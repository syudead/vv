package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/syudead/vv/internal/domain"
)

// fakeWebhookStore holds the receivers and the external video list in memory.
type fakeWebhookStore struct {
	mu       sync.Mutex
	webhooks []domain.Webhook
	videos   []domain.WebhookVideo
}

func (f *fakeWebhookStore) Webhooks(context.Context) ([]domain.Webhook, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.webhooks), nil
}

func (f *fakeWebhookStore) Webhook(_ context.Context, id int64) (domain.Webhook, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, webhook := range f.webhooks {
		if webhook.ID == id {
			return webhook, nil
		}
	}
	return domain.Webhook{}, domain.ErrNotFound
}

func (f *fakeWebhookStore) AddWebhook(
	_ context.Context, change domain.WebhookChange, secret string, now time.Time,
) (domain.Webhook, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	webhook := domain.Webhook{
		ID: int64(len(f.webhooks) + 1), URL: change.URL, Events: change.Events, Enabled: change.Enabled,
		Secret: secret, CreatedAt: now,
	}
	f.webhooks = append(f.webhooks, webhook)
	return webhook, nil
}

func (f *fakeWebhookStore) UpdateWebhook(_ context.Context, id int64, change domain.WebhookChange) (domain.Webhook, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.webhooks {
		if f.webhooks[i].ID == id {
			f.webhooks[i].URL, f.webhooks[i].Events, f.webhooks[i].Enabled = change.URL, change.Events, change.Enabled
			return f.webhooks[i], nil
		}
	}
	return domain.Webhook{}, domain.ErrNotFound
}

func (f *fakeWebhookStore) DisableWebhook(_ context.Context, id int64, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.webhooks {
		if f.webhooks[i].ID == id {
			f.webhooks[i].Enabled = false
		}
	}
	return nil
}

func (f *fakeWebhookStore) DeleteWebhook(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.webhooks = slices.DeleteFunc(f.webhooks, func(webhook domain.Webhook) bool { return webhook.ID == id })
	return nil
}

func (f *fakeWebhookStore) WebhookVideos(context.Context) ([]domain.WebhookVideo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.videos), nil
}

func (f *fakeWebhookStore) setVideos(ids ...int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.videos = nil
	for _, id := range ids {
		f.videos = append(f.videos, domain.WebhookVideo{ID: id, ContentKey: "key"})
	}
}

// fakeWebhookSender answers by URL, with 200 for others and a transport error for status zero.
type fakeWebhookSender struct {
	mu       sync.Mutex
	statuses map[string]int
	sent     []domain.WebhookMessage
}

func (f *fakeWebhookSender) Send(_ context.Context, message domain.WebhookMessage) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, message)
	status, ok := f.statuses[message.URL]
	if !ok {
		return 200, nil
	}
	if status == 0 {
		return 0, errors.New("no answer")
	}
	return status, nil
}

func (f *fakeWebhookSender) answer(url string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statuses[url] = status
}

func (f *fakeWebhookSender) take() []domain.WebhookMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	sent := f.sent
	f.sent = nil
	return sent
}

type webhookFixture struct {
	t        *testing.T
	store    *fakeWebhookStore
	sender   *fakeWebhookSender
	webhooks *Webhooks
}

const webhookTestURL = "http://receiver.test/hook"

func runWebhooks(t *testing.T, test func(f *webhookFixture)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		f := &webhookFixture{t: t, store: &fakeWebhookStore{}, sender: &fakeWebhookSender{statuses: map[string]int{}}}
		f.webhooks = NewWebhooks(WebhooksOptions{Store: f.store, Sender: f.sender})
		ctx, cancel := context.WithCancel(t.Context())
		var done sync.WaitGroup
		done.Go(func() { f.webhooks.Run(ctx) })
		defer done.Wait()
		defer cancel()
		test(f)
	})
}

func (f *webhookFixture) create(url string, events ...domain.WebhookEvent) domain.WebhookState {
	f.t.Helper()
	state, err := f.webhooks.Create(f.t.Context(), domain.WebhookChange{URL: url, Events: events, Enabled: true}, "")
	if err != nil {
		f.t.Fatal(err)
	}
	return state
}

// changeVideos publishes a new list and waits out one pass.
func (f *webhookFixture) changeVideos(ids ...int64) {
	f.store.setVideos(ids...)
	f.webhooks.VideosChanged()
	time.Sleep(webhookSettle)
	synctest.Wait()
}

func TestWebhooksTellOnlyChangesAfterRegistration(t *testing.T) {
	runWebhooks(t, func(f *webhookFixture) {
		f.changeVideos(1)
		created := f.create(webhookTestURL, domain.WebhookVideoAdded)
		if _, err := domain.WebhookSecretKey(created.Secret); err != nil || !created.Last.At.IsZero() {
			f.t.Errorf("created = %+v, err = %v", created, err)
		}
		f.changeVideos(2)
		sent := f.sender.take()
		if len(sent) != 1 || sent[0].Notice.Event != domain.WebhookVideoAdded || sent[0].Notice.Video.ID != 2 ||
			sent[0].Secret != created.Secret || !strings.HasPrefix(sent[0].ID, "msg_") {
			f.t.Errorf("sent = %+v", sent)
		}
		states, err := f.webhooks.List(f.t.Context())
		if err != nil || !states[0].Last.Delivered() {
			f.t.Errorf("states = %+v, err = %v", states, err)
		}
	})
}

