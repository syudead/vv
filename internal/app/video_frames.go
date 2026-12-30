package app

import (
	"context"
	"errors"

	"github.com/syudead/vv/internal/domain"
)

// FrameReader extracts one frame of a media file.
type FrameReader interface {
	FrameAt(ctx context.Context, path string, positionMs int64, maxSide int) (domain.ThumbnailFrame, error)
}

// ForegroundReads holds the disk of a media file the owner is waiting on to one background read until end is called.
type ForegroundReads interface {
	ReadInForeground(path string) (end func())
}

// VideoFrames reads single frames the owner is waiting for.
type VideoFrames struct {
	frames     FrameReader
	foreground ForegroundReads
}

// NewVideoFrames returns the reader; a nil foreground leaves background reads alone while a frame is read.
func NewVideoFrames(frames FrameReader, foreground ForegroundReads) *VideoFrames {
	return &VideoFrames{frames: frames, foreground: foreground}
}

// VideoFrame returns a PNG of the video file at positionMs, its long side at most maxSide; an unreadable frame wraps
// domain.ErrThumbnailFrameUnavailable.
func (f *VideoFrames) VideoFrame(
	ctx context.Context, path string, positionMs int64, maxSide int,
) (domain.ThumbnailFrame, error) {
	if f.foreground != nil {
		defer f.foreground.ReadInForeground(path)()
	}
	frame, err := f.frames.FrameAt(ctx, path, positionMs, maxSide)
	if err != nil {
		return domain.ThumbnailFrame{}, errors.Join(domain.ErrThumbnailFrameUnavailable, err)
	}
	return frame, nil
}
