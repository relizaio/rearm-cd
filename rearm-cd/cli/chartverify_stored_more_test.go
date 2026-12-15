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

// TPF-343 child 1, mutation round: pulls tried again, the version alone, and
// the size of the checked bytes at the unpacking.

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A pull that failed, and a pull whose result fails the look, are no refusal of
// an archive: they are tried again on the next pass, with no wait.
func TestAFailedPullAndAFailedLookAreTriedAgainOnTheNextPass(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name string
		pull func(t *testing.T) *recorder
	}{
		{"the registry is down", func(t *testing.T) *recorder { return pullLeaving(t, nil, nil) }},
		{"two files are left", func(t *testing.T) *recorder {
			return record(t, func(c command, n int) (runResult, error) {
				for _, a := range c.args {
					if dest, ok := strings.CutPrefix(a, "--destination="); ok {
						putBytes(t, dest+"/a.tgz", []byte("a"))
						putBytes(t, dest+"/b.tgz", []byte("b"))
					}
				}
				return runResult{}, nil
			})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			inGoldenDirectory(t)
			chartClock = func() time.Time { return now }
			t.Cleanup(resetChartState)
			r := c.pull(t)
			rd := fixtureDeployment("1.2.3", "sha256", firstSha256)
			for pass := 1; pass <= 3; pass++ {
				outcome, err := chartStep(rd)
				if outcome != ChartUnchanged || err == nil {
					t.Fatalf("pass %d: %v %v", pass, outcome, err)
				}
				if got := pullsOf(r); got < pass {
					t.Errorf("pass %d: %d pulls", pass, got)
				}
				now = now.Add(time.Second)
			}
			assertNoWorkDirectories(t)
		})
	}
}

// The version alone makes an install due: with the same bytes stored under
// the old version, and with nothing stored.
func TestAChangedVersionMakesAnInstallDueWhateverTheBytes(t *testing.T) {
	data := fixtureArchive(t, firstFixture)
	for name, setup := range map[string]func(t *testing.T){
		"the same bytes stored under the old version": func(t *testing.T) { putBytes(t, goldenDir+"shop-1.2.2.tgz", data) },
		"nothing stored": func(t *testing.T) {},
	} {
		t.Run(name, func(t *testing.T) {
			inGoldenDirectory(t)
			setup(t)
			writeFile(t, goldenDir+LastVersionFile, "1.2.2\n")
			r := pullLeaving(t, data, nil)
			outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256))
			if outcome != ChartChanged || err != nil || pullsOf(r) != 1 {
				t.Fatalf("%v %v %d", outcome, err, pullsOf(r))
			}
			if got := readFile(t, goldenDir+LastVersionFile); got != "1.2.3\n" {
				t.Errorf("last_version is %q", got)
			}
			if got := archivesOf(t); !reflect.DeepEqual(got, []string{"shop.tgz"}) {
				t.Errorf("the archives are %v", got)
			}
		})
	}
}

// The unpacking looks at the size of the checked bytes itself: 32 MiB less
// one and 32 MiB are unpacked, one byte more is refused, with nothing left
// beside the chart directory.
func TestTheUnpackingTakesCheckedBytesOfUpTo32MiBAndNotOneByteMore(t *testing.T) {
	const limit = 32 * 1024 * 1024
	for _, c := range []struct {
		size int
		ok   bool
	}{{limit - 1, true}, {limit, true}, {limit + 1, false}} {
		t.Run(fmt.Sprint(c.size), func(t *testing.T) {
			data := archiveOfSize(t, c.size)
			dir, d := storedIn(t, nil)
			archive, err := compareArchive(data, uncheckedDigests("sha256", sha256Hex(data)))
			if err != nil {
				t.Fatal(err)
			}
			m, err := d.unpackChart(archive, "shop")
			if c.ok && (err != nil || len(m.files) != 2) {
				t.Errorf("%v, %d files", err, len(m.files))
			}
			if !c.ok && (RuleOfRefusal(err) != RuleChartArchive || len(m.files) != 0) {
				t.Errorf("the error is %v, %d files", err, len(m.files))
			}
			if _, err := os.Stat(dir + ".unpack/shop/Chart.yaml"); (err == nil) != c.ok {
				t.Errorf("unpacked: %v, want %v", err == nil, c.ok)
			}
			if !c.ok {
				if _, err := os.Lstat(dir + ".unpack"); err == nil {
					t.Error(".unpack is still there")
				}
			}
		})
	}
}

// last_version is read as the text of the file without its newline when that
// is a version, and as "none" when the file is missing or holds anything a
// version cannot be: a blank, a path, a version of 128 characters (the longest
// allowed) and of 129, a version that begins with a dot or a dash.
func TestTheLastVersionIsAVersionOrNone(t *testing.T) {
	long := "v" + strings.Repeat("1", 127)
	for _, c := range []struct {
		name, content, want string
		missing             bool
	}{
		{"missing", "", noLastVersion, true},
		{"empty", "", noLastVersion, false},
		{"a version with a newline", "1.2.3\n", "1.2.3", false},
		{"a version without a newline", "1.2.3", "1.2.3", false},
		{"a version with a v and a plus", "v1.2.3+build.5\n", "v1.2.3+build.5", false},
		{"128 characters", long + "\n", long, false},
		{"129 characters", long + "1\n", noLastVersion, false},
		{"a blank inside", "1.2 3\n", noLastVersion, false},
		{"a path", "../1.2.3\n", noLastVersion, false},
		{"a leading dot", ".1.2.3\n", noLastVersion, false},
		{"a leading dash", "-1.2.3\n", noLastVersion, false},
		{"a tab", "1.2.3\t\n", noLastVersion, false},
		{"non-ASCII", "1.2.3-caf\u00e9\n", noLastVersion, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, d := storedIn(t, nil)
			if !c.missing {
				if err := os.WriteFile(dir+LastVersionFile, []byte(c.content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if got := lastVersionOf(d); got != c.want {
				t.Errorf("last_version %q reads as %q, want %q", c.content, got, c.want)
			}
		})
	}
}
