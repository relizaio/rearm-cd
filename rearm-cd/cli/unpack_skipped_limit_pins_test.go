package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

// T-4 of the TPF-359 mutant tester: the skip branch refuses on its own. No
// later entry looks at the counter after a skipped entry that is the last one
// of the archive: header 512 + a file of 0 bytes, header 512 + data 100: 1124.
func TestASkippedEntryThatIsTheLastOneIsRefusedOverTheUnpackedLimit(t *testing.T) {
	entries := []tarEntry{{name: "shop/Chart.yaml"}, {name: ".", body: strings.Repeat("x", 100)}}
	limits(t, 1124, 10000)
	dir, d := storedIn(t, buildArchive(t, entries...))
	if err := d.unpackChartArchive("shop"); err != nil {
		t.Fatalf("at the limit: %v", err)
	}
	if !exists(dir + "shop/Chart.yaml") {
		t.Error("the file is not unpacked")
	}
	limits(t, 1123, 10000)
	dir, d = storedIn(t, buildArchive(t, entries...))
	assertRefused(t, d.unpackChartArchive("shop"))
	if exists(dir + "shop") {
		t.Error("the chart directory is there")
	}
}

// A directory has no data in the archive, whatever its size field says, so a
// skipped directory entry counts its header only.
func TestTheSizeFieldOfASkippedDirectoryEntryIsNotCounted(t *testing.T) {
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	tw := tar.NewWriter(gz)
	for _, hdr := range []*tar.Header{
		{Name: "./", Typeflag: tar.TypeDir, Mode: 0755, Size: 1 << 20},
		{Name: "shop/Chart.yaml", Typeflag: tar.TypeReg, Mode: 0644},
	} {
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	limits(t, 4096, 10000)
	dir, d := storedIn(t, raw.Bytes())
	if err := d.unpackChartArchive("shop"); err != nil {
		t.Fatalf("a directory entry with a size field: %v", err)
	}
	if !exists(dir + "shop/Chart.yaml") {
		t.Error("the file is not unpacked")
	}
}
