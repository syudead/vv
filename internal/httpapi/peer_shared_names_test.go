package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
)

// personState is "name/image width" of f's person, or "gone".
func personState(t *testing.T, f *guestFixture, id int64) string {
	t.Helper()
	credit, err := f.env.db.Credits().Get(context.Background(), domain.CreditPerson, id)
	if errors.Is(err, domain.ErrNotFound) {
		return "gone"
	}
	if err != nil {
		t.Fatal(err)
	}
	width := 0
	if credit.ImageRevision != 0 {
		image, err := f.env.db.Credits().CreditImage(context.Background(), domain.CreditPerson, id)
		if err != nil {
			t.Fatal(err)
		}
		width = image.Width
	}
	return fmt.Sprintf("%s/%d", credit.Name, width)
}

// A change of a person whose name another person shares, here or on the link, cannot tell which of them the other
// node means, so the link's people stay as they are and the change is made here.
func TestChangingAPersonOfASharedNameKeepsTheLinksPeople(t *testing.T) {
	changes := map[string]func(t *testing.T, fb *guestFixture, b *peerNode, id int64) int{
		"set the image": func(t *testing.T, fb *guestFixture, _ *peerNode, id int64) int {
			t.Helper()
			return (&creditFixture{env: fb.env, owner: fb.owner}).putCreditImage(t, "/api/people", id).Code
		},
		"remove the image": func(_ *testing.T, _ *guestFixture, b *peerNode, id int64) int {
			return b.owner(http.MethodDelete, fmt.Sprintf("/api/people/%d/image", id), "").Code
		},
		"rename": func(_ *testing.T, _ *guestFixture, b *peerNode, id int64) int {
			return b.owner(http.MethodPatch, fmt.Sprintf("/api/people/%d", id), `{"name":"田中B"}`).Code
		},
		"empty the names": func(_ *testing.T, _ *guestFixture, b *peerNode, id int64) int {
			return b.owner(http.MethodPatch, fmt.Sprintf("/api/people/%d", id), `{"names":[]}`).Code
		},
		"delete": func(_ *testing.T, _ *guestFixture, b *peerNode, id int64) int {
			return b.owner(http.MethodDelete, fmt.Sprintf("/api/people/%d", id), "").Code
		},
		"merge into another": func(t *testing.T, fb *guestFixture, b *peerNode, id int64) int {
			t.Helper()
			into := newCredit(t, fb, domain.CreditPerson, "佐藤")
			return b.owner(http.MethodPost, fmt.Sprintf("/api/people/%d/merge", into), fmt.Sprintf(`{"sourceIds":[%d]}`, id)).Code
		},
	}
	for _, shared := range []string{"here", "on the link"} {
		for name, change := range changes {
			t.Run(shared+"/"+name, func(t *testing.T) {
				t.Parallel()
				fa, fb, b, _ := mergedNodes(t)
				peer := []int64{newCredit(t, fa, domain.CreditPerson, "田中")}
				changed := newCredit(t, fb, domain.CreditPerson, "田中")
				if shared == "here" {
					changed = newCredit(t, fb, domain.CreditPerson, "田中")
				} else {
					peer = append(peer, newCredit(t, fa, domain.CreditPerson, "田中"))
				}
				storeImage(t, fb, domain.CreditPerson, changed, 5)
				for _, id := range peer {
					storeImage(t, fa, domain.CreditPerson, id, 7)
				}

				if code := change(t, fb, b, changed); code >= 300 {
					t.Fatalf("status = %d", code)
				}

				if got := personState(t, fb, changed); got == "田中/5" {
					t.Error("the change was not made here")
				}
				for _, id := range peer {
					if got := personState(t, fa, id); got != "田中/7" {
						t.Errorf("the link's person %d = %s, want 田中/7", id, got)
					}
				}
			})
		}
	}
}

// Deleting a link's own person deletes that one by id when its name, shared or missing, does not tell it apart.
func TestDeletingALinksPersonWithoutAnOwnNameDeletesItByID(t *testing.T) {
	t.Parallel()
	fa, _, b, _ := mergedNodes(t)
	first, second := newCredit(t, fa, domain.CreditPerson, "田中"), newCredit(t, fa, domain.CreditPerson, "田中")
	unnamed := provisionalPersonOn(t, fa)
	for _, id := range []int64{second, unnamed} {
		if rec := b.owner(http.MethodDelete, fmt.Sprintf("/api/people/%d", domain.RemoteID(1, id)), ""); rec.Code != http.StatusNoContent {
			t.Fatalf("delete %d: status = %d: %s", id, rec.Code, rec.Body)
		}
	}
	got := []string{personState(t, fa, first), personState(t, fa, second), personState(t, fa, unnamed)}
	if want := []string{"田中/0", "gone", "gone"}; !slices.Equal(got, want) {
		t.Errorf("the link's people = %v, want %v", got, want)
	}
}

// A link's person whose merge by name its link cannot resolve is reported as not merged, though another link
// merged the same names.
func TestMergingALinksPersonOfASharedNameReportsIt(t *testing.T) {
	t.Parallel()
	fa, fb, fc, b, _ := threeNodes(t)
	newCredit(t, fa, domain.CreditPerson, "田中")
	source := newCredit(t, fa, domain.CreditPerson, "田中")
	target := newCredit(t, fb, domain.CreditPerson, "佐藤")
	// The destination's name is the one the link holds twice.
	lone := newCredit(t, fa, domain.CreditPerson, "鈴木")
	newCredit(t, fa, domain.CreditPerson, "佐藤")
	newCredit(t, fa, domain.CreditPerson, "佐藤")
	merged := newCredit(t, fc, domain.CreditPerson, "鈴木")
	newCredit(t, fc, domain.CreditPerson, "佐藤")

	rec := b.owner(http.MethodPost, fmt.Sprintf("/api/people/%d/merge", target),
		fmt.Sprintf(`{"sourceIds":[%d,%d]}`, domain.RemoteID(1, source), domain.RemoteID(1, lone)))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	want := []int64{domain.RemoteID(1, source), domain.RemoteID(1, lone)}
	if got := decode[gen.PersonMergeResponse](t, rec).NotFoundIds; !slices.Equal(got, want) {
		t.Errorf("notFoundIds = %v, want %v", got, want)
	}
	if got := []string{personState(t, fa, source), personState(t, fa, lone)}; !slices.Equal(got, []string{"田中/0", "鈴木/0"}) {
		t.Errorf("the link's people = %v, want them kept", got)
	}
	if got := personState(t, fc, merged); got != "gone" {
		t.Errorf("the other link's 鈴木 = %s, want it merged", got)
	}
}

// Crediting a person of a shared name on a link's video leaves the missing face of the link's person missing.
func TestCreditingAPersonOfASharedNameFillsNoImage(t *testing.T) {
	t.Parallel()
	fa, fb, b, _ := mergedNodes(t)
	peer := newCredit(t, fa, domain.CreditPerson, "田中")
	newCredit(t, fb, domain.CreditPerson, "田中")
	second := newCredit(t, fb, domain.CreditPerson, "田中")
	storeImage(t, fb, domain.CreditPerson, second, 5)

	rec := b.owner(http.MethodPut, fmt.Sprintf("/api/videos/%d/work-info", domain.RemoteID(1, fa.ids["a"])),
		fmt.Sprintf(`{"people":[{"role":"performer","person":{"id":%d}}]}`, second))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if got := personState(t, fa, peer); got != "田中/0" {
		t.Errorf("the link's person = %s, want no image", got)
	}
}
