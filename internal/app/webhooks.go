package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/syudead/vv/internal/domain"
)

type WebhookStore interface {
	// Webhooks lists every receiver, oldest first.
	Webhooks(ctx context.Context) ([]domain.Webhook, error)
	// Webhook returns domain.ErrNotFound for a missing receiver, as UpdateWebhook does.
	Webhook(ctx context.Context, id int64) (domain.Webhook, error)
	AddWebhook(ctx context.Context, change domain.WebhookChange, secret string, now time.Time) (domain.Webhook, error)
	UpdateWebhook(ctx context.Context, id int64, change domain.WebhookChange) (domain.Webhook, error)
	// DisableWebhook switches a receiver off unless its URL changed.
	DisableWebhook(ctx context.Context, id int64, url string) error
	DeleteWebhook(ctx context.Context, id int64) error
	// WebhookVideos lists the videos the external API lists.
	WebhookVideos(ctx context.Context) ([]domain.WebhookVideo, error)
}

// WebhookSender makes one signed attempt. An error means no response arrived.
type WebhookSender interface {
	Send(ctx context.Context, message domain.WebhookMessage) (status int, err error)
}

const (
	// webhookSettle gathers a burst of changes into one pass and lets edit times, which count seconds, pass.
	webhookSettle = 2 * time.Second

	webhookSecretBytes    = 32
	webhookMessageIDBytes = 16
)

// webhookRetryDelays separate the attempts at one notice; after the last one it is given up.
var webhookRetryDelays = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute}

// Webhooks tells receivers which videos were added, updated or removed; see docs/design-docs/webhooks.md.
type Webhooks struct {
	store  WebhookStore
	sender WebhookSender
	logger *slog.Logger
	now    func() time.Time
	wake   chan struct{}

	// passMu orders passes over the video list; snapshot is nil while no receiver is enabled.
	passMu   sync.Mutex
	snapshot domain.WebhookSnapshot

	mu        sync.Mutex
	receivers map[int64]*webhookReceiver
}

type webhookReceiver struct {
	queue   domain.WebhookQueue
	sending bool
	// failing is set after a notice was given up; the next ones get one attempt each until one arrives.
	failing bool
	last    domain.WebhookDelivery
}

type WebhooksOptions struct {
	Store  WebhookStore
	Sender WebhookSender
	Logger *slog.Logger
}

func NewWebhooks(opts WebhooksOptions) *Webhooks {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Webhooks{
		store: opts.Store, sender: opts.Sender, logger: logger, now: time.Now,
		wake: make(chan struct{}, 1), receivers: map[int64]*webhookReceiver{},
	}
}

func (w *Webhooks) List(ctx context.Context) ([]domain.WebhookState, error) {
	webhooks, err := w.store.Webhooks(ctx)
	if err != nil {
		return nil, err
	}
	states := make([]domain.WebhookState, 0, len(webhooks))
	for _, webhook := range webhooks {
		states = append(states, w.state(webhook))
	}
	return states, nil
}

// Create generates the signing key when secret is empty. Only this result carries the key.
func (w *Webhooks) Create(ctx context.Context, change domain.WebhookChange, secret string) (domain.WebhookState, error) {
	change, err := domain.NormalizeWebhookChange(change)
	if err != nil {
		return domain.WebhookState{}, err
	}
	if secret == "" {
		secret = domain.WebhookSecretPrefix + base64.StdEncoding.EncodeToString(randomBytes(webhookSecretBytes))
	} else if _, err := domain.WebhookSecretKey(secret); err != nil {
		return domain.WebhookState{}, err
	}
	webhook, err := w.store.AddWebhook(ctx, change, secret, w.now())
	if err != nil {
		return domain.WebhookState{}, err
	}
	w.startTracking(ctx)
	return w.state(webhook), nil
}

// Update drops the waiting notices of a receiver it switches off.
func (w *Webhooks) Update(ctx context.Context, id int64, change domain.WebhookChange) (domain.WebhookState, error) {
	change, err := domain.NormalizeWebhookChange(change)
	if err != nil {
		return domain.WebhookState{}, err
	}
	webhook, err := w.store.UpdateWebhook(ctx, id, change)
	if err != nil {
		return domain.WebhookState{}, err
	}
	w.startTracking(ctx)
	return w.state(webhook), nil
}

