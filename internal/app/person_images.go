package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"

	"golang.org/x/image/draw"

	"github.com/syudead/vv/internal/domain"
)

// PersonImageStore keeps one fitted face per person.
type PersonImageStore interface {
	PersonImage(ctx context.Context, id int64) (domain.PersonImage, error)
	SetPersonImage(ctx context.Context, id int64, image domain.PersonImage) (domain.Credit, error)
	DeletePersonImage(ctx context.Context, id int64) (domain.Credit, error)
}

// CreditImageStore keeps one fitted image per person (a face) or organization (a logo).
type CreditImageStore interface {
	PersonImageStore
	CreditImage(ctx context.Context, kind domain.CreditKind, id int64) (domain.PersonImage, error)
	SetCreditImage(ctx context.Context, kind domain.CreditKind, id int64, image domain.PersonImage) (domain.Credit, error)
	DeleteCreditImage(ctx context.Context, kind domain.CreditKind, id int64) (domain.Credit, error)
}

// PersonImages fits uploaded faces and logos under the thumbnail uploads' gate, so the two kinds of upload never
// decode at once.
type PersonImages struct {
	store   CreditImageStore
	uploads uploadGate
}

// NewPersonImages shares ingest's upload gate.
func NewPersonImages(store CreditImageStore, ingest *Ingest) *PersonImages {
	return &PersonImages{store: store, uploads: ingest.uploads}
}

// personImageJPEGQuality keeps a face's JPEG blocks out of sight when a Retina profile enlarges it.
const personImageJPEGQuality = 92

// UploadPersonImage decodes, fits and stores a face. A body over the byte
// limit returns ThumbnailUploadTooLargeError and any other unreadable image ErrPersonImageInvalid; nothing is written
// on error.
func (p *PersonImages) UploadPersonImage(ctx context.Context, id int64, data []byte) (domain.Credit, error) {
	return p.UploadCreditImage(ctx, domain.CreditPerson, id, data)
}

// UploadCreditImage is UploadPersonImage for either kind.
func (p *PersonImages) UploadCreditImage(ctx context.Context, kind domain.CreditKind, id int64, data []byte) (domain.Credit, error) {
	fitted, err := p.fit(ctx, data)
	if err != nil {
		return domain.Credit{}, err
	}
	return p.store.SetCreditImage(ctx, kind, id, fitted)
}

// ReframePersonImage replaces a person's stored face with the portrait frame cuts out of it. A person without a face
// returns ErrPersonImageNotFound.
func (p *PersonImages) ReframePersonImage(ctx context.Context, id int64, frame domain.PortraitFrame) (domain.Credit, error) {
	stored, err := p.store.CreditImage(ctx, domain.CreditPerson, id)
	if err != nil {
		return domain.Credit{}, err
	}
	cut, err := p.cutPortrait(ctx, stored, frame)
	if err != nil {
		return domain.Credit{}, err
	}
	return p.store.SetCreditImage(ctx, domain.CreditPerson, id, cut)
}

// cutPortrait enlarges a small cut to PersonImageMaxSide, as the screen's framing does, so a Retina profile does not
// enlarge its JPEG blocks.
func (p *PersonImages) cutPortrait(ctx context.Context, stored domain.PersonImage, frame domain.PortraitFrame) (domain.PersonImage, error) {
	release, err := p.uploads.acquire(ctx)
	if err != nil {
		return domain.PersonImage{}, err
	}
	defer release()
	decoded, err := jpeg.Decode(bytes.NewReader(stored.JPEG))
	if err != nil {
		return domain.PersonImage{}, fmt.Errorf("cannot decode the stored face: %w", err)
	}
	bounds := decoded.Bounds()
	cut := frame.Rect(bounds.Dx(), bounds.Dy()).Add(bounds.Min)
	return scalePersonImage(decoded, cut, (domain.PersonImageMaxSide*2+1)/3, domain.PersonImageMaxSide)
}

// fit runs fitPersonImage under the upload gate.
func (p *PersonImages) fit(ctx context.Context, data []byte) (domain.PersonImage, error) {
	release, err := p.uploads.acquire(ctx)
	if err != nil {
		return domain.PersonImage{}, err
	}
	defer release()
	return fitPersonImage(data)
}

func (p *PersonImages) CreditImage(ctx context.Context, kind domain.CreditKind, id int64) (domain.PersonImage, error) {
	return p.store.CreditImage(ctx, kind, id)
}

func (p *PersonImages) DeleteCreditImage(ctx context.Context, kind domain.CreditKind, id int64) (domain.Credit, error) {
	return p.store.DeleteCreditImage(ctx, kind, id)
}

// fitPersonImage scales the image down to PersonImageMaxSide on its long side, never up, over black for transparency.
func fitPersonImage(data []byte) (domain.PersonImage, error) {
	decoded, err := decodeUpload(data)
	var tooLarge *domain.ThumbnailUploadTooLargeError
	switch {
	case errors.As(err, &tooLarge) && tooLarge.Limit == domain.ThumbnailUploadMaxBytes:
		return domain.PersonImage{}, err
	case err != nil:
		return domain.PersonImage{}, domain.ErrPersonImageInvalid
	}
	return encodePersonImage(decoded)
}

// encodePersonImage fits img into PersonImageMaxSide and encodes it as a stored face's JPEG.
func encodePersonImage(decoded image.Image) (domain.PersonImage, error) {
	bounds := decoded.Bounds()
	width, height := fitWithin(bounds.Dx(), bounds.Dy(), domain.PersonImageMaxSide)
	return scalePersonImage(decoded, bounds, width, height)
}

// scalePersonImage resamples the cut of img to width x height as a stored face's JPEG.
func scalePersonImage(img image.Image, cut image.Rectangle, width, height int) (domain.PersonImage, error) {
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(canvas, canvas.Bounds(), image.Black, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(canvas, canvas.Bounds(), img, cut, draw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, canvas, &jpeg.Options{Quality: personImageJPEGQuality}); err != nil {
		return domain.PersonImage{}, err
	}
	return domain.PersonImage{JPEG: buf.Bytes(), Width: width, Height: height}, nil
}

// fitWithin keeps the aspect ratio, rounding the short side and keeping it at least 1 px.
func fitWithin(width, height, maxSide int) (int, int) {
	if width <= maxSide && height <= maxSide {
		return width, height
	}
	if width >= height {
		return maxSide, max(1, (height*maxSide+width/2)/width)
	}
	return max(1, (width*maxSide+height/2)/height), maxSide
}
