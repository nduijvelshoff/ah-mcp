package util

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"testing"
)

func TestDecodeBase64(t *testing.T) {
	raw := []byte{0xfb, 0xff, 0xfe, 'a', 'b'}
	std := base64.StdEncoding.EncodeToString(raw)
	url := base64.RawURLEncoding.EncodeToString(raw)
	for _, tc := range []struct {
		in   string
		max  int
		want []byte
		err  error
	}{
		{std, 10, raw, nil},
		{url, 10, raw, nil},
		{" " + std[:4] + "\n" + std[4:] + "\r\n", 10, raw, nil},
		{"data:image/png;base64," + std, 10, raw, nil},
		{"data:image/png," + std, 10, nil, ErrBase64},
		{"", 10, nil, ErrBase64},
		{"not base64!", 10, nil, ErrBase64},
		{std, 4, nil, ErrTooLarge},
	} {
		got, err := DecodeBase64(tc.in, tc.max)
		if !errors.Is(err, tc.err) || !bytes.Equal(got, tc.want) {
			t.Errorf("DecodeBase64(%q, %d) = %v, %v; want %v, %v", tc.in, tc.max, got, err, tc.want, tc.err)
		}
	}
}

func TestFracBox(t *testing.T) {
	r := image.Rect(0, 0, 200, 100)
	for _, tc := range []struct {
		b     FracBox
		valid bool
		px    image.Rectangle
	}{
		{FracBox{0, 0, 1, 1}, true, r},
		{FracBox{0.25, 0.5, 0.5, 0.5}, true, image.Rect(50, 50, 150, 100)},
		{FracBox{0.999, 0.999, 0.001, 0.001}, true, image.Rect(199, 99, 200, 100)},
		{FracBox{0.5, 0, 0.6, 1}, false, image.Rectangle{}},
		{FracBox{0, 0, 0, 1}, false, image.Rectangle{}},
		{FracBox{-0.1, 0, 0.5, 0.5}, false, image.Rectangle{}},
		{FracBox{0, 0, math.NaN(), 0.5}, false, image.Rectangle{}},
		{FracBox{0, 0.5, 1, 0.6}, false, image.Rectangle{}},
	} {
		if got := tc.b.Valid(); got != tc.valid {
			t.Errorf("%+v.Valid() = %v", tc.b, got)
		}
		if tc.valid {
			if got := tc.b.In(r); got != tc.px {
				t.Errorf("%+v.In = %v, want %v", tc.b, got, tc.px)
			}
		}
	}
	// A tiny box is still one pixel.
	if got := (FracBox{0.5, 0.5, 0.0001, 0.0001}).In(r); got.Dx() != 1 || got.Dy() != 1 {
		t.Errorf("tiny box = %v", got)
	}
}

func encoded(t *testing.T, format string, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 100, A: 128})
		}
	}
	var b bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&b, img)
	case "jpeg":
		err = jpeg.Encode(&b, img, nil)
	case "gif":
		err = gif.Encode(&b, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestToJPEG(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		box  *FracBox
		size image.Point
		err  error
	}{
		{"png", encoded(t, "png", 40, 20), nil, image.Pt(40, 20), nil},
		{"jpeg cropped", encoded(t, "jpeg", 40, 20), &FracBox{0.5, 0, 0.5, 0.5}, image.Pt(20, 10), nil},
		{"png cropped", encoded(t, "png", 40, 20), &FracBox{0, 0.5, 0.25, 0.5}, image.Pt(10, 10), nil},
		{"gif", encoded(t, "gif", 4, 4), nil, image.Point{}, ErrImageFormat},
		{"text", []byte("hello"), nil, image.Point{}, ErrImageFormat},
		{"too wide", encoded(t, "png", 41, 2), nil, image.Point{}, ErrImageTooWide},
		{"too many pixels", encoded(t, "png", 40, 40), nil, image.Point{}, ErrImageTooWide},
	} {
		out, size, err := ToJPEG(tc.data, tc.box, 40, 1000, 90)
		if !errors.Is(err, tc.err) || size != tc.size {
			t.Errorf("%s: size %v err %v; want %v %v", tc.name, size, err, tc.size, tc.err)
			continue
		}
		if err != nil {
			continue
		}
		cfg, format, derr := image.DecodeConfig(bytes.NewReader(out))
		if derr != nil || format != "jpeg" || cfg.Width != tc.size.X || cfg.Height != tc.size.Y {
			t.Errorf("%s: output %s %dx%d %v", tc.name, format, cfg.Width, cfg.Height, derr)
		}
	}
	if _, _, err := ToJPEG(encoded(t, "png", 4, 4), &FracBox{0.5, 0.5, 0.6, 0.1}, 40, 1000, 90); err == nil {
		t.Error("invalid box accepted")
	}
}
