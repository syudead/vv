// clefrelay adapts Ollama judging and chat requests to Workers AI for development without a local Ollama server.
// Run CLOUDFLARE_ACCOUNT_ID=<id> go run ./scripts/clefrelay, then select http://127.0.0.1:11434 and clef, clef-flash
// or clef-2.
// The assistant's generation model is one of the function calling chat models in chat.go, such as llama3.3:70b;
// /api/show reports which of them take tools and images.
//
// Set CLOUDFLARE_API_TOKEN unless the proxy supplies authentication. Connection checks stay local; use "Test judging" to verify Workers AI.
// The adapter tiles more images than the model takes (four, or 32 for clef-2), drops keep_alive, relays tools and tool calls as OpenAI-style function
// calling (reading the Gemma calls Workers AI leaves in the reasoning), logs every chat answer, and converts Workers AI
// responses and errors to Ollama format.
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/syudead/vv/internal/ollama"
)

// decisionModels maps each Clef model on Workers AI to the most images it accepts on one request.
var decisionModels = map[string]int{"clef": 4, "clef-flash": 4, "clef-2": 32}

// models lists the decision models in the order /api/tags reports them.
var models = []string{"clef", "clef-flash", "clef-2"}

// Workers AI normally responds in seconds, well below the product Ollama timeout.
const requestTimeout = 2 * time.Minute

// Limit both request and response bodies.
const maxBodyBytes = 64 << 20

type config struct {
	addr    string
	account string
	baseURL string
	token   string
}

func main() {
	cfg := config{token: os.Getenv("CLOUDFLARE_API_TOKEN")}
	flag.StringVar(&cfg.addr, "addr", "127.0.0.1:11434", "受け付けるアドレス（Ollama の既定と同じ）")
	flag.StringVar(&cfg.account, "account", os.Getenv("CLOUDFLARE_ACCOUNT_ID"), "Cloudflare の Account ID（既定は CLOUDFLARE_ACCOUNT_ID）")
	flag.StringVar(&cfg.baseURL, "base-url", "https://api.cloudflare.com/client/v4", "Cloudflare API の URL")
	flag.Parse()
	if cfg.account == "" {
		fmt.Fprintln(os.Stderr, "clefrelay: Account ID が無い（-account か CLOUDFLARE_ACCOUNT_ID）")
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := &http.Server{
		Addr:              cfg.addr,
		Handler:           newRelay(cfg, &http.Client{Timeout: requestTimeout}),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	log.Printf("clefrelay: listening on http://%s, relaying to Workers AI account %s", cfg.addr, cfg.account)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("clefrelay: %v", err)
	}
}

type workersImage struct {
	ContentType string `json:"content_type"`
	Base64      string `json:"base64"`
}

// workersRequest is ollama.DecisionRequest without keep_alive, with typed images.
type workersRequest struct {
	Model     string                             `json:"model"`
	State     map[string]string                  `json:"state"`
	Images    []workersImage                     `json:"images,omitempty"`
	Questions map[string]ollama.DecisionQuestion `json:"questions"`
}

type workersResponse struct {
	Success bool `json:"success"`
	Result  *struct {
		Answers json.RawMessage `json:"answers"`
		Usage   struct {
			InputTokens int `json:"input_tokens"`
		} `json:"usage"`
	} `json:"result"`
	Errors []workersError `json:"errors"`
}

// The product recognizes any nonempty /api/version response as Ollama.
const relayVersion = "0.0.0-clefrelay"

func newRelay(cfg config, client *http.Client) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"version": relayVersion})
	})
	mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, _ *http.Request) {
		var list []map[string]string
		for _, m := range models {
			list = append(list, map[string]string{"name": m + ":latest", "model": m + ":latest"})
		}
		for _, m := range chatModelNames() {
			list = append(list, map[string]string{"name": m, "model": m})
		}
		writeJSON(w, http.StatusOK, map[string]any{"models": list})
	})
	mux.HandleFunc("POST /api/show", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes)).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "cannot read the request: "+err.Error())
			return
		}
		capabilities, ok := showCapabilities(in.Model)
		if !ok {
			writeError(w, http.StatusNotFound, fmt.Sprintf("model '%s' not found", in.Model))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"capabilities": capabilities})
	})
	mux.HandleFunc("GET /api/ps", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, loadedModels())
	})
	mux.HandleFunc("POST /v1/systemone", func(w http.ResponseWriter, r *http.Request) {
		relay(w, r, cfg, client)
	})
	mux.HandleFunc("POST /api/chat", func(w http.ResponseWriter, r *http.Request) {
		relayChat(w, r, cfg, client)
	})
	return mux
}

