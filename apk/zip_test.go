package apk

import (
	"archive/zip"
	"bytes"
	"io"
	"runtime"
	"strings"
	"testing"
)

// zeroReader returns an endless stream of zeros.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

// newTestZip returns a ZIP archive that has an entry filled with size zeros.
func newTestZip(t *testing.T, name string, size int64) []byte {
	t.Helper()
	buf := new(bytes.Buffer)
	w := zip.NewWriter(buf)
	f, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(f, zeroReader{}, size); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestOpenZipReader_TooLargeEntry(t *testing.T) {
	data := newTestZip(t, "resources.arsc", 128<<20)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := OpenZipReader(bytes.NewReader(data), int64(len(data)))
	runtime.ReadMemStats(&after)
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("want a too large error, got %v", err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 16<<20 {
		t.Errorf("too many allocations: %d bytes", n)
	}
}

func TestReadZipFile_Limit(t *testing.T) {
	const name = "test.bin"
	read := func(size int64) ([]byte, error) {
		data := newTestZip(t, name, size)
		r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		k := &Apk{zipreader: r, size: int64(len(data))}
		return k.readZipFile(name)
	}

	// Small entries are allowed even if the compression ratio is high.
	data, err := read(minZipEntryLimit)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != minZipEntryLimit {
		t.Errorf("got %d bytes, want %d bytes", len(data), minZipEntryLimit)
	}

	if _, err := read(2 * minZipEntryLimit); err == nil {
		t.Error("want an error, but not")
	}
}

func TestReadAll(t *testing.T) {
	const limit = 1000
	data, err := readAll(io.LimitReader(zeroReader{}, limit), limit)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != limit {
		t.Errorf("got %d bytes, want %d bytes", len(data), limit)
	}

	// The stream may be longer than the size in the ZIP header.
	if _, err := readAll(zeroReader{}, limit); err == nil {
		t.Error("want an error, but not")
	}
}
