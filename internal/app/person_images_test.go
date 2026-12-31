package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"testing"

	"github.com/syudead/vv/internal/domain"
)

// personImageStoreFunc records the stored face; reads are not used by the upload.
type personImageStoreFunc func(id int64, image domain.PersonImage) (domain.Credit, error)

func (f personImageStoreFunc) PersonImage(context.Context, int64) (domain.PersonImage, error) {
	return domain.PersonImage{}, errors.New("not used")
}

func (f personImageStoreFunc) SetPersonImage(_ context.Context, id int64, image domain.PersonImage) (domain.Credit, error) {
	return f(id, image)
}

func (f personImageStoreFunc) AddPersonImage(context.Context, int64, domain.PersonImage) (int64, error) {
	return 0, errors.New("not used")
}

func (f personImageStoreFunc) DeletePersonImage(context.Context, int64) (domain.Credit, error) {
	return domain.Credit{}, errors.New("not used")
}

func (f personImageStoreFunc) CreditImage(context.Context, domain.CreditKind, int64) (domain.PersonImage, error) {
	return domain.PersonImage{}, errors.New("not used")
}

func (f personImageStoreFunc) SetCreditImage(_ context.Context, _ domain.CreditKind, id int64, image domain.PersonImage) (domain.Credit, error) {
	return f(id, image)
}

func (f personImageStoreFunc) DeleteCreditImage(context.Context, domain.CreditKind, int64) (domain.Credit, error) {
	return domain.Credit{}, errors.New("not used")
}

func TestUploadPersonImageFitsTheLongSideTo800(t *testing.T) {
	var stored domain.PersonImage
	images := &PersonImages{uploads: newUploadGate(), store: personImageStoreFunc(func(id int64, image domain.PersonImage) (domain.Credit, error) {
		if id != 7 {
			t.Errorf("id = %d", id)
		}
		stored = image
		return domain.Credit{ID: id, ImageRevision: 1}, nil
	})}
	if _, err := images.UploadPersonImage(context.Background(), 7, testPNG(t, 2000, 3000)); err != nil {
		t.Fatal(err)
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(stored.JPEG))
	if err != nil {
		t.Fatalf("保存した画像が JPEG でない: %v", err)
	}
	if config.Width != 533 || config.Height != 800 || stored.Width != 533 || stored.Height != 800 {
		t.Errorf("JPEG %d×%d, 記録 %d×%d, want 533×800", config.Width, config.Height, stored.Width, stored.Height)
	}
}

func TestUploadPersonImageRefusesAnimatedWebPWithoutStoring(t *testing.T) {
	images := &PersonImages{uploads: newUploadGate(), store: personImageStoreFunc(func(int64, domain.PersonImage) (domain.Credit, error) {
		t.Error("アニメーションの WebP を保存した")
		return domain.Credit{}, nil
	})}
	if _, err := images.UploadPersonImage(context.Background(), 7, animatedWebPImage()); !errors.Is(err, domain.ErrPersonImageInvalid) {
		t.Fatalf("err = %v, want ErrPersonImageInvalid", err)
	}
}

// storedFace serves one stored face and records its replacement.
type storedFace struct {
	personImageStoreFunc
	face domain.PersonImage
}

func (s storedFace) CreditImage(context.Context, domain.CreditKind, int64) (domain.PersonImage, error) {
	return s.face, nil
}

func TestReframePersonImageStoresTheCutAt800(t *testing.T) {
	picture := image.NewGray(image.Rect(0, 0, 120, 60))
	draw.Draw(picture, image.Rect(80, 0, 120, 60), image.White, image.Point{}, draw.Src)
	var face bytes.Buffer
	if err := jpeg.Encode(&face, picture, nil); err != nil {
		t.Fatal(err)
	}
	var stored domain.PersonImage
	images := &PersonImages{uploads: newUploadGate(), store: storedFace{
		face: domain.PersonImage{JPEG: face.Bytes(), Width: 120, Height: 60},
		personImageStoreFunc: func(id int64, image domain.PersonImage) (domain.Credit, error) {
			stored = image
			return domain.Credit{ID: id}, nil
		},
	}}
	credit, err := images.ReframePersonImage(context.Background(), 7, domain.PortraitFrame{X: 1, Y: 0.5, Width: 1})
	if err != nil || credit.ID != 7 {
		t.Fatalf("credit = %+v, err = %v", credit, err)
	}
	cut, err := jpeg.Decode(bytes.NewReader(stored.JPEG))
	if err != nil {
		t.Fatal(err)
	}
	if size := cut.Bounds().Size(); size != image.Pt(533, 800) || stored.Width != 533 || stored.Height != 800 {
		t.Errorf("JPEG %v, recorded %d×%d, want 533×800", size, stored.Width, stored.Height)
	}
	// Only the white right third is inside the portrait.
	for _, x := range []int{30, 500} {
		if gray := color.GrayModel.Convert(cut.At(x, 400)).(color.Gray); gray.Y < 240 {
			t.Errorf("pixel at x=%d is %d, want white", x, gray.Y)
		}
	}
}
