package domain

import (
	"errors"
	"image"
	"math"
)

// PersonImageMaxSide bounds the long side of a stored face; uploads share the thumbnail upload's limits.
const PersonImageMaxSide = 800

// PersonImage is a stored face: a JPEG that fits PersonImageMaxSide.
type PersonImage struct {
	JPEG          []byte
	Width, Height int
	// Revision is the person's image revision, which changes with every change of the face.
	Revision int64
}

var (
	// ErrPersonImageNotFound means the person exists but has no face.
	ErrPersonImageNotFound = errors.New("the person has no image")
	// ErrPersonImageInvalid covers a body that is not a readable PNG, JPEG or still WebP, or is over the pixel limit.
	ErrPersonImageInvalid = errors.New("the image is not a readable PNG, JPEG or still WebP within the pixel limit")
)

// PortraitFrame is a 2:3 portrait inside an image: its centre and width as fractions of the image's width and height.
type PortraitFrame struct {
	X, Y, Width float64
}

// WidestPortrait is the widest portrait in the middle of any image.
var WidestPortrait = PortraitFrame{X: 0.5, Y: 0.5, Width: 1}

// Valid reports whether every fraction is in range; Rect fits a valid frame inside the image.
func (f PortraitFrame) Valid() bool {
	return f.X >= 0 && f.X <= 1 && f.Y >= 0 && f.Y <= 1 && f.Width > 0 && f.Width <= 1
}

// portraitMinWidth is the narrowest portrait as a fraction of the image's long side.
const portraitMinWidth = 0.05

// Rect is the frame in pixels of a width x height image, narrowed and moved to lie inside it as the screen's
// clampFaceFrame does.
func (f PortraitFrame) Rect(width, height int) image.Rectangle {
	w, h := float64(width), float64(height)
	widest := min(w, h*2/3)
	narrowest := min(portraitMinWidth*max(w, h), widest)
	cutWidth := min(max(f.Width*w, narrowest), widest)
	pixelsX := min(max(1, int(math.Round(cutWidth))), width)
	pixelsY := min(max(1, int(math.Round(cutWidth*3/2))), height)
	left := min(max(0, int(math.Round(f.X*w-float64(pixelsX)/2))), width-pixelsX)
	top := min(max(0, int(math.Round(f.Y*h-float64(pixelsY)/2))), height-pixelsY)
	return image.Rect(left, top, left+pixelsX, top+pixelsY)
}
