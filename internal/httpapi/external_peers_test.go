package httpapi

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/extgen"
	"github.com/syudead/vv/internal/store"
)

// externalCaller sends external requests to n with one of its API tokens.
func externalCaller(n *peerNode) func(method, path, body string) *httptest.ResponseRecorder {
	header := bearer(n.env.createAPIToken(n.cookie, "tool").Secret)
	return func(method, path, body string) *httptest.ResponseRecorder {
		return n.env.serve(authRequest{method: method, target: externalAPIBase + path, body: body, header: header})
	}
}

func wantExternalRefusal(t *testing.T, label string, rec *httptest.ResponseRecorder, status int, reason extgen.ErrorReason) extgen.Error {
	t.Helper()
	body := decode[extgen.Error](t, rec)
	if rec.Code != status || valueOrZero(body.Reason) != reason {
		t.Errorf("%s: status = %d: %s, want %d %s", label, rec.Code, rec.Body, status, reason)
	}
	return body
}

func externalOK[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	return decode[T](t, rec)
}

func TestExternalPeerVideosAreListedAndLookedUpWithRemoteIDs(t *testing.T) {
	fa, fb, b, _ := mergedNodes(t)
	call := externalCaller(b)
	cat := tagOn(t, fb, "猫")
	tagOn(t, fa, "犬")
	tagOn(t, fa, "猫", "a")

	peers := externalOK[extgen.PeerList](t, call(http.MethodGet, "/peers", ""))
	if want := []extgen.Peer{{Id: 1, Name: "node-a", Connected: true}}; !slices.Equal(peers.Items, want) {
		t.Fatalf("peers = %+v, want %+v", peers.Items, want)
	}

	var ids []int64
	cursor := ""
	for {
		page := externalOK[extgen.ExternalVideoPage](t,
			call(http.MethodGet, "/videos?peer=1&limit=2&cursor="+url.QueryEscape(cursor), ""))
		for _, video := range page.Items {
			ids = append(ids, video.Id)
		}
		if cursor = page.NextCursor; cursor == "" || len(ids) > 5 {
			break
		}
		if len(ids) == 2 {
			wantExternalRefusal(t, "手元の一覧へのピアのカーソル",
				call(http.MethodGet, "/videos?cursor="+url.QueryEscape(cursor), ""), http.StatusBadRequest, extgen.InvalidCursor)
		}
	}
	var want []int64
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		want = append(want, domain.RemoteID(1, fa.ids[name]))
	}
	if !slices.Equal(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}

	for _, query := range []string{fmt.Sprintf("id=%d", want[0]), "peer=1&contentKey=content-key-a"} {
		video := externalOK[extgen.ExternalVideo](t, call(http.MethodGet, "/videos/lookup?"+query, ""))
		if video.Id != want[0] || video.ContentKey != "content-key-a" {
			t.Errorf("%s: id = %d, contentKey = %s", query, video.Id, video.ContentKey)
		}
		tags := map[string]int64{}
		for _, tag := range video.Tags {
			tags[tag.Name] = tag.Id
		}
		if tags["猫"] != cat.ID || tags[guestSecretTag] == 0 {
			t.Errorf("%s: tags = %v, want 猫 with b's id %d", query, tags, cat.ID)
		}
	}
	// Without peer, a content key names this node's own video.
	if video := externalOK[extgen.ExternalVideo](t, call(http.MethodGet, "/videos/lookup?contentKey=content-key-a", "")); video.Id != fb.ids["a"] {
		t.Errorf("peer なしの id = %d, want %d", video.Id, fb.ids["a"])
	}

	wantExternalRefusal(t, "無いピア", call(http.MethodGet, "/videos?peer=9", ""), http.StatusNotFound, extgen.PeerNotFound)
	wantExternalRefusal(t, "id と peer", call(http.MethodGet, "/videos/lookup?peer=1&id=1", ""), http.StatusBadRequest, "")
}

