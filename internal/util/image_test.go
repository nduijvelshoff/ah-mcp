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

// exifSegment is an APP1 Exif segment with an IFD0 holding one Orientation
// entry (and one other entry before it), in big ("MM") or little ("II")
// endian order.
func exifSegment(order string, orientation int) []byte {
	be := order == "MM"
	u16 := func(v int) []byte {
		if be {
			return []byte{byte(v >> 8), byte(v)}
		}
		return []byte{byte(v), byte(v >> 8)}
	}
	u32 := func(v int) []byte {
		if be {
			return append(u16(v>>16), u16(v)...)
		}
		return append(u16(v), u16(v>>16)...)
	}
	tiff := append([]byte(order), u16(42)...)
	tiff = append(tiff, u32(8)...)
	tiff = append(tiff, u16(2)...)
	tiff = append(append(append(append(tiff, u16(0x010F)...), u16(2)...), u32(4)...), 'A', 'H', 0, 0) // Make
	tiff = append(append(append(append(tiff, u16(0x0112)...), u16(3)...), u32(1)...), append(u16(orientation), 0, 0)...)
	tiff = append(tiff, u32(0)...)
	body := append([]byte("Exif\x00\x00"), tiff...)
	n := len(body) + 2
	return append([]byte{0xFF, 0xE1, byte(n >> 8), byte(n)}, body...)
}

// withSegment inserts a segment right after a JPEG's SOI marker.
func withSegment(jpg, seg []byte) []byte {
	return append(append(append([]byte{}, jpg[:2]...), seg...), jpg[2:]...)
}

