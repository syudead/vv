package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
	"github.com/syudead/vv/internal/store"
)

// The joined person of a link's video, list and page shows this node's image, or the link's when this node has none.
func TestJoinedPersonShowsTheImageEitherNodeHas(t *testing.T) {
	t.Parallel()
	fa, fb, b, _ := mergedNodes(t)
	newCredit(t, fa, domain.CreditPerson, "ずらし") // gives the two nodes different ids
	for video, tc := range map[string]struct{ here, link, want int }{
		"a": {link: 7, want: 7}, "b": {here: 5, want: 5}, "c": {here: 5, link: 7, want: 5}, "d": {},
	} {
		peer, local := newCredit(t, fa, domain.CreditPerson, video), newCredit(t, fb, domain.CreditPerson, video)
		if tc.link > 0 {
			storeImage(t, fa, domain.CreditPerson, peer, tc.link)
		}
		if tc.here > 0 {
			storeImage(t, fb, domain.CreditPerson, local, tc.here)
		}
		rec := b.owner(http.MethodPut, fmt.Sprintf("/api/videos/%d/work-info", domain.RemoteID(1, fa.ids[video])),
			fmt.Sprintf(`{"people":[{"role":"performer","person":{"id":%d}}]}`, domain.RemoteID(1, peer)))
		if rec.Code != http.StatusOK {
			t.Fatalf("credit %s: status = %d: %s", video, rec.Code, rec.Body)
		}

		performer := decode[gen.Video](t, b.owner(http.MethodGet, fmt.Sprintf("/api/videos/%d", domain.RemoteID(1, fa.ids[video])), "")).WorkInfo.People[0]
		path := fmt.Sprintf("/api/people/%d", local)
		page := decode[gen.Person](t, b.owner(http.MethodGet, path, ""))
		list := decode[gen.PersonList](t, b.owner(http.MethodGet, "/api/people?q="+video, "")).Items
		if performer.Person.Id != local || len(list) != 1 || list[0].Id != local {
			t.Fatalf("%s: performer %+v, list %+v, want the local id %d", video, performer, list, local)
		}
		for place, revision := range map[string]*int64{"video": performer.ImageRevision, "page": page.ImageRevision, "list": list[0].ImageRevision} {
			if (revision != nil) != (tc.want > 0) {
				t.Errorf("%s on the %s: image revision = %v, want one %t", video, place, revision, tc.want > 0)
			}
		}
		image := b.owner(http.MethodGet, path+"/image", "")
		if tc.want == 0 {
			if image.Code != http.StatusNotFound {
				t.Errorf("%s: image status = %d, want 404", video, image.Code)
			}
			continue
		}
		stored := fb
		id := local
		if tc.here == 0 {
			stored, id = fa, peer
		}
		want, err := stored.env.db.Credits().CreditImage(context.Background(), domain.CreditPerson, id)
		if err != nil {
			t.Fatal(err)
		}
		if image.Code != http.StatusOK || !slices.Equal(image.Body.Bytes(), want.JPEG) {
			t.Errorf("%s: image status = %d, %d bytes, want the %d bytes of width %d", video, image.Code, image.Body.Len(), len(want.JPEG), tc.want)
		}
	}
}

// A folder stored here whose rule names entities only the link has keeps this node's entities of the same names, so
// it lists what the same filter lists.
func TestLocalSmartFolderTakesTheLinksEntities(t *testing.T) {
	t.Parallel()
	fa, fb, _, b, _ := smartFolderNodes(t)
	tagOn(t, fa, "ずらし")
	tag := tagOn(t, fa, "相手", "a", "b")
	kind := kindOn(t, fa, "相手種別", tag.ID)
	rules := []string{
		fmt.Sprintf(`{"tags":[%d]}`, domain.RemoteID(1, tag.ID)),
		fmt.Sprintf(`{"tagKind":%d}`, domain.RemoteID(1, kind.ID)),
	}
	check := func(what string, id int64) {
		t.Helper()
		got := pageSmartFolder(t, fa, fb, func(path string) *httptest.ResponseRecorder { return b.owner(http.MethodGet, path, "") }, id)
		slices.Sort(got)
		if want := []string{"a:a", "a:b"}; !slices.Equal(got, want) {
			t.Errorf("%s lists %v, want %v", what, got, want)
		}
	}
	for i, rule := range rules {
		check("created "+rule, createSmartFolder(t, b, fmt.Sprintf(`{"name":"作成%d","rule":%s}`, i, rule)))
	}
	changed := createSmartFolder(t, b, `{"name":"変更","rule":{"q":"なし"}}`)
	if rec := b.owner(http.MethodPatch, fmt.Sprintf("/api/smart-folders/%d", changed), `{"rule":`+rules[0]+`}`); rec.Code != http.StatusOK {
		t.Fatalf("change: status = %d: %s", rec.Code, rec.Body)
	}
	check("changed", changed)
}