// The list a peer asks for follows the reader's folder switches in its header, never this node's own.
func TestExternalPeerListFollowsTheReadersFolderSwitches(t *testing.T) {
	fa, _, a, b, _ := mergedNodesWith(t, nil)
	if _, err := fa.env.db.Settings().SetMediaFolderEnabled(context.Background(), fa.otherID, false); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ excluded, want string }{
		{"", "abcde"}, {fmt.Sprint(fa.otherID), "abcd"},
	} {
		header := map[string]string{"Authorization": "VV-Peer " + b.linkSecret(t)}
		if tc.excluded != "" {
			header["X-VV-Peer-Excluded-Folders"] = tc.excluded
		}
		page := externalOK[extgen.ExternalVideoPage](t,
			a.env.serve(authRequest{method: http.MethodGet, target: "/api/v1/videos", header: header}))
		got := ""
		for _, video := range page.Items {
			got += video.FileTitle
		}
		if got != tc.want {
			t.Errorf("除外 %q の一覧 = %s, want %s", tc.excluded, got, tc.want)
		}
	}
}

func TestExternalWritesChangeThePeersVideos(t *testing.T) {
	var uploaded []string
	upload := thumbnailUploadFunc(func(_ context.Context, id int64, key string, image []byte) (domain.Video, error) {
		uploaded = append(uploaded, fmt.Sprintf("%d %s %s", id, key, image))
		return domain.Video{ID: id, ContentKey: key}, nil
	})
	fa, a, _ := mergedNode(t, "node-a", func(_ *store.DB, opts *Options) { opts.ThumbnailUploads = upload })
	fb, b, _ := mergedNode(t, "node-b", func(_ *store.DB, opts *Options) {
		opts.ThumbnailUploads = thumbnailUploadFunc(func(context.Context, int64, string, []byte) (domain.Video, error) {
			t.Error("b took the image")
			return domain.Video{}, nil
		})
	})
	pairNodes(t, a, b)
	call := externalCaller(b)
	remote := domain.RemoteID(1, fa.ids["a"])
	ref := fmt.Sprintf(`"video":{"id":%d}`, remote)
	before := externalOK[extgen.ExternalVideo](t, call(http.MethodGet, "/videos/lookup?contentKey=content-key-a", ""))

	tags := externalOK[extgen.VideoTagsResponse](t, call(http.MethodPost, "/video-tags",
		fmt.Sprintf(`{"videos":[{"id":%d}],"action":"add","tags":["新しい"],"tentative":true}`, remote)))
	if len(tags.Items) != 1 || tags.Items[0].Video.Id != remote {
		t.Errorf("tags = %+v, want the video %d", tags, remote)
	}
	if tag, found := tagNamed(t, fa, "新しい"); !found || !tag.Tentative || tag.VideoCount != 1 {
		t.Errorf("a の 新しい = %+v, %v, want 1 本に付いた仮タグ", tag, found)
	}
	if _, found := tagNamed(t, fb, "新しい"); found {
		t.Error("b にもタグができた")
	}

	names := externalOK[extgen.VideoDisplayNamesResponse](t, call(http.MethodPost, "/video-display-names",
		`{"items":[{`+ref+`,"displayName":"遠く <1>"}]}`))
	if names.Items[0].Video.Id != remote || names.Items[0].Title != "遠く <1>" {
		t.Errorf("display names = %+v", names)
	}
	positions := externalOK[extgen.VideoThumbnailsResponse](t, call(http.MethodPost, "/video-thumbnails",
		`{"items":[{`+ref+`,"positionMs":12500}]}`))
	if positions.Items[0].Video.Id != remote || valueOrZero(positions.Items[0].ThumbnailPositionMs) != 12_500 {
		t.Errorf("thumbnails = %+v", positions)
	}
	image := externalOK[extgen.VideoImageResponse](t, call(http.MethodPost, "/video-images",
		`{`+ref+`,"image":"`+base64.StdEncoding.EncodeToString([]byte("img"))+`"}`))
	if want := fmt.Sprintf("%d content-key-a img", fa.ids["a"]); image.Video.Id != remote || !slices.Equal(uploaded, []string{want}) {
		t.Errorf("image = %+v, uploads = %q, want %q", image, uploaded, want)
	}

	onA := externalOK[extgen.ExternalVideo](t, externalCaller(a)(http.MethodGet, "/videos/lookup?contentKey=content-key-a", ""))
	if onA.Title != "遠く <1>" || valueOrZero(onA.ThumbnailPositionMs) != 12_500 {
		t.Errorf("a の動画: title = %q, position = %v", onA.Title, onA.ThumbnailPositionMs)
	}
	activity, err := fa.env.db.Activity().ListActivity(context.Background(), domain.AudienceOwner, domain.ActivityQuery{}, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(activity.Items) == 0 || activity.Items[0].Source != domain.ActivitySourceAPI {
		t.Errorf("a のアクティビティ = %+v, want source api", activity.Items)
	}
	after := externalOK[extgen.ExternalVideo](t, call(http.MethodGet, "/videos/lookup?contentKey=content-key-a", ""))
	if after.Title != before.Title || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("同じ内容の b の動画が変わった: %+v", after)
	}
}

