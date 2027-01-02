package httpapi

import (
	"context"
	"net/http"
	"reflect"
	"testing"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
)

func tagOn(t *testing.T, f *guestFixture, name string, videos ...string) domain.Tag {
	t.Helper()
	ctx := context.Background()
	tag, err := f.env.db.Tags().CreateTag(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, len(videos))
	for i, video := range videos {
		ids[i] = f.ids[video]
	}
	if len(ids) > 0 {
		if _, _, err := f.env.db.Tags().AttachTagByID(ctx, ids, tag.ID); err != nil {
			t.Fatal(err)
		}
	}
	return tag
}

func kindOn(t *testing.T, f *guestFixture, name string, tagIDs ...int64) domain.TagKind {
	t.Helper()
	ctx := context.Background()
	kind, err := f.env.db.Tags().CreateTagKind(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.env.db.Tags().BatchTags(ctx, domain.TagBatchRequest{Action: domain.TagBatchSetKind, KindID: kind.ID}, tagIDs); err != nil {
		t.Fatal(err)
	}
	return kind
}

func addSynonymOn(t *testing.T, f *guestFixture, id int64, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := f.env.db.Tags().AddSynonym(context.Background(), id, name, nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGetTagAnswersTheTagListTagsGives(t *testing.T) {
	f := newGuestFixture(t, true)
	cat := tagOn(t, f, "猫", "a", "c")
	addSynonymOn(t, f, cat.ID, "ねこ")
	kindOn(t, f, "動物", cat.ID)

	list := f.ownerRequest(http.MethodGet, "/api/tags", "")
	listed, found := findTag(decode[gen.TagList](t, list).Items, cat.ID)
	if !found {
		t.Fatalf("listTags has no tag %d: %s", cat.ID, list.Body)
	}
	rec := f.ownerRequest(http.MethodGet, tagPath(cat.ID, ""), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("getTag: status = %d: %s", rec.Code, rec.Body)
	}
	if got := decode[gen.Tag](t, rec); !reflect.DeepEqual(got, listed) {
		t.Errorf("getTag = %+v, want listTags' %+v", got, listed)
	}

	rec = f.ownerRequest(http.MethodGet, tagPath(999_999, ""), "")
	assertErrorBody(t, "getTag of a missing tag", rec.Code, rec.Body.Bytes(), wantError{
		status: http.StatusNotFound, code: gen.ErrorCodeTagNotFound,
	})
}

// Each operation maps its store error to the contract's answer.
func TestSynonymOperationsAnswerTheirErrors(t *testing.T) {
	_, emptyName := domain.NormalizeTagName(" ")
	cases := []struct {
		label, target, body string
		err                 error
		wantCall            string
		want                wantError
	}{
		{"move to its own tag", "/api/tags/3/synonyms/move", `{"name":"ねこ","targetId":3}`, domain.ErrMoveSameTag, "move",
			wantError{status: http.StatusBadRequest, code: gen.ErrorCodeInvalidRequest, reason: gen.ErrorReasonMoveSameTag}},
		{"promote a name that is no synonym", "/api/tags/3/synonyms/promote", `{"name":"猫"}`, domain.ErrTagSynonymNotFound,
			"promote", wantError{status: http.StatusConflict, code: gen.ErrorCodeTagSynonymNotFound}},
		{"detach from a missing tag", "/api/tags/3/synonyms/detach", `{"name":"ねこ"}`, domain.ErrTagNotFound, "detach",
			wantError{status: http.StatusNotFound, code: gen.ErrorCodeTagNotFound}},
		{"detach an empty name", "/api/tags/3/synonyms/detach", `{"name":" "}`,
			emptyName, "detach",
			wantError{status: http.StatusBadRequest, code: gen.ErrorCodeInvalidRequest, reason: gen.ErrorReasonTagNameEmpty}},
	}
	for _, tc := range cases {
		fake := &fakeTags{err: tc.err}
		rec := jsonRequest(t, newTestServer(t, Options{Tags: fake}), http.MethodPost, tc.target, tc.body)
		assertErrorBody(t, tc.label, rec.Code, rec.Body.Bytes(), tc.want)
		if fake.operation != tc.wantCall {
			t.Errorf("%s: store call = %q, want %q", tc.label, fake.operation, tc.wantCall)
		}
	}
}