// A bulk confirmation, rejection or kind changes each tag on the node of its id, taking the kind by name.
func TestBatchTagsChangesEachTagOnItsNode(t *testing.T) {
	t.Parallel()
	fa, fb, b, _ := mergedNodes(t)
	here, there := tagOn(t, fb, "手元", "a"), tagOn(t, fa, "相手", "a")
	kindOn(t, fa, "ずらし")
	kind := kindOn(t, fa, "種別")
	ids := fmt.Sprintf("[%d,%d]", domain.RemoteID(1, there.ID), here.ID)

	kinds := func() []string {
		var out []string
		for _, side := range []struct {
			f  *guestFixture
			id int64
		}{{fa, there.ID}, {fb, here.ID}} {
			all, err := side.f.env.db.Tags().ListTags(context.Background(), domain.AudienceOwner, domain.TagListQuery{Sort: domain.TagSortName})
			if err != nil {
				t.Fatal(err)
			}
			tag := all.Items[slices.IndexFunc(all.Items, func(tag domain.Tag) bool { return tag.ID == side.id })]
			name := "なし"
			if tag.Kind != nil {
				name = tag.Kind.Name
			}
			out = append(out, name)
		}
		return out
	}
	for _, step := range []struct {
		body string
		want []string
	}{
		{fmt.Sprintf(`{"action":"setKind","kindId":%d,"ids":%s}`, domain.RemoteID(1, kind.ID), ids), []string{"種別", "種別"}},
		{`{"action":"clearKind","ids":` + ids + `}`, []string{"なし", "なし"}},
	} {
		rec := b.owner(http.MethodPost, "/api/tags/batch", step.body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d: %s", step.body, rec.Code, rec.Body)
		}
		if got := decode[gen.TagBatchResponse](t, rec); !slices.Equal(got.AppliedIds, []int64{domain.RemoteID(1, there.ID), here.ID}) {
			t.Errorf("%s: answer = %+v, want both applied in order", step.body, got)
		}
		if got := kinds(); !slices.Equal(got, step.want) {
			t.Errorf("%s: kinds = %v, want %v", step.body, got, step.want)
		}
	}

	rec := b.owner(http.MethodPost, "/api/tags/batch", `{"action":"confirm","ids":`+ids+`}`)
	if got := decode[gen.TagBatchResponse](t, rec); len(got.NotFoundIds) != 0 || len(got.NotApplicableIds) != 2 {
		t.Errorf("confirm = %+v, want two confirmed tags it does not apply to", got)
	}
}

// The count before a deletion covers every video the deletion reaches, and a rejection, which stays on a tag's node,
// counts no joined tag of a link.
func TestTagImpactCountsTheLinksVideos(t *testing.T) {
	t.Parallel()
	fa, fb, b, _ := mergedNodes(t)
	shared, only := tagOn(t, fb, "両方", "a"), tagOn(t, fa, "相手", "a", "b")
	tagOn(t, fa, "両方", "b", "c")
	ids := []int64{shared.ID, domain.RemoteID(1, only.ID)}
	for _, tc := range []struct {
		action string
		ids    []int64
		want   gen.TagImpactResponse
	}{
		{"delete", ids[1:], gen.TagImpactResponse{TagCount: 1, VideoCount: 2}},
		{"delete", ids, gen.TagImpactResponse{TagCount: 2, VideoCount: 4}},
		{"merge", ids[:1], gen.TagImpactResponse{TagCount: 1, VideoCount: 3}},
		{"reject", ids, gen.TagImpactResponse{}},
	} {
		body, err := json.Marshal(map[string]any{"action": tc.action, "ids": tc.ids})
		if err != nil {
			t.Fatal(err)
		}
		rec := b.owner(http.MethodPost, "/api/tags/impact", string(body))
		if got := decode[gen.TagImpactResponse](t, rec); got != tc.want {
			t.Errorf("%s %v = %+v, want %+v", tc.action, tc.ids, got, tc.want)
		}
	}
}

// A deletion of one link's tag goes to every link by name, so the count covers the other link's videos too.
func TestTagImpactOfALinksTagCountsTheOtherLinks(t *testing.T) {
	t.Parallel()
	nodes := threeNodesWith(t, nil)
	id := domain.RemoteID(1, tagOn(t, nodes.fa, "共通", "a").ID)
	tagOn(t, nodes.fc, "ずらし")
	tagOn(t, nodes.fc, "共通", "a", "b")

	rec := nodes.b.owner(http.MethodPost, "/api/tags/impact", fmt.Sprintf(`{"action":"delete","ids":[%d]}`, id))

	if got, want := decode[gen.TagImpactResponse](t, rec), (gen.TagImpactResponse{TagCount: 1, VideoCount: 3}); got != want {
		t.Errorf("impact = %+v, want %+v", got, want)
	}
}

