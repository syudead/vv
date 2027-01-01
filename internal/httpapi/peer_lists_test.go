package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/syudead/vv/internal/app"
	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
	"github.com/syudead/vv/internal/store"
)

// mergedNodes pairs two nodes that each hold the guest fixture; b lists a's videos beside its own. stopA stops
// a's server.
func mergedNodes(t *testing.T) (fa, fb *guestFixture, b *peerNode, stopA func()) {
	t.Helper()
	fa, fb, _, b, stopA = mergedNodesWith(t, nil)
	return fa, fb, b, stopA
}

// mergedNodesWith is mergedNodes with extend applied to both nodes' options.
func mergedNodesWith(t *testing.T, extend func(db *store.DB, opts *Options)) (fa, fb *guestFixture, a, b *peerNode, stopA func()) {
	t.Helper()
	fa, a, stopA = mergedNode(t, "node-a", extend)
	fb, b, _ = mergedNode(t, "node-b", extend)
	pairNodes(t, a, b)
	return fa, fb, a, b, stopA
}

// mergedNode is one served node of mergedNodesWith, unpaired, with the function that stops serving it.
func mergedNode(t *testing.T, name string, extend func(db *store.DB, opts *Options)) (*guestFixture, *peerNode, func()) {
	t.Helper()
	var pairing *app.Pairing
	f := newGuestFixtureWith(t, true, func(db *store.DB, opts *Options) {
		pairing = withTestPairing(db, name, nil, opts)
		opts.PersonImages = app.NewPersonImages(db.Credits(), app.NewIngest(app.IngestOptions{}))
		if extend != nil {
			extend(db, opts)
		}
	})
	server := httptest.NewServer(f.env.handler)
	t.Cleanup(server.Close)
	return f, &peerNode{env: f.env, url: server.URL, cookie: f.owner, pairing: pairing}, server.Close
}

// listLabel names a listed video by node and title, such as "a:e" for a's video e seen from b.
func listLabel(t *testing.T, fa, fb *guestFixture, id int64) string {
	t.Helper()
	return nodeLabel(t, []string{"b", "a"}, []*guestFixture{fb, fa}, id)
}

// nodeLabel names a listed video by node and title; nodes[0], named names[0], is the reading node and nodes[k] the
// link in slot k.
func nodeLabel(t *testing.T, names []string, nodes []*guestFixture, id int64) string {
	t.Helper()
	if slot := domain.RemoteSlot(id); slot < int64(len(nodes)) {
		for name, own := range nodes[slot].ids {
			if own == domain.FromRemoteID(id) {
				return names[slot] + ":" + name
			}
		}
	}
	t.Fatalf("unknown id %d", id)
	return ""
}

// pageVideos follows nextCursor from path with limit 2 and returns every listed video's label with the totals.
func pageVideos(t *testing.T, fa, fb *guestFixture, get func(string) *httptest.ResponseRecorder, path string, query url.Values) ([]string, []int) {
	t.Helper()
	return pageVideosBy(t, func(id int64) string { return listLabel(t, fa, fb, id) }, get, path, query)
}

// pageVideosBy is pageVideos naming each video by label.
func pageVideosBy(t *testing.T, label func(int64) string, get func(string) *httptest.ResponseRecorder, path string, query url.Values) ([]string, []int) {
	t.Helper()
	query.Set("limit", "2")
	var labels []string
	var totals []int
	for range 20 {
		rec := get(path + "?" + query.Encode())
		if rec.Code != http.StatusOK {
			t.Fatalf("%s?%s: status = %d: %s", path, query.Encode(), rec.Code, rec.Body)
		}
		page := decode[gen.VideoPage](t, rec)
		if len(page.Items) > 2 || page.PeerItems != nil {
			t.Fatalf("%s: %d items, peerItems %v", path, len(page.Items), page.PeerItems)
		}
		for _, video := range page.Items {
			labels = append(labels, label(video.Id))
		}
		totals = append(totals, page.Total)
		if page.NextCursor == nil {
			return labels, totals
		}
		query.Set("cursor", *page.NextCursor)
	}
	t.Fatalf("%s: the list did not end", path)
	return nil, nil
}

