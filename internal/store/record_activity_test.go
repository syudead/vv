package store

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/syudead/vv/internal/domain"
)

type recordEntry struct {
	kind    domain.ActivityKind
	feature domain.ActivityFeature
	subject domain.ActivitySubjectKind
	key     string
	label   string
	detail  string
}

// expectRecordEntries compares the entries written since the last call, oldest first, and clears the log.
func expectRecordEntries(t *testing.T, db *DB, source domain.ActivitySource, want ...recordEntry) {
	t.Helper()
	page := listActivity(t, db, domain.ActivityQuery{}, "", 100)
	var got []recordEntry
	for _, entry := range slices.Backward(page.Items) {
		if entry.Status != domain.ActivityDone || entry.Outcome != domain.ActivityCompleted ||
			entry.Decider != domain.ActivityByOwner || entry.Source != source {
			t.Errorf("entry = %+v, want done by the owner with source %q", entry, source)
		}
		got = append(got, recordEntry{entry.Kind, entry.Feature, entry.Subject.Kind, entry.Subject.Key,
			entry.Subject.Label, entry.Detail})
	}
	if !slices.Equal(got, want) {
		t.Errorf("entries = %+v, want %+v", got, want)
	}
	execAll(t, db, `delete from activity_entries`)
}

func idKey(id int64) string { return strconv.FormatInt(id, 10) }

func TestCreditChangesWriteEntries(t *testing.T) {
	for kind, subject := range map[domain.CreditKind]domain.ActivitySubjectKind{
		domain.CreditPerson:       domain.ActivitySubjectPerson,
		domain.CreditOrganization: domain.ActivitySubjectOrganization,
	} {
		t.Run(string(kind), func(t *testing.T) {
			ctx := domain.WithActivitySource(context.Background(), domain.ActivitySourceAPI)
			db := migratedDB(t)
			credits := db.Credits()
			entry := func(kind domain.ActivityKind, id int64, label, detail string) recordEntry {
				return recordEntry{kind, domain.ActivityFeatureCredits, subject, idKey(id), label, detail}
			}
			var ids []int64
			for _, name := range []string{"A", "B", "C"} {
				credit, err := credits.Create(ctx, kind, domain.CreditInput{Names: namesOf(name)})
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, credit.ID)
			}
			a := ids[0]
			expectRecordEntries(t, db, domain.ActivitySourceAPI,
				entry(domain.ActivityRecordCreate, a, "A", ""),
				entry(domain.ActivityRecordCreate, ids[1], "B", ""),
				entry(domain.ActivityRecordCreate, ids[2], "C", ""))

			name, externalIDs := "A2", []domain.ExternalID{{Source: "s", Value: "1"}}
			for _, patch := range []domain.CreditPatch{{Name: &name}, {Name: &name}, {ExternalIDs: &externalIDs}} {
				if _, err := credits.Update(ctx, kind, a, patch); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := credits.SetCreditImage(ctx, kind, a, domain.PersonImage{JPEG: []byte("jpeg"), Width: 1, Height: 1}); err != nil {
				t.Fatal(err)
			}
			// The second removal finds no image and changes nothing.
			for range 2 {
				if _, err := credits.DeleteCreditImage(ctx, kind, a); err != nil {
					t.Fatal(err)
				}
			}
			expectRecordEntries(t, db, domain.ActivitySourceAPI,
				entry(domain.ActivityRecordRename, a, "A2", "A"),
				entry(domain.ActivityRecordEdit, a, "A2", ""),
				entry(domain.ActivityRecordImage, a, "A2", ""),
				entry(domain.ActivityRecordImage, a, "A2", ""))

			if _, err := credits.Merge(ctx, kind, a, []int64{ids[2], ids[1]}); err != nil {
				t.Fatal(err)
			}
			if err := credits.Delete(ctx, kind, a); err != nil {
				t.Fatal(err)
			}
			expectRecordEntries(t, db, domain.ActivitySourceAPI,
				entry(domain.ActivityRecordMerge, a, "A2", "C, B"),
				entry(domain.ActivityRecordDelete, a, "A2", ""))
		})
	}
}