// People and organizations of this node go to the peer by name, and what the peer lacks is created there once.
func TestExternalWorkInfoForAPeerJoinsCreditsByName(t *testing.T) {
	fa, fb, b, _ := mergedNodes(t)
	call := externalCaller(b)
	ctx := context.Background()
	person := func(f *guestFixture, names ...domain.CreditName) int64 {
		created, err := f.env.db.Credits().Create(ctx, domain.CreditPerson, domain.CreditInput{Names: names})
		if err != nil {
			t.Fatal(err)
		}
		return created.ID
	}
	onlyOnA := person(fa, domain.CreditName{Name: "山田"})
	person(fa, domain.CreditName{Name: "佐藤"})
	shared, onlyOnB := person(fb, domain.CreditName{Name: "佐藤"}), person(fb, domain.CreditName{Name: "新人"})
	item := func(video string, people ...int64) string {
		var links []string
		for _, id := range people {
			links = append(links, fmt.Sprintf(`{"role":"performer","person":{"id":%d}}`, id))
		}
		return fmt.Sprintf(`{"video":{"id":%d},"workInfo":{"people":[%s]}}`,
			domain.RemoteID(1, fa.ids[video]), strings.Join(links, ","))
	}

	saved := externalOK[extgen.VideoWorkInfoResponse](t, call(http.MethodPost, "/video-work-info",
		`{"items":[`+item("a", shared, domain.RemoteID(1, onlyOnA), onlyOnB)+`,`+item("b", onlyOnB)+`]}`))
	var got []int64
	for _, link := range saved.Items[0].WorkInfo.People {
		got = append(got, link.Person.Id)
	}
	if want := []int64{shared, domain.RemoteID(1, onlyOnA), onlyOnB}; !slices.Equal(got, want) ||
		saved.Items[1].Video.Id != domain.RemoteID(1, fa.ids["b"]) {
		t.Errorf("answer = %+v, want people %v", saved.Items, want)
	}
	page, err := fa.env.db.Credits().List(ctx, domain.AudienceOwner, domain.CreditPerson, domain.CreditQuery{})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, credit := range page.Items {
		counts[credit.Name] += credit.VideoCount
	}
	if len(page.Items) != 3 || counts["佐藤"] != 1 || counts["山田"] != 1 || counts["新人"] != 2 {
		t.Errorf("a の人物 = %v (%d 人), want 新人 created once", counts, len(page.Items))
	}

	missing := wantExternalRefusal(t, "無い人物", call(http.MethodPost, "/video-work-info",
		`{"items":[`+item("a", shared)+`,`+item("b", 999)+`]}`), http.StatusNotFound, extgen.PersonNotFound)
	if valueOrZero(missing.Index) != 1 || valueOrZero(missing.Field) != "people[0].person.id" {
		t.Errorf("無い人物 = %+v, want index 1 and its field", missing)
	}
}