// Delete is a no-op for a missing receiver.
func (w *Webhooks) Delete(ctx context.Context, id int64) error {
	return w.store.DeleteWebhook(ctx, id)
}

// VideosChanged asks for a pass after any change that can alter the external video list.
func (w *Webhooks) VideosChanged() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Run passes over the video list after changes and delivers notices until ctx ends. Unsent notices are not kept
// across a restart; a receiver catches up by reading the list.
func (w *Webhooks) Run(ctx context.Context) {
	var senders sync.WaitGroup
	defer senders.Wait()
	w.startTracking(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		}
		if !sleepFor(ctx, webhookSettle) {
			return
		}
		webhooks, notices, unsettled, err := w.pass(ctx)
		if err != nil {
			if ctx.Err() == nil {
				w.logger.Warn("could not look for changed videos for the webhooks", slog.Any("error", err))
			}
			continue
		}
		if unsettled {
			w.VideosChanged()
		}
		for _, webhook := range webhooks {
			if w.enqueue(webhook, notices) {
				senders.Go(func() { w.deliver(ctx, webhook.ID) })
			}
		}
	}
}

// startTracking takes the first snapshot, so a new receiver is told only what changes from here on.
func (w *Webhooks) startTracking(ctx context.Context) {
	w.passMu.Lock()
	defer w.passMu.Unlock()
	if w.snapshot != nil {
		return
	}
	if _, _, _, err := w.passLocked(ctx); err != nil && ctx.Err() == nil {
		w.logger.Warn("could not read the videos for the webhooks", slog.Any("error", err))
	}
}

func (w *Webhooks) pass(ctx context.Context) ([]domain.Webhook, []domain.WebhookNotice, bool, error) {
	w.passMu.Lock()
	defer w.passMu.Unlock()
	return w.passLocked(ctx)
}

func (w *Webhooks) passLocked(ctx context.Context) ([]domain.Webhook, []domain.WebhookNotice, bool, error) {
	webhooks, err := w.enabled(ctx)
	if err != nil {
		return nil, nil, false, err
	}
	if len(webhooks) == 0 {
		w.snapshot = nil
		return nil, nil, false, nil
	}
	now := w.now()
	videos, err := w.store.WebhookVideos(ctx)
	if err != nil {
		return nil, nil, false, err
	}
	if w.snapshot == nil {
		w.snapshot = domain.NewWebhookSnapshot(videos)
		return webhooks, nil, false, nil
	}
	notices, unsettled := w.snapshot.Advance(videos, now, now.Add(-time.Second))
	return webhooks, notices, unsettled, nil
}

func (w *Webhooks) enabled(ctx context.Context) ([]domain.Webhook, error) {
	webhooks, err := w.store.Webhooks(ctx)
	if err != nil {
		return nil, err
	}
	enabled := webhooks[:0]
	for _, webhook := range webhooks {
		if webhook.Enabled {
			enabled = append(enabled, webhook)
		}
	}
	return enabled, nil
}

// enqueue reports whether the receiver needs a sender started.
func (w *Webhooks) enqueue(webhook domain.Webhook, notices []domain.WebhookNotice) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	receiver := w.receivers[webhook.ID]
	if receiver == nil {
		receiver = &webhookReceiver{}
		w.receivers[webhook.ID] = receiver
	}
	for _, notice := range notices {
		if webhook.Wants(notice.Event) {
			receiver.queue.Add(notice)
		}
	}
	if receiver.sending || receiver.queue.Empty() {
		return false
	}
	receiver.sending = true
	return true
}

