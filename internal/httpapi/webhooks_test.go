package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
)

// fakeWebhooks answers with state or err and keeps the last arguments.
type fakeWebhooks struct {
	state  domain.WebhookState
	err    error
	id     int64
	change domain.WebhookChange
	secret string
}

func (f *fakeWebhooks) List(context.Context) ([]domain.WebhookState, error) {
	return []domain.WebhookState{f.state}, f.err
}

func (f *fakeWebhooks) Create(_ context.Context, change domain.WebhookChange, secret string) (domain.WebhookState, error) {
	f.change, f.secret = change, secret
	return f.state, f.err
}

func (f *fakeWebhooks) Update(_ context.Context, id int64, change domain.WebhookChange) (domain.WebhookState, error) {
	f.id, f.change = id, change
	return f.state, f.err
}

func (f *fakeWebhooks) Delete(_ context.Context, id int64) error {
	f.id = id
	return f.err
}

func webhookEnv(t *testing.T, webhooks *fakeWebhooks) func(method, target, body string) (int, string) {
	t.Helper()
	env := newAuthEnv(t, t.TempDir(), Options{Webhooks: webhooks})
	cookie := env.setup()
	return func(method, target, body string) (int, string) {
		rec := env.serve(authRequest{method: method, target: target, body: body, cookies: []*http.Cookie{cookie}})
		return rec.Code, rec.Body.String()
	}
}

func TestWebhookSecretAppearsOnlyAtRegistration(t *testing.T) {
	webhooks := &fakeWebhooks{state: domain.WebhookState{Webhook: domain.Webhook{
		ID: 3, URL: "http://a.test", Events: domain.WebhookEvents[:1], Enabled: true, Secret: "whsec_key",
		CreatedAt: time.Unix(0, 0),
	}}}
	call := webhookEnv(t, webhooks)

	code, body := call(http.MethodPost, "/api/webhooks", `{"url":"http://a.test","events":["video.added"],"secret":"whsec_key"}`)
	var created gen.CreatedWebhook
	if err := json.Unmarshal([]byte(body), &created); err != nil || code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	if created.Secret != "whsec_key" || webhooks.secret != "whsec_key" || !webhooks.change.Enabled ||
		webhooks.change.URL != "http://a.test" || !slices.Equal(webhooks.change.Events, domain.WebhookEvents[:1]) {
		t.Errorf("created = %s, change = %+v", body, webhooks.change)
	}

	code, body = call(http.MethodGet, "/api/webhooks", "")
	if code != http.StatusOK || strings.Contains(body, "whsec_key") || !strings.Contains(body, `"lastDelivery":null`) {
		t.Errorf("list: %d %s", code, body)
	}
}

func TestUpdateAndDeleteWebhook(t *testing.T) {
	webhooks := &fakeWebhooks{state: domain.WebhookState{
		Webhook: domain.Webhook{ID: 3}, Last: domain.WebhookDelivery{At: time.Unix(0, 0)},
	}}
	call := webhookEnv(t, webhooks)
	code, body := call(http.MethodPut, "/api/webhooks/3", `{"url":"http://b.test","events":["video.removed"],"enabled":false}`)
	if code != http.StatusOK || webhooks.id != 3 || webhooks.change.Enabled || webhooks.change.URL != "http://b.test" ||
		!strings.Contains(body, `"delivered":false`) || !strings.Contains(body, `"status":null`) {
		t.Errorf("update: %d %s, change = %+v", code, body, webhooks.change)
	}
	if code, body := call(http.MethodDelete, "/api/webhooks/4", ""); code != http.StatusNoContent || webhooks.id != 4 {
		t.Errorf("delete: %d %s, id = %d", code, body, webhooks.id)
	}
}

func TestWebhookErrors(t *testing.T) {
	webhooks := &fakeWebhooks{}
	call := webhookEnv(t, webhooks)
	for _, test := range []struct {
		err    error
		status int
		reason string
	}{
		{domain.ErrInvalidWebhookURL, http.StatusBadRequest, "webhook_url_invalid"},
		{domain.ErrInvalidWebhookEvents, http.StatusBadRequest, "webhook_events_invalid"},
		{domain.ErrInvalidWebhookSecret, http.StatusBadRequest, "webhook_secret_invalid"},
		{domain.ErrNotFound, http.StatusNotFound, "not_found"},
	} {
		webhooks.err = test.err
		code, body := call(http.MethodPut, "/api/webhooks/1", `{"url":"","events":[],"enabled":true}`)
		if code != test.status || !strings.Contains(body, test.reason) {
			t.Errorf("%v: %d %s", test.err, code, body)
		}
	}
}