func TestTagChangesWriteEntries(t *testing.T) {
	ctx := context.Background()
	db := migratedDB(t)
	tags := db.Tags()
	entry := func(kind domain.ActivityKind, id int64, label, detail string) recordEntry {
		return recordEntry{kind, domain.ActivityFeatureTags, domain.ActivitySubjectTag, idKey(id), label, detail}
	}
	ids := createTags(t, db, "a", "b", "c", "d")
	a, b, c, d := ids[0], ids[1], ids[2], ids[3]
	expectRecordEntries(t, db, "",
		entry(domain.ActivityRecordCreate, a, "a", ""), entry(domain.ActivityRecordCreate, b, "b", ""),
		entry(domain.ActivityRecordCreate, c, "c", ""), entry(domain.ActivityRecordCreate, d, "d", ""))

	for range 2 {
		if _, err := tags.RenameTag(ctx, a, "a2"); err != nil {
			t.Fatal(err)
		}
		if _, err := tags.AddSynonym(ctx, a, "alias", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tags.PromoteSynonym(ctx, a, "alias"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := tags.RemoveSynonym(ctx, a, "a2"); err != nil {
			t.Fatal(err)
		}
	}
	expectRecordEntries(t, db, "",
		entry(domain.ActivityRecordRename, a, "a2", "a"), entry(domain.ActivityRecordEdit, a, "a2", ""),
		entry(domain.ActivityRecordRename, a, "alias", "a2"), entry(domain.ActivityRecordEdit, a, "alias", ""))

	if _, err := tags.MergeTags(ctx, a, []int64{c, b}); err != nil {
		t.Fatal(err)
	}
	if _, err := tags.BatchTags(ctx, domain.TagBatchRequest{Action: domain.TagBatchDelete}, []int64{d, a}); err != nil {
		t.Fatal(err)
	}
	expectRecordEntries(t, db, "",
		entry(domain.ActivityRecordMerge, a, "alias", "c, b"),
		entry(domain.ActivityRecordDelete, d, "d", ""), entry(domain.ActivityRecordDelete, a, "alias", ""))
}

func TestTagKindChangesWriteEntries(t *testing.T) {
	ctx := context.Background()
	db := migratedDB(t)
	kind, err := db.Tags().CreateTagKind(ctx, "Mood")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Tags().RenameTagKind(ctx, kind.ID, "Tone"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if saved, err := db.Tags().SetTagKindCardFirst(ctx, kind.ID, true); err != nil || !saved.CardFirst {
			t.Fatalf("SetTagKindCardFirst() = %+v, %v", saved, err)
		}
	}
	if err := db.Tags().DeleteTagKind(ctx, kind.ID); err != nil {
		t.Fatal(err)
	}
	entry := func(kindOf domain.ActivityKind, label, detail string) recordEntry {
		return recordEntry{kindOf, domain.ActivityFeatureTags, domain.ActivitySubjectTagKind, idKey(kind.ID), label, detail}
	}
	expectRecordEntries(t, db, "",
		entry(domain.ActivityRecordCreate, "Mood", ""), entry(domain.ActivityRecordRename, "Tone", "Mood"),
		entry(domain.ActivityRecordEdit, "Tone", ""), entry(domain.ActivityRecordDelete, "Tone", ""))
}

func TestVideoChangesWriteEntries(t *testing.T) {
	ctx := domain.WithActivitySource(context.Background(), domain.ActivitySourceAPI)
	db, ids := tentativeFixture(t)
	execAll(t, db, `delete from activity_pipeline_members`, `delete from activity_entries`)
	entry := func(kind domain.ActivityKind, key, label, detail string) recordEntry {
		return recordEntry{kind, domain.ActivityFeatureWorkInfo, domain.ActivitySubjectVideo, key, label, detail}
	}

	// The repeated round writes the values already stored.
	for range 2 {
		if _, err := db.WorkInfo().SetMany(ctx, []domain.WorkInfoChange{
			{Video: bothVideos[0], Patch: workInfoPatchOf(domain.WorkInfo{Code: "A-1"})},
			{Video: bothVideos[1], Patch: workInfoPatchOf(domain.WorkInfo{Code: "B-1"})},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Overrides().SetDisplayNames(ctx, []domain.DisplayNameChange{{Video: bothVideos[0], DisplayName: "First"}}); err != nil {
			t.Fatal(err)
		}
	}
	expectRecordEntries(t, db, domain.ActivitySourceAPI,
		entry(domain.ActivityRecordEdit, "key-a", "a", ""), entry(domain.ActivityRecordEdit, "key-b", "b", ""),
		entry(domain.ActivityRecordRename, "key-a", "First", ""))

	id := ids["a"]
	if id == 0 {
		id = ids[fixturePath("/media/a.mp4")]
	}
	if _, err := db.WorkInfo().SetDetails(ctx, id, "Second", domain.WorkInfo{Code: "A-2"}); err != nil {
		t.Fatal(err)
	}
	position := int64(1000)
	for range 2 {
		if _, err := db.Overrides().SetThumbnailPosition(ctx, id, &position); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Overrides().ApplyThumbnailImage(ctx, id, "key-a", domain.AppliedThumbnailImage{
		Image: []byte("jpeg"), Source: []byte("jpeg"), Origin: domain.ThumbnailImageUploaded,
	}); err != nil {
		t.Fatal(err)
	}
	expectRecordEntries(t, db, domain.ActivitySourceAPI,
		entry(domain.ActivityRecordRename, "key-a", "Second", "First"), entry(domain.ActivityRecordEdit, "key-a", "Second", ""),
		entry(domain.ActivityRecordImage, "key-a", "Second", ""), entry(domain.ActivityRecordImage, "key-a", "Second", ""))
}

func TestVirtualVideoSaveWritesEntries(t *testing.T) {
	ctx := context.Background()
	db := migratedDB(t)
	video, err := db.VirtualVideos().Create(ctx, "Before")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := db.VirtualVideos().SaveDetails(ctx, video.ID, video.UserKey, "After", domain.WorkInfo{Code: "V-1"}); err != nil {
			t.Fatal(err)
		}
	}
	expectRecordEntries(t, db, "",
		recordEntry{domain.ActivityRecordRename, domain.ActivityFeatureWorkInfo, domain.ActivitySubjectVideo, video.UserKey, "After", "Before"},
		recordEntry{domain.ActivityRecordEdit, domain.ActivityFeatureWorkInfo, domain.ActivitySubjectVideo, video.UserKey, "After", ""})
}

// An automatic entry written while serving an API request is not the owner's change.
func TestAutomaticEntriesHaveNoSource(t *testing.T) {
	ctx := domain.WithActivitySource(context.Background(), domain.ActivitySourceAPI)
	if got := activitySource(ctx, domain.ActivityByRule); got != nil {
		t.Errorf("source of a rule's entry = %v, want nil", got)
	}
}

func TestActivitySourceMigrationKeepsEntries(t *testing.T) {
	const version = 104
	db, provider := migrateTo(t, version-1)
	execAll(t, db, `insert into activity_entries (id, kind, feature, subject_kind, subject_key, subject_label, status,
		outcome, detail, decider, tag_id, created_at, updated_at, scan_id, superseded_by, evidence)
		values (7, 'tag_attach', 'tags', 'video', 'a', 'A', 'done', 'completed', 'cat', 'owner', 3, 1, 2, 4, 5, '{}')`)
	query := `select id, kind, subject_label, detail, tag_id, created_at, updated_at, scan_id, superseded_by, evidence
		from activity_entries`
	want := []any{int64(7), "tag_attach", "A", "cat", int64(3), int64(1), int64(2), int64(4), int64(5), "{}"}
	check := func(when string) {
		t.Helper()
		if got := queryRows(t, db.sql, query, len(want)); len(got) != 1 || !slices.Equal(got[0], want) {
			t.Errorf("%s: rows = %v, want %v", when, got, want)
		}
	}
	if _, err := provider.UpTo(context.Background(), version); err != nil {
		t.Fatal(err)
	}
	check("up")
	execAll(t, db, `insert into activity_entries (kind, feature, subject_kind, subject_key, subject_label, status,
		decider, source, created_at, updated_at) values ('record_edit', 'tags', 'tag', '1', 't', 'done', 'owner', 'api', 1, 1)`)
	if _, err := provider.DownTo(context.Background(), version-1); err != nil {
		t.Fatal(err)
	}
	check("down")
}

func createTags(t *testing.T, db *DB, names ...string) []int64 {
	t.Helper()
	ids := make([]int64, len(names))
	for i, name := range names {
		tag, err := db.Tags().CreateTag(context.Background(), name)
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = tag.ID
	}
	return ids
}
