//go:build go1.18
// +build go1.18

package androidbinary

import (
	"bytes"
	"os"
	"testing"
)

func FuzzNewXMLFile(f *testing.F) {
	data, err := os.ReadFile("testdata/AndroidManifest.xml")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data)

	f.Fuzz(func(t *testing.T, data []byte) {
		_, err := NewXMLFile(bytes.NewReader(data))
		if err != nil {
			t.Skip(err)
		}
	})
}

func FuzzNewTableFile(f *testing.F) {
	data, err := os.ReadFile("testdata/resources.arsc")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data)
	f.Add(newTestTable(newTestStringPool(), newTestPackage(newTestStringType(0))))

	f.Fuzz(func(t *testing.T, data []byte) {
		table, err := NewTableFile(bytes.NewReader(data))
		if err != nil {
			t.Skip(err)
		}
		for id, p := range table.tablePackages {
			for _, typ := range p.TableTypes {
				for i := range typ.Entries {
					// it may return an error, but must not panic.
					_, _ = table.GetResource(ResID(id<<24|uint32(typ.Header.ID)<<16|uint32(i&0xFFFF)), nil)
				}
			}
		}
	})
}