func TestWebhooksRetryThenTryEachNoticeOnceUntilOneArrives(t *testing.T) {
	runWebhooks(t, func(f *webhookFixture) {
		f.create(webhookTestURL, domain.WebhookEvents...)
		f.sender.answer(webhookTestURL, 500)
		f.changeVideos(1, 2)
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		sent := f.sender.take()
		if len(sent) != len(webhookRetryDelays)+2 {
			f.t.Fatalf("attempts = %d", len(sent))
		}
		for _, message := range sent[:len(webhookRetryDelays)+1] {
			if message.ID != sent[0].ID || message.Notice.Video.ID != 1 {
				f.t.Errorf("a retry sent %+v", message)
			}
		}
		f.sender.answer(webhookTestURL, 200)
		f.changeVideos(1, 2, 3)
		f.sender.answer(webhookTestURL, 0)
		f.changeVideos(1, 2, 3, 4)
		time.Sleep(webhookRetryDelays[0])
		synctest.Wait()
		if sent := f.sender.take(); len(sent) != 3 {
			f.t.Errorf("attempts after a recovery = %d, want 1 and then a retried one", len(sent))
		}
	})
}

func TestStoppedWebhookDelaysNoOther(t *testing.T) {
	runWebhooks(t, func(f *webhookFixture) {
		f.sender.answer(webhookTestURL, 0)
		f.create(webhookTestURL, domain.WebhookVideoAdded)
		f.create("http://other.test", domain.WebhookVideoAdded)
		f.changeVideos(1, 2)
		var other int
		for _, message := range f.sender.take() {
			if message.URL == "http://other.test" {
				other++
			}
		}
		if other != 2 {
			f.t.Errorf("the working receiver got %d notices", other)
		}
	})
}

func TestWebhookAnswering410IsSwitchedOff(t *testing.T) {
	runWebhooks(t, func(f *webhookFixture) {
		f.create(webhookTestURL, domain.WebhookVideoAdded)
		f.sender.answer(webhookTestURL, 410)
		f.changeVideos(1, 2)
		if sent := f.sender.take(); len(sent) != 1 {
			f.t.Errorf("attempts = %d", len(sent))
		}
		states, err := f.webhooks.List(f.t.Context())
		if err != nil || states[0].Enabled || states[0].Last.Status != 410 {
			f.t.Errorf("states = %+v, err = %v", states, err)
		}
	})
}

func TestDeletedWebhookStopsItsRetries(t *testing.T) {
	runWebhooks(t, func(f *webhookFixture) {
		created := f.create(webhookTestURL, domain.WebhookVideoAdded)
		f.sender.answer(webhookTestURL, 500)
		f.changeVideos(1)
		if err := f.webhooks.Delete(f.t.Context(), created.ID); err != nil {
			f.t.Fatal(err)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if sent := f.sender.take(); len(sent) != 1 {
			f.t.Errorf("attempts = %d", len(sent))
		}
	})
}

func TestCreateWebhookChecksAGivenKey(t *testing.T) {
	webhooks := NewWebhooks(WebhooksOptions{Store: &fakeWebhookStore{}, Sender: &fakeWebhookSender{}})
	change := domain.WebhookChange{URL: webhookTestURL, Events: domain.WebhookEvents}
	if _, err := webhooks.Create(t.Context(), change, "short"); !errors.Is(err, domain.ErrInvalidWebhookSecret) {
		t.Errorf("err = %v", err)
	}
	const secret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"
	if state, err := webhooks.Create(t.Context(), change, secret); err != nil || state.Secret != secret {
		t.Errorf("state = %+v, err = %v", state, err)
	}
}

func TestUnsubscribedEventStopsItsRetriesAndLetsTheRestThrough(t *testing.T) {
	runWebhooks(t, func(f *webhookFixture) {
		created := f.create(webhookTestURL, domain.WebhookEvents...)
		f.changeVideos(1)
		f.sender.take()
		f.sender.answer(webhookTestURL, 500)
		f.changeVideos()
		f.changeVideos(2)
		f.sender.take()
		if _, err := f.webhooks.Update(f.t.Context(), created.ID, domain.WebhookChange{
			URL: webhookTestURL, Events: []domain.WebhookEvent{domain.WebhookVideoAdded}, Enabled: true,
		}); err != nil {
			f.t.Fatal(err)
		}
		f.sender.answer(webhookTestURL, 200)
		time.Sleep(time.Hour)
		synctest.Wait()
		sent := f.sender.take()
		if len(sent) != 1 || sent[0].Notice.Event != domain.WebhookVideoAdded || sent[0].Notice.Video.ID != 2 {
			f.t.Errorf("sent = %+v, want only the added video", sent)
		}
	})
}
