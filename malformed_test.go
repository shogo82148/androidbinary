package androidbinary

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"runtime"
	"testing"
	"time"
)

// Tests for malformed inputs. See GHSA-3cwx-j72g-pmqv.

// encode serializes the values in little endian.
func encode(values ...interface{}) []byte {
	buf := new(bytes.Buffer)
	for _, v := range values {
		if err := binary.Write(buf, binary.LittleEndian, v); err != nil {
			panic(err)
		}
	}
	return buf.Bytes()
}

// newTestTable returns a resource table that contains the chunks.
func newTestTable(chunks ...[]byte) []byte {
	body := bytes.Join(chunks, nil)
	return encode(ResTableHeader{
		Header:       ResChunkHeader{Type: ResTableChunkType, HeaderSize: 12, Size: uint32(12 + len(body))},
		PackageCount: 1,
	}, body)
}

// newTestStringPool returns a UTF-8 string pool that contains only "a".
func newTestStringPool() []byte {
	return encode(ResStringPoolHeader{
		Header:      ResChunkHeader{Type: ResStringPoolChunkType, HeaderSize: 28, Size: 36},
		StringCount: 1,
		Flags:       UTF8Flag,
		StringStart: 32,
	}, uint32(0), []byte{1, 1, 'a', 0})
}

// newTestPackage returns a table package that contains the chunks.
func newTestPackage(chunks ...[]byte) []byte {
	const headerSize = 284
	pool := newTestStringPool()
	body := bytes.Join(append([][]byte{pool, pool}, chunks...), nil)
	return encode(ResTablePackage{
		Header:      ResChunkHeader{Type: ResTablePackageType, HeaderSize: headerSize, Size: uint32(headerSize + len(body))},
		ID:          0x7f,
		TypeStrings: headerSize,
		KeyStrings:  uint32(headerSize + len(pool)),
	}, body)
}

// newTestStringType returns a table type that has one string entry.
func newTestStringType(ref ResStringPoolRef) []byte {
	const headerSize = 56
	return encode(ResTableType{
		Header:       ResChunkHeader{Type: ResTableTypeType, HeaderSize: headerSize, Size: headerSize + 20},
		ID:           1,
		EntryCount:   1,
		EntriesStart: headerSize + 4,
	}, uint32(0), ResTableEntry{Size: 8}, ResValue{Size: 8, DataType: TypeString, Data: uint32(ref)})
}

// parseMalformedTable parses data, and checks that it finishes in time.
func parseMalformedTable(t *testing.T, data []byte) error {
	t.Helper()
	ch := make(chan error, 1)
	go func() {
		_, err := NewTableFile(bytes.NewReader(data))
		ch <- err
	}()
	select {
	case err := <-ch:
		return err
	case <-time.After(10 * time.Second):
		// The goroutine can't be stopped, and it may exhaust the memory.
		panic("NewTableFile doesn't finish")
	}
}

func TestNewTableFile_InvalidChunkHeader(t *testing.T) {
	tests := []struct {
		name  string
		chunk ResChunkHeader
	}{
		{"zero size", ResChunkHeader{Type: ResNullChunkType, HeaderSize: 8, Size: 0}},
		{"zero size type", ResChunkHeader{Type: ResTableTypeType, HeaderSize: 8, Size: 0}},
		{"too small header", ResChunkHeader{Type: ResNullChunkType, HeaderSize: 7, Size: 8}},
		{"smaller than header", ResChunkHeader{Type: ResNullChunkType, HeaderSize: 8, Size: 7}},
		{"larger than parent", ResChunkHeader{Type: ResNullChunkType, HeaderSize: 8, Size: 9}},
	}
	for _, tt := range tests {
		tt := tt
		t.Run("table/"+tt.name, func(t *testing.T) {
			if err := parseMalformedTable(t, newTestTable(encode(tt.chunk))); err == nil {
				t.Error("want an error, but not")
			}
		})
		t.Run("package/"+tt.name, func(t *testing.T) {
			if err := parseMalformedTable(t, newTestTable(newTestPackage(encode(tt.chunk)))); err == nil {
				t.Error("want an error, but not")
			}
		})
	}
}

func TestNewTableFile_InvalidPackage(t *testing.T) {
	t.Run("truncated", func(t *testing.T) {
		chunk := encode(ResChunkHeader{Type: ResTablePackageType, HeaderSize: 8, Size: 8})
		if err := parseMalformedTable(t, newTestTable(chunk)); err == nil {
			t.Error("want an error, but not")
		}
	})

	// the offsets of TypeStrings and KeyStrings in the package header.
	for _, offset := range []int{268, 276} {
		pkg := newTestPackage()
		binary.LittleEndian.PutUint32(pkg[offset:], uint32(len(pkg)+1))
		if err := parseMalformedTable(t, newTestTable(pkg)); err == nil {
			t.Errorf("offset %d: want an error, but not", offset)
		}
	}
}

