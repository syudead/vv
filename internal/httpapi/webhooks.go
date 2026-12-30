package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
)

// Webhooks manages the receivers of video events.
type Webhooks interface {
	List(ctx context.Context) ([]domain.WebhookState, error)
	// Create generates the signing key when secret is empty.
	Create(ctx context.Context, change domain.WebhookChange, secret string) (domain.WebhookState, error)
	Update(ctx context.Context, id int64, change domain.WebhookChange) (domain.WebhookState, error)
	// Delete is a no-op for a missing receiver.
	Delete(ctx context.Context, id int64) error
}

func (s *server) webhooksConfigured(w http.ResponseWriter) bool {
	if s.webhooks == nil {
		s.internalError(w, "Webhook storage is not configured.", nil)
		return false
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	return true
}

func (s *server) ListWebhooks(w http.ResponseWriter, r *http.Request) {
	if !s.webhooksConfigured(w) {
		return
	}
	webhooks, err := s.webhooks.List(r.Context())
	if err != nil {
		s.internalError(w, "Could not load the webhooks.", err)
		return
	}
	items := make([]gen.Webhook, 0, len(webhooks))
	for _, webhook := range webhooks {
		items = append(items, toWebhook(webhook))
	}
	writeJSON(w, http.StatusOK, gen.WebhookList{Items: items}, s.logger)
}

func (s *server) CreateWebhook(w http.ResponseWriter, r *http.Request) {
	var body gen.CreateWebhookRequest
	if !s.readJSONBody(w, r, &body) || !s.webhooksConfigured(w) {
		return
	}
	secret := ""
	if body.Secret != nil {
		secret = *body.Secret
	}
	webhook, err := s.webhooks.Create(r.Context(), domain.WebhookChange{
		URL: body.Url, Events: toWebhookEvents(body.Events), Enabled: true,
	}, secret)
	if err != nil {
		s.writeWebhookError(w, "Could not register the webhook.", err)
		return
	}
	writeJSON(w, http.StatusCreated, gen.CreatedWebhook{Webhook: toWebhook(webhook), Secret: webhook.Secret}, s.logger)
}

func (s *server) UpdateWebhook(w http.ResponseWriter, r *http.Request, id gen.WebhookId) {
	var body gen.UpdateWebhookRequest
	if !s.readJSONBody(w, r, &body) || !s.webhooksConfigured(w) {
		return
	}
	webhook, err := s.webhooks.Update(r.Context(), id, domain.WebhookChange{
		URL: body.Url, Events: toWebhookEvents(body.Events), Enabled: body.Enabled,
	})
	if err != nil {
		s.writeWebhookError(w, "Could not change the webhook.", err)
		return
	}
	writeJSON(w, http.StatusOK, toWebhook(webhook), s.logger)
}

func (s *server) DeleteWebhook(w http.ResponseWriter, r *http.Request, id gen.WebhookId) {
	if !s.webhooksConfigured(w) {
		return
	}
	if err := s.webhooks.Delete(r.Context(), id); err != nil {
		s.internalError(w, "Could not delete the webhook.", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) writeWebhookError(w http.ResponseWriter, message string, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidWebhookURL):
		s.invalidRequestReason(w, reasonWebhookURLInvalid, "Enter an http or https URL without credentials or a fragment.")
	case errors.Is(err, domain.ErrInvalidWebhookEvents):
		s.invalidRequestReason(w, reasonWebhookEventsInvalid, "Choose at least one known event.")
	case errors.Is(err, domain.ErrInvalidWebhookSecret):
		s.invalidRequestReason(w, reasonWebhookSecretInvalid,
			"The signing key must be whsec_ followed by 24 to 64 bytes in base64.")
	case errors.Is(err, domain.ErrNotFound):
		s.notFound(w, "The webhook was not found.")
	default:
		s.internalError(w, message, err)
	}
}

func toWebhookEvents(events []gen.WebhookEvent) []domain.WebhookEvent {
	out := make([]domain.WebhookEvent, 0, len(events))
	for _, event := range events {
		out = append(out, domain.WebhookEvent(event))
	}
	return out
}

func toWebhook(state domain.WebhookState) gen.Webhook {
	out := gen.Webhook{
		Id: state.ID, Url: state.URL, Events: make([]gen.WebhookEvent, 0, len(state.Events)),
		Enabled: state.Enabled, CreatedAt: state.CreatedAt.UTC(),
	}
	for _, event := range state.Events {
		out.Events = append(out.Events, gen.WebhookEvent(event))
	}
	if state.Last.At.IsZero() {
		return out
	}
	delivery := gen.WebhookDelivery{At: state.Last.At.UTC(), Delivered: state.Last.Delivered()}
	if state.Last.Status != 0 {
		status := state.Last.Status
		delivery.Status = &status
	}
	out.LastDelivery = &delivery
	return out
}