// Two people of one name on either node may be different people, so neither shows the other node's image.
func TestSharedNameTakesNoImageOfTheLink(t *testing.T) {
	t.Parallel()
	fa, fb, b, _ := mergedNodes(t)
	for name, count := range map[string]struct{ here, link int }{"手元": {2, 1}, "相手": {1, 2}} {
		var local int64
		for range count.here {
			local = newCredit(t, fb, domain.CreditPerson, name)
		}
		for range count.link {
			storeImage(t, fa, domain.CreditPerson, newCredit(t, fa, domain.CreditPerson, name), 7)
		}
		path := fmt.Sprintf("/api/people/%d", local)
		if page := decode[gen.Person](t, b.owner(http.MethodGet, path, "")); page.ImageRevision != nil {
			t.Errorf("%s: page revision = %d, want none", name, *page.ImageRevision)
		}
		if image := b.owner(http.MethodGet, path+"/image", ""); image.Code != http.StatusNotFound {
			t.Errorf("%s: image status = %d, want 404", name, image.Code)
		}
	}
}

// An organization here takes a link's organization as its parent by name, created here when missing.
func TestLocalOrganizationTakesALinksParent(t *testing.T) {
	t.Parallel()
	fa, fb, b, _ := mergedNodes(t)
	newCredit(t, fa, domain.CreditOrganization, "ずらし")
	parent := domain.RemoteID(1, newCredit(t, fa, domain.CreditOrganization, "親"))
	child := newCredit(t, fb, domain.CreditOrganization, "子")
	for _, request := range []struct{ method, path, body string }{
		{http.MethodPatch, fmt.Sprintf("/api/organizations/%d", child), fmt.Sprintf(`{"parentId":%d}`, parent)},
		{http.MethodPost, "/api/organizations", fmt.Sprintf(`{"names":[{"name":"新"}],"parentId":%d}`, parent)},
	} {
		rec := b.owner(request.method, request.path, request.body)
		if rec.Code >= 300 {
			t.Fatalf("%s: status = %d: %s", request.method, rec.Code, rec.Body)
		}
		want := creditNamed(t, fb, domain.CreditOrganization, "親").ID
		if got := decode[gen.Organization](t, rec).Parent; got == nil || got.Id != want {
			t.Errorf("%s: parent = %+v, want this node's 親 %d", request.method, got, want)
		}
	}
}

// The external API takes the ids a link's video answers for this node's videos too, by name.
func TestExternalWorkInfoOfALocalVideoTakesALinksPeople(t *testing.T) {
	t.Parallel()
	fa, fb, b, _ := mergedNodes(t)
	newCredit(t, fa, domain.CreditPerson, "ずらし")
	person := domain.RemoteID(1, newCredit(t, fa, domain.CreditPerson, "相手だけ"))
	maker := domain.RemoteID(1, newCredit(t, fa, domain.CreditOrganization, "会社"))
	info := fmt.Sprintf(`{"people":[{"role":"performer","person":{"id":%d}}],"organizations":[{"role":"label","organization":{"id":%d}}]}`, person, maker)

	rec := externalCaller(b)(http.MethodPost, "/video-work-info", fmt.Sprintf(
		`{"items":[{"video":{"id":%d},"workInfo":%s},{"video":{"id":%d},"workInfo":%s}]}`, fb.ids["a"], info, fb.ids["b"], info))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	for _, video := range []string{"a", "b"} {
		got := decode[gen.Video](t, b.owner(http.MethodGet, fmt.Sprintf("/api/videos/%d", fb.ids[video]), "")).WorkInfo
		if got.People[0].Person.Id != creditNamed(t, fb, domain.CreditPerson, "相手だけ").ID ||
			got.Organizations[0].Organization.Id != creditNamed(t, fb, domain.CreditOrganization, "会社").ID {
			t.Errorf("%s: work info = %+v, want this node's 相手だけ and 会社", video, got)
		}
	}
}

// A link's folder takes an entity of another link by name, as it takes this node's.
func TestLinksSmartFolderTakesAnotherLinksEntity(t *testing.T) {
	t.Parallel()
	nodes := threeNodesWith(t, func(db *store.DB, opts *Options) { opts.SmartFolders = db.SmartFolders() })
	fa, fc, b := nodes.fa, nodes.fc, nodes.b
	tagOn(t, fa, "ずらし")
	want := tagOn(t, fa, "共通", "a").ID
	other := domain.RemoteID(2, tagOn(t, fc, "共通", "a").ID)
	parent, err := fa.env.db.SmartFolders().CreateSmartFolder(context.Background(), domain.SmartFolderCreate{Name: "親"})
	if err != nil {
		t.Fatal(err)
	}

	id := createSmartFolder(t, b, fmt.Sprintf(`{"name":"子","parentId":%d,"rule":{"tags":[%d]}}`, domain.RemoteID(1, parent.ID), other))

	detail := decode[gen.SmartFolderDetail](t, (&peerNode{env: fa.env, cookie: fa.owner}).owner(
		http.MethodGet, fmt.Sprintf("/api/smart-folders/%d", domain.FromRemoteID(id)), ""))
	if got := detail.Settings.Rule.Tags; got == nil || !slices.Equal(*got, []int64{want}) {
		t.Errorf("rule tags = %v, want the link's own 共通 %d", got, want)
	}
}
