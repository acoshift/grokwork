// Package picture makes a picture that somebody sent ready for a model to look at.
package picture

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // the first frame of one
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"sync"
)

const (
	// maxEdge is the longest side in pixels. Above it, Claude refuses a request that
	// has many pictures, and a conversation keeps every picture that was opened in it.
	maxEdge = 2000
	// maxBytes stays under the 5 MB that a picture may have in base64.
	maxBytes = 3 << 20
	// maxPNG is where a photo saved as PNG becomes a JPEG.
	maxPNG = 1 << 20
	// maxPixels is a little more than the 48 megapixels of a phone. Each needs up to
	// eight bytes of memory here.
	maxPixels = 50_000_000
)

var (
	// ErrUnknown is for what is no PNG, JPEG, or GIF.
	ErrUnknown = errors.New("not a picture that can be shown")
	// ErrTooLarge is for a picture with too many pixels.
	ErrTooLarge = errors.New("the picture has too many pixels")
)

// one is held while a picture is decoded, because of the memory.
var one sync.Mutex

// Picture is what a model gets. Width and Height are those of the original, upright.
type Picture struct {
	Data          []byte
	Type          string
	Width, Height int
	// Scaled is the size of Data when it is smaller than the original.
	Scaled image.Point
}

// Prepare decodes the picture in r and writes a new one. Never pass the original bytes on:
// a damaged file that the model's API refuses would stay in the conversation and fail each
// turn after it, and a photo can say where it was taken.
func Prepare(r io.ReadSeeker) (Picture, error) {
	one.Lock()
	defer one.Unlock()
	cfg, format, err := image.DecodeConfig(r)
	if err != nil {
		return Picture{}, ErrUnknown
	}
	if cfg.Width < 1 || cfg.Height < 1 {
		return Picture{}, ErrUnknown
	}
	if cfg.Width > maxPixels/cfg.Height {
		return Picture{}, ErrTooLarge
	}
	turn := 1
	if format == "jpeg" {
		if _, err := r.Seek(0, io.SeekStart); err != nil {
			return Picture{}, err
		}
		turn = orientation(r)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return Picture{}, err
	}
	src, _, err := image.Decode(r)
	if err != nil || src.Bounds().Empty() {
		return Picture{}, ErrUnknown
	}
	size := src.Bounds().Size()
	img := upright(shrink(src), turn)
	out := Picture{Width: size.X, Height: size.Y}
	if turn > 4 {
		out.Width, out.Height = size.Y, size.X
	}
	if s := img.Bounds().Size(); s.X != out.Width || s.Y != out.Height {
		out.Scaled = s
	}
	var buf bytes.Buffer
	if format != "jpeg" {
		if err := png.Encode(&buf, img); err != nil {
			return Picture{}, err
		}
		if buf.Len() <= maxPNG {
			out.Data, out.Type = buf.Bytes(), "image/png"
			return out, nil
		}
	}
	for _, quality := range []int{90, 75, 50} {
		buf.Reset()
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
			return Picture{}, err
		}
		if buf.Len() <= maxBytes {
			break
		}
	}
	out.Data, out.Type = buf.Bytes(), "image/jpeg"
	return out, nil
}

// shrink draws src on white, at most maxEdge long. Each new pixel is the average of the
// area that it covers, so small text stays readable. It reads one row at a time.
func shrink(src image.Image) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if long := max(w, h); long > maxEdge {
		dw = max(1, (w*maxEdge+long/2)/long)
		dh = max(1, (h*maxEdge+long/2)/long)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	white := image.NewUniform(color.White)
	if dw == w && dh == h {
		draw.Draw(dst, dst.Bounds(), white, image.Point{}, draw.Src)
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
		return dst
	}
	fx, fy := float64(w)/float64(dw), float64(h)/float64(dh)
	row := image.NewRGBA(image.Rect(0, 0, w, 1))
	line := make([]float64, dw*3) // the source row, already narrow
	sum := make([]float64, dw*3)  // the target row so far
	flush := func(y int) {
		for x := range dw {
			p := dst.Pix[dst.PixOffset(x, y):]
			for c := range 3 {
				p[c] = uint8(min(255, sum[x*3+c]/(fx*fy)+0.5))
			}
			p[3] = 255
		}
		clear(sum)
	}
	y := 0
	for sy := range h {
		draw.Draw(row, row.Bounds(), white, image.Point{}, draw.Src)
		draw.Draw(row, row.Bounds(), src, image.Pt(b.Min.X, b.Min.Y+sy), draw.Over)
		clear(line)
		for sx := range w {
			p := row.Pix[sx*4 : sx*4+3 : sx*4+3]
			x := min(int(float64(sx)/fx), dw-1)
			here := min(1, float64(x+1)*fx-float64(sx)) // the rest is the next pixel's
			for c := range 3 {
				line[x*3+c] += float64(p[c]) * here
				if here < 1 && x+1 < dw {
					line[(x+1)*3+c] += float64(p[c]) * (1 - here)
				}
			}
		}
		here := min(1, float64(y+1)*fy-float64(sy))
		for i, v := range line {
			sum[i] += v * here
		}
		if float64(sy+1) < float64(y+1)*fy-1e-9 || y+1 >= dh {
			continue
		}
		flush(y)
		y++
		for i, v := range line {
			sum[i] += v * max(0, 1-here)
		}
	}
	if y < dh {
		flush(y)
	}
	return dst
}

// upright turns a picture as its EXIF orientation says.
func upright(src *image.RGBA, turn int) *image.RGBA {
	if turn < 2 || turn > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	size := image.Rect(0, 0, w, h)
	if turn > 4 {
		size = image.Rect(0, 0, h, w)
	}
	dst := image.NewRGBA(size)
	for y := range h {
		for x := range w {
			dx, dy := x, y
			switch turn {
			case 2:
				dx = w - 1 - x
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dy = h - 1 - y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			copy(dst.Pix[dst.PixOffset(dx, dy):][:4], src.Pix[src.PixOffset(x, y):][:4])
		}
	}
	return dst
}

// orientation reads the EXIF orientation of a JPEG, 1 to 8. 1 is upright, and also the
// answer for everything that cannot be read.
func orientation(r io.Reader) int {
	var b [4]byte
	if _, err := io.ReadFull(r, b[:2]); err != nil || b[0] != 0xFF || b[1] != 0xD8 {
		return 1
	}
	for range 32 {
		if _, err := io.ReadFull(r, b[:]); err != nil || b[0] != 0xFF || b[1] == 0xDA {
			return 1
		}
		n := int64(binary.BigEndian.Uint16(b[2:])) - 2
		if n < 0 {
			return 1
		}
		if b[1] != 0xE1 {
			if _, err := io.CopyN(io.Discard, r, n); err != nil {
				return 1
			}
			continue
		}
		seg := make([]byte, n)
		if _, err := io.ReadFull(r, seg); err != nil {
			return 1
		}
		if tiff, ok := bytes.CutPrefix(seg, []byte("Exif\x00\x00")); ok {
			return tiffOrientation(tiff)
		}
	}
	return 1
}

func tiffOrientation(b []byte) int {
	if len(b) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	at := uint64(order.Uint32(b[4:]))
	if at+2 > uint64(len(b)) || at > math.MaxInt32 {
		return 1
	}
	n := order.Uint16(b[at:])
	for e := range uint64(n) {
		off := at + 2 + e*12
		if off+12 > uint64(len(b)) {
			return 1
		}
		if order.Uint16(b[off:]) == 0x0112 {
			if v := int(order.Uint16(b[off+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}
