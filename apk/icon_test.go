package apk

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"runtime"
	"strings"
	"testing"
)

// newTestPNG returns a 16-bit RGBA PNG that has the size in its header, but no pixel data.
func newTestPNG(width, height uint32) []byte {
	buf := bytes.NewBufferString("\x89PNG\r\n\x1a\n")
	writeChunk := func(typ string, data []byte) {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], uint32(len(data)))
		buf.Write(b[:])
		body := append([]byte(typ), data...)
		buf.Write(body)
		binary.BigEndian.PutUint32(b[:], crc32.ChecksumIEEE(body))
		buf.Write(b[:])
	}
	header := make([]byte, 13)
	binary.BigEndian.PutUint32(header[0:], width)
	binary.BigEndian.PutUint32(header[4:], height)
	header[8] = 16 // bit depth
	header[9] = 6  // RGBA
	writeChunk("IHDR", header)
	// an empty zlib stream
	writeChunk("IDAT", []byte{0x78, 0x9c, 0x01, 0x00, 0x00, 0xff, 0xff, 0x00, 0x00, 0x00, 0x01})
	writeChunk("IEND", nil)
	return buf.Bytes()
}

func TestIcon_TooLarge(t *testing.T) {
	tests := []struct {
		width, height uint32
		tooLarge      bool
	}{
		{1, 1, false},
		{4096, 4096, false},
		{4096, 4097, true},
		{8000, 8000, true},
		{1, 4096*4096 + 1, true},
	}
	for _, tt := range tests {
		buf := new(bytes.Buffer)
		w := zip.NewWriter(buf)
		f, err := w.Create("icon.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(newTestPNG(tt.width, tt.height)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		r, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal(err)
		}
		k := &Apk{zipreader: r}
		k.manifest.App.Icon.SetString("icon.png")

		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err = k.Icon(nil)
		runtime.ReadMemStats(&after)

		// All of the images are broken, so it always fails.
		if err == nil {
			t.Errorf("%dx%d: want an error, but not", tt.width, tt.height)
			continue
		}
		if got := strings.Contains(err.Error(), "too large"); got != tt.tooLarge {
			t.Errorf("%dx%d: unexpected error: %v", tt.width, tt.height, err)
		}
		if n := after.TotalAlloc - before.TotalAlloc; tt.tooLarge && n > 1<<20 {
			t.Errorf("%dx%d: too many allocations: %d bytes", tt.width, tt.height, n)
		}
	}
}
