package domain

import (
	"encoding/base64"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
)

type WebhookEvent string

const (
	WebhookVideoAdded   WebhookEvent = "video.added"
	WebhookVideoUpdated WebhookEvent = "video.updated"
	WebhookVideoRemoved WebhookEvent = "video.removed"
)

// WebhookEvents lists every event in display order.
var WebhookEvents = []WebhookEvent{WebhookVideoAdded, WebhookVideoUpdated, WebhookVideoRemoved}

const (
	// WebhookSecretPrefix and the key sizes follow Standard Webhooks.
	WebhookSecretPrefix   = "whsec_"
	WebhookSecretMinBytes = 24
	WebhookSecretMaxBytes = 64

	WebhookURLMaxLength = 2048
)

// Webhook is one receiver; Secret stays in plaintext because every delivery is signed with it.
type Webhook struct {
	ID        int64
	URL       string
	Events    []WebhookEvent
	Enabled   bool
	Secret    string
	CreatedAt time.Time
}

// Wants reports whether an enabled receiver subscribed to the event.
func (w Webhook) Wants(event WebhookEvent) bool {
	return w.Enabled && slices.Contains(w.Events, event)
}

// WebhookChange is the editable part of a receiver.
type WebhookChange struct {
	URL     string
	Events  []WebhookEvent
	Enabled bool
}

var (
	ErrInvalidWebhookURL    = errors.New("the webhook URL must be an http or https URL without credentials or a fragment")
	ErrInvalidWebhookEvents = errors.New("choose at least one known webhook event")
	ErrInvalidWebhookSecret = errors.New("the signing key must be whsec_ followed by 24 to 64 bytes in base64")
)

// NormalizeWebhookChange trims the URL and orders the events without duplicates.
func NormalizeWebhookChange(change WebhookChange) (WebhookChange, error) {
	change.URL = strings.TrimSpace(change.URL)
	parsed, err := url.Parse(change.URL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" ||
		parsed.User != nil || strings.Contains(change.URL, "#") || len(change.URL) > WebhookURLMaxLength {
		return WebhookChange{}, ErrInvalidWebhookURL
	}
	events := make([]WebhookEvent, 0, len(WebhookEvents))
	for _, event := range WebhookEvents {
		if slices.Contains(change.Events, event) {
			events = append(events, event)
		}
	}
	for _, event := range change.Events {
		if !slices.Contains(WebhookEvents, event) {
			return WebhookChange{}, ErrInvalidWebhookEvents
		}
	}
	if len(events) == 0 {
		return WebhookChange{}, ErrInvalidWebhookEvents
	}
	change.Events = events
	return change, nil
}

// WebhookSecretKey returns the key bytes a signing key holds.
func WebhookSecretKey(secret string) ([]byte, error) {
	encoded, ok := strings.CutPrefix(secret, WebhookSecretPrefix)
	if !ok {
		return nil, ErrInvalidWebhookSecret
	}
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) < WebhookSecretMinBytes || len(key) > WebhookSecretMaxBytes {
		return nil, ErrInvalidWebhookSecret
	}
	return key, nil
}

// WebhookVideo is what a receiver can observe of one video in the external API's list.
type WebhookVideo struct {
	ID         int64
	ContentKey string
	// EditedAt is the owner's last edit in unix seconds, zero without one.
	EditedAt int64
}

// WebhookNotice is one video event before it is addressed to a receiver.
type WebhookNotice struct {
	Event WebhookEvent
	Video WebhookVideo
	At    time.Time
}

// WebhookSnapshot is the video list the receivers were last told about, by video id.
type WebhookSnapshot map[int64]WebhookVideo

func NewWebhookSnapshot(videos []WebhookVideo) WebhookSnapshot {
	snapshot := make(WebhookSnapshot, len(videos))
	for _, video := range videos {
		snapshot[video.ID] = video
	}
	return snapshot
}

// Advance moves the snapshot to the current list and returns what changed. Edit times count seconds, so an edit
// younger than settled waits for a later pass, which unsettled asks for; otherwise a second edit within the same
// second would go unnoticed.
func (s WebhookSnapshot) Advance(videos []WebhookVideo, now time.Time, settled time.Time) (notices []WebhookNotice, unsettled bool) {
	present := make(map[int64]struct{}, len(videos))
	for _, video := range videos {
		present[video.ID] = struct{}{}
		known, ok := s[video.ID]
		if ok && known == video {
			continue
		}
		if !ok {
			// The addition covers the edits made up to now, so a young one is reported again rather than lost.
			if video.EditedAt >= settled.Unix() {
				video.EditedAt = 0
				unsettled = true
			}
			s[video.ID] = video
			notices = append(notices, WebhookNotice{Event: WebhookVideoAdded, Video: video, At: now})
			continue
		}
		if known.ContentKey == video.ContentKey && video.EditedAt >= settled.Unix() {
			unsettled = true
			continue
		}
		s[video.ID] = video
		notices = append(notices, WebhookNotice{Event: WebhookVideoUpdated, Video: video, At: now})
	}
	for id, video := range s {
		if _, ok := present[id]; !ok {
			delete(s, id)
			notices = append(notices, WebhookNotice{Event: WebhookVideoRemoved, Video: video, At: now})
		}
	}
	return notices, unsettled
}

// WebhookQueue holds one receiver's unsent notices, at most one per video, oldest first.
type WebhookQueue struct {
	order   []int64
	notices map[int64]WebhookNotice
}

// Add merges the notice into a waiting one for the same video, so the receiver learns the net change.
func (q *WebhookQueue) Add(notice WebhookNotice) {
	id := notice.Video.ID
	waiting, ok := q.notices[id]
	if !ok {
		if q.notices == nil {
			q.notices = map[int64]WebhookNotice{}
		}
		q.notices[id] = notice
		q.order = append(q.order, id)
		return
	}
	switch {
	case waiting.Event == WebhookVideoAdded && notice.Event == WebhookVideoRemoved:
		delete(q.notices, id)
		q.order = slices.DeleteFunc(q.order, func(other int64) bool { return other == id })
		return
	case waiting.Event == WebhookVideoAdded:
		notice.Event = WebhookVideoAdded
	case waiting.Event == WebhookVideoRemoved && notice.Event == WebhookVideoAdded:
		notice.Event = WebhookVideoUpdated
	}
	q.notices[id] = notice
}

// Next removes and returns the oldest notice.
func (q *WebhookQueue) Next() (WebhookNotice, bool) {
	if len(q.order) == 0 {
		return WebhookNotice{}, false
	}
	id := q.order[0]
	q.order = q.order[1:]
	notice := q.notices[id]
	delete(q.notices, id)
	return notice, true
}

func (q *WebhookQueue) Empty() bool { return len(q.order) == 0 }

// WebhookMessage is one signed request; ID stays the same across retries so a receiver can drop duplicates.
type WebhookMessage struct {
	ID     string
	URL    string
	Secret string
	Notice WebhookNotice
}

// WebhookDelivery is the outcome of the latest attempt; Status is zero when no response arrived.
type WebhookDelivery struct {
	At     time.Time
	Status int
}

// WebhookState is a receiver with its latest delivery, which has a zero time before the first one since the start.
type WebhookState struct {
	Webhook
	Last WebhookDelivery
}

func (d WebhookDelivery) Delivered() bool { return d.Status >= 200 && d.Status < 300 }

// Gone reports a receiver that asked to stop, as Standard Webhooks defines 410.
func (d WebhookDelivery) Gone() bool { return d.Status == 410 }
