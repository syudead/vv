package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/syudead/vv/internal/domain"
)

type recordedFrames struct {
	events *[]string
	err    error
}

func (f recordedFrames) FrameAt(_ context.Context, path string, _ int64, _ int) (domain.ThumbnailFrame, error) {
	*f.events = append(*f.events, "frame "+path)
	return domain.ThumbnailFrame{PNG: []byte("png")}, f.err
}

type recordedHold struct{ events *[]string }

func (f recordedHold) ReadInForeground(path string) func() {
	*f.events = append(*f.events, "hold "+path)
	return func() { *f.events = append(*f.events, "end") }
}

func TestVideoFrameHoldsTheDiskWhileItReads(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{{"read", nil}, {"unreadable", errors.New("no frame")}} {
		t.Run(tc.name, func(t *testing.T) {
			var events []string
			frames := NewVideoFrames(recordedFrames{&events, tc.err}, recordedHold{&events})
			_, err := frames.VideoFrame(context.Background(), "a.mp4", 1_000, 320)
			if tc.err == nil && err != nil || tc.err != nil && !errors.Is(err, domain.ErrThumbnailFrameUnavailable) {
				t.Errorf("err = %v", err)
			}
			if want := []string{"hold a.mp4", "frame a.mp4", "end"}; !slices.Equal(events, want) {
				t.Errorf("events = %q, want %q", events, want)
			}
		})
	}
}
