package webhook

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/syudead/vv/internal/domain"
)

// The key, id, timestamp, body and signature are the example of the Standard Webhooks specification's libraries.
func TestSignMatchesStandardWebhooks(t *testing.T) {
	key, err := domain.WebhookSecretKey("whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw")
	if err != nil {
		t.Fatal(err)
	}
	got := sign(key, "msg_p5jXN8AQM9LWM0D4loKWxJek", "1614265330", []byte(`{"test": 2432232314}`))
	if got != "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE=" {
		t.Errorf("signature = %s", got)
	}
}

func message(url string) domain.WebhookMessage {
	return domain.WebhookMessage{
		ID: "msg_1", URL: url, Secret: "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw",
		Notice: domain.WebhookNotice{
			Event: domain.WebhookVideoAdded, Video: domain.WebhookVideo{ID: 7, ContentKey: "abc"}, At: time.Unix(100, 0),
		},
	}
}

func TestSendPostsTheSignedNotice(t *testing.T) {
	var got *http.Request
	var body []byte
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer receiver.Close()
	sender := New()
	sender.now = func() time.Time { return time.Unix(200, 0) }

	status, err := sender.Send(t.Context(), message(receiver.URL+"/hook"))
	if err != nil || status != http.StatusAccepted {
		t.Fatalf("status = %d, err = %v", status, err)
	}
	if got.Method != http.MethodPost || got.URL.Path != "/hook" || got.Header.Get("Content-Type") != "application/json" {
		t.Errorf("request = %s %s %v", got.Method, got.URL, got.Header)
	}
	want := `{"type":"video.added","timestamp":"1970-01-01T00:01:40Z","data":{"id":7,"contentKey":"abc"}}`
	if string(body) != want {
		t.Errorf("body = %s", body)
	}
	key, _ := domain.WebhookSecretKey("whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw")
	if got.Header.Get("webhook-id") != "msg_1" || got.Header.Get("webhook-timestamp") != "200" ||
		got.Header.Get("webhook-signature") != sign(key, "msg_1", "200", body) {
		t.Errorf("headers = %v", got.Header)
	}
}

func TestSendDoesNotFollowRedirects(t *testing.T) {
	followed := false
	mux := http.NewServeMux()
	mux.HandleFunc("/other", func(http.ResponseWriter, *http.Request) { followed = true })
	mux.Handle("/hook", http.RedirectHandler("/other", http.StatusTemporaryRedirect))
	receiver := httptest.NewServer(mux)
	defer receiver.Close()

	status, err := New().Send(t.Context(), message(receiver.URL+"/hook"))
	if err != nil || status != http.StatusTemporaryRedirect || followed {
		t.Errorf("status = %d, err = %v, followed = %v", status, err, followed)
	}
}

func TestSendErrorLeavesOutTheURL(t *testing.T) {
	receiver := httptest.NewServer(http.NotFoundHandler())
	url := receiver.URL
	receiver.Close()
	status, err := New().Send(t.Context(), message(url+"/hook?token=hidden"))
	if err == nil || status != 0 || strings.Contains(err.Error(), "hidden") {
		t.Errorf("status = %d, err = %v", status, err)
	}
}