func TestMalformedCount(t *testing.T) {
	const count = 0x08000000
	const maxAlloc = 16 << 20

	stringPool := func(strings, styles uint32) []byte {
		return encode(ResStringPoolHeader{
			// The chunk size is also untrusted.
			Header:      ResChunkHeader{Type: ResStringPoolChunkType, HeaderSize: 28, Size: 0xFFFFFFFF},
			StringCount: strings,
			StyleCount:  styles,
		})
	}
	readPool := func(data []byte) error {
		// the size of the section is unknown in NewXMLFile.
		_, err := readStringPool(io.NewSectionReader(bytes.NewReader(data), 0, 1<<63-1))
		return err
	}
	tableType := encode(ResTableType{
		Header:     ResChunkHeader{Type: ResTableTypeType, HeaderSize: 56, Size: 56},
		EntryCount: count,
	})
	typeSpec := encode(ResTableTypeSpec{
		Header:     ResChunkHeader{Type: ResTableTypeSpecType, HeaderSize: 16, Size: 16},
		EntryCount: count,
	})

	tests := []struct {
		name string
		f    func() error
	}{
		{"string count", func() error { return readPool(stringPool(count, 0)) }},
		{"style count", func() error { return readPool(stringPool(0, count)) }},
		{"utf16 length", func() error {
			data := encode(uint16(0x8000|count>>16), uint16(0), uint16('a'))
			_, err := readUTF16(io.NewSectionReader(bytes.NewReader(data), 0, 1<<63-1))
			return err
		}},
		{"type entry count", func() error { return parseMalformedTable(t, newTestTable(newTestPackage(tableType))) }},
		{"type spec entry count", func() error { return parseMalformedTable(t, newTestTable(newTestPackage(typeSpec))) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			err := tt.f()
			runtime.ReadMemStats(&after)
			if err == nil {
				t.Error("want an error, but not")
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > maxAlloc {
				t.Errorf("too many allocations: %d bytes", n)
			}
		})
	}
}

func TestGetResource_StringReference(t *testing.T) {
	const id = ResID(0x7f010000)

	t.Run("valid", func(t *testing.T) {
		f, err := NewTableFile(bytes.NewReader(newTestTable(newTestStringPool(), newTestPackage(newTestStringType(0)))))
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.GetResource(id, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got != "a" {
			t.Errorf("got %v, want %q", got, "a")
		}
	})

	tests := []struct {
		name string
		ref  ResStringPoolRef
		data []byte
	}{
		{"out of range", 1, newTestTable(newTestStringPool(), newTestPackage(newTestStringType(1)))},
		{"nil reference", NilResStringPoolRef, newTestTable(newTestStringPool(), newTestPackage(newTestStringType(NilResStringPoolRef)))},
		{"no string pool", 0, newTestTable(newTestPackage(newTestStringType(0)))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := NewTableFile(bytes.NewReader(tt.data))
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.GetResource(id, nil)
			var refErr *InvalidReferenceError
			if !errors.As(err, &refErr) {
				t.Fatalf("got %v, want InvalidReferenceError", err)
			}
			if refErr.Ref != tt.ref {
				t.Errorf("got %v, want %v", refErr.Ref, tt.ref)
			}
		})
	}
}

// newOverlappedStringPool returns a UTF-8 string pool. The i-th string starts at i*step,
// and all of them share the same long data.
func newOverlappedStringPool(count, step int, size uint32) []byte {
	const length = 0x7070
	starts := make([]uint32, count)
	for i := range starts {
		starts[i] = uint32(i * step)
	}
	// Any even offset in the data is a valid header of a string.
	data := bytes.Repeat([]byte{0x80 | length>>8, length & 0xFF}, length/2+2+count*step/2)
	header := ResStringPoolHeader{
		Header:      ResChunkHeader{Type: ResStringPoolChunkType, HeaderSize: 28, Size: size},
		StringCount: uint32(count),
		Flags:       UTF8Flag,
		StringStart: uint32(28 + count*4),
	}
	if size == 0 {
		header.Header.Size = header.StringStart + uint32(len(data))
	}
	return encode(header, starts, data)
}

func TestReadStringPool_Amplification(t *testing.T) {
	const count = 2000
	const maxAlloc = 4 << 20
	read := func(data []byte) (*ResStringPool, uint64, error) {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		pool, err := readStringPool(io.NewSectionReader(bytes.NewReader(data), 0, 1<<63-1))
		runtime.ReadMemStats(&after)
		return pool, after.TotalAlloc - before.TotalAlloc, err
	}

	t.Run("same offset", func(t *testing.T) {
		// Sharing a string is valid.
		pool, n, err := read(newOverlappedStringPool(count, 0, 0))
		if err != nil {
			t.Fatal(err)
		}
		if len(pool.Strings) != count || pool.Strings[0] == "" || pool.Strings[0] != pool.Strings[count-1] {
			t.Error("unexpected strings")
		}
		if n > maxAlloc {
			t.Errorf("too many allocations: %d bytes", n)
		}
	})

	// The chunk size is also untrusted.
	for _, size := range []uint32{0, 0xFFFFFFFF} {
		_, n, err := read(newOverlappedStringPool(count, 2, size))
		if err == nil {
			t.Errorf("size %#x: want an error, but not", size)
		}
		if n > maxAlloc {
			t.Errorf("size %#x: too many allocations: %d bytes", size, n)
		}
	}
}

// newTestXML returns a binary XML. Its string pool has count references to the same string "aaa...".
func newTestXML(count, length int, chunks ...[]byte) []byte {
	starts := make([]uint32, count)
	start := uint32(28 + count*4)
	pool := encode(ResStringPoolHeader{
		Header:      ResChunkHeader{Type: ResStringPoolChunkType, HeaderSize: 28, Size: start + 4 + uint32(length)},
		StringCount: uint32(count),
		Flags:       UTF8Flag,
		StringStart: start,
	}, starts, []byte{
		0x80 | byte(length>>8), byte(length), 0x80 | byte(length>>8), byte(length),
	}, bytes.Repeat([]byte("a"), length))
	body := append(pool, bytes.Join(chunks, nil)...)
	return encode(ResChunkHeader{Type: ResXMLChunkType, HeaderSize: 8, Size: uint32(8 + len(body))}, body)
}

// newTestStartElement returns a start element that contains attrs attributes.
func newTestStartElement(attrs int, ext ResXMLTreeAttrExt) []byte {
	ext.NS = NilResStringPoolRef
	list := make([]ResXMLTreeAttribute, attrs)
	for i := range list {
		list[i].NS = NilResStringPoolRef
	}
	return encode(ResXMLTreeNode{
		Header: ResChunkHeader{Type: ResXMLStartElementType, HeaderSize: 16, Size: uint32(16 + 20 + 20*attrs)},
	}, ext, list)
}

func TestNewXMLFile_InvalidAttributes(t *testing.T) {
	tests := []struct {
		name    string
		ext     ResXMLTreeAttrExt
		wantErr bool
	}{
		{"valid", ResXMLTreeAttrExt{AttributeStart: 20, AttributeSize: 20, AttributeCount: 2}, false},
		{"no attributes", ResXMLTreeAttrExt{}, false},
		{"zero size", ResXMLTreeAttrExt{AttributeStart: 20, AttributeSize: 0, AttributeCount: 2}, true},
		{"too small size", ResXMLTreeAttrExt{AttributeStart: 20, AttributeSize: 19, AttributeCount: 2}, true},
		{"too many", ResXMLTreeAttrExt{AttributeStart: 20, AttributeSize: 20, AttributeCount: 3}, true},
		{"out of chunk", ResXMLTreeAttrExt{AttributeStart: 21, AttributeSize: 20, AttributeCount: 2}, true},
		{"overflow", ResXMLTreeAttrExt{AttributeStart: 0xFFFF, AttributeSize: 20, AttributeCount: 1}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The trailing element must not be read as attributes.
			data := newTestXML(1, 1, newTestStartElement(2, tt.ext), newTestStartElement(2, ResXMLTreeAttrExt{}))
			_, err := NewXMLFile(bytes.NewReader(data))
			if (err != nil) != tt.wantErr {
				t.Errorf("got %v, want error: %t", err, tt.wantErr)
			}
		})
	}
}