func TestMergedVideoListPagesBothNodesOnce(t *testing.T) {
	fa, fb, b, _ := mergedNodes(t)
	owner := func(target string) *httptest.ResponseRecorder { return b.owner(http.MethodGet, target, "") }

	// Both nodes hold e as the newest and a as the oldest; on equal values the local video comes first.
	for _, tc := range []struct {
		sort string
		want []string
	}{
		{"addedDesc", []string{"b:e", "a:e", "b:d", "a:d", "b:c", "a:c", "b:b", "a:b", "b:a", "a:a"}},
		{"titleAsc", []string{"b:a", "a:a", "b:b", "a:b", "b:c", "a:c", "b:d", "a:d", "b:e", "a:e"}},
	} {
		got, totals := pageVideos(t, fa, fb, owner, "/api/videos", url.Values{"sort": {tc.sort}})
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s = %v, want %v", tc.sort, got, tc.want)
		}
		if slices.ContainsFunc(totals, func(total int) bool { return total != 10 }) {
			t.Errorf("%s: totals = %v, want 10 on every page", tc.sort, totals)
		}
	}

	got, _ := pageVideos(t, fa, fb, owner, "/api/videos", url.Values{"sort": {"random"}, "seed": {"7"}})
	want := []string{"a:a", "a:b", "a:c", "a:d", "a:e", "b:a", "b:b", "b:c", "b:d", "b:e"}
	if sorted := slices.Sorted(slices.Values(got)); !slices.Equal(sorted, want) {
		t.Errorf("random = %v, want each of %v once", got, want)
	}
	again, _ := pageVideos(t, fa, fb, owner, "/api/videos", url.Values{"sort": {"random"}, "seed": {"7"}})
	if !slices.Equal(again, got) {
		t.Errorf("random with the same seed = %v, then %v", got, again)
	}
}

// Neither node leads its library with smart folders, so the merged page holds the videos alone.
func TestMergedLibraryListsNoSmartFolders(t *testing.T) {
	_, _, a, b, _ := mergedNodesWith(t, func(db *store.DB, opts *Options) { opts.SmartFolders = db.SmartFolders() })
	createSmartFolder(t, a, `{"name":"a の全部","rule":{}}`)
	createSmartFolder(t, b, `{"name":"b の全部","rule":{}}`)

	for _, query := range []string{"", "&favorite=true"} {
		rec := b.owner(http.MethodGet, "/api/library?limit=100"+query, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("library%s: status = %d: %s", query, rec.Code, rec.Body)
		}
		library := decode[gen.LibraryPage](t, rec)
		if slices.ContainsFunc(library.Items, func(item gen.LibraryItem) bool { return item.Kind == gen.LibraryItemKindSmartFolder }) {
			t.Errorf("library%s holds a smart folder: %+v", query, library.Items)
		}
		if library.Total != len(library.Items) {
			t.Errorf("library%s: total = %d, want the %d items", query, library.Total, len(library.Items))
		}
	}
}

func TestMergedLibrarySumsTotalsAndKeepsTheGuestsAudience(t *testing.T) {
	fa, fb, b, _ := mergedNodes(t)

	rec := b.owner(http.MethodGet, "/api/library?limit=3&sort=addedDesc", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("library: status = %d: %s", rec.Code, rec.Body)
	}
	library := decode[gen.LibraryPage](t, rec)
	if library.Total != 10 || len(library.Items) != 3 || library.NextCursor == nil {
		t.Errorf("library: total = %d, %d items, next %v, want 10 and 3 items with a next page",
			library.Total, len(library.Items), library.NextCursor)
	}
	var labels []string
	for _, item := range library.Items {
		if item.Video == nil {
			t.Fatalf("library item %+v is not a video", item)
		}
		labels = append(labels, listLabel(t, fa, fb, item.Video.Id))
	}
	if want := []string{"b:e", "a:e", "b:d"}; !slices.Equal(labels, want) {
		t.Errorf("library = %v, want %v", labels, want)
	}

	guest := func(target string) *httptest.ResponseRecorder { return b.env.get(target) }
	got, totals := pageVideos(t, fa, fb, guest, "/api/videos", url.Values{"sort": {"addedDesc"}})
	if want := []string{"b:d", "a:d", "b:a", "a:a"}; !slices.Equal(got, want) || totals[0] != 4 {
		t.Errorf("guest list = %v, totals %v, want %v and 4", got, totals, want)
	}
	rec = b.env.get("/api/library")
	assertAudience(t, "guest library", rec, "guest")
	for _, item := range rawItems(t, rec.Body.Bytes(), "items") {
		var video map[string]json.RawMessage
		if err := json.Unmarshal(item["video"], &video); err != nil {
			t.Fatal(err)
		}
		assertGuestVideo(t, "guest library", video)
	}
}

