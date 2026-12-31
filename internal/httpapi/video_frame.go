package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
)

// VideoFrames reads single frames of media files.
type VideoFrames interface {
	// VideoFrame returns domain.ErrThumbnailFrameUnavailable when no frame can be read at the position.
	VideoFrame(ctx context.Context, path string, positionMs int64, maxSide int) (domain.ThumbnailFrame, error)
}

// GetVideoFrame answers a PNG of the video at positionMs whose long side is at most maxEdge, for image search's
// matched frames.
func (s *server) GetVideoFrame(w http.ResponseWriter, r *http.Request, id gen.VideoId, params gen.GetVideoFrameParams) {
	if s.frames == nil || s.files == nil {
		s.internalError(w, "Frame extraction is not configured.", nil)
		return
	}
	maxSide := domain.ThumbnailFrameMaxSide
	if params.MaxEdge != nil {
		maxSide = *params.MaxEdge
	}
	if maxSide < domain.VideoFrameMinSide || maxSide > domain.ThumbnailFrameMaxSide {
		s.invalidRequest(w, "maxEdge must be between 64 and 2048.")
		return
	}
	video, ok := s.lookupVideo(w, r, id)
	if !ok {
		return
	}
	if err := domain.CheckThumbnailPosition(video, params.PositionMs); err != nil {
		s.thumbnailPositionError(w, video, err)
		return
	}
	_, path, err := s.resolveMediaFile(r, video)
	if err != nil {
		s.mediaFileError(w, err)
		return
	}
	frame, err := s.frames.VideoFrame(r.Context(), path, params.PositionMs, maxSide)
	if errors.Is(err, domain.ErrThumbnailFrameUnavailable) {
		s.conflictReason(w, reasonThumbnailFrameUnavailable, "No frame could be read at this position.")
		return
	}
	if err != nil {
		s.internalError(w, "Could not read the frame.", err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(frame.PNG)
}

// writeImage answers an image that changes over time, so it must not be cached.
func (s *server) writeImage(w http.ResponseWriter, contentType string, data []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", cacheNoStore)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err != nil {
		s.logger.Debug("could not write the image", "error", err)
	}
}
