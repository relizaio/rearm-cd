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

// TPF-343 child 1, mutation round: the stored archive (which file counts, its
// size at 32 MiB less one, 32 MiB and one more, a link), the memory of what
// this process unpacked and of the pulls it refused (per deployment, per
// chart, per list of digests and version), and the pull of an empty file.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func pullsOf(r *recorder) int {
	n := 0
	for _, c := range r.lists() {
		if c.Program == HelmApp && len(c.Args) > 0 && c.Args[0] == "pull" {
			n++
		}
	}
	return n
}

// A stored archive of 32 MiB less one byte, of 32 MiB and of one byte more:
// the first two are compared and used, with no pull; the third is no stored
// archive at all, so the chart is pulled. The entry names the digest of the
// big archive and of the small fixture, so that either can match.
func TestTheStoredArchiveOfTheChartStepIsUsedUpTo32MiBAndNotOneByteMore(t *testing.T) {
	const limit = 32 * 1024 * 1024
	for _, c := range []struct {
		size  int
		pulls int
	}{{limit - 1, 0}, {limit, 0}, {limit + 1, 1}} {
		t.Run(fmt.Sprint(c.size), func(t *testing.T) {
			inGoldenDirectory(t)
			archive := archiveOfSize(t, c.size)
			putBytes(t, goldenDir+"shop.tgz", archive)
			writeFile(t, goldenDir+LastVersionFile, "1.2.3\n")
			r := pullLeaving(t, fixtureArchive(t, firstFixture), nil)
			rd := fixtureDeployment("1.2.3", "sha256", sha256Hex(archive), "sha256", firstSha256)
			outcome, err := chartStep(rd)
			if err != nil || outcome != ChartUnchanged {
				t.Fatalf("%v %v", outcome, err)
			}
			if got := pullsOf(r); got != c.pulls {
				t.Errorf("%d pulls, want %d", got, c.pulls)
			}
			if c.pulls == 0 {
				if _, err := os.Stat(goldenDir + "shop/pad"); err != nil {
					t.Errorf("the stored archive was not unpacked: %v", err)
				}
				return
			}
			if got := chartTree(t); !reflect.DeepEqual(got, fixtureChart) {
				t.Errorf("the chart directory holds %v", got)
			}
			if got := sha256Hex([]byte(readFile(t, goldenDir+"shop.tgz"))); got != firstSha256 {
				t.Errorf("the stored archive has the sha256 %s", got)
			}
		})
	}
}

// Only a deployment directory with exactly one archive has a stored archive,
// whichever of the names holds the right bytes; a name that begins with a dot
// is no archive; a link, and a directory with the name of an archive, are none.
func TestOnlyTheOneRegularArchiveOfADirectoryIsTheStoredArchive(t *testing.T) {
	good, junk := fixtureArchive(t, firstFixture), []byte("not an archive")
	for _, c := range []struct {
		name  string
		setup func(t *testing.T)
		pulls int
	}{
		{"the first of two", func(t *testing.T) { putBytes(t, goldenDir+"a.tgz", good); putBytes(t, goldenDir+"b.tgz", junk) }, 1},
		{"the second of two", func(t *testing.T) { putBytes(t, goldenDir+"a.tgz", junk); putBytes(t, goldenDir+"b.tgz", good) }, 1},
		{"the first of three", func(t *testing.T) {
			putBytes(t, goldenDir+"a.tgz", good)
			putBytes(t, goldenDir+"b.tgz", junk)
			putBytes(t, goldenDir+"c.tgz", junk)
		}, 1},
		{"one and a dot name", func(t *testing.T) { putBytes(t, goldenDir+"shop.tgz", good); putBytes(t, goldenDir+".other.tgz", junk) }, 0},
		{"one and a directory of an archive's name", func(t *testing.T) {
			putBytes(t, goldenDir+"a.tgz", good)
			if err := os.Mkdir(goldenDir+"b.tgz", 0700); err != nil {
				t.Fatal(err)
			}
		}, 1},
		{"a link to the right bytes", func(t *testing.T) {
			outside := filepath.Join(t.TempDir(), "outside.tgz")
			putBytes(t, outside, good)
			if err := os.Symlink(outside, goldenDir+"shop.tgz"); err != nil {
				t.Fatal(err)
			}
		}, 1},
		{"a link inside the directory", func(t *testing.T) {
			putBytes(t, goldenDir+"real.tgz.bak", good)
			if err := os.Symlink("real.tgz.bak", goldenDir+"shop.tgz"); err != nil {
				t.Fatal(err)
			}
		}, 1},
		{"one regular archive", func(t *testing.T) { putBytes(t, goldenDir+"shop-1.2.3.tgz", good) }, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			inGoldenDirectory(t)
			c.setup(t)
			writeFile(t, goldenDir+LastVersionFile, "1.2.3\n")
			r := pullLeaving(t, good, nil)
			outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256))
			if err != nil || outcome != ChartUnchanged {
				t.Fatalf("%v %v", outcome, err)
			}
			if got := pullsOf(r); got != c.pulls {
				t.Errorf("%d pulls, want %d", got, c.pulls)
			}
			if got := chartTree(t); !reflect.DeepEqual(got, fixtureChart) {
				t.Errorf("the chart directory holds %v", got)
			}
			if c.pulls == 1 {
				if got := archivesOf(t); !reflect.DeepEqual(got, []string{"shop.tgz"}) {
					t.Errorf("the archives are %v", got)
				}
				if info, err := os.Lstat(goldenDir + "shop.tgz"); err != nil || !info.Mode().IsRegular() {
					t.Errorf("shop.tgz: %v %v", info, err)
				}
			}
		})
	}
}

