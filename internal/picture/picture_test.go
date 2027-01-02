package picture

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

// halves is red on top and blue below.
func halves(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{R: 255, A: 255}
			if y >= h/2 {
				c = color.RGBA{B: 255, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func encodeJPEG(t *testing.T, img image.Image, turn byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	exif := append([]byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00"), turn, 0, 0, 0, 0, 0, 0, 0)
	head := append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0, byte(len(exif) + 2)}, exif...)
	return append(head, buf.Bytes()[2:]...)
}

func decode(t *testing.T, p Picture) image.Image {
	t.Helper()
	img, format, err := image.Decode(bytes.NewReader(p.Data))
	if err != nil || "image/"+format != p.Type {
		t.Fatalf("format %q type %q err %v", format, p.Type, err)
	}
	return img
}

func isColor(c color.Color, want color.RGBA) bool {
	r, g, b, _ := c.RGBA()
	near := func(got uint32, want uint8) bool { d := int(got>>8) - int(want); return d > -12 && d < 12 }
	return near(r, want.R) && near(g, want.G) && near(b, want.B)
}

var (
	red   = color.RGBA{R: 255, A: 255}
	blue  = color.RGBA{B: 255, A: 255}
	white = color.RGBA{255, 255, 255, 255}
)

func TestPrepareScalesDown(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, halves(1290, 2796)); err != nil {
		t.Fatal(err)
	}
	p, err := Prepare(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	img := decode(t, p)
	if s := img.Bounds().Size(); s != (image.Point{923, 2000}) || p.Scaled != s || p.Width != 1290 || p.Height != 2796 {
		t.Fatalf("size %v, picture %+v", s, p.Scaled)
	}
	for _, at := range []struct {
		x, y int
		want color.RGBA
	}{{0, 0, red}, {922, 0, red}, {450, 990, red}, {450, 1010, blue}, {0, 1999, blue}, {922, 1999, blue}} {
		if got := img.At(at.x, at.y); !isColor(got, at.want) {
			t.Errorf("at %d,%d: %v, want %v", at.x, at.y, got, at.want)
		}
	}
}

// Every size near the limit has to fill its last row and column.
func TestShrinkFillsEverySize(t *testing.T) {
	for _, size := range []image.Point{{2001, 3}, {3, 2001}, {2999, 2000}, {4032, 3024}, {2000, 2000}, {7, 9000}, {2003, 1}} {
		img := image.NewUniform(red)
		dst := shrink(&bounded{img, image.Rect(5, 7, 5+size.X, 7+size.Y)})
		b := dst.Bounds()
		if max(b.Dx(), b.Dy()) > maxEdge {
			t.Errorf("%v became %v", size, b.Size())
		}
		for _, at := range []image.Point{{}, {b.Max.X - 1, 0}, {0, b.Max.Y - 1}, {b.Max.X - 1, b.Max.Y - 1}} {
			if got := dst.At(at.X, at.Y); !isColor(got, red) {
				t.Errorf("%v at %v: %v", size, at, got)
			}
		}
	}
}

type bounded struct {
	image.Image
	r image.Rectangle
}

func (b *bounded) Bounds() image.Rectangle { return b.r }

func TestPrepareTurnsPhotosUpright(t *testing.T) {
	// How a phone stores a photo that was taken upright: lying, with orientation 6.
	lying := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := range 40 {
		for x := range 80 {
			lying.SetRGBA(x, y, red)
			if x >= 40 {
				lying.SetRGBA(x, y, blue)
			}
		}
	}
	p, err := Prepare(bytes.NewReader(encodeJPEG(t, lying, 6)))
	if err != nil {
		t.Fatal(err)
	}
	img := decode(t, p)
	if s := img.Bounds().Size(); s != (image.Point{40, 80}) || p.Width != 40 || p.Scaled != (image.Point{}) {
		t.Fatalf("size %v, picture %dx%d", s, p.Width, p.Height)
	}
	if !isColor(img.At(20, 10), red) || !isColor(img.At(20, 70), blue) {
		t.Errorf("top %v, bottom %v", img.At(20, 10), img.At(20, 70))
	}
	if bytes.Contains(p.Data, []byte("Exif")) {
		t.Error("the photo's metadata went along")
	}
}

func TestPrepareTransparentIsWhite(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	p, err := Prepare(bytes.NewReader(buf.Bytes()))
	if err != nil || !isColor(decode(t, p).At(1, 1), white) {
		t.Fatalf("err %v", err)
	}
}

func TestPrepareGIF(t *testing.T) {
	var buf bytes.Buffer
	if err := gif.Encode(&buf, halves(10, 10), nil); err != nil {
		t.Fatal(err)
	}
	if p, err := Prepare(bytes.NewReader(buf.Bytes())); err != nil || p.Type != "image/png" {
		t.Fatalf("type %q err %v", p.Type, err)
	}
}

func TestPrepareRefuses(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, halves(100, 100)); err != nil {
		t.Fatal(err)
	}
	huge := bytes.Clone(buf.Bytes())
	copy(huge[16:], []byte{0, 1, 0, 0, 0, 1, 0, 0}) // 65536 x 65536
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"text":    {[]byte("hello"), ErrUnknown},
		"empty":   {nil, ErrUnknown},
		"cut off": {buf.Bytes()[:60], ErrUnknown},
		"huge":    {huge, ErrTooLarge},
	} {
		p, err := Prepare(bytes.NewReader(c.data))
		if err == nil || len(p.Data) > 0 || !errors.Is(err, c.want) {
			t.Errorf("%s: err %v", name, err)
		}
	}
}

func FuzzOrientation(f *testing.F) {
	f.Add([]byte("\xFF\xD8\xFF\xE1\x00\x22Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if o := orientation(bytes.NewReader(b)); o < 1 || o > 8 {
			t.Fatal(o)
		}
	})
}
