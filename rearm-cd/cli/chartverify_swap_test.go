/*
The MIT License (MIT)

Copyright (c) 2022-2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package cli

// TPF-343 child 1, mutation round: the swap of the unpacked chart into the
// chart directory (what fails, what is known afterwards), the work directory
// the unpacking starts from, an archive that has no entry, the step for a
// deployment directory that cannot be opened, and the chart name the download
// stores under.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func checkedOf(t *testing.T, data []byte) checkedArchive {
	t.Helper()
	archive, err := compareArchive(data, uncheckedDigests("sha256", sha256Hex(data)))
	if err != nil {
		t.Fatal(err)
	}
	return archive
}

// A swap whose rename fails (nothing is unpacked beside) is an error, the old
// chart directory is gone, nothing is remembered of it, and no work directory
// is left; the control is the swap of the same unpacking.
func TestASwapThatCannotRenameIsAnErrorAndForgetsWhatWasKnown(t *testing.T) {
	data := positionArchive(t)
	const chart = "Caf\u00e9-Shop.v2"
	dir, d := storedIn(t, data)
	archive := checkedOf(t, data)
	m, err := d.unpackChart(archive, chart)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.swapChart(archive, chart, m); err != nil {
		t.Fatal(err)
	}
	if s, ok := d.chartStateOf(chart); !ok || s.archiveSha256 != sha256Hex(data) || len(s.manifest.files) != len(m.files) {
		t.Fatalf("after a good swap: %v %+v", ok, s)
	}
	if _, err := os.Lstat(dir + ".unpack"); err == nil {
		t.Error(".unpack is there after a good swap")
	}
	if m, err = d.unpackChart(archive, chart); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir + ".unpack/" + chart); err != nil {
		t.Fatal(err)
	}
	if err := d.swapChart(archive, chart, m); err == nil {
		t.Error("a swap without anything unpacked beside succeeded")
	}
	if s, ok := d.chartStateOf(chart); ok {
		t.Errorf("the state of the chart that is gone is still known: %+v", s)
	}
	if _, err := os.Lstat(dir + chart); err == nil {
		t.Error("the old chart directory is still there")
	}
	if _, err := os.Lstat(dir + ".unpack"); err == nil {
		t.Error(".unpack is still there")
	}
}

// The unpacking starts from an empty work directory of mode 0700: what an
// earlier pass left in it (a file, a directory with files, a link to a
// directory outside, a link to a file) is gone and the unpacking succeeds.
func TestTheUnpackingStartsFromAnEmptyWorkDirectoryOfMode0700(t *testing.T) {
	outside := t.TempDir()
	mustWrite(t, outside+"/precious.txt", "keep")
	for name, leave := range map[string]func(t *testing.T, dir string){
		"a file": func(t *testing.T, dir string) { mustWrite(t, dir+".unpack", "x") },
		"a directory with files": func(t *testing.T, dir string) {
			if err := os.MkdirAll(dir+".unpack/shop/templates", 0700); err != nil {
				t.Fatal(err)
			}
			mustWrite(t, dir+".unpack/shop/templates/old.yaml", "old")
			mustWrite(t, dir+".unpack/leftover", "old")
		},
		"a link to a directory outside": func(t *testing.T, dir string) {
			if err := os.Symlink(outside, dir+".unpack"); err != nil {
				t.Fatal(err)
			}
		},
		"a link to a file outside": func(t *testing.T, dir string) {
			if err := os.Symlink(outside+"/precious.txt", dir+".unpack"); err != nil {
				t.Fatal(err)
			}
		},
		"nothing": func(t *testing.T, dir string) {},
	} {
		t.Run(name, func(t *testing.T) {
			data := goodArchive(t, "shop")
			dir, d := storedIn(t, data)
			leave(t, dir)
			if _, err := d.unpackChart(checkedOf(t, data), "shop"); err != nil {
				t.Fatalf("the unpacking failed: %v", err)
			}
			info, err := os.Lstat(dir + ".unpack")
			if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
				t.Errorf(".unpack: %v %v, want a directory of 0700", info, err)
			}
			names, _ := filepath.Glob(dir + ".unpack/*")
			if len(names) != 1 || names[0] != dir+".unpack/shop" {
				t.Errorf(".unpack holds %v", names)
			}
			if got := readFile(t, outside+"/precious.txt"); got != "keep" {
				t.Errorf("the file outside is %q", got)
			}
		})
	}
}

// An archive that has no entry (or only a global header) makes the empty chart
// directory; it is the directory that was unpacked, so it is kept with the
// file the agent writes at its top, as the chart of any other archive is.
func TestAChartDirectoryOfAnArchiveWithoutEntriesIsKeptLikeAnyOther(t *testing.T) {
	for name, entries := range map[string][]tarEntry{
		"no entry":           nil,
		"a global header":    {{name: "pax_global_header", typeflag: 'g'}},
		"the root directory": {{name: "./", typeflag: '5'}},
	} {
		t.Run(name, func(t *testing.T) {
			data := buildArchive(t, entries...)
			dir, d := storedIn(t, data)
			archive := checkedOf(t, data)
			if err := d.ensureChartDirectory(archive, "shop"); err != nil {
				t.Fatal(err)
			}
			mustWrite(t, dir+"shop/"+CustomValuesFile, "replicaCount: 2\n")
			if err := d.ensureChartDirectory(archive, "shop"); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, dir+"shop/"+CustomValuesFile); got != "replicaCount: 2\n" {
				t.Errorf("the chart directory was unpacked again: %q", got)
			}
		})
	}
}

// A deployment directory that cannot be opened (a link, a file, missing) is an
// error of the step, and no chart is changed, refused or put in place.
func TestTheStepForADirectoryThatCannotBeOpenedIsAnUnchangedErrorNotAChange(t *testing.T) {
	for name, make := range map[string]func(t *testing.T){
		"a link": func(t *testing.T) {
			os.RemoveAll(goldenDir)
			if err := os.MkdirAll("elsewhere", 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("../../elsewhere", goldenDir[:len(goldenDir)-1]); err != nil {
				t.Fatal(err)
			}
		},
		"a file":  func(t *testing.T) { os.RemoveAll(goldenDir); mustWrite(t, goldenDir[:len(goldenDir)-1], "x") },
		"missing": func(t *testing.T) { os.RemoveAll(goldenDir) },
	} {
		t.Run(name, func(t *testing.T) {
			inGoldenDirectory(t)
			t.Cleanup(resetChartState)
			make(t)
			r := pullLeaving(t, fixtureArchive(t, firstFixture), nil)
			outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256))
			if outcome != ChartUnchanged || err == nil {
				t.Errorf("the step gave %v and %v, want ChartUnchanged and an error", outcome, err)
			}
			if pullsOf(r) != 0 {
				t.Errorf("%d pulls", pullsOf(r))
			}
		})
	}
}

// DownloadHelmChart stores the chart under the name of the chart address of
// the entry, whatever chart name the repository information of the call holds.
func TestTheDownloadStoresTheChartUnderTheNameOfTheEntryNotOfTheRepositoryInformation(t *testing.T) {
	inGoldenDirectory(t)
	t.Cleanup(resetChartState)
	pullLeaving(t, fixtureArchive(t, firstFixture), nil)
	rd := fixtureDeployment("1.2.3", "sha256", firstSha256)
	info := GetHelmRepoInfoFromDeployment(rd)
	info.ChartName = "Other-Chart.v9"
	if err := DownloadHelmChart(goldenDir, rd, &RegistryCredentials{Type: "NOCREDS"}, info); err != nil {
		t.Fatal(err)
	}
	if got := archivesOf(t); len(got) != 1 || got[0] != "shop.tgz" {
		t.Errorf("the archives are %v", got)
	}
	if _, err := os.Lstat(goldenDir + "shop/Chart.yaml"); err != nil {
		t.Errorf("no chart directory of the entry: %v", err)
	}
	if _, err := os.Lstat(goldenDir + "Other-Chart.v9"); err == nil {
		t.Error("a directory of the other name was made")
	}
}

// The unpacking reads the checked bytes to their very end: of an archive whose
// tar stream has no end marker (it is read to the end of the gzip stream, which
// ends with its checksum) the last byte is needed, and an archive of which one
// byte less is given is refused.
func TestTheUnpackingReadsTheCheckedBytesToTheEndOfTheirGzipStream(t *testing.T) {
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	tw := tar.NewWriter(gz)
	for _, e := range []struct{ name, body string }{{"shop/Chart.yaml", "apiVersion: v2\nname: shop\n"}, {"shop/values.yaml", "replicaCount: 1\n"}} {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0644, Size: int64(len(e.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	data := raw.Bytes()
	_, d := storedIn(t, data)
	m, err := d.unpackChart(checkedOf(t, data), "shop")
	if err != nil || len(m.files) != 2 {
		t.Fatalf("the archive without an end marker: %v, %d files", err, len(m.files))
	}
	short := data[:len(data)-1]
	_, d = storedIn(t, short)
	if _, err := d.unpackChart(checkedOf(t, short), "shop"); RuleOfRefusal(err) != RuleChartArchive {
		t.Errorf("the archive of which the last byte is gone: %v", err)
	}
}
