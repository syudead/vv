package httpapi

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
	"github.com/syudead/vv/internal/store"
)

type frameRead struct {
	positionMs int64
	maxSide    int
}

// fakeVideoFrames records each read and answers fixed bytes, or err when set.
type fakeVideoFrames struct {
	err   error
	reads []frameRead
}

func (f *fakeVideoFrames) VideoFrame(_ context.Context, path string, positionMs int64, maxSide int) (domain.ThumbnailFrame, error) {
	f.reads = append(f.reads, frameRead{positionMs, maxSide})
	if f.err != nil {
		return domain.ThumbnailFrame{}, f.err
	}
	return domain.ThumbnailFrame{PNG: []byte("png-bytes"), Width: 4, Height: 4}, nil
}

func TestGetVideoFrameStatuses(t *testing.T) {
	frames := &fakeVideoFrames{}
	f := newGuestFixtureWith(t, true, func(_ *store.DB, opts *Options) { opts.VideoFrames = frames })
	frame := func(name, position string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		return f.env.get(f.videoPath(name, "/frame?positionMs="+position), cookies...)
	}
	check := func(label string, rec *httptest.ResponseRecorder, want wantError) {
		t.Helper()
		assertErrorBody(t, label, rec.Code, rec.Body.Bytes(), want)
	}

	assertUnauthenticated(t, "guest", frame("a", "1000"))
	check("past the end", frame("a", "60000", f.owner),
		wantError{status: http.StatusBadRequest, code: gen.ErrorCodeInvalidRequest, reason: reasonThumbnailPositionOutOfRange, limit: 60_000})
	check("no duration", frame("d", "1000", f.owner),
		wantError{status: http.StatusConflict, code: gen.ErrorCodeConflict, reason: reasonDurationUnknown})
	for _, edge := range []string{"63", "2049"} {
		check("maxEdge "+edge, frame("a", "1500&maxEdge="+edge, f.owner),
			wantError{status: http.StatusBadRequest, code: gen.ErrorCodeInvalidRequest})
	}
	if len(frames.reads) != 0 {
		t.Fatalf("reads = %v, want none for refused requests", frames.reads)
	}

	rec := frame("a", "1500", f.owner)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), []byte("png-bytes")) {
		t.Fatalf("frame = %d %v", rec.Code, rec.Header())
	}
	if rec := frame("a", "1500&maxEdge=320", f.owner); rec.Code != http.StatusOK {
		t.Fatalf("frame at maxEdge 320 = %d %s", rec.Code, rec.Body)
	}
	if want := []frameRead{{1500, 2048}, {1500, 320}}; !slices.Equal(frames.reads, want) {
		t.Errorf("reads = %v, want %v", frames.reads, want)
	}

	frames.err = domain.ErrThumbnailFrameUnavailable
	check("no frame", frame("a", "1000", f.owner),
		wantError{status: http.StatusConflict, code: gen.ErrorCodeConflict, reason: reasonThumbnailFrameUnavailable})
	video := decode[gen.Video](t, f.env.get(f.videoPath("b", ""), f.owner))
	if err := os.Remove(video.Location.Path); err != nil {
		t.Fatal(err)
	}
	check("no file", frame("b", "1000", f.owner),
		wantError{status: http.StatusNotFound, code: gen.ErrorCodeNotFound, reason: reasonFileUnavailable})
}
