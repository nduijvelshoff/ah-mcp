package util

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png" // registers PNG for image.Decode
	"math"
	"strings"
)

// Errors of DecodeBase64 and ToJPEG.
var (
	ErrBase64       = errors.New("not valid base64")
	ErrTooLarge     = errors.New("too large")
	ErrImageFormat  = errors.New("not a JPEG or PNG image")
	ErrImageTooWide = errors.New("image too large")
)

// DecodeBase64 decodes standard or URL-safe base64, with or without
// padding, ignoring whitespace and a "data:<type>;base64," prefix. Input
// that would decode to more than maxBytes is refused before decoding.
func DecodeBase64(s string, maxBytes int) ([]byte, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "data:") {
		i := strings.Index(s, ";base64,")
		if i < 0 {
			return nil, ErrBase64
		}
		s = s[i+len(";base64,"):]
	}
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\r':
			return -1
		case '-':
			return '+'
		case '_':
			return '/'
		}
		return r
	}, s)
	s = strings.TrimRight(s, "=")
	if s == "" {
		return nil, ErrBase64
	}
	if base64.RawStdEncoding.DecodedLen(len(s)) > maxBytes {
		return nil, ErrTooLarge
	}
	b, err := base64.RawStdEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrBase64
	}
	return b, nil
}

// FracBox is a rectangle as fractions (0 to 1) of an image's width and
// height, from its top left corner.
type FracBox struct {
	Left, Top, Width, Height float64
}

// Valid reports whether the box has a positive size and lies within the
// image.
func (b FracBox) Valid() bool {
	for _, v := range []float64{b.Left, b.Top, b.Width, b.Height} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
			return false
		}
	}
	const eps = 1e-9
	return b.Width > 0 && b.Height > 0 && b.Left+b.Width <= 1+eps && b.Top+b.Height <= 1+eps
}

// In returns the box in pixels of r, at least one pixel wide and high. The
// box must be Valid.
func (b FracBox) In(r image.Rectangle) image.Rectangle {
	span := func(lo, size float64, origin, n int) (int, int) {
		a := origin + int(math.Round(lo*float64(n)))
		z := origin + int(math.Round((lo+size)*float64(n)))
		a = max(origin, min(a, origin+n-1))
		z = max(a+1, min(z, origin+n))
		return a, z
	}
	x0, x1 := span(b.Left, b.Width, r.Min.X, r.Dx())
	y0, y1 := span(b.Top, b.Height, r.Min.Y, r.Dy())
	return image.Rect(x0, y0, x1, y1)
}

// ToJPEG decodes a JPEG or PNG image, crops it to box when box is not nil,
// and encodes it as JPEG with the given quality. Transparent parts become
// white. Images wider or higher than maxSide pixels, or with more than
// maxPixels pixels, are refused before they are decoded. It returns the
// JPEG and its size.
func ToJPEG(data []byte, box *FracBox, maxSide, maxPixels, quality int) ([]byte, image.Point, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		return nil, image.Point{}, ErrImageFormat
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxSide || cfg.Height > maxSide || cfg.Width*cfg.Height > maxPixels {
		return nil, image.Point{}, ErrImageTooWide
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, image.Point{}, ErrImageFormat
	}
	r := img.Bounds()
	if box != nil {
		if !box.Valid() {
			return nil, image.Point{}, errors.New("crop box outside the image")
		}
		r = box.In(r)
		sub, ok := img.(interface {
			SubImage(image.Rectangle) image.Image
		})
		if !ok {
			return nil, image.Point{}, ErrImageFormat
		}
		img = sub.SubImage(r)
	}
	if o, ok := img.(interface{ Opaque() bool }); !ok || !o.Opaque() {
		flat := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
		draw.Draw(flat, flat.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.Draw(flat, flat.Bounds(), img, r.Min, draw.Over)
		img = flat
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, image.Point{}, err
	}
	return out.Bytes(), image.Pt(r.Dx(), r.Dy()), nil
}