// The memory of what this process unpacked is one entry for each deployment
// and each chart.
func TestWhatTheProcessUnpackedIsRememberedPerDeploymentAndPerChart(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	var dirs []*deploymentDir
	for _, name := range []string{"ns-a---shop", "ns-b---shop"} {
		path := "workspace/" + name + "/"
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		d, err := openDeployment(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		dirs = append(dirs, d)
	}
	states := map[string]chartState{}
	for _, d := range dirs {
		for _, chart := range []string{"shop", "shop2"} {
			s := chartState{archiveSha256: sha256Hex([]byte(d.path + chart))}
			states[d.path+chart] = s
			d.rememberChart(chart, s)
		}
	}
	for _, d := range dirs {
		for _, chart := range []string{"shop", "shop2"} {
			if got, ok := d.chartStateOf(chart); !ok || got.archiveSha256 != states[d.path+chart].archiveSha256 {
				t.Errorf("%s %s: %v %v", d.path, chart, got, ok)
			}
		}
	}
	dirs[0].forgetChart("shop")
	for _, c := range []struct {
		d     *deploymentDir
		chart string
		known bool
	}{{dirs[0], "shop", false}, {dirs[0], "shop2", true}, {dirs[1], "shop", true}, {dirs[1], "shop2", true}} {
		if _, ok := c.d.chartStateOf(c.chart); ok != c.known {
			t.Errorf("after forgetting shop of %s: %s %s known %v", dirs[0].path, c.d.path, c.chart, ok)
		}
	}
}

// A pulled archive that was refused is remembered per deployment and chart, and
// forgotten after a pull that was accepted.
func TestARefusedPullIsRememberedPerDeploymentAndPerChartAndForgottenAfterAGoodOne(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	chartClock = func() time.Time { return now }
	t.Cleanup(resetChartState)
	var dirs []*deploymentDir
	for _, name := range []string{"ns-a---shop", "ns-b---shop"} {
		path := "workspace/" + name + "/"
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		d, err := openDeployment(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		dirs = append(dirs, d)
	}
	rd := fixtureDeployment("1.2.3", "sha256", otherSha256)
	boom := errors.New("refused here")
	dirs[0].rememberRefusedPull("shop", rd, boom)
	for _, c := range []struct {
		d     *deploymentDir
		chart string
		held  bool
	}{{dirs[0], "shop", true}, {dirs[0], "shop2", false}, {dirs[1], "shop", false}, {dirs[1], "shop2", false}} {
		got, held := c.d.heldRefusal(c.chart, rd)
		if held != c.held || (held && got != boom) {
			t.Errorf("%s %s: held %v %v", c.d.path, c.chart, held, got)
		}
	}
	dirs[1].forgetRefusedPull("shop")
	if _, held := dirs[0].heldRefusal("shop", rd); !held {
		t.Error("forgetting the refusal of another deployment forgot this one")
	}
	dirs[0].forgetRefusedPull("shop2")
	if _, held := dirs[0].heldRefusal("shop", rd); !held {
		t.Error("forgetting the refusal of another chart forgot this one")
	}
	dirs[0].forgetRefusedPull("shop")
	if _, held := dirs[0].heldRefusal("shop", rd); held {
		t.Error("a forgotten refusal is held")
	}
}

// One refusal, then the same entry a minute later with the digests and
// version as they were, or with one thing changed: only a change of the list
// at ANY position, of the version, ends the hold; the same digests in other
// letters do not.
func TestARefusedPullIsHeldUntilAnyDigestOfTheListOrTheVersionChanges(t *testing.T) {
	for _, n := range []int{1, 2, 3, 4, 5, 6, 10, 16} {
		var base []string
		for j := 1; j <= n; j++ {
			base = append(base, "sha256", sha256Hex([]byte(fmt.Sprint("some other chart ", j))))
		}
		type variant struct {
			name    string
			version string
			pairs   []string
			pulls   int
		}
		variants := []variant{
			{"the same", "1.2.3", base, 1},
			{"the same in capitals", "1.2.3", upperAll(base), 1},
			{"another version", "1.2.4", base, 2},
		}
		for k := 1; k <= n; k++ {
			changed := append([]string(nil), base...)
			changed[2*(k-1)+1] = sha256Hex([]byte(fmt.Sprint("a changed digest ", k)))
			variants = append(variants, variant{fmt.Sprintf("digest %d of %d changed", k, n), "1.2.3", changed, 2})
		}
		for _, v := range variants {
			t.Run(fmt.Sprintf("n=%d %s", n, v.name), func(t *testing.T) {
				inGoldenDirectory(t)
				now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
				chartClock = func() time.Time { return now }
				t.Cleanup(resetChartState)
				r := pullLeaving(t, fixtureArchive(t, firstFixture), nil)
				first, err := chartStep(fixtureDeployment("1.2.3", base...))
				var mismatch *digestMismatchError
				if first != ChartRefused || !errors.As(err, &mismatch) || pullsOf(r) != 1 {
					t.Fatalf("the first pass: %v %v %d", first, err, pullsOf(r))
				}
				now = now.Add(time.Minute)
				outcome, again := chartStep(fixtureDeployment(v.version, v.pairs...))
				if outcome != ChartRefused || !errors.As(again, &mismatch) {
					t.Errorf("the second pass: %v %v", outcome, again)
				}
				if got := pullsOf(r); got != v.pulls {
					t.Errorf("%d pulls, want %d", got, v.pulls)
				}
				if v.pulls == 1 && again != err {
					t.Errorf("the held refusal is another error: %v and %v", err, again)
				}
			})
		}
	}
}

func upperAll(pairs []string) []string {
	out := append([]string(nil), pairs...)
	for i := 1; i < len(out); i += 2 {
		out[i] = strings.ToUpper(out[i])
	}
	return out
}

// A refusal, then an accepted pull for other digests, then the refused
// digests again: the refusal of the first time is not held any more.
func TestARefusalIsNotHeldAfterAGoodPullForOtherDigests(t *testing.T) {
	inGoldenDirectory(t)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	chartClock = func() time.Time { return now }
	t.Cleanup(resetChartState)
	r := pullLeaving(t, fixtureArchive(t, firstFixture), nil)
	if outcome, _ := chartStep(fixtureDeployment("1.2.3", "sha256", otherSha256)); outcome != ChartRefused || pullsOf(r) != 1 {
		t.Fatalf("the first pass: %v %d", outcome, pullsOf(r))
	}
	now = now.Add(time.Minute)
	if outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256)); outcome != ChartChanged || err != nil || pullsOf(r) != 2 {
		t.Fatalf("the good pass: %v %v %d", outcome, err, pullsOf(r))
	}
	// The stored archive is replaced by another one, so a pull is due again.
	putBytes(t, goldenDir+"shop.tgz", []byte("changed on the volume"))
	now = now.Add(time.Minute)
	if outcome, _ := chartStep(fixtureDeployment("1.2.3", "sha256", otherSha256)); outcome != ChartRefused || pullsOf(r) != 3 {
		t.Errorf("the refused digests again: %v %d pulls", outcome, pullsOf(r))
	}
}

