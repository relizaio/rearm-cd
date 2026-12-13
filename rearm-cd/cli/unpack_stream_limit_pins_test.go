package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

// TPF-359 mutation round, T-7: the bound on the tar stream has to refuse, never
// to end the stream. The tar reader takes an end of the stream on a header
// boundary as the end of the archive, so a bound that ends it would accept a
// chart with files missing.

func TestAStreamOverItsLimitOnAHeaderBoundaryIsRefusedAndNotCutShort(t *testing.T) {
	const entries = 10
	var rawTar bytes.Buffer
	tw := tar.NewWriter(&rawTar)
	records := map[string]string{"comment": string(bytes.Repeat([]byte("x"), 64<<10))}
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: records}); err != nil {
		t.Fatal(err)
	}
	boundary := 0
	for _, name := range []string{"shop/a", "shop/b"} {
		if err := tw.Flush(); err != nil {
			t.Fatal(err)
		}
		boundary = rawTar.Len() // where the header of the last file starts
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0644, Size: 1, Format: tar.FormatUSTAR}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte("y")); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	limits(t, int64(boundary-(entries+2)*entryStreamSlack), entries)
	if got := maxStreamBytes(); got != int64(boundary) {
		t.Fatalf("the stream limit is %d, the test wants %d", got, boundary)
	}

	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	if _, err := gz.Write(rawTar.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	dir, d := storedIn(t, archive.Bytes())
	assertRefused(t, d.unpackChartArchive("shop"))
	if exists(dir + "shop") {
		t.Error("the chart directory is there")
	}
}

// A stream of up to its limit is passed on unchanged, with the end and the
// errors of the stream below. One over it ends in an error that is not an end,
// and the read that goes over hands out nothing: io.ReadFull drops the error of
// a read that fills its buffer.
func TestTheBoundedStreamPassesUpToItsLimitAndFailsBeyondIt(t *testing.T) {
	const content = "0123456789"
	for _, size := range []int64{int64(len(content)) + 1, int64(len(content))} {
		got, err := io.ReadAll(&boundedStream{r: bytes.NewReader([]byte(content)), n: size})
		if err != nil || string(got) != content {
			t.Errorf("a limit of %d: %q, %v", size, got, err)
		}
	}

	over := &boundedStream{r: bytes.NewReader([]byte(content)), n: int64(len(content)) - 1}
	head := make([]byte, len(content)-1)
	if _, err := io.ReadFull(over, head); err != nil {
		t.Fatalf("the bytes up to the limit: %v", err)
	}
	for i, which := range []string{"the read that goes over", "a read after it"} {
		k, err := over.Read(make([]byte, 4))
		if k != 0 || err == nil || errors.Is(err, io.EOF) {
			t.Errorf("%s (%d): %d bytes, error %v", which, i, k, err)
		}
	}

	failure := errors.New("the stream below failed")
	k, err := (&boundedStream{r: iotest.ErrReader(failure), n: 100}).Read(make([]byte, 4))
	if k != 0 || !errors.Is(err, failure) {
		t.Errorf("the error of the stream below: %d bytes, %v", k, err)
	}
}