func TestJPEGOrientation(t *testing.T) {
	jpg := encoded(t, "jpeg", 4, 4)
	jfif := []byte{0xFF, 0xE0, 0, 7, 'J', 'F', 'I', 'F', 0}
	garbledTIFF := exifSegment("MM", 6)
	garbledTIFF[10] = 'X' // byte order "XM"
	shortIFD := exifSegment("II", 6)[:20]
	shortIFD[2], shortIFD[3] = 0, 18 // a segment that ends inside the IFD
	wrongType := exifSegment("MM", 6)
	wrongType[10+8+2+12+3] = 4 // Orientation as LONG
	for _, tc := range []struct {
		name string
		data []byte
		want int
	}{
		{"no exif", jpg, 1},
		{"big endian 6", withSegment(jpg, exifSegment("MM", 6)), 6},
		{"little endian 6", withSegment(jpg, exifSegment("II", 6)), 6},
		{"big endian 8", withSegment(jpg, exifSegment("MM", 8)), 8},
		{"little endian 3", withSegment(jpg, exifSegment("II", 3)), 3},
		{"after JFIF", withSegment(withSegment(jpg, exifSegment("II", 5)), jfif), 5},
		{"value 9", withSegment(jpg, exifSegment("MM", 9)), 1},
		{"garbled byte order", withSegment(jpg, garbledTIFF), 1},
		{"truncated IFD", withSegment(jpg, shortIFD), 1},
		{"wrong type", withSegment(jpg, wrongType), 1},
		{"segment past the end", append(append([]byte{}, jpg[:2]...), exifSegment("MM", 6)[:12]...), 1},
		{"png", encoded(t, "png", 4, 4), 1},
		{"empty", nil, 1},
	} {
		if got := JPEGOrientation(tc.data); got != tc.want {
			t.Errorf("%s: JPEGOrientation = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestFracBoxStored(t *testing.T) {
	b := FracBox{0.1, 0.2, 0.3, 0.4}
	for o, want := range map[int]FracBox{
		1: b, 0: b,
		2: {0.6, 0.2, 0.3, 0.4},
		3: {0.6, 0.4, 0.3, 0.4},
		4: {0.1, 0.4, 0.3, 0.4},
		5: {0.2, 0.1, 0.4, 0.3},
		6: {0.2, 0.6, 0.4, 0.3},
		7: {0.4, 0.6, 0.4, 0.3},
		8: {0.4, 0.1, 0.4, 0.3},
	} {
		got := b.Stored(o)
		for _, d := range []float64{got.Left - want.Left, got.Top - want.Top, got.Width - want.Width, got.Height - want.Height} {
			if math.Abs(d) > 1e-9 {
				t.Errorf("Stored(%d) = %+v, want %+v", o, got, want)
				break
			}
		}
	}
}

// halves is a 40×20 JPEG, red on the left half and blue on the right,
// stored with EXIF orientation o.
func halves(t *testing.T, o int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 40 {
			c := color.RGBA{R: 255, A: 255}
			if x >= 20 {
				c = color.RGBA{B: 255, A: 255}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	if o == 1 {
		return b.Bytes()
	}
	return withSegment(b.Bytes(), exifSegment("MM", o))
}

func colourAt(t *testing.T, jpg []byte, x, y int) string {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		t.Fatal(err)
	}
	r, _, b, _ := img.At(x, y).RGBA()
	switch {
	case r > 0xc000 && b < 0x4000:
		return "red"
	case b > 0xc000 && r < 0x4000:
		return "blue"
	}
	return "other"
}

// A phone photo stored landscape with an Orientation tag is turned upright
// before the crop (fractions of the upright photo) and sent without EXIF.
func TestToJPEGOrientation(t *testing.T) {
	top := &FracBox{0, 0, 1, 0.5}
	left := &FracBox{0, 0, 0.5, 1}
	for _, tc := range []struct {
		o             int
		box           *FracBox
		size          image.Point
		probe         image.Point
		colour, other string // at probe, and at the far corner
	}{
		{1, left, image.Pt(20, 20), image.Pt(10, 10), "red", "red"},
		{1, nil, image.Pt(40, 20), image.Pt(5, 10), "red", "blue"},
		{6, nil, image.Pt(20, 40), image.Pt(10, 5), "red", "blue"}, // left column on top
		{6, top, image.Pt(20, 20), image.Pt(10, 10), "red", "red"},
		{8, top, image.Pt(20, 20), image.Pt(10, 10), "blue", "blue"},
		{8, nil, image.Pt(20, 40), image.Pt(10, 5), "blue", "red"},
		{3, nil, image.Pt(40, 20), image.Pt(5, 10), "blue", "red"},
		{3, left, image.Pt(20, 20), image.Pt(10, 10), "blue", "blue"},
		{2, left, image.Pt(20, 20), image.Pt(10, 10), "blue", "blue"},
		{5, top, image.Pt(20, 20), image.Pt(10, 10), "red", "red"},
		{7, top, image.Pt(20, 20), image.Pt(10, 10), "blue", "blue"},
	} {
		out, size, err := ToJPEG(halves(t, tc.o), tc.box, 40, 1000, 95)
		if err != nil || size != tc.size {
			t.Errorf("orientation %d %v: size %v err %v, want %v", tc.o, tc.box, size, err, tc.size)
			continue
		}
		if JPEGOrientation(out) != 1 || bytes.Contains(out, []byte("Exif")) {
			t.Errorf("orientation %d: output carries EXIF", tc.o)
		}
		if got := colourAt(t, out, tc.probe.X, tc.probe.Y); got != tc.colour {
			t.Errorf("orientation %d %v: %v is %s, want %s", tc.o, tc.box, tc.probe, got, tc.colour)
		}
		if got := colourAt(t, out, size.X-3, size.Y-3); got != tc.other {
			t.Errorf("orientation %d %v: far corner is %s, want %s", tc.o, tc.box, got, tc.other)
		}
	}
}

func TestToJPEGTransparentBecomesWhite(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8)) // fully transparent
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	out, _, err := ToJPEG(b.Bytes(), &FracBox{0, 0, 0.5, 0.5}, 40, 1000, 95)
	if err != nil {
		t.Fatal(err)
	}
	dec, _ := jpeg.Decode(bytes.NewReader(out))
	if r, g, bl, _ := dec.At(2, 2).RGBA(); r < 0xf000 || g < 0xf000 || bl < 0xf000 {
		t.Errorf("not white: %v %v %v", r, g, bl)
	}
}
