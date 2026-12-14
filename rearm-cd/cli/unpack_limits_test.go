/*
The MIT License (MIT)

Copyright (c) 2022-2023 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package cli

// TPF-359 mutation round: the limits of the unpacking and of the download at
// their real figures (32 MiB, 100 MiB, 512 bytes per entry, 10,000 entries),
// each from both sides, and each kind of header counted by itself.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
)

type zeroSource struct{}

func (zeroSource) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// bigEntry is one entry of a test archive: a regular file of size zero bytes,
// or another kind when kind is set.
type bigEntry struct {
	name string
	kind byte
	size int64
}

// bigArchive builds a gzip archive of the entries.
func bigArchive(t *testing.T, entries ...bigEntry) []byte {
	return levelArchive(t, gzip.BestSpeed, entries...)
}

func levelArchive(t *testing.T, level int, entries ...bigEntry) []byte {
	return paddedArchive(t, level, "", "", entries...)
}

// paddedArchive is levelArchive with a name and a comment in the gzip header,
// which add len+1 bytes each when they are not empty.
func paddedArchive(t *testing.T, level int, name, comment string, entries ...bigEntry) []byte {
	t.Helper()
	var raw bytes.Buffer
	gz, err := gzip.NewWriterLevel(&raw, level)
	if err != nil {
		t.Fatal(err)
	}
	gz.Name, gz.Comment = name, comment
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Typeflag: e.kind, Mode: 0644}
		switch e.kind {
		case 0:
			hdr.Typeflag = tar.TypeReg
			hdr.Size = e.size
		case tar.TypeXGlobalHeader:
			hdr = &tar.Header{Typeflag: e.kind, PAXRecords: map[string]string{"comment": "0123456789"}}
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag == tar.TypeReg {
			if _, err := io.CopyN(tw, zeroSource{}, e.size); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return raw.Bytes()
}

// archiveOfSize is a good archive of the chart shop of exactly size bytes: a
// Chart.yaml and a padding file, stored without compression, and the rest in
// the name and the comment of the gzip header.
func archiveOfSize(t *testing.T, size int) []byte {
	t.Helper()
	entries := func(pad int64) []bigEntry {
		return []bigEntry{{name: "shop/Chart.yaml", size: 20}, {name: "shop/pad", size: pad}}
	}
	pad := int64(size - 8192)
	for pad > 0 {
		short := size - len(levelArchive(t, gzip.NoCompression, entries(pad)...))
		if short >= 2 && short <= 1024 {
			name, comment := "", strings.Repeat("a", short-1)
			if short > 512 {
				comment = strings.Repeat("a", 511)
				name = strings.Repeat("b", short-512-1)
			}
			archive := paddedArchive(t, gzip.NoCompression, name, comment, entries(pad)...)
			if len(archive) != size {
				t.Fatalf("the archive has %d bytes, want %d", len(archive), size)
			}
			return archive
		}
		pad += int64(short) - 600
	}
	t.Fatalf("no archive of %d bytes", size)
	return nil
}

func refusedWithChartArchive(err error) bool {
	var ruleErr *RuleError
	return errors.As(err, &ruleErr) && ruleErr.Rule == RuleChartArchive
}

func TestTheDefaultLimitsAreTheStatedFigures(t *testing.T) {
	if maxArchiveBytes != 32*1024*1024 {
		t.Errorf("maxArchiveBytes is %d", maxArchiveBytes)
	}
	if maxUnpackedBytes != 100*1024*1024 {
		t.Errorf("maxUnpackedBytes is %d", maxUnpackedBytes)
	}
	if maxArchiveEntries != 10000 {
		t.Errorf("maxArchiveEntries is %d", maxArchiveEntries)
	}
	if entryHeaderBytes != 512 {
		t.Errorf("entryHeaderBytes is %d", entryHeaderBytes)
	}
	if maxValuesFileBytes != 32*1024*1024 {
		t.Errorf("maxValuesFileBytes is %d", maxValuesFileBytes)
	}
	if maxChartFileBytes != 4*1024*1024 {
		t.Errorf("maxChartFileBytes is %d", maxChartFileBytes)
	}
}

// The stored archive of 32 MiB less one byte, of 32 MiB and of one byte more.
func TestTheStoredArchiveIsUnpackedUpTo32MiBAndNotOneByteMore(t *testing.T) {
	const limit = 32 * 1024 * 1024
	for _, c := range []struct {
		size int
		ok   bool
	}{{limit - 1, true}, {limit, true}, {limit + 1, false}} {
		archive := archiveOfSize(t, c.size)
		dir, d := storedIn(t, archive)
		err := d.unpackChartArchive("shop")
		if c.ok && err != nil {
			t.Errorf("%d bytes: %v", c.size, err)
		}
		if c.ok && !exists(dir+"shop/Chart.yaml") {
			t.Errorf("%d bytes: not unpacked", c.size)
		}
		if !c.ok && !refusedWithChartArchive(err) {
			t.Errorf("%d bytes: the error is %v, want the rule CHART_ARCHIVE", c.size, err)
		}
		if !c.ok && exists(dir+"shop") {
			t.Errorf("%d bytes: a chart directory is there", c.size)
		}
	}
}

// What a pull left is looked at by its size: 32 MiB less one, 32 MiB, one more.
func TestAPulledArchiveIsKeptUpTo32MiBAndNotOneByteMore(t *testing.T) {
	const limit = 32 * 1024 * 1024
	for _, c := range []struct {
		size int64
		ok   bool
	}{{limit - 1, true}, {limit, true}, {limit + 1, false}} {
		_, d := storedIn(t, nil)
		if err := d.freshDownloadDir(); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(d.path+downloadDestination+"/Shop-1.2.3+b.tgz", 0); err == nil {
			t.Fatal("the file was there")
		}
		f, err := os.Create(d.path + downloadDestination + "/Shop-1.2.3+b.tgz")
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(c.size); err != nil {
			t.Fatal(err)
		}
		f.Close()
		name, err := d.checkDownload()
		if c.ok && (err != nil || name != "Shop-1.2.3+b.tgz") {
			t.Errorf("%d bytes: %q %v", c.size, name, err)
		}
		if !c.ok && !refusedWithChartArchive(err) {
			t.Errorf("%d bytes: the error is %v, want the rule CHART_ARCHIVE", c.size, err)
		}
	}
}

// 100 MiB of unpacked content, and 512 bytes for the header of every entry: a
// file of 100 MiB less 512 bytes is the largest chart, with its header.
func TestTheUnpackedSizeIs100MiBWithAHeaderOf512BytesPerEntry(t *testing.T) {
	const limit = 100 * 1024 * 1024
	for _, c := range []struct {
		size int64
		ok   bool
	}{{limit - 513, true}, {limit - 512, true}, {limit - 511, false}} {
		dir, d := storedIn(t, bigArchive(t, bigEntry{name: "shop/big", size: c.size}))
		err := d.unpackChartArchive("shop")
		if c.ok && (err != nil || !exists(dir+"shop/big")) {
			t.Errorf("a file of %d bytes: %v", c.size, err)
		}
		if !c.ok && !refusedWithChartArchive(err) {
			t.Errorf("a file of %d bytes: the error is %v, want the rule CHART_ARCHIVE", c.size, err)
		}
		if !c.ok && exists(dir+"shop") {
			t.Errorf("a file of %d bytes: a chart directory is there", c.size)
		}
	}
}

// The entries add up: two files of half the limit each, and the second one byte longer.
func TestTheUnpackedSizeAddsUpOverTheEntries(t *testing.T) {
	limits(t, 4096, 10000)
	for _, c := range []struct {
		second int64
		ok     bool
	}{{2048 - 512, true}, {2048 - 511, false}} {
		dir, d := storedIn(t, bigArchive(t, bigEntry{name: "shop/a", size: 2048 - 512}, bigEntry{name: "shop/b", size: c.second}))
		err := d.unpackChartArchive("shop")
		if c.ok && (err != nil || !exists(dir+"shop/b")) {
			t.Errorf("second file of %d: %v", c.second, err)
		}
		if !c.ok && !refusedWithChartArchive(err) {
			t.Errorf("second file of %d: the error is %v", c.second, err)
		}
		if !c.ok && exists(dir+"shop") {
			t.Errorf("second file of %d: a chart directory is there", c.second)
		}
	}
}

// Every kind of header counts 512 bytes by itself, also the ones that write nothing.
func TestEveryKindOfHeaderCounts512BytesTowardsTheLimit(t *testing.T) {
	kinds := map[string]func(i int) bigEntry{
		"a directory":     func(i int) bigEntry { return bigEntry{name: "shop/d" + strconv.Itoa(i) + "/", kind: tar.TypeDir} },
		"the dot entry":   func(i int) bigEntry { return bigEntry{name: "./", kind: tar.TypeDir} },
		"a global header": func(i int) bigEntry { return bigEntry{name: "pax_global_header", kind: tar.TypeXGlobalHeader} },
		"an empty file":   func(i int) bigEntry { return bigEntry{name: "shop/e" + strconv.Itoa(i)} },
	}
	for name, kind := range kinds {
		t.Run(name, func(t *testing.T) {
			limits(t, 2048, 10000)
			for n, ok := range map[int]bool{3: true, 4: true, 5: false} {
				entries := []bigEntry{{name: "shop/Chart.yaml"}}
				for i := 1; i < n; i++ {
					entries = append(entries, kind(i))
				}
				dir, d := storedIn(t, bigArchive(t, entries...))
				err := d.unpackChartArchive("shop")
				if ok && err != nil {
					t.Errorf("%d entries: %v", n, err)
				}
				if !ok && !refusedWithChartArchive(err) {
					t.Errorf("%d entries: the error is %v, want the rule CHART_ARCHIVE", n, err)
				}
				if !ok && exists(dir+"shop") {
					t.Errorf("%d entries: a chart directory is there", n)
				}
			}
		})
	}
}

// 10,000 entries are unpacked, 10,001 are not.
func TestAnArchiveOf10000EntriesIsUnpackedAndOf10001IsNot(t *testing.T) {
	for _, c := range []struct {
		n  int
		ok bool
	}{{10000, true}, {10001, false}} {
		entries := []bigEntry{{name: "shop/Chart.yaml"}}
		for i := 1; i < c.n; i++ {
			entries = append(entries, bigEntry{name: "shop/t/f" + strconv.Itoa(i)})
		}
		dir, d := storedIn(t, bigArchive(t, entries...))
		err := d.unpackChartArchive("shop")
		if c.ok && (err != nil || !exists(dir+"shop/t/f"+strconv.Itoa(c.n-1))) {
			t.Errorf("%d entries: %v", c.n, err)
		}
		if !c.ok && !refusedWithChartArchive(err) {
			t.Errorf("%d entries: the error is %v, want the rule CHART_ARCHIVE", c.n, err)
		}
		if !c.ok && exists(dir+"shop") {
			t.Errorf("%d entries: a chart directory is there", c.n)
		}
	}
}
