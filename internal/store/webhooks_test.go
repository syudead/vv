package store

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/syudead/vv/internal/domain"
)

func TestWebhookLifecycle(t *testing.T) {
	db := migratedDB(t)
	webhooks := db.Webhooks()
	change := domain.WebhookChange{URL: "http://a.test", Events: domain.WebhookEvents, Enabled: true}
	added, err := webhooks.AddWebhook(t.Context(), change, "whsec_a", time.Unix(100, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := webhooks.DisableWebhook(t.Context(), added.ID, "http://old.test"); err != nil {
		t.Fatal(err)
	}
	got, err := webhooks.Webhook(t.Context(), added.ID)
	if err != nil || got.URL != change.URL || !slices.Equal(got.Events, change.Events) || !got.Enabled ||
		got.Secret != "whsec_a" || !got.CreatedAt.Equal(time.Unix(100, 0)) {
		t.Errorf("added = %+v, err = %v", got, err)
	}
	if err := webhooks.DisableWebhook(t.Context(), added.ID, change.URL); err != nil {
		t.Fatal(err)
	}
	if list, err := webhooks.Webhooks(t.Context()); err != nil || len(list) != 1 || list[0].Enabled {
		t.Errorf("after switching off: %+v, err = %v", list, err)
	}

	change = domain.WebhookChange{URL: "http://b.test", Events: domain.WebhookEvents[:1], Enabled: true}
	updated, err := webhooks.UpdateWebhook(t.Context(), added.ID, change)
	if err != nil || updated.URL != change.URL || !slices.Equal(updated.Events, change.Events) || !updated.Enabled ||
		updated.Secret != "whsec_a" {
		t.Errorf("updated = %+v, err = %v", updated, err)
	}
	if err := webhooks.DeleteWebhook(t.Context(), added.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := webhooks.UpdateWebhook(t.Context(), added.ID, change); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("update after delete: err = %v", err)
	}
	if _, err := webhooks.Webhook(t.Context(), added.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("read after delete: err = %v", err)
	}
}

func TestWebhookVideosFollowTheExternalList(t *testing.T) {
	db := migratedDB(t)
	ids := upsertAll(t, db,
		listingFile(fixturePath("/media/a.mp4"), "a", "key-a", 1),
		listingFile(fixturePath("/media/b.mp4"), "b", "key-b", 2),
	)
	a, b := ids[fixturePath("/media/a.mp4")], ids[fixturePath("/media/b.mp4")]
	if _, err := db.Visibility().SetVideosPublic(t.Context(), []int64{b}, true); err != nil {
		t.Fatal(err)
	}
	videos, err := db.Webhooks().WebhookVideos(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(videos) != 2 || videos[0] != (domain.WebhookVideo{ID: a, ContentKey: "key-a"}) ||
		videos[1].ID != b || videos[1].EditedAt == 0 {
		t.Errorf("videos = %+v", videos)
	}
	if listed := readAllExternal(t, db, 10); !slices.Equal(listed, []int64{a, b}) {
		t.Errorf("the external list = %v", listed)
	}
}