func relay(w http.ResponseWriter, r *http.Request, cfg config, client *http.Client) {
	started := time.Now()
	var in ollama.DecisionRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "cannot read the request: "+err.Error())
		return
	}
	model := strings.TrimSuffix(strings.TrimSpace(in.Model), ":latest")
	maxImages, ok := decisionModels[model]
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("model %q is not on Workers AI; use one of %s", in.Model,
			strings.Join(models, ", ")))
		return
	}
	images, err := workersImages(in.Images, maxImages)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	body, err := json.Marshal(workersRequest{Model: model, State: in.State, Images: images, Questions: in.Questions})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	url := fmt.Sprintf("%s/accounts/%s/ai/run/@cf/cloudflare/%s", strings.TrimRight(cfg.baseURL, "/"), cfg.account, model)
	status, raw, err := postWorkers(r, cfg, client, url, body)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	var out workersResponse
	decodeErr := json.Unmarshal(raw, &out)

	if status == http.StatusOK && decodeErr == nil && out.Success && out.Result != nil {
		log.Printf("clefrelay: %s %d questions, %d→%d images, %d tokens, %s",
			model, len(in.Questions), len(in.Images), len(images), out.Result.Usage.InputTokens,
			time.Since(started).Round(time.Millisecond))
		writeJSON(w, http.StatusOK, map[string]any{"model": model, "answers": out.Result.Answers})
		return
	}
	message := errorMessage(status, out.Errors)
	log.Printf("clefrelay: %s failed (%d): %s", model, status, message)
	writeError(w, errorStatus(status), message)
}

// postWorkers sends one Workers AI request with the relay's credentials and reads its whole answer.
func postWorkers(r *http.Request, cfg config, client *http.Client, url string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("cannot reach Workers AI: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return 0, nil, fmt.Errorf("cannot read the Workers AI response: %w", err)
	}
	return resp.StatusCode, raw, nil
}

type workersError struct {
	Message string `json:"message"`
}

func errorMessage(status int, errs []workersError) string {
	messages := make([]string, 0, len(errs))
	for _, e := range errs {
		messages = append(messages, e.Message)
	}
	if message := strings.Join(messages, "; "); message != "" {
		return message
	}
	return fmt.Sprintf("Workers AI answered %d", status)
}

// errorStatus keeps a Workers AI error status and turns an unreadable success into a gateway error.
func errorStatus(status int) int {
	if status < 400 {
		return http.StatusBadGateway
	}
	return status
}

// Tile more images than the model takes instead of discarding later scenes.
func workersImages(encoded []string, maxImages int) ([]workersImage, error) {
	if len(encoded) == 0 {
		return nil, nil
	}
	decoded := make([][]byte, len(encoded))
	for i, s := range encoded {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("image %d is not base64: %w", i, err)
		}
		decoded[i] = b
	}
	if len(decoded) <= maxImages {
		images := make([]workersImage, len(decoded))
		for i, b := range decoded {
			images[i] = workersImage{ContentType: http.DetectContentType(b), Base64: base64.StdEncoding.EncodeToString(b)}
		}
		return images, nil
	}
	tiled, err := ollama.Tile(decoded)
	if err != nil {
		return nil, err
	}
	return []workersImage{{ContentType: "image/jpeg", Base64: base64.StdEncoding.EncodeToString(tiled)}}, nil
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
