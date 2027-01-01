package store

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/syudead/vv/internal/domain"
)

var allSorts = []domain.VideoSort{
	domain.SortAddedAsc, domain.SortAddedDesc, domain.SortModifiedAsc, domain.SortModifiedDesc,
	domain.SortCreatedAsc, domain.SortCreatedDesc, domain.SortEditedAsc, domain.SortEditedDesc,
	domain.SortTitleAsc, domain.SortTitleDesc, domain.SortDurationAsc, domain.SortDurationDesc,
	domain.SortSizeAsc, domain.SortSizeDesc, domain.SortPlayedAsc, domain.SortPlayedDesc,
	domain.SortFavoritedAsc, domain.SortFavoritedDesc, domain.SortRandom,
}

// Include tied values for ID ordering and nil values for NULL placement.
type sortRow struct {
	title    string
	added    int // Minutes.
	mtime    int // Minutes.
	size     int64
	duration *int64
	played   *int64 // Playback save time in Unix seconds.
	created  *int64 // Creation time in minutes; nil falls back to modification time.
	// Nil means not favorited.
	favorited *int64
	// Edit time in minutes; nil falls back to added time.
	edited *int64
}

func ptr(v int64) *int64 { return &v }

var sortRows = []sortRow{
	{"10話", 3, 5, 300, nil, nil, ptr(1), ptr(20), nil},
	{"2話", 1, 2, 100, ptr(5000), ptr(100), nil, nil, ptr(8)},
	{"b", 5, 2, 300, ptr(3000), nil, ptr(4), ptr(10), nil},
	{"A", 2, 9, 200, nil, ptr(300), ptr(2), nil, ptr(3)},
	{"1話", 4, 1, 500, ptr(5000), ptr(200), nil, ptr(20), nil},
	{"2話", 3, 7, 100, ptr(1000), ptr(100), ptr(0), ptr(5), ptr(9)},
	{"ア", 0, 5, 400, nil, nil, ptr(4), nil, nil},
}