// The local part is read beside the link's, and its failure fails the page instead of leaving that side out.
func TestMergedLibraryAnswersTheLocalPartsError(t *testing.T) {
	_, _, b, _ := mergedNodes(t)
	cursor := domain.MergedCursor{Sides: map[int64]domain.SideCursor{0: {Cursor: "broken"}, 1: {}}}.Encode()
	rec := b.owner(http.MethodGet, "/api/library?limit=2&cursor="+url.QueryEscape(cursor), "")
	assertErrorBody(t, "broken local cursor", rec.Code, rec.Body.Bytes(),
		wantError{status: http.StatusBadRequest, code: gen.ErrorCodeInvalidRequest, reason: gen.ErrorReasonInvalidCursor})
}

func TestMergedListSendsALocalTagToThePeerByName(t *testing.T) {
	fa, fb, b, _ := mergedNodes(t)
	ctx := context.Background()
	// The same name has another id on each node, and a's id of b's tag names a different tag.
	if _, err := fa.env.db.Tags().CreateTag(ctx, "別の名前"); err != nil {
		t.Fatal(err)
	}
	cat := func(f *guestFixture, video string) int64 {
		tag, err := f.env.db.Tags().CreateTag(ctx, "猫")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.env.db.Tags().AttachTagByID(ctx, []int64{f.ids[video]}, tag.ID); err != nil {
			t.Fatal(err)
		}
		return tag.ID
	}
	localCat := cat(fb, "c")
	if remoteCat := cat(fa, "e"); remoteCat == localCat {
		t.Fatalf("前提: 両方の台の猫が同じ id %d", localCat)
	}
	owner := func(target string) *httptest.ResponseRecorder { return b.owner(http.MethodGet, target, "") }

	got, totals := pageVideos(t, fa, fb, owner, "/api/videos", url.Values{"tag": {strconv.FormatInt(localCat, 10)}})
	if want := []string{"a:e", "b:c"}; !slices.Equal(got, want) || totals[0] != 2 {
		t.Errorf("tag filter = %v, totals %v, want %v and 2", got, totals, want)
	}
	// A filter by an entity only the peer has lists the peer's matches alone.
	remoteTag := strconv.FormatInt(domain.RemoteID(1, fa.tagID), 10)
	got, _ = pageVideos(t, fa, fb, owner, "/api/videos", url.Values{"tag": {remoteTag}})
	if want := []string{"a:b", "a:a"}; !slices.Equal(got, want) {
		t.Errorf("remote tag filter = %v, want %v", got, want)
	}
}

// The role goes with the organization filter: by name to the peer for a local organization, by id for a remote one.
func TestMergedListSendsTheOrganizationRoleWithTheOrganization(t *testing.T) {
	fa, fb, b, _ := mergedNodes(t)
	ctx := context.Background()
	maker := func(f *guestFixture) int64 {
		credit, err := f.env.db.Credits().Create(ctx, domain.CreditOrganization, domain.CreditInput{Names: namesOf("メーカー")})
		if err != nil {
			t.Fatal(err)
		}
		for video, role := range map[string]domain.OrganizationRole{"c": domain.OrganizationMaker, "e": domain.OrganizationLabel} {
			link := domain.WorkOrganization{Role: role, Organization: domain.CreditRef{ID: credit.ID}}
			if _, err := f.env.db.WorkInfo().Set(ctx, f.ids[video], domain.WorkInfo{Organizations: []domain.WorkOrganization{link}}); err != nil {
				t.Fatal(err)
			}
		}
		return credit.ID
	}
	local, remote := maker(fb), domain.RemoteID(1, maker(fa))
	owner := func(target string) *httptest.ResponseRecorder { return b.owner(http.MethodGet, target, "") }

	for _, tc := range []struct {
		organization int64
		role         string
		want         []string
	}{
		{local, "maker", []string{"b:c", "a:c"}},
		{remote, "label", []string{"a:e"}},
	} {
		query := url.Values{"organization": {strconv.FormatInt(tc.organization, 10)}, "organizationRole": {tc.role}}
		if got, totals := pageVideos(t, fa, fb, owner, "/api/videos", query); !slices.Equal(got, tc.want) ||
			totals[0] != len(tc.want) {
			t.Errorf("%d %s = %v, totals %v, want %v", tc.organization, tc.role, got, totals, tc.want)
		}
	}
}