// deliver sends one receiver's notices in order, so a stopped receiver delays no other one.
func (w *Webhooks) deliver(ctx context.Context, id int64) {
	for {
		notice, retries, ok := w.next(id)
		if !ok {
			return
		}
		delivery, err := w.send(ctx, id, notice, retries)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			w.stop(ctx, id, err)
			return
		}
		if delivery.Gone() {
			w.logger.Info("switched off a webhook whose receiver answered 410", slog.Int64("webhook", id))
			w.forget(id, delivery)
			return
		}
	}
}

// errWebhookOff ends the deliveries of a receiver that is gone or switched off.
var errWebhookOff = errors.New("the webhook is switched off")

// send retries one notice and reads the receiver again before each attempt, so an edit takes effect at once.
func (w *Webhooks) send(
	ctx context.Context, id int64, notice domain.WebhookNotice, retries []time.Duration,
) (domain.WebhookDelivery, error) {
	messageID := "msg_" + base64.RawURLEncoding.EncodeToString(randomBytes(webhookMessageIDBytes))
	for attempt := 0; ; attempt++ {
		webhook, err := w.store.Webhook(ctx, id)
		if errors.Is(err, domain.ErrNotFound) || (err == nil && !webhook.Enabled) {
			return domain.WebhookDelivery{}, errWebhookOff
		}
		if err != nil {
			return domain.WebhookDelivery{}, err
		}
		if !webhook.Wants(notice.Event) {
			return domain.WebhookDelivery{}, nil
		}
		status, sendErr := w.sender.Send(ctx, domain.WebhookMessage{
			ID: messageID, URL: webhook.URL, Secret: webhook.Secret, Notice: notice,
		})
		if ctx.Err() != nil {
			return domain.WebhookDelivery{}, ctx.Err()
		}
		delivery := domain.WebhookDelivery{At: w.now(), Status: status}
		if delivery.Gone() {
			return delivery, w.store.DisableWebhook(ctx, id, webhook.URL)
		}
		givenUp := !delivery.Delivered() && attempt == len(retries)
		w.record(id, delivery, givenUp)
		if delivery.Delivered() {
			return delivery, nil
		}
		if givenUp {
			w.logger.Warn("gave up a webhook delivery", slog.Int64("webhook", id), slog.Int("status", status),
				slog.String("event", string(notice.Event)), slog.Any("error", sendErr))
			return delivery, nil
		}
		if !sleepFor(ctx, retries[attempt]) {
			return delivery, ctx.Err()
		}
	}
}

func (w *Webhooks) next(id int64) (domain.WebhookNotice, []time.Duration, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	receiver := w.receivers[id]
	notice, ok := receiver.queue.Next()
	if !ok {
		receiver.sending = false
		return domain.WebhookNotice{}, nil, false
	}
	if receiver.failing {
		return notice, nil, true
	}
	return notice, webhookRetryDelays, true
}

func (w *Webhooks) record(id int64, delivery domain.WebhookDelivery, givenUp bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	receiver := w.receivers[id]
	receiver.last = delivery
	if delivery.Delivered() || givenUp {
		receiver.failing = givenUp
	}
}

func (w *Webhooks) stop(ctx context.Context, id int64, err error) {
	if !errors.Is(err, errWebhookOff) && ctx.Err() == nil {
		w.logger.Warn("could not deliver to a webhook", slog.Int64("webhook", id), slog.Any("error", err))
	}
	w.mu.Lock()
	last := w.receivers[id].last
	w.mu.Unlock()
	w.forget(id, last)
}

// forget drops the waiting notices and keeps the latest delivery for the settings page.
func (w *Webhooks) forget(id int64, last domain.WebhookDelivery) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.receivers[id] = &webhookReceiver{last: last}
}

func (w *Webhooks) state(webhook domain.Webhook) domain.WebhookState {
	w.mu.Lock()
	defer w.mu.Unlock()
	state := domain.WebhookState{Webhook: webhook}
	if receiver := w.receivers[webhook.ID]; receiver != nil {
		state.Last = receiver.last
	}
	return state
}

func randomBytes(size int) []byte {
	out := make([]byte, size)
	// Read never fails; it stops the process when the system has no random source.
	_, _ = rand.Read(out)
	return out
}

// sleepFor reports false when ctx ends first.
func sleepFor(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
