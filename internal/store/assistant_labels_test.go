package store

import (
	"context"
	"maps"
	"testing"

	"github.com/syudead/vv/internal/domain"
)

// Schema rows label activity entries, which the card names and the stale check re-reads.
func TestAssistantEntityNamesReadActivityEntries(t *testing.T) {
	db := migratedDB(t)
	ctx := context.Background()
	execSQL(t, db, `insert into activity_entries (id, kind, feature, subject_kind, subject_key, subject_label, status,
		reason, decider, created_at, updated_at)
		values (7, 'import', 'import', 'video', 'k1', 'a.mp4', 'done', null, 'rule', 1, 1)`)

	for kind, want := range map[domain.AssistantLabelKind]map[int64]string{
		domain.AssistantLabelActivity: {7: "a.mp4"},
	} {
		got, err := db.Assistant().EntityNames(ctx, kind, []int64{7, 999})
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s names = %v, want %v", kind, got, want)
		}
	}
}