func TestMergedListContinuesWithTheLocalPartWhenThePeerStops(t *testing.T) {
	fa, fb, b, stopA := mergedNodes(t)

	first := decode[gen.VideoPage](t, b.owner(http.MethodGet, "/api/videos?limit=2&sort=addedDesc", ""))
	if first.Total != 10 || first.NextCursor == nil {
		t.Fatalf("first page: total = %d, next %v", first.Total, first.NextCursor)
	}
	stopA()

	owner := func(target string) *httptest.ResponseRecorder { return b.owner(http.MethodGet, target, "") }
	got, totals := pageVideos(t, fa, fb, owner, "/api/videos", url.Values{"sort": {"addedDesc"}, "cursor": {*first.NextCursor}})
	if want := []string{"b:d", "b:c", "b:b", "b:a"}; !slices.Equal(got, want) {
		t.Errorf("after the peer stopped = %v, want %v", got, want)
	}
	if !slices.Equal(totals, []int{5, 5}) {
		t.Errorf("totals = %v, want the local total on each page", totals)
	}
	if link := onlyLinkState(t, b); link.State != gen.PeerLinkStateStateUnreachable {
		t.Errorf("state = %s, want unreachable", link.State)
	}
}

func TestMergedFoldersListBothNodesRootsAndForwardARemoteRoot(t *testing.T) {
	fa, fb, b, _ := mergedNodes(t)

	roots := decode[gen.RootFolderListing](t, b.owner(http.MethodGet, "/api/folders", ""))
	var ids []int64
	for _, root := range roots.Folders {
		ids = append(ids, root.RootId)
	}
	remoteRoot := domain.RemoteID(1, fa.rootID)
	for _, want := range []int64{fb.rootID, fb.otherID, remoteRoot, domain.RemoteID(1, fa.otherID)} {
		if !slices.Contains(ids, want) {
			t.Errorf("roots = %v, want %d among them", ids, want)
		}
	}

	path := fb.folderPath(remoteRoot, "/videos")
	got, _ := pageVideos(t, fa, fb, func(target string) *httptest.ResponseRecorder {
		return b.owner(http.MethodGet, target, "")
	}, path, url.Values{"scope": {"subtree"}, "sort": {"titleAsc"}})
	if want := []string{"a:a", "a:b", "a:c", "a:d"}; !slices.Equal(got, want) {
		t.Errorf("remote root videos = %v, want %v", got, want)
	}
	listing := decode[gen.FolderListing](t, b.owner(http.MethodGet, fb.folderPath(remoteRoot, ""), ""))
	if listing.Folder.RootId != remoteRoot || len(listing.Folders) == 0 || listing.Folders[0].RootId != remoteRoot {
		t.Errorf("remote root listing = %+v", listing)
	}
}

// A favorites-only read of the peer's folder lists the peer's own favorites.
func TestRemoteFolderFavoritesListThePeersFavorites(t *testing.T) {
	fa, fb, b, _ := mergedNodes(t)
	favoriteOn(t, fa, "a")

	got, totals := pageVideos(t, fa, fb, func(target string) *httptest.ResponseRecorder {
		return b.owner(http.MethodGet, target, "")
	}, fb.folderPath(domain.RemoteID(1, fa.rootID), "/videos"), url.Values{"scope": {"subtree"}, "favorite": {"true"}})
	if !slices.Equal(got, []string{"a:a"}) || !slices.Equal(totals, []int{1}) {
		t.Errorf("favorites of the remote root = %v, totals %v, want a:a", got, totals)
	}
}