func sortFixture(t *testing.T) (*DB, []int64) {
	t.Helper()
	db := migratedDB(t)
	ctx := context.Background()
	ids := make([]int64, 0, len(sortRows))
	for i, row := range sortRows {
		key := fmt.Sprintf("key-%d", i)
		var created time.Time
		if row.created != nil {
			created = fixedTime.Add(time.Duration(*row.created) * time.Minute)
		}
		got, err := db.ScanIndex().UpsertVideo(ctx, domain.VideoFile{
			Path: fmt.Sprintf(fixturePath("/media/%d-%s.mp4"), i, row.title), Title: row.title, ContentKey: key,
			SizeBytes: row.size, MTime: fixedTime.Add(time.Duration(row.mtime) * time.Minute),
			FileCreatedAt: created,
			AddedAt:       fixedTime.Add(time.Duration(row.added) * time.Minute), Container: "mp4",
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, got.ID)
		if row.duration != nil {
			if err := db.Ingest().ApplyProbe(ctx, got.ID, domain.Probe{DurationMs: *row.duration, VideoCodec: "h264"}, domain.Playability{Playable: true}); err != nil {
				t.Fatal(err)
			}
		}
		if row.played != nil {
			if _, err := db.Playback().SaveProgress(ctx, key, domain.Progress{PositionMs: 1000}, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := db.sql.Exec(`update playback_progress set updated_at = ? where content_key = ?`, *row.played, key); err != nil {
				t.Fatal(err)
			}
		}
		if row.favorited != nil {
			if _, err := db.sql.Exec(`insert into video_favorites (content_key, favorited_at) values (?, ?)`, key, *row.favorited); err != nil {
				t.Fatal(err)
			}
		}
		if row.edited != nil {
			at := fixedTime.Add(time.Duration(*row.edited) * time.Minute).Unix()
			execSQL(t, db, `insert into video_edits (content_key, edited_at) values (?, ?)`, key, at)
		}
	}
	return db, ids
}

func expectedOrder(sort domain.VideoSort, seed int64, ids []int64) []int64 {
	type entry struct {
		id     int64
		isNull bool
		num    int64
		text   string
	}
	entries := make([]entry, len(ids))
	for i, row := range sortRows {
		e := entry{id: ids[i]}
		nullable := func(v *int64) {
			if v == nil {
				e.isNull = true
			} else {
				e.num = *v
			}
		}
		switch sort {
		case domain.SortAddedAsc, domain.SortAddedDesc:
			e.num = int64(row.added)
		case domain.SortModifiedAsc, domain.SortModifiedDesc:
			e.num = int64(row.mtime)
		case domain.SortCreatedAsc, domain.SortCreatedDesc:
			e.num = int64(row.mtime)
			if row.created != nil {
				e.num = *row.created
			}
		case domain.SortEditedAsc, domain.SortEditedDesc:
			e.num = int64(row.added)
			if row.edited != nil {
				e.num = *row.edited
			}
		case domain.SortTitleAsc, domain.SortTitleDesc:
			e.text = domain.NaturalSortKey(row.title)
		case domain.SortDurationAsc, domain.SortDurationDesc:
			nullable(row.duration)
		case domain.SortSizeAsc, domain.SortSizeDesc:
			e.num = row.size
		case domain.SortPlayedAsc, domain.SortPlayedDesc:
			nullable(row.played)
		case domain.SortFavoritedAsc, domain.SortFavoritedDesc:
			nullable(row.favorited)
		case domain.SortRandom:
			e.num = domain.ShuffleKey(seed, ids[i])
		}
		entries[i] = e
	}
	desc := sort != domain.SortRandom && sort[len(sort)-4:] == "Desc"
	slices.SortFunc(entries, func(a, b entry) int {
		if a.isNull != b.isNull {
			if a.isNull {
				return 1
			}
			return -1
		}
		c := cmp.Or(cmp.Compare(a.num, b.num), cmp.Compare(a.text, b.text), cmp.Compare(a.id, b.id))
		if desc {
			return -c
		}
		return c
	})
	out := make([]int64, len(entries))
	for i, e := range entries {
		out[i] = e.id
	}
	return out
}

func pageIDs(t *testing.T, db *DB, q domain.VideoQuery) []int64 {
	t.Helper()
	var out []int64
	for range 50 {
		page, err := db.Library().ListVideos(context.Background(), domain.AudienceOwner, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		assertPageSize(t, len(page.Items), q.Limit, page.NextCursor)
		for _, item := range page.Items {
			out = append(out, item.ID)
		}
		if page.NextCursor == "" {
			return out
		}
		q.Cursor = page.NextCursor
	}
	t.Fatalf("%+v: ページが終わらない", q)
	return nil
}

func TestListVideosAllSortsPageInExpectedOrder(t *testing.T) {
	db, ids := sortFixture(t)
	for _, tc := range pagingCases(allSorts, 2, 3) {
		got := pageIDs(t, db, domain.VideoQuery{Sort: tc.value, Seed: 42, Limit: tc.limit})
		if want := expectedOrder(tc.value, 42, ids); !slices.Equal(got, want) {
			t.Errorf("%s limit=%d = %v, want %v", tc.value, tc.limit, got, want)
		}
	}
}

func TestListFolderVideosSortsWithSeed(t *testing.T) {
	db, ids := sortFixture(t)
	for _, sort := range []domain.VideoSort{domain.SortRandom, domain.SortDurationDesc, domain.SortCreatedAsc, domain.SortCreatedDesc} {
		var got []int64
		cursor := ""
		for range 20 {
			page, err := db.Library().ListFolderVideos(context.Background(), domain.AudienceOwner, domain.FolderVideoQuery{Dir: fixturePath("/media"), VideoQuery: domain.VideoQuery{Sort: sort, Seed: 9, Limit: 2, Cursor: cursor}})
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range page.Items {
				got = append(got, item.ID)
			}
			if cursor = page.NextCursor; cursor == "" {
				break
			}
		}
		if want := expectedOrder(sort, 9, ids); !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", sort, got, want)
		}
	}
}

func TestListVideosTitleAscIsNatural(t *testing.T) {
	db := migratedDB(t)
	upsertAll(t, db,
		listingFile(fixturePath("/media/10話.mp4"), "10話", "key-10", 0),
		listingFile(fixturePath("/media/2話.mp4"), "2話", "key-2", 1),
		listingFile(fixturePath("/media/1話.mp4"), "1話", "key-1", 2),
	)
	page, err := db.Library().ListVideos(context.Background(), domain.AudienceOwner, domain.VideoQuery{Sort: domain.SortTitleAsc})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := titlesOf(page), []string{"1話", "2話", "10話"}; !slices.Equal(got, want) {
		t.Errorf("titleAsc = %q, want %q", got, want)
	}
}

func TestListVideosMissingValuesComeLast(t *testing.T) {
	db, ids := sortFixture(t)
	for _, tc := range []struct {
		sorts   []domain.VideoSort
		missing func(sortRow) bool
	}{
		{[]domain.VideoSort{domain.SortDurationAsc, domain.SortDurationDesc}, func(r sortRow) bool { return r.duration == nil }},
		{[]domain.VideoSort{domain.SortPlayedAsc, domain.SortPlayedDesc}, func(r sortRow) bool { return r.played == nil }},
		{[]domain.VideoSort{domain.SortFavoritedAsc, domain.SortFavoritedDesc}, func(r sortRow) bool { return r.favorited == nil }},
	} {
		missing := map[int64]bool{}
		for i, row := range sortRows {
			if tc.missing(row) {
				missing[ids[i]] = true
			}
		}
		for _, sort := range tc.sorts {
			got := pageIDs(t, db, domain.VideoQuery{Sort: sort, Limit: 2})
			tail := got[len(got)-len(missing):]
			for _, id := range tail {
				if !missing[id] {
					t.Errorf("%s: 末尾 %v に値のある動画 %d が混じった", sort, tail, id)
				}
			}
		}
	}
}

func TestListVideosRandomDependsOnlyOnSeed(t *testing.T) {
	db, _ := sortFixture(t)
	first := pageIDs(t, db, domain.VideoQuery{Sort: domain.SortRandom, Seed: 1, Limit: 3})
	if again := pageIDs(t, db, domain.VideoQuery{Sort: domain.SortRandom, Seed: 1, Limit: 2}); !slices.Equal(first, again) {
		t.Errorf("同じ seed で並びが変わった: %v, %v", first, again)
	}
	differs := false
	for seed := int64(2); seed < 6; seed++ {
		if !slices.Equal(first, pageIDs(t, db, domain.VideoQuery{Sort: domain.SortRandom, Seed: seed, Limit: 3})) {
			differs = true
		}
	}
	if !differs {
		t.Errorf("seed を変えても並びが変わらない: %v", first)
	}
}

// Changing representative paths cannot disturb shuffle paging because shuffle keys depend only on seed and ID.
func TestListVideosRandomSurvivesAddedLocations(t *testing.T) {
	db, ids := sortFixture(t)
	ctx := context.Background()
	q := domain.VideoQuery{Sort: domain.SortRandom, Seed: 5, Limit: 2}
	var seen []int64
	for pageIndex := range 20 {
		page, err := db.Library().ListVideos(ctx, domain.AudienceOwner, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			seen = append(seen, item.ID)
		}
		if pageIndex == 0 {
			for i := range sortRows {
				if !slices.Contains(seen, ids[i]) {
					upsertAll(t, db, listingFile(fmt.Sprintf(fixturePath("/media/0-extra-%d.mp4"), i), "extra", fmt.Sprintf("key-%d", i), 0))
				}
			}
		}
		if page.NextCursor == "" {
			break
		}
		q.Cursor = page.NextCursor
	}
	got := slices.Clone(seen)
	slices.Sort(got)
	want := slices.Clone(ids)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("出た id = %v, want 全件が1度ずつ %v", seen, ids)
	}
}

func TestListVideosRejectsCursorOfOtherSortOrSeed(t *testing.T) {
	db, _ := sortFixture(t)
	ctx := context.Background()
	cursorOf := func(q domain.VideoQuery) string {
		t.Helper()
		q.Limit = 1
		page, err := db.Library().ListVideos(ctx, domain.AudienceOwner, q)
		if err != nil || page.NextCursor == "" {
			t.Fatalf("%+v: cursor = %q, err = %v", q, page.NextCursor, err)
		}
		return page.NextCursor
	}

	added := cursorOf(domain.VideoQuery{Sort: domain.SortAddedDesc})
	random := cursorOf(domain.VideoQuery{Sort: domain.SortRandom, Seed: 1})
	for _, tc := range []struct {
		name string
		q    domain.VideoQuery
	}{
		{"addedDesc のカーソルを addedAsc に", domain.VideoQuery{Sort: domain.SortAddedAsc, Cursor: added}},
		{"addedDesc のカーソルを random に", domain.VideoQuery{Sort: domain.SortRandom, Seed: 1, Cursor: added}},
		{"random のカーソルを addedDesc に", domain.VideoQuery{Sort: domain.SortAddedDesc, Cursor: random}},
		{"random のカーソルを別の seed に", domain.VideoQuery{Sort: domain.SortRandom, Seed: 2, Cursor: random}},
		{"値の無いカーソルを値の必ずある並びに", domain.VideoQuery{Sort: domain.SortAddedAsc,
			Cursor: base64.RawURLEncoding.EncodeToString([]byte("addedAsc\x1f\x1f1\x1f1\x1f"))}},
		{"数でない値", domain.VideoQuery{Sort: domain.SortSizeAsc,
			Cursor: base64.RawURLEncoding.EncodeToString([]byte("sizeAsc\x1f\x1f0\x1f1\x1fabc"))}},
	} {
		if _, err := db.Library().ListVideos(ctx, domain.AudienceOwner, tc.q); !errors.Is(err, domain.ErrInvalidCursor) {
			t.Errorf("%s: err = %v, want domain.ErrInvalidCursor", tc.name, err)
		}
	}

	if _, err := db.Library().ListVideos(ctx, domain.AudienceOwner, domain.VideoQuery{Sort: domain.SortRandom, Seed: 1, Cursor: random}); err != nil {
		t.Errorf("同じ seed のカーソルで失敗した: %v", err)
	}
}

// Every domain sort enum needs an SQL order definition; otherwise queries would contain empty expressions.
func TestListOrdersCoverEveryValidSort(t *testing.T) {
	for _, sort := range allSorts {
		if !sort.Valid() {
			t.Errorf("%s が Valid ではない", sort)
		}
		if _, ok := listOrders[sort]; !ok {
			t.Errorf("%s の並べ替えの定義が listOrders に無い", sort)
		}
	}
	if len(listOrders) != len(allSorts) {
		t.Errorf("listOrders = %d 件, want %d 件", len(listOrders), len(allSorts))
	}
}
