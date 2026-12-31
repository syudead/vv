package domain

const (
	// ThumbnailFrameMaxSide bounds the long side of an extracted frame.
	ThumbnailFrameMaxSide = 2048
	// VideoFrameMinSide is the smallest long side a caller may ask a video frame for.
	VideoFrameMinSide = 64
)

// ThumbnailFrame is one extracted video frame as a PNG.
type ThumbnailFrame struct {
	PNG    []byte
	Width  int
	Height int
}
