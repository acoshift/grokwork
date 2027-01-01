package deploy

import (
	"io"
	"slices"
)

// capWriter bounds a step's log while keeping both ends of it.
//
// The first headBytes stream straight through, so a live tail is complete for
// any step whose output fits — which is nearly all of them. Past that, output is
// buffered into a rolling tail and written on Close, so the bytes that explain a
// failure survive even when a chatty build pushes the middle out. The trade-off
// is deliberate: a step that overflows shows nothing new mid-run between the
// head and the end, which is better than either unbounded disk use or losing the
// failure itself to a head-only truncation.
type capWriter struct {
	w         io.Writer
	headBytes int
	tailBytes int

	written  int64
	head     int
	tail     []byte
	elided   int64
	overflow bool
}

func newCapWriter(w io.Writer, headBytes, tailBytes int) *capWriter {
	return &capWriter{w: w, headBytes: headBytes, tailBytes: tailBytes}
}

func (c *capWriter) Write(p []byte) (int, error) {
	n := len(p)
	if c.head < c.headBytes {
		room := c.headBytes - c.head
		if room > len(p) {
			room = len(p)
		}
		if _, err := c.w.Write(p[:room]); err != nil {
			return 0, err
		}
		c.head += room
		c.written += int64(room)
		p = p[room:]
	}
	if len(p) == 0 {
		return n, nil
	}
	c.overflow = true
	c.tail = append(c.tail, p...)
	if len(c.tail) > c.tailBytes {
		drop := len(c.tail) - c.tailBytes
		c.tail = c.tail[drop:]
		c.elided += int64(drop)
	}
	return n, nil
}

// Close writes the elision marker and the retained tail.
func (c *capWriter) Close() error {
	if !c.overflow {
		return nil
	}
	marker := []byte("\n… " + itoa(c.elided) + " bytes elided …\n")
	if _, err := c.w.Write(marker); err != nil {
		return err
	}
	c.written += int64(len(marker))
	if _, err := c.w.Write(c.tail); err != nil {
		return err
	}
	c.written += int64(len(c.tail))
	return nil
}

// Truncated reports whether output was elided.
func (c *capWriter) Truncated() bool { return c.overflow }

// Written reports how many bytes reached the underlying writer.
func (c *capWriter) Written() int64 { return c.written }

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append(b, byte('0'+n%10))
		n /= 10
	}
	slices.Reverse(b)
	return string(b)
}
