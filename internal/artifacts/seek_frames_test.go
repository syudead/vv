package artifacts

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/syudead/vv/internal/domain"
)

// Encode frame indexes as solid brightness values in 32x18 cells of 10x10 sheets.
func numberedSheetWriter(t *testing.T, sheets int) func(string) error {
	t.Helper()
	return func(dir string) error {
		for s := range sheets {
			img := image.NewGray(image.Rect(0, 0, 320, 180))
			for position := range 100 {
				x, y := (position%10)*32, (position/10)*18
				shade := color.Gray{Y: uint8(s*100 + position)}
				for py := y; py < y+18; py++ {
					for px := x; px < x+32; px++ {
						img.SetGray(px, py, shade)
					}
				}
			}
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 100}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d.jpg", s)), buf.Bytes(), 0o644); err != nil {
				return err
			}
		}
		return nil
	}
}

func TestSeekFramePairsSideBySide(t *testing.T) {
	const other = "ef56ab78:1234"
	store := New(t.TempDir())
	for _, contentKey := range []string{key, other} {
		if err := publishSeek(store, contentKey, spriteLayout, numberedSheetWriter(t, 2)); err != nil {
			t.Fatal(err)
		}
	}
	pairs := []domain.FramePair{{A: 3, B: 40}, {A: 120, B: 7}}
	images, err := store.SeekFramePairs(key, other, pairs)
	if err != nil {
		t.Fatal(err)
	}
	if len(images) != len(pairs) {
		t.Fatalf("画像の数 = %d", len(images))
	}
	for i, data := range images {
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if b := img.Bounds(); b.Dx() != 64 || b.Dy() != 18 {
			t.Fatalf("画像 %d の大きさ = %v, want 64 × 18", i, b)
		}
		for _, side := range []struct {
			x    int
			want int
		}{{16, pairs[i].A}, {48, pairs[i].B}} {
			gray := color.GrayModel.Convert(img.At(side.x, 9)).(color.Gray)
			if diff := int(gray.Y) - side.want; diff < -3 || diff > 3 {
				t.Errorf("画像 %d の x=%d の明るさ = %d, want %d", i, side.x, gray.Y, side.want)
			}
		}
	}
}

func TestSeekFramePairsErrors(t *testing.T) {
	store := New(t.TempDir())
	if err := publishSeek(store, key, spriteLayout, numberedSheetWriter(t, 2)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SeekFramePairs(key, "ef56ab78:1234", []domain.FramePair{{}}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("無い側: err = %v", err)
	}
	if _, err := store.SeekFramePairs(key, key, []domain.FramePair{{A: 150}}); err == nil {
		t.Error("範囲外のコマで誤りにならない")
	}
}
