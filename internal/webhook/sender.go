// Package webhook delivers signed video notices to receivers as Standard Webhooks defines; see
// docs/design-docs/webhooks.md. Only domain is an internal dependency; see ARCHITECTURE.md.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/syudead/vv/internal/domain"
)

const (
	requestTimeout = 10 * time.Second
	// Read a little of the answer so the connection can be reused.
	maxResponseBytes = 64 << 10
)

type Sender struct {
	http *http.Client
	now  func() time.Time
}

// New refuses redirects, which would hand a signed notice to a receiver the owner did not register.
func New() *Sender {
	return &Sender{
		http: &http.Client{
			Timeout:       requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now: time.Now,
	}
}

type payload struct {
	Type      domain.WebhookEvent `json:"type"`
	Timestamp time.Time           `json:"timestamp"`
	Data      payloadData         `json:"data"`
}

type payloadData struct {
	ID         int64  `json:"id"`
	ContentKey string `json:"contentKey"`
}

// Send makes one attempt and returns the response status. Errors leave out the URL, which may hold a credential.
func (s *Sender) Send(ctx context.Context, message domain.WebhookMessage) (int, error) {
	key, err := domain.WebhookSecretKey(message.Secret)
	if err != nil {
		return 0, err
	}
	body, err := json.Marshal(payload{
		Type: message.Notice.Event, Timestamp: message.Notice.At.UTC(),
		Data: payloadData{ID: message.Notice.Video.ID, ContentKey: message.Notice.Video.ContentKey},
	})
	if err != nil {
		return 0, fmt.Errorf("cannot build the webhook body: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, message.URL, bytes.NewReader(body))
	if err != nil {
		return 0, withoutURL(err)
	}
	timestamp := strconv.FormatInt(s.now().Unix(), 10)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "vvmdm")
	request.Header.Set("Webhook-Id", message.ID)
	request.Header.Set("Webhook-Timestamp", timestamp)
	request.Header.Set("Webhook-Signature", sign(key, message.ID, timestamp, body))
	response, err := s.http.Do(request)
	if err != nil {
		return 0, withoutURL(err)
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.CopyN(io.Discard, response.Body, maxResponseBytes)
	return response.StatusCode, nil
}

func sign(key []byte, id, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + timestamp + "."))
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func withoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("cannot deliver the webhook: %w", urlErr.Err)
	}
	return fmt.Errorf("cannot deliver the webhook: %w", err)
}
