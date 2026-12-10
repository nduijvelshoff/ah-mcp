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

// JPEGOrientation reads the EXIF Orientation tag (1 to 8) from a JPEG's
// APP1 Exif segment, in big- or little-endian TIFF order. It returns 1
// (upright) when the data is not a JPEG, has no Exif segment or no
// Orientation tag, or the segment is garbled.
func JPEGOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xFF {
			return 1
		}
		marker := data[i+1]
		if marker == 0xFF { // fill byte
			i++
			continue
		}
		if marker == 0xDA || marker == 0xD9 { // start of scan, end of image
			return 1
		}
		n := int(data[i+2])<<8 | int(data[i+3])
		if n < 2 || i+2+n > len(data) {
			return 1
		}
		seg := data[i+4 : i+2+n]
		if marker == 0xE1 && len(seg) >= 6 && string(seg[:6]) == "Exif\x00\x00" {
			if o := tiffOrientation(seg[6:]); o != 0 {
				return o
			}
		}
		i += 2 + n
	}
	return 1
}

// tiffOrientation reads tag 0x0112 from IFD0 of a TIFF header; 0 when it
// has none or the header is garbled.
func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 0
	}
	var u16 func([]byte) int
	var u32 func([]byte) int
	switch string(t[:2]) {
	case "II":
		u16 = func(b []byte) int { return int(b[0]) | int(b[1])<<8 }
		u32 = func(b []byte) int { return u16(b) | u16(b[2:])<<16 }
	case "MM":
		u16 = func(b []byte) int { return int(b[0])<<8 | int(b[1]) }
		u32 = func(b []byte) int { return u16(b)<<16 | u16(b[2:]) }
	default:
		return 0
	}
	if u16(t[2:]) != 42 {
		return 0
	}
	ifd := u32(t[4:])
	if ifd < 8 || ifd+2 > len(t) {
		return 0
	}
	count := u16(t[ifd:])
	for k := range count {
		e := ifd + 2 + 12*k
		if e+12 > len(t) {
			return 0
		}
		if u16(t[e:]) != 0x0112 {
			continue
		}
		if u16(t[e+2:]) != 3 || u32(t[e+4:]) != 1 { // one SHORT
			return 0
		}
		if o := u16(t[e+8:]); o >= 1 && o <= 8 {
			return o
		}
		return 0
	}
	return 0
}

// orientMap maps a point (u, v) of the upright image, as fractions of its
// width and height, to the stored image under EXIF orientation o; swap
// reports whether width and height trade places.
func orientMap(o int, u, v float64) (x, y float64, swap bool) {
	switch o {
	case 2:
		return 1 - u, v, false
	case 3:
		return 1 - u, 1 - v, false
	case 4:
		return u, 1 - v, false
	case 5:
		return v, u, true
	case 6:
		return v, 1 - u, true
	case 7:
		return 1 - v, 1 - u, true
	case 8:
		return 1 - v, u, true
	}
	return u, v, false
}

// Stored returns the box, given in the upright image, in the stored image
// under EXIF orientation o (1 to 8; anything else is upright).
func (b FracBox) Stored(o int) FracBox {
	x0, y0, _ := orientMap(o, b.Left, b.Top)
	x1, y1, _ := orientMap(o, b.Left+b.Width, b.Top+b.Height)
	return FracBox{Left: math.Min(x0, x1), Top: math.Min(y0, y1), Width: math.Abs(x1 - x0), Height: math.Abs(y1 - y0)}
}

// uprightRGBA turns the region r of img upright under EXIF orientation o
// into a new RGBA image, flattened onto white.
func uprightRGBA(img image.Image, r image.Rectangle, o int) *image.RGBA {
	sw, sh := r.Dx(), r.Dy()
	_, _, swap := orientMap(o, 0, 0)
	ow, oh := sw, sh
	if swap {
		ow, oh = sh, sw
	}
	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	if o < 2 || o > 8 { // upright: draw is faster than a pixel at a time
		draw.Draw(out, out.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.Draw(out, out.Bounds(), img, r.Min, draw.Over)
		return out
	}
	for j := range oh {
		for i := range ow {
			var x, y int
			switch o {
			case 2:
				x, y = sw-1-i, j
			case 3:
				x, y = sw-1-i, sh-1-j
			case 4:
				x, y = i, sh-1-j
			case 5:
				x, y = j, i
			case 6:
				x, y = j, sh-1-i
			case 7:
				x, y = sw-1-j, sh-1-i
			case 8:
				x, y = sw-1-j, i
			default:
				x, y = i, j
			}
			cr, cg, cb, ca := img.At(r.Min.X+x, r.Min.Y+y).RGBA()
			white := 0xffff - ca // premultiplied: add white for the transparent part
			k := out.PixOffset(i, j)
			out.Pix[k] = uint8(((cr + white) >> 8) & 0xff)
			out.Pix[k+1] = uint8(((cg + white) >> 8) & 0xff)
			out.Pix[k+2] = uint8(((cb + white) >> 8) & 0xff)
			out.Pix[k+3] = 0xff
		}
	}
	return out
}

// ToJPEG decodes a JPEG or PNG image, turns a JPEG upright by its EXIF
// orientation, crops it to box (fractions of the upright image) when box is
// not nil, and encodes it as JPEG with the given quality, without EXIF.
// Transparent parts become white. Images wider or higher than maxSide
// pixels, or with more than maxPixels pixels, are refused before they are
// decoded. Only the cropped region is copied, and only when it must be
// turned or flattened. It returns the JPEG and its size.
func ToJPEG(data []byte, box *FracBox, maxSide, maxPixels, quality int) ([]byte, image.Point, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		return nil, image.Point{}, ErrImageFormat
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxSide || cfg.Height > maxSide || cfg.Width*cfg.Height > maxPixels {
		return nil, image.Point{}, ErrImageTooWide
	}
	orientation := 1
	if format == "jpeg" {
		orientation = JPEGOrientation(data)
	}
	if box != nil && !box.Valid() {
		return nil, image.Point{}, errors.New("crop box outside the image")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, image.Point{}, ErrImageFormat
	}
	r := img.Bounds()
	if box != nil {
		r = box.Stored(orientation).In(r)
	}
	opaque := false
	if o, ok := img.(interface{ Opaque() bool }); ok {
		opaque = o.Opaque()
	}
	switch {
	case orientation != 1 || !opaque:
		img = uprightRGBA(img, r, orientation)
	case box != nil:
		sub, ok := img.(interface {
			SubImage(image.Rectangle) image.Image
		})
		if !ok {
			return nil, image.Point{}, ErrImageFormat
		}
		img = sub.SubImage(r)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, image.Point{}, err
	}
	b := img.Bounds()
	return out.Bytes(), image.Pt(b.Dx(), b.Dy()), nil
}
