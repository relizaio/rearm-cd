package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

// T-7 of the TPF-359 mutant tester: the records of extended (PAX) headers are
// read by the tar reader inside Next, where the unpacking cannot count them,
// so the stream the reader may read is bounded instead.

// tarWithRecords builds an archive of shop/Chart.yaml with one header that
// carries a record of the given size, as a per-file header or as global ones.
// It returns the tar bytes and the gzip of them.
func tarWithRecords(t *testing.T, global bool, headers int, record int) (rawTar []byte, archive []byte) {
	t.Helper()
	var tarBuf, gzBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	records := map[string]string{"comment": strings.Repeat("x", record)}
	if global {
		for i := 0; i < headers; i++ {
			if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: records}); err != nil {
				t.Fatal(err)
			}
		}
		records = nil
	}
	if err := tw.WriteHeader(&tar.Header{Name: "shop/Chart.yaml", Typeflag: tar.TypeReg, Mode: 0644, PAXRecords: records}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(&gzBuf)
	if _, err := gz.Write(tarBuf.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return tarBuf.Bytes(), gzBuf.Bytes()
}

func TestTheRecordsOfAPerFileHeaderCountTowardTheStreamLimit(t *testing.T) {
	limits(t, 4096, 3)
	_, raw := tarWithRecords(t, false, 1, 64<<10)
	dir, d := storedIn(t, raw)
	assertRefused(t, d.unpackChartArchive("shop"))
	if exists(dir + "shop") {
		t.Error("the chart directory is there")
	}
}

func TestTheRecordsOfGlobalHeadersCountTowardTheStreamLimit(t *testing.T) {
	limits(t, 4096, 3)
	_, raw := tarWithRecords(t, true, 2, 1<<19)
	_, d := storedIn(t, raw)
	assertRefused(t, d.unpackChartArchive("shop"))
}

// The stream may be exactly maxStreamBytes() long, not one byte more.
func TestTheStreamLimitIsExactAndNothingUnderItIsRefused(t *testing.T) {
	rawTar, archive := tarWithRecords(t, false, 1, 100<<10)
	size := int64(len(rawTar))
	const entries = 10
	unpackedFor := func(stream int64) int64 { return stream - int64(entries+2)*entryStreamSlack }

	limits(t, unpackedFor(size), entries)
	if got := maxStreamBytes(); got != size {
		t.Fatalf("the stream limit is %d, the test wants %d", got, size)
	}
	dir, d := storedIn(t, archive)
	if err := d.unpackChartArchive("shop"); err != nil {
		t.Fatalf("a stream of exactly the limit: %v", err)
	}
	if !exists(dir + "shop/Chart.yaml") {
		t.Error("the file is not unpacked")
	}

	limits(t, unpackedFor(size-1), entries)
	dir, d = storedIn(t, archive)
	assertRefused(t, d.unpackChartArchive("shop"))
	if exists(dir + "shop") {
		t.Error("the chart directory is there")
	}
}

// A chart with a long path and a header record of ordinary size is far under
// the limit of the default figures.
func TestAnArchiveWithAnOrdinaryHeaderRecordIsUnpackedUnderTheDefaultLimits(t *testing.T) {
	_, archive := tarWithRecords(t, false, 1, 2000)
	dir, d := storedIn(t, archive)
	if err := d.unpackChartArchive("shop"); err != nil {
		t.Fatal(err)
	}
	if !exists(dir + "shop/Chart.yaml") {
		t.Error("the file is not unpacked")
	}
}

func TestTheStreamLimitFollowsTheTwoLimitsAndTheSlackOfEveryEntry(t *testing.T) {
	limits(t, 1000, 7)
	if got, want := maxStreamBytes(), int64(1000+9*4096); got != want {
		t.Errorf("the stream limit is %d, want %d", got, want)
	}
}
