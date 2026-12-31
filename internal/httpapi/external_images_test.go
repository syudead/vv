package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"net/http"
	"testing"

	"github.com/syudead/vv/internal/app"
	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/extgen"
	"github.com/syudead/vv/internal/httpapi/gen"
	"github.com/syudead/vv/internal/store"
)

func pngBase64(t *testing.T) string {
	t.Helper()
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(picture.Bytes())
}

func newExternalImagesFixture(t *testing.T, upload thumbnailUploadFunc) externalOverridesFixture {
	t.Helper()
	f := newGuestFixtureWith(t, true, func(db *store.DB, opts *Options) {
		opts.ThumbnailUploads = upload
		opts.Activity = app.NewActivity(app.ActivityOptions{Store: db.Activity()})
		opts.PersonImages = app.NewPersonImages(db.Credits(), app.NewIngest(app.IngestOptions{}))
	})
	return externalOverridesFixture{guestFixture: f, secret: f.env.createAPIToken(f.owner, "scraper").Secret}
}

func TestExternalVideoImagePassesTheDecodedImage(t *testing.T) {
	var gotID int64
	var gotKey string
	var gotImage []byte
	uploadErr := error(nil)
	f := newExternalImagesFixture(t, func(_ context.Context, id int64, key string, image []byte) (domain.Video, error) {
		gotID, gotKey, gotImage = id, key, image
		return domain.Video{ID: id, ContentKey: key}, uploadErr
	})
	video := f.lookup(t, "a")
	body := map[string]any{"video": map[string]any{"contentKey": video.ContentKey}, "image": "aW1hZ2U="}
	rec := f.post(t, "/api/v1/video-images", body)
	if rec.Code != http.StatusOK || decode[extgen.VideoImageResponse](t, rec).Video.Id != video.Id {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if gotID != video.Id || gotKey != video.ContentKey || string(gotImage) != "image" {
		t.Errorf("upload got (%d, %q, %q)", gotID, gotKey, gotImage)
	}

	for _, test := range []struct {
		label string
		err   error
		want  wantExternalError
	}{
		{"unreadable", domain.ErrThumbnailUploadInvalid, wantExternalError{http.StatusBadRequest, extgen.ErrorCodeInvalidRequest, extgen.ImageInvalid, -1, 0}},
		{"too large", &domain.ThumbnailUploadTooLargeError{Limit: 5}, wantExternalError{http.StatusBadRequest, extgen.ErrorCodeInvalidRequest, extgen.ImageTooLarge, -1, 5}},
		{"gone", domain.ErrContentChanged, wantExternalError{http.StatusNotFound, extgen.ErrorCodeNotFound, extgen.VideoNotFound, -1, 0}},
	} {
		uploadErr = test.err
		assertExternalError(t, test.label, f.post(t, "/api/v1/video-images", body), test.want)
	}
}

// The source reaches the store through plain writes and the detached upload context alike; a screen's change has
// none.
func TestActivityNamesChangesMadeThroughTheAPI(t *testing.T) {
	f := newExternalImagesFixture(t, nil)
	created := f.post(t, "/api/v1/people", map[string]any{"names": []any{map[string]any{"name": "Alice"}}})
	if created.Code != http.StatusCreated && created.Code != http.StatusOK {
		t.Fatalf("create: status = %d: %s", created.Code, created.Body)
	}
	id := decode[extgen.Person](t, created).Id
	if rec := f.post(t, "/api/v1/people/image", map[string]any{"id": id, "image": pngBase64(t)}); rec.Code != http.StatusOK {
		t.Fatalf("image: status = %d: %s", rec.Code, rec.Body)
	}
	f.createCredit(t, domain.CreditPerson, domain.CreditInput{Names: namesOf("Bob")})

	page := decode[gen.ActivityPage](t, f.env.get("/api/activity?feature=credits", f.owner))
	if len(page.Items) != 3 || page.Features.Credits != 3 {
		t.Fatalf("page = %+v, want 3 entries", page)
	}
	if page.Items[0].Source != nil {
		t.Errorf("screen's entry source = %v, want none", *page.Items[0].Source)
	}
	for i, kind := range []gen.ActivityKind{gen.ActivityKindRecordImage, gen.ActivityKindRecordCreate} {
		item := page.Items[i+1]
		if item.Kind != kind || item.Source == nil || *item.Source != gen.ActivitySourceApi ||
			item.Subject.Items[0].PersonId == nil || *item.Subject.Items[0].PersonId != id {
			t.Errorf("entry %d = %+v, want %s of person %d by the API", i+1, item, kind, id)
		}
	}
}

func TestExternalVideoImageRefusesBadBodies(t *testing.T) {
	f := newExternalImagesFixture(t, func(context.Context, int64, string, []byte) (domain.Video, error) {
		t.Error("the upload was called")
		return domain.Video{}, nil
	})
	known := map[string]any{"id": f.ids["a"]}
	invalid := wantExternalError{http.StatusBadRequest, extgen.ErrorCodeInvalidRequest, "", -1, 0}
	for _, test := range []struct {
		label string
		body  map[string]any
		want  wantExternalError
	}{
		{"two references", map[string]any{"video": map[string]any{"id": 1, "path": "/a"}, "image": "aW1hZ2U="}, invalid},
		{"no image", map[string]any{"video": known, "image": nil}, invalid},
		{"not Base64", map[string]any{"video": known, "image": "data:image/png"}, wantExternalError{http.StatusBadRequest, extgen.ErrorCodeInvalidRequest, extgen.ImageInvalid, -1, 0}},
		{"unknown video", map[string]any{"video": map[string]any{"id": 9999}, "image": "aW1hZ2U="}, wantExternalError{http.StatusNotFound, extgen.ErrorCodeNotFound, extgen.VideoNotFound, -1, 0}},
	} {
		assertExternalError(t, test.label, f.post(t, "/api/v1/video-images", test.body), test.want)
	}
}

func TestExternalCreditImages(t *testing.T) {
	f := newExternalImagesFixture(t, nil)
	for _, test := range []struct {
		path     string
		notFound extgen.ErrorReason
	}{
		{"/api/v1/people", extgen.PersonNotFound},
		{"/api/v1/organizations", extgen.OrganizationNotFound},
	} {
		// Both kinds share the fields read here.
		created := decode[extgen.Person](t, f.post(t, test.path, map[string]any{"names": []any{map[string]any{"name": "A"}}}))
		set := f.post(t, test.path+"/image", map[string]any{"id": created.Id, "image": pngBase64(t)})
		if set.Code != http.StatusOK || !decode[extgen.Person](t, set).HasImage {
			t.Errorf("%s: set: %d %s", test.path, set.Code, set.Body)
		}
		removed := f.post(t, test.path+"/image", map[string]any{"id": created.Id, "image": nil})
		if removed.Code != http.StatusOK || decode[extgen.Person](t, removed).HasImage {
			t.Errorf("%s: remove: %d %s", test.path, removed.Code, removed.Body)
		}
		assertExternalError(t, test.path+" without image", f.post(t, test.path+"/image", map[string]any{"id": created.Id}),
			wantExternalError{http.StatusBadRequest, extgen.ErrorCodeInvalidRequest, "", -1, 0})
		assertExternalError(t, test.path+" unknown", f.post(t, test.path+"/image", map[string]any{"id": 9999, "image": pngBase64(t)}),
			wantExternalError{http.StatusNotFound, extgen.ErrorCodeNotFound, test.notFound, -1, 0})
	}
}

func TestExternalOrganizationProfile(t *testing.T) {
	f := newExternalOverridesFixture(t)
	created := decode[extgen.Organization](t, f.post(t, "/api/v1/organizations", map[string]any{
		"names":               []any{map[string]any{"name": "A"}},
		"organizationProfile": map[string]any{"foundedDate": "1990", "location": "Tokyo"},
	}))
	rec := f.post(t, "/api/v1/organizations/update", map[string]any{
		"id": created.Id, "organizationProfile": map[string]any{"location": nil, "bio": "text"},
	})
	profile := decode[extgen.Organization](t, rec).Profile
	if rec.Code != http.StatusOK || valueOrZero(profile.FoundedDate) != "1990" || profile.Location != nil || valueOrZero(profile.Bio) != "text" {
		t.Errorf("update: %d %s", rec.Code, rec.Body)
	}
}