// A null reaches the peer as a null, and a property left out stays out, so the peer patches as this node does.
func TestExternalWorkInfoForAPeerPatchesOnlyTheGivenProperties(t *testing.T) {
	fa, _, b, _ := mergedNodes(t)
	ctx := context.Background()
	person, err := fa.env.db.Credits().Create(ctx, domain.CreditPerson, domain.CreditInput{Names: namesOf("佐藤")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fa.env.db.WorkInfo().Set(ctx, fa.ids["a"], domain.WorkInfo{
		Code: "A-1", Description: "old", URLs: []string{"https://example.com/old"},
		People: []domain.WorkPerson{{Role: domain.PersonPerformer, Person: domain.CreditRef{ID: person.ID}}},
	}); err != nil {
		t.Fatal(err)
	}
	saved := externalOK[extgen.VideoWorkInfoResponse](t, externalCaller(b)(http.MethodPost, "/video-work-info", fmt.Sprintf(
		`{"items":[{"video":{"id":%d},"workInfo":{"description":null,"people":null,"urls":["https://example.com/new"]}}]}`,
		domain.RemoteID(1, fa.ids["a"]))))
	got := saved.Items[0].WorkInfo
	if valueOrZero(got.Code) != "A-1" || got.Description != nil || len(got.People) != 0 ||
		!slices.Equal(got.Urls, []string{"https://example.com/new"}) {
		t.Errorf("workInfo = %+v, want code kept, description and people cleared, urls replaced", got)
	}
}

func TestExternalWritesRefuseVideosOfTwoNodesAndKeepThePeersErrors(t *testing.T) {
	fa, fb, b, stopA := mergedNodes(t)
	call := externalCaller(b)
	tagBody := func(refs ...string) string {
		return `{"videos":[` + strings.Join(refs, ",") + `],"action":"add","tags":["星"]}`
	}
	id := func(id int64) string { return fmt.Sprintf(`{"id":%d}`, id) }
	remote, local := id(domain.RemoteID(1, fa.ids["a"])), id(fb.ids["a"])

	for _, refs := range [][]string{{remote, local}, {local, remote}, {remote, `{"contentKey":"content-key-b"}`}} {
		wantExternalRefusal(t, strings.Join(refs, " "), call(http.MethodPost, "/video-tags", tagBody(refs...)),
			http.StatusBadRequest, extgen.MixedNodes)
	}
	for label, refs := range map[string][]string{
		"ピアに無い動画":    {remote, id(domain.RemoteID(1, 999))},
		"リンクの無いスロット": {local, id(domain.RemoteID(7, 1))},
	} {
		if body := wantExternalRefusal(t, label, call(http.MethodPost, "/video-tags", tagBody(refs...)),
			http.StatusNotFound, extgen.VideoNotFound); valueOrZero(body.Index) != 1 {
			t.Errorf("%s: index = %v, want 1", label, body.Index)
		}
	}
	for node, f := range map[string]*guestFixture{"a": fa, "b": fb} {
		if _, found := tagNamed(t, f, "星"); found {
			t.Errorf("断られた要求が %s を変えた", node)
		}
	}

	stopA()
	wantExternalRefusal(t, "止まったピア", call(http.MethodPost, "/video-tags", tagBody(remote)),
		http.StatusServiceUnavailable, extgen.PeerUnreachable)
}

type answeringPeerLink struct{ status int }

func (l answeringPeerLink) Forward(*http.Request, int64, bool, bool) (*http.Response, error) {
	return &http.Response{StatusCode: l.status, Body: io.NopCloser(strings.NewReader(`{"code":"unauthenticated","message":"x"}`))}, nil
}

// A release before this operation answers its Bearer 401, which must not read as this node's own token failing.
func TestExternalForwardToAnOlderPeerIsUnsupported(t *testing.T) {
	e := &externalServer{s: &server{peerLink: answeringPeerLink{status: http.StatusUnauthorized}, logger: discardLogger()}}
	rec := httptest.NewRecorder()
	forwardExternal(e, rec, httptest.NewRequest(http.MethodGet, "/api/v1/videos", nil),
		externalForward{slot: 1, path: "/videos"}, rewriteExternalVideoPage)
	wantExternalRefusal(t, "古い版", rec, http.StatusServiceUnavailable, extgen.PeerUnsupported)
}
