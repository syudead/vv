package domain

import (
	"image"
	"testing"
)

func TestPortraitFrameRectLiesInsideTheImage(t *testing.T) {
	for _, test := range []struct {
		label         string
		frame         PortraitFrame
		width, height int
		want          image.Rectangle
	}{
		{"widest in a landscape", WidestPortrait, 800, 600, image.Rect(200, 0, 600, 600)},
		{"widest in a tall image", WidestPortrait, 300, 800, image.Rect(0, 175, 300, 625)},
		{"around a centre", PortraitFrame{X: 0.25, Y: 0.5, Width: 0.25}, 800, 600, image.Rect(100, 150, 300, 450)},
		{"moved off the corner", PortraitFrame{X: 1, Y: 0, Width: 0.25}, 800, 600, image.Rect(600, 0, 800, 300)},
		{"widened to 5% of the long side", PortraitFrame{X: 0.5, Y: 0.5, Width: 0.001}, 800, 600, image.Rect(380, 270, 420, 330)},
		{"one pixel", WidestPortrait, 1, 1, image.Rect(0, 0, 1, 1)},
	} {
		if got := test.frame.Rect(test.width, test.height); got != test.want {
			t.Errorf("%s: %v, want %v", test.label, got, test.want)
		}
	}
}

func TestPortraitFrameValid(t *testing.T) {
	for frame, want := range map[PortraitFrame]bool{
		{X: 0, Y: 1, Width: 1}:       true,
		{X: -0.1, Y: 0, Width: 1}:    false,
		{X: 0, Y: 1.1, Width: 1}:     false,
		{X: 0.5, Y: 0.5, Width: 0}:   false,
		{X: 0.5, Y: 0.5, Width: 1.1}: false,
	} {
		if frame.Valid() != want {
			t.Errorf("%+v: Valid = %v", frame, !want)
		}
	}
}
