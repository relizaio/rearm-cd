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

// The rig of the chart steps for tests in the package. The digests a test
// gives an entry are computed here with the standard library, never with the
// agent's own digest function; the expected values of the tests of the design
// (T-4000 to T-4078) are written out in those tests.

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fixtureDir is the directory of the fixture charts, taken before any test
// changes the working directory.
var fixtureDir, _ = filepath.Abs("testdata")

// fixtureArchive is the bytes of a fixture chart of testdata/.
func fixtureArchive(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixtureDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// sha256Hex is the SHA-256 of the bytes, computed by the test.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// uncheckedDigests builds the digests of an entry from pairs of algorithm (in
// the agent's spelling) and value, without the rules.
func uncheckedDigests(pairs ...string) Digests {
	var ds Digests
	for i := 0; i+1 < len(pairs); i += 2 {
		ds.kept = append(ds.kept, uncheckedDigest(pairs[i], pairs[i+1]))
	}
	return ds
}

// withDigestOf gives a deployment the SHA-256 of the bytes as its one digest,
// also as the hash the hub is asked with.
func withDigestOf(rd *RearmDeployment, data []byte) *RearmDeployment {
	rd.ArtHash = uncheckedDigest("sha256", sha256Hex(data))
	rd.Digests = uncheckedDigests("sha256", sha256Hex(data))
	return rd
}

// unpackChartArchive unpacks the stored archive <chart>.tgz into the chart
// directory as the chart step does for an archive that matched: compared
// (with its own SHA-256, so it matches), unpacked beside and swapped in. A
// refusal leaves the chart directory as it was and gives CHART_ARCHIVE.
func (d *deploymentDir) unpackChartArchive(chart string) error {
	data, err := d.readArchive(chart + ".tgz")
	if err != nil {
		return err
	}
	archive, err := compareArchive(data, uncheckedDigests("sha256", sha256Hex(data)))
	if err != nil {
		return err
	}
	m, err := d.unpackChart(archive, chart)
	if err != nil {
		return err
	}
	return d.swapChart(archive, chart, m)
}

// downloadHelmChart is the download of the chart step without its log line.
func downloadHelmChart(path string, rd *RearmDeployment, pa *RegistryCredentials, hri HelmRepoInfo) error {
	d, err := openDeployment(path)
	if err != nil {
		return err
	}
	defer d.Close()
	_, err = d.downloadChart(rd, pa, hri, rd.ArtUri.Part().String())
	return err
}

// resetChartState forgets what this process unpacked and which pulls it
// refused, and puts the clock of the ten-minute limit back.
func resetChartState() {
	chartMu.Lock()
	chartStates = map[string]chartState{}
	refusedPulls = map[string]refusedPull{}
	chartClock = time.Now
	chartMu.Unlock()
}

// chartDirectoryUsable tells whether this process unpacked the chart
// directory and it still holds what was unpacked: what the chart step leaves
// in place without unpacking again.
func (d *deploymentDir) chartDirectoryUsable(chart string) bool {
	s, ok := d.chartStateOf(chart)
	return ok && d.chartDirectoryMatches(chart, s.manifest)
}

// ChartDirectoryUsable is chartDirectoryUsable for a deployment directory.
func ChartDirectoryUsable(groupPath string, rd *RearmDeployment) bool {
	d, err := openDeployment(groupPath)
	if err != nil {
		return false
	}
	defer d.Close()
	return d.chartDirectoryUsable(rd.ArtUri.Part().String())
}

// markChartUnpacked records the chart directory as it now is as what this
// process unpacked, as if it had unpacked it.
func (d *deploymentDir) markChartUnpacked(chart string) {
	m := newChartManifest()
	sub, err := d.root.OpenRoot(chart)
	if err != nil {
		return
	}
	defer sub.Close()
	fs.WalkDir(sub.FS(), ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		full := chart
		if p != "." {
			full = chart + "/" + p
		}
		if e.IsDir() {
			m.dirs[full] = true
			return nil
		}
		if data, err := fs.ReadFile(sub.FS(), p); err == nil && e.Type().IsRegular() {
			m.files[full] = sha256Hex(data)
		}
		return nil
	})
	d.rememberChart(chart, chartState{manifest: m})
}
