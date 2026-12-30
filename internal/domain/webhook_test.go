package domain_test

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/syudead/vv/internal/domain"
)

func TestNormalizeWebhookChange(t *testing.T) {
	added := []domain.WebhookEvent{domain.WebhookVideoAdded}
	got, err := domain.NormalizeWebhookChange(domain.WebhookChange{
		URL: " http://192.168.0.5:8080/hook?key=1 ",
		Events: []domain.WebhookEvent{
			domain.WebhookVideoRemoved, domain.WebhookVideoAdded, domain.WebhookVideoAdded,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.WebhookEvent{domain.WebhookVideoAdded, domain.WebhookVideoRemoved}
	if got.URL != "http://192.168.0.5:8080/hook?key=1" || !slices.Equal(got.Events, want) {
		t.Errorf("got %+v", got)
	}

	for _, url := range []string{
		"", "example.com/hook", "ftp://example.com", "http://", "http://user:pass@example.com", "http://example.com/#a",
		"http://example.com/" + strings.Repeat("a", domain.WebhookURLMaxLength),
	} {
		if _, err := domain.NormalizeWebhookChange(domain.WebhookChange{URL: url, Events: added}); !errors.Is(err, domain.ErrInvalidWebhookURL) {
			t.Errorf("%q: err = %v", url, err)
		}
	}
	for _, events := range [][]domain.WebhookEvent{nil, {"video.played"}, {domain.WebhookVideoAdded, "video.played"}} {
		_, err := domain.NormalizeWebhookChange(domain.WebhookChange{URL: "http://example.com", Events: events})
		if !errors.Is(err, domain.ErrInvalidWebhookEvents) {
			t.Errorf("%v: err = %v", events, err)
		}
	}
}

func TestWebhookSecretKey(t *testing.T) {
	encode := func(size int) string { return base64.StdEncoding.EncodeToString(make([]byte, size)) }
	for _, size := range []int{24, 64} {
		if key, err := domain.WebhookSecretKey("whsec_" + encode(size)); err != nil || len(key) != size {
			t.Errorf("%d bytes: len = %d, err = %v", size, len(key), err)
		}
	}
	for _, secret := range []string{"", encode(24), "whsec_???", "whsec_" + encode(23), "whsec_" + encode(65)} {
		if _, err := domain.WebhookSecretKey(secret); !errors.Is(err, domain.ErrInvalidWebhookSecret) {
			t.Errorf("%q: err = %v", secret, err)
		}
	}
}

func TestWebhookSnapshotAdvance(t *testing.T) {
	now := time.Unix(1000, 0)
	settled := time.Unix(998, 0)
	same := domain.WebhookVideo{ID: 1, ContentKey: "a", EditedAt: 10}
	edited := domain.WebhookVideo{ID: 2, ContentKey: "b", EditedAt: 10}
	replaced := domain.WebhookVideo{ID: 3, ContentKey: "c"}
	young := domain.WebhookVideo{ID: 4, ContentKey: "d"}
	removed := domain.WebhookVideo{ID: 5, ContentKey: "e"}
	snapshot := domain.NewWebhookSnapshot([]domain.WebhookVideo{same, edited, replaced, young, removed})

	edited.EditedAt = 20
	replaced.ContentKey = "c2"
	young.EditedAt = 998
	added := domain.WebhookVideo{ID: 6, ContentKey: "f"}
	current := []domain.WebhookVideo{same, edited, replaced, young, added}
	notices, unsettled := snapshot.Advance(current, now, settled)
	want := []domain.WebhookNotice{
		{Event: domain.WebhookVideoUpdated, Video: edited, At: now},
		{Event: domain.WebhookVideoUpdated, Video: replaced, At: now},
		{Event: domain.WebhookVideoAdded, Video: added, At: now},
		{Event: domain.WebhookVideoRemoved, Video: removed, At: now},
	}
	if !slices.Equal(notices, want) || !unsettled {
		t.Errorf("notices = %+v, unsettled = %v", notices, unsettled)
	}

	notices, unsettled = snapshot.Advance(current, now, settled.Add(time.Second))
	if len(notices) != 1 || notices[0].Video != young || unsettled {
		t.Errorf("settled pass: notices = %+v, unsettled = %v", notices, unsettled)
	}
}

func TestWebhookQueueMergesPerVideo(t *testing.T) {
	const added, updated, removed = domain.WebhookVideoAdded, domain.WebhookVideoUpdated, domain.WebhookVideoRemoved
	for _, test := range []struct {
		name   string
		events []domain.WebhookEvent
		want   domain.WebhookEvent
	}{
		{"an edit joins the addition", []domain.WebhookEvent{added, updated}, added},
		{"a removal cancels the addition", []domain.WebhookEvent{added, removed}, ""},
		{"a removal replaces the edit", []domain.WebhookEvent{updated, removed}, removed},
		{"a return after a removal is an update", []domain.WebhookEvent{removed, added}, updated},
	} {
		t.Run(test.name, func(t *testing.T) {
			var queue domain.WebhookQueue
			for _, event := range test.events {
				queue.Add(domain.WebhookNotice{Event: event, Video: domain.WebhookVideo{ID: 1}})
			}
			queue.Add(domain.WebhookNotice{Event: updated, Video: domain.WebhookVideo{ID: 2}})
			if test.want != "" {
				if got, _ := queue.Next(); got.Event != test.want || got.Video.ID != 1 {
					t.Errorf("first = %+v, want %s", got, test.want)
				}
			}
			if got, _ := queue.Next(); got.Video.ID != 2 || !queue.Empty() {
				t.Errorf("last = %+v, empty = %v", got, queue.Empty())
			}
		})
	}
}