// playedOn sets each video's last play on f to base plus its offset in seconds.
func playedOn(t *testing.T, f *guestFixture, base time.Time, offsets map[string]int) {
	t.Helper()
	for video, offset := range offsets {
		at := base.Add(time.Duration(offset) * time.Second)
		if err := store.SetPlayedAtForTest(context.Background(), f.env.db, "content-key-"+video, at); err != nil {
			t.Fatal(err)
		}
	}
}

// Played sorts and the favorite filter use each node's own history and favorites, so both nodes' videos
// interleave by play time and the peer's favorites are listed.
func TestMergedListSortsAndFiltersByEachNodesWatchValues(t *testing.T) {
	fa, fb, b, _ := mergedNodes(t)
	base := time.Now().Add(-time.Hour)
	playedOn(t, fa, base, map[string]int{"a": 5, "b": 3, "c": 1})
	playedOn(t, fb, base, map[string]int{"a": 4, "c": 2})
	favoriteOn(t, fa, "a", "b")
	favoriteOn(t, fb, "b", "c")
	owner := func(target string) *httptest.ResponseRecorder { return b.owner(http.MethodGet, target, "") }

	got, _ := pageVideos(t, fa, fb, owner, "/api/videos", url.Values{"sort": {"playedDesc"}})
	if played := []string{"a:a", "b:a", "a:b", "b:c", "a:c"}; len(got) != 10 || !slices.Equal(got[:5], played) {
		t.Errorf("playedDesc = %v, want %v first, then the five unplayed videos", got, played)
	}
	got, totals := pageVideos(t, fa, fb, owner, "/api/videos", url.Values{"sort": {"playedDesc"}, "favorite": {"true"}})
	if want := []string{"a:a", "a:b", "b:c", "b:b"}; !slices.Equal(got, want) || totals[0] != 4 {
		t.Errorf("favorites by playedDesc = %v, totals %v, want %v of 4", got, totals, want)
	}
}

// A target takes the list whole, so the runner refuses the page a link dropped out of; any other read takes the
// rest, as the screens do.
func TestActionRunnerRefusesAWholeListALinkDroppedOutOf(t *testing.T) {
	_, _, _, b, stopA := mergedNodesWith(t, func(db *store.DB, opts *Options) { opts.SmartFolders = db.SmartFolders() })
	folder := createSmartFolder(t, b, `{"name":"全部","rule":{"favorite":false,"minDurationMs":0}}`)
	runner := &ActionRunner{api: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(b.cookie)
		b.env.handler.ServeHTTP(w, r)
	})}
	lists := map[string]map[string]any{"listVideos": {"limit": 2}, "listSmartFolderItems": {"id": folder, "limit": 2}}
	read := func(operation string, whole bool) (string, error) {
		arguments, err := json.Marshal(lists[operation])
		if err != nil {
			t.Fatal(err)
		}
		result, err := runner.Read(context.Background(), domain.AssistantRead{Operation: operation, Arguments: arguments, WholeList: whole})
		var page struct {
			NextCursor string `json:"nextCursor"`
		}
		_ = json.Unmarshal(result.Body, &page)
		return page.NextCursor, err
	}
	for first, next := range map[string]string{"listVideos": "listVideos", "getSmartFolder": "listSmartFolderItems"} {
		lists[first] = lists[next]
		cursor, err := read(first, true)
		if err != nil || cursor == "" {
			t.Fatalf("%s: cursor = %q, error = %v; want a first page", first, cursor, err)
		}
		lists[next]["cursor"] = cursor
	}

	stopA()

	for _, operation := range []string{"listVideos", "listSmartFolderItems"} {
		var refusal *domain.AssistantCallError
		if _, err := read(operation, true); !errors.As(err, &refusal) || refusal.Reason != string(gen.ErrorReasonPeerUnreachable) {
			t.Errorf("%s whole: error = %v, want peer_unreachable", operation, err)
		}
		if _, err := read(operation, false); err != nil {
			t.Errorf("%s: error = %v, want the rest of the list", operation, err)
		}
	}
}