// An empty file is no archive: its SHA-256 can be named (the published value
// for the empty input), the comparison matches, and the unpacking refuses it.
// Nothing is stored and the refusal is held like any pulled refusal.
func TestAnEmptyPulledFileWhoseDigestMatchesIsRefusedByTheUnpackingAndHeld(t *testing.T) {
	inGoldenDirectory(t)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	chartClock = func() time.Time { return now }
	t.Cleanup(resetChartState)
	r := pullLeaving(t, []byte{}, nil)
	rd := fixtureDeployment("1.2.3", "sha256", strings.ToUpper(emptySha256))
	outcome, err := chartStep(rd)
	if outcome != ChartUnchanged || RuleOfRefusal(err) != RuleChartArchive || pullsOf(r) != 1 {
		t.Fatalf("%v %v %d", outcome, err, pullsOf(r))
	}
	if strings.Contains(err.Error(), "gzip") || strings.Contains(err.Error(), "EOF") {
		t.Errorf("the refusal carries the text of the archive: %v", err)
	}
	if got := archivesOf(t); len(got) != 0 {
		t.Errorf("the archives are %v", got)
	}
	for _, name := range []string{"shop", LastVersionFile} {
		if _, err := os.Lstat(goldenDir + name); err == nil {
			t.Errorf("%s is there", name)
		}
	}
	assertNoWorkDirectories(t)
	now = now.Add(time.Minute)
	if _, again := chartStep(rd); RuleOfRefusal(again) != RuleChartArchive || pullsOf(r) != 1 {
		t.Errorf("a minute later: %v, %d pulls", again, pullsOf(r))
	}
}

