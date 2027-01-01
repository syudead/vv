package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"

	"github.com/syudead/vv/internal/app"
	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/extgen"
	"github.com/syudead/vv/internal/httpapi/gen"
	"github.com/syudead/vv/internal/store"
)

func pngBase64(t *testing.T) string {
	t.Helper()
	return base64.StdEncoding.EncodeToString(pngOf(t, 4))
}

// pngOf is a PNG width pixels wide and 3 high.
func pngOf(t *testing.T, width int) []byte {
	t.Helper()
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, width, 3))); err != nil {
		t.Fatal(err)
	}
	return picture.Bytes()
}

// fittedUploadFunc is a thumbnailUploadFunc that also receives the fit.
type fittedUploadFunc func(context.Context, int64, string, []byte, domain.ThumbnailFit) (domain.Video, error)

func (f fittedUploadFunc) UploadThumbnailImage(ctx context.Context, id int64, key string, image []byte, fit domain.ThumbnailFit) (domain.Video, error) {
	return f(ctx, id, key, image, fit)
}

func newExternalImagesFixture(t *testing.T, upload fittedUploadFunc) externalOverridesFixture {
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
	var gotFit domain.ThumbnailFit
	uploadErr := error(nil)
	f := newExternalImagesFixture(t, func(_ context.Context, id int64, key string, image []byte, fit domain.ThumbnailFit) (domain.Video, error) {
		gotID, gotKey, gotImage, gotFit = id, key, image, fit
		return domain.Video{ID: id, ContentKey: key}, uploadErr
	})
	video := f.lookup(t, "a")
	body := map[string]any{"video": map[string]any{"contentKey": video.ContentKey}, "image": "aW1hZ2U="}
	rec := f.post(t, "/api/v1/video-images", body)
	if rec.Code != http.StatusOK || decode[extgen.VideoImageResponse](t, rec).Video.Id != video.Id {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if gotID != video.Id || gotKey != video.ContentKey || string(gotImage) != "image" || gotFit != domain.ThumbnailFill {
		t.Errorf("upload got (%d, %q, %q, %q)", gotID, gotKey, gotImage, gotFit)
	}
	for _, fit := range []domain.ThumbnailFit{domain.ThumbnailWhole, domain.ThumbnailFill} {
		body["fit"] = fit
		if rec := f.post(t, "/api/v1/video-images", body); rec.Code != http.StatusOK || gotFit != fit {
			t.Errorf("fit %q: status = %d, upload got %q", fit, rec.Code, gotFit)
		}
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
	f := newExternalImagesFixture(t, func(context.Context, int64, string, []byte, domain.ThumbnailFit) (domain.Video, error) {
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
		{"unknown fit", map[string]any{"video": known, "image": "aW1hZ2U=", "fit": "cover"}, invalid},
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
		get := func(id int64, etag string) *httptest.ResponseRecorder {
			header := bearer(f.secret)
			if etag != "" {
				header["If-None-Match"] = etag
			}
			return f.env.serve(authRequest{
				method: http.MethodGet, target: test.path + "/image?id=" + strconv.FormatInt(id, 10), header: header,
			})
		}
		got := get(created.Id, "")
		if config, err := jpeg.DecodeConfig(got.Body); got.Code != http.StatusOK || err != nil || config.Width != 4 || config.Height != 3 {
			t.Errorf("%s: get: %d, %+v, %v", test.path, got.Code, config, err)
		}
		if again := get(created.Id, got.Header().Get("ETag")); again.Code != http.StatusNotModified {
			t.Errorf("%s: get with its ETag: %d", test.path, again.Code)
		}
		assertExternalError(t, test.path+" get unknown", get(9999, ""),
			wantExternalError{http.StatusNotFound, extgen.ErrorCodeNotFound, test.notFound, -1, 0})
		if test.path == "/api/v1/people" {
			// The route reaches the real cut: 4×3 holds a 2×3 portrait, stored 800 px high.
			reframed := f.post(t, test.path+"/image/reframe", map[string]any{"id": created.Id})
			config, err := jpeg.DecodeConfig(get(created.Id, "").Body)
			if reframed.Code != http.StatusOK || err != nil || config.Width != 533 || config.Height != 800 {
				t.Errorf("reframe: %d %s, %+v, %v", reframed.Code, reframed.Body, config, err)
			}
		}
		removed := f.post(t, test.path+"/image", map[string]any{"id": created.Id, "image": nil})
		if removed.Code != http.StatusOK || decode[extgen.Person](t, removed).HasImage {
			t.Errorf("%s: remove: %d %s", test.path, removed.Code, removed.Body)
		}
		assertExternalError(t, test.path+" get without image", get(created.Id, ""),
			wantExternalError{http.StatusNotFound, extgen.ErrorCodeNotFound, extgen.ImageNotFound, -1, 0})
		assertExternalError(t, test.path+" without image", f.post(t, test.path+"/image", map[string]any{"id": created.Id}),
			wantExternalError{http.StatusBadRequest, extgen.ErrorCodeInvalidRequest, "", -1, 0})
		assertExternalError(t, test.path+" unknown", f.post(t, test.path+"/image", map[string]any{"id": 9999, "image": pngBase64(t)}),
			wantExternalError{http.StatusNotFound, extgen.ErrorCodeNotFound, test.notFound, -1, 0})
	}
}

// reframeRecorder stands in for the images and records the frame it is asked to cut.
type reframeRecorder struct {
	PersonImages
	calls []domain.PortraitFrame
	err   error
}

func (r *reframeRecorder) ReframePersonImage(_ context.Context, id int64, frame domain.PortraitFrame) (domain.Credit, error) {
	r.calls = append(r.calls, frame)
	return domain.Credit{ID: id, ImageRevision: 2}, r.err
}

func TestExternalPersonImageReframe(t *testing.T) {
	images := &reframeRecorder{}
	handler := &externalServer{s: &server{personImages: images, logger: slog.New(slog.DiscardHandler)}}
	post := func(body map[string]any) *httptest.ResponseRecorder {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/people/image/reframe", bytes.NewReader(encoded))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ReframePersonImage(rec, req)
		return rec
	}

	for _, test := range []struct {
		body map[string]any
		want domain.PortraitFrame
	}{
		{map[string]any{"id": 7}, domain.WidestPortrait},
		{map[string]any{"id": 7, "x": 0, "y": 0.25, "width": 0.4}, domain.PortraitFrame{X: 0, Y: 0.25, Width: 0.4}},
	} {
		images.calls = nil
		rec := post(test.body)
		if rec.Code != http.StatusOK || decode[extgen.Person](t, rec).Id != 7 {
			t.Fatalf("%v: %d %s", test.body, rec.Code, rec.Body)
		}
		if len(images.calls) != 1 || images.calls[0] != test.want {
			t.Errorf("%v: frames = %+v, want %+v", test.body, images.calls, test.want)
		}
	}

	images.calls = nil
	invalid := wantExternalError{http.StatusBadRequest, extgen.ErrorCodeInvalidRequest, "", -1, 0}
	assertExternalError(t, "no id", post(map[string]any{"x": 0.5}), invalid)
	assertExternalError(t, "out of range", post(map[string]any{"id": 7, "x": 1.5}), invalid)
	if len(images.calls) != 0 {
		t.Errorf("a refused request was run: %+v", images.calls)
	}

	for err, reason := range map[error]extgen.ErrorReason{
		domain.ErrPersonImageNotFound: extgen.ImageNotFound,
		domain.ErrNotFound:            extgen.PersonNotFound,
	} {
		images.err = err
		assertExternalError(t, string(reason), post(map[string]any{"id": 7}),
			wantExternalError{http.StatusNotFound, extgen.ErrorCodeNotFound, reason, -1, 0})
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

func TestVideoImageToolOffersBothFits(t *testing.T) {
	fit := videoImageInputSchema().Properties["fit"]
	if fit == nil || !slices.Equal(fit.Enum, []any{"fill", "whole"}) || string(fit.Default) != `"fill"` {
		t.Errorf("fit schema = %+v", fit)
	}
}
