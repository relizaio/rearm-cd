package cli

// A rig for the tests of the download and the unpacking: archives are built
// in the test with archive/tar and compress/gzip, and a scripted helm pull
// writes the files a test names into the destination it was given.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

// tarEntry is one entry of a test archive.
type tarEntry struct {
	name     string
	body     string
	typeflag byte
	link     string
	mode     int64
}

func buildArchive(t testing.TB, entries ...tarEntry) []byte {
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		flag := e.typeflag
		if flag == 0 {
			flag = tar.TypeReg
			if strings.HasSuffix(e.name, "/") {
				flag = tar.TypeDir
			}
		}
		mode := e.mode
		if mode == 0 {
			mode = 0644
		}
		hdr := &tar.Header{Name: e.name, Typeflag: flag, Mode: mode, Linkname: e.link}
		if flag == tar.TypeXGlobalHeader {
			hdr = &tar.Header{Typeflag: flag, PAXRecords: map[string]string{"comment": "0123456789abcdef"}}
		}
		if flag == tar.TypeReg {
			hdr.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			fail(t, err)
		}
		if flag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				fail(t, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		fail(t, err)
	}
	if err := gz.Close(); err != nil {
		fail(t, err)
	}
	return raw.Bytes()
}

// goodArchive is a chart <chart>/ with a Chart.yaml and one template.
func goodArchive(t testing.TB, chart string) []byte {
	return buildArchive(t,
		tarEntry{name: chart + "/Chart.yaml", body: "apiVersion: v2\nname: " + chart + "\nversion: 1.2.3\nappVersion: 1.0.0\n"},
		tarEntry{name: chart + "/templates/", typeflag: tar.TypeDir},
		tarEntry{name: chart + "/templates/a.yaml", body: "kind: ConfigMap\n"},
	)
}

// fail stops the test, or panics when the archive is built outside a test.
func fail(t testing.TB, err error) {
	if t != nil {
		t.Helper()
		t.Fatal(err)
	}
	panic(err)
}