// The chart directory the process unpacked is left alone on the next pass
// whatever algorithm of the entry matched; it is unpacked again when the
// archive is another one even if the directory still holds what the first
// archive made; and when the archive is the same but the directory changed.
func TestAChartDirectoryIsKeptWhileArchiveAndDirectoryAreWhatWasUnpacked(t *testing.T) {
	data := fixtureArchive(t, firstFixture)
	other := fixtureArchive(t, otherFixture)
	for _, alg := range []string{"sha256", "sha384", "sha512"} {
		t.Run("kept with "+alg, func(t *testing.T) {
			inGoldenDirectory(t)
			r := pullLeaving(t, data, nil)
			rd := fixtureDeployment("1.2.3", alg, stdDigest(alg, data))
			if outcome, err := chartStep(rd); outcome != ChartChanged || err != nil || pullsOf(r) != 1 {
				t.Fatalf("%v %v %d", outcome, err, pullsOf(r))
			}
			old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
			for _, f := range []string{"shop/Chart.yaml", "shop/values.yaml", "shop/templates/configmap.yaml"} {
				if err := os.Chtimes(goldenDir+f, old, old); err != nil {
					t.Fatal(err)
				}
			}
			if outcome, err := chartStep(rd); outcome != ChartUnchanged || err != nil || pullsOf(r) != 1 {
				t.Fatalf("%v %v %d", outcome, err, pullsOf(r))
			}
			for _, f := range []string{"shop/Chart.yaml", "shop/values.yaml", "shop/templates/configmap.yaml"} {
				if info, err := os.Stat(goldenDir + f); err != nil || !info.ModTime().Equal(old) {
					t.Errorf("%s was written again", f)
				}
			}
		})
	}
	t.Run("another archive, the directory still as the first made it", func(t *testing.T) {
		inGoldenDirectory(t)
		r := pullLeaving(t, data, nil)
		if outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256)); outcome != ChartChanged || err != nil {
			t.Fatalf("%v %v", outcome, err)
		}
		// The stored archive is replaced by other bytes, which the entry now names.
		putBytes(t, goldenDir+"shop.tgz", other)
		outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", otherSha256))
		if outcome != ChartUnchanged || err != nil || pullsOf(r) != 1 {
			t.Fatalf("%v %v %d", outcome, err, pullsOf(r))
		}
		if got := readFile(t, goldenDir+"shop/templates/configmap.yaml"); got != otherTemplate {
			t.Errorf("the template holds %q", got)
		}
	})
	t.Run("the same archive, the directory changed", func(t *testing.T) {
		inGoldenDirectory(t)
		pullLeaving(t, data, nil)
		rd := fixtureDeployment("1.2.3", "sha256", firstSha256)
		if _, err := chartStep(rd); err != nil {
			t.Fatal(err)
		}
		writeFile(t, goldenDir+"shop/templates/configmap.yaml", "kind: Secret\n")
		writeFile(t, goldenDir+"shop/templates/added.yaml", "kind: Pod\n")
		if outcome, err := chartStep(rd); outcome != ChartUnchanged || err != nil {
			t.Fatalf("%v %v", outcome, err)
		}
		if got := chartTree(t); !reflect.DeepEqual(got, fixtureChart) {
			t.Errorf("the chart directory holds %v", got)
		}
	})
}

// With last_version equal and no stored archive the chart is pulled: also when
// the entry names the digest of NOTHING (the empty input), which the missing
// stored archive would match if it were compared.
func TestNoStoredArchiveIsNeverComparedAsAnEmptyOne(t *testing.T) {
	inGoldenDirectory(t)
	writeFile(t, goldenDir+LastVersionFile, "1.2.3\n")
	r := pullLeaving(t, fixtureArchive(t, firstFixture), nil)
	outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", emptySha256, "sha256", firstSha256))
	if outcome != ChartUnchanged || err != nil || pullsOf(r) != 1 {
		t.Fatalf("%v %v %d", outcome, err, pullsOf(r))
	}
	if got := chartTree(t); !reflect.DeepEqual(got, fixtureChart) {
		t.Errorf("the chart directory holds %v", got)
	}
}
