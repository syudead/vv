package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/syudead/vv/internal/app"
	"github.com/syudead/vv/internal/domain"
)

func creditNamed(t *testing.T, f *guestFixture, kind domain.CreditKind, name string) domain.Credit {
	t.Helper()
	page, err := f.env.db.Credits().List(context.Background(), domain.AudienceOwner, kind, domain.CreditQuery{Q: name})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("%s %s = %+v, want one", kind, name, page.Items)
	}
	return page.Items[0]
}

func newCredit(t *testing.T, f *guestFixture, kind domain.CreditKind, name string) int64 {
	t.Helper()
	credit, err := f.env.db.Credits().Create(context.Background(), kind, domain.CreditInput{Names: namesOf(name)})
	if err != nil {
		t.Fatal(err)
	}
	return credit.ID
}

// storeImage stores an image width pixels wide on f's node alone, so a test tells two images apart by their width.
func storeImage(t *testing.T, f *guestFixture, kind domain.CreditKind, id int64, width int) {
	t.Helper()
	_, err := app.NewPersonImages(f.env.db.Credits(), app.NewIngest(app.IngestOptions{})).
		UploadCreditImage(context.Background(), kind, id, pngOf(t, width))
	if err != nil {
		t.Fatal(err)
	}
}

// imageWidth is the width of the stored image, or 0 without one.
func imageWidth(t *testing.T, f *guestFixture, kind domain.CreditKind, name string) int {
	t.Helper()
	credit := creditNamed(t, f, kind, name)
	if credit.ImageRevision == 0 {
		return 0
	}
	stored, err := f.env.db.Credits().CreditImage(context.Background(), kind, credit.ID)
	if err != nil {
		t.Fatal(err)
	}
	return stored.Width
}

func TestChangedCreditImageReachesTheLinksEntryOfTheSameName(t *testing.T) {
	fa, fb, b, _ := mergedNodes(t)
	call := externalCaller(b)
	screen := &creditFixture{env: fb.env, owner: fb.owner}
	for _, kind := range []struct {
		kind       domain.CreditKind
		collection string
	}{{domain.CreditPerson, "/people"}, {domain.CreditOrganization, "/organizations"}} {
		newCredit(t, fa, kind.kind, "ずらし") // gives the two nodes different ids
		id := newCredit(t, fb, kind.kind, "佐藤")
		newCredit(t, fa, kind.kind, "佐藤")
		newCredit(t, fb, kind.kind, "手元だけ")
		check := func(step string, code int, want bool) {
			t.Helper()
			if got := imageWidth(t, fa, kind.kind, "佐藤") != 0; code != http.StatusOK || got != want {
				t.Errorf("%s %s: status = %d, image on a = %t, want 200 and %t", kind.kind, step, code, got, want)
			}
			if imageWidth(t, fa, kind.kind, "ずらし") != 0 {
				t.Errorf("%s %s: another entry of a took the image", kind.kind, step)
			}
		}
		check("screen upload", screen.putCreditImage(t, "/api"+kind.collection, id).Code, true)
		check("screen removal", b.owner(http.MethodDelete, creditPath("/api"+kind.collection, id, "/image"), "").Code, false)
		check("external set", call(http.MethodPost, kind.collection+"/image",
			fmt.Sprintf(`{"id":%d,"image":%q}`, id, pngBase64(t))).Code, true)
		check("external removal", call(http.MethodPost, kind.collection+"/image", fmt.Sprintf(`{"id":%d,"image":null}`, id)).Code, false)
	}
}

func TestReframedFaceReachesTheLink(t *testing.T) {
	fa, fb, b, _ := mergedNodes(t)
	id := newCredit(t, fb, domain.CreditPerson, "佐藤")
	storeImage(t, fb, domain.CreditPerson, id, 30)
	storeImage(t, fa, domain.CreditPerson, newCredit(t, fa, domain.CreditPerson, "佐藤"), 30)
	rec := externalCaller(b)(http.MethodPost, "/people/image/reframe", fmt.Sprintf(`{"id":%d}`, id))
	want := imageWidth(t, fb, domain.CreditPerson, "佐藤")
	if got := imageWidth(t, fa, domain.CreditPerson, "佐藤"); rec.Code != http.StatusOK || want == 30 || got != want {
		t.Errorf("status = %d, width on a = %d, want 200 and the reframed %d", rec.Code, got, want)
	}
}

func TestCreditImageIsSavedHereWhenTheLinkIsGone(t *testing.T) {
	_, fb, _, stopA := mergedNodes(t)
	id := newCredit(t, fb, domain.CreditPerson, "佐藤")
	stopA()
	rec := (&creditFixture{env: fb.env, owner: fb.owner}).putCreditImage(t, "/api/people", id)
	if rec.Code != http.StatusOK || imageWidth(t, fb, domain.CreditPerson, "佐藤") == 0 {
		t.Errorf("status = %d: %s, want 200 with the image stored here", rec.Code, rec.Body)
	}
}

// Crediting an entity on another node's video fills the image that node lacks and keeps one it has.
func TestCreditingAcrossNodesFillsAMissingImage(t *testing.T) {
	fa, fb, b, _ := mergedNodes(t)
	const person = domain.CreditPerson
	created, kept := newCredit(t, fb, person, "新人"), newCredit(t, fb, person, "既存")
	storeImage(t, fb, person, created, 4)
	storeImage(t, fb, person, kept, 4)
	storeImage(t, fa, person, newCredit(t, fa, person, "既存"), 7)
	onlyOnA := newCredit(t, fa, person, "相手だけ")
	storeImage(t, fa, person, onlyOnA, 7)

	rec := externalCaller(b)(http.MethodPost, "/video-work-info", fmt.Sprintf(
		`{"items":[{"video":{"id":%d},"workInfo":{"people":[{"role":"performer","person":{"id":%d}},{"role":"performer","person":{"id":%d}}]}}]}`,
		domain.RemoteID(1, fa.ids["a"]), created, kept))
	if rec.Code != http.StatusOK {
		t.Fatalf("work info: status = %d: %s", rec.Code, rec.Body)
	}
	rec = b.owner(http.MethodPost, "/api/video-edits", fmt.Sprintf(
		`{"videoIds":[%d],"credits":[{"kind":"person","role":"performer","add":[%d]}]}`, fb.ids["a"], domain.RemoteID(1, onlyOnA)))
	if rec.Code != http.StatusOK {
		t.Fatalf("bulk edit: status = %d: %s", rec.Code, rec.Body)
	}
	for _, tc := range []struct {
		node  string
		f     *guestFixture
		name  string
		width int
	}{{"a", fa, "新人", 4}, {"a", fa, "既存", 7}, {"b", fb, "相手だけ", 7}} {
		if got := imageWidth(t, tc.f, person, tc.name); got != tc.width {
			t.Errorf("%s on %s: image width = %d, want %d", tc.name, tc.node, got, tc.width)
		}
	}
}