func TestNewXMLFile_Amplification(t *testing.T) {
	const count = 1000
	const length = 0x7000
	const maxAlloc = 32 << 20

	element := newTestStartElement(0, ResXMLTreeAttrExt{})
	var namespaces [][]byte
	for i := 0; i < count; i++ {
		namespaces = append(namespaces, encode(ResXMLTreeNode{
			Header: ResChunkHeader{Type: ResXMLStartNamespaceType, HeaderSize: 16, Size: 24},
		}, ResXMLTreeNamespaceExt{URI: ResStringPoolRef(i)}))
	}
	endElement := encode(ResXMLTreeNode{
		Header: ResChunkHeader{Type: ResXMLEndElementType, HeaderSize: 16, Size: 24},
	}, ResXMLTreeEndElementExt{NS: NilResStringPoolRef})

	tests := []struct {
		name string
		data []byte
	}{
		{"attributes", newTestXML(1, length, newTestStartElement(count, ResXMLTreeAttrExt{
			AttributeStart: 20, AttributeSize: 20, AttributeCount: count,
		}))},
		{"start elements", newTestXML(1, length, bytes.Repeat(element, count))},
		{"end elements", newTestXML(1, length, bytes.Repeat(endElement, count))},
		{"namespaces", newTestXML(count, length, append(namespaces, element)...)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := NewXMLFile(bytes.NewReader(tt.data))
			runtime.ReadMemStats(&after)
			if err == nil {
				t.Error("want an error, but not")
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > maxAlloc {
				t.Errorf("too many allocations: %d bytes", n)
			}
		})
	}
}
