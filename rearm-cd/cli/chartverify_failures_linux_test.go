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

// TPF-343 child 1, mutation round: the steps of a download that can fail,
// each of them made to fail on the volume (a directory that cannot be
// emptied, a file that cannot be read, a last_version that is a directory),
// and what each leaves: the order of the steps (compare, unpack beside, store,
// swap, last_version), the work directories removed on every way out, and
// what is told of the failure.

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// lockedTree makes dir hold a directory with a file, closed to writing, so
// that removing dir fails; the permissions are given back after the test.
func lockedTree(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir+"/locked", 0700); err != nil {
		t.Fatal(err)
	}
	putBytes(t, dir+"/locked/file", []byte("x"))
	if err := os.Chmod(dir+"/locked", 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir+"/locked", 0700) })
}

// The swap fails (the old chart directory cannot be removed): the archive was
// stored (step C came first), last_version is NOT written (it comes after the
// swap), nothing is left beside, and the step fails.
func TestAFailedSwapLeavesLastVersionAsItWasAndNoWorkDirectories(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions are not obeyed by root")
	}
	inGoldenDirectory(t)
	putBytes(t, goldenDir+"shop-1.2.2.tgz", []byte("old-chart"))
	writeFile(t, goldenDir+LastVersionFile, "1.2.2\n")
	putBytes(t, goldenDir+"shop/Chart.yaml", []byte("old"))
	lockedTree(t, goldenDir+"shop")
	pullLeaving(t, fixtureArchive(t, firstFixture), nil)
	outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256))
	if err == nil || outcome != ChartUnchanged {
		t.Fatalf("%v %v", outcome, err)
	}
	if got := readFile(t, goldenDir+LastVersionFile); got != "1.2.2\n" {
		t.Errorf("last_version is %q", got)
	}
	if got := archivesOf(t); !reflect.DeepEqual(got, []string{"shop.tgz"}) {
		t.Errorf("the archives are %v", got)
	}
	assertNoWorkDirectories(t)
}

// The stored archive cannot be replaced (a directory of that name that cannot
// be removed): the step fails before the swap and before last_version, and
// .pull and .unpack are removed.
func TestAFailedStoreLeavesTheChartDirectoryLastVersionAndNoWorkDirectories(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions are not obeyed by root")
	}
	inGoldenDirectory(t)
	writeFile(t, goldenDir+LastVersionFile, "1.2.2\n")
	putBytes(t, goldenDir+"shop/Chart.yaml", []byte("old"))
	lockedTree(t, goldenDir+"shop.tgz")
	pullLeaving(t, fixtureArchive(t, firstFixture), nil)
	outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256))
	if err == nil || outcome != ChartUnchanged {
		t.Fatalf("%v %v", outcome, err)
	}
	if got := readFile(t, goldenDir+LastVersionFile); got != "1.2.2\n" {
		t.Errorf("last_version is %q", got)
	}
	if got := readFile(t, goldenDir+"shop/Chart.yaml"); got != "old" {
		t.Errorf("the chart directory changed: %q", got)
	}
	assertNoWorkDirectories(t)
}

// last_version cannot be written (a directory of that name): the step fails,
// after the swap, and nothing is left beside.
func TestALastVersionThatCannotBeWrittenFailsTheStep(t *testing.T) {
	inGoldenDirectory(t)
	if err := os.Mkdir(goldenDir+LastVersionFile, 0700); err != nil {
		t.Fatal(err)
	}
	pullLeaving(t, fixtureArchive(t, firstFixture), nil)
	outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256))
	if err == nil || outcome != ChartUnchanged {
		t.Fatalf("%v %v", outcome, err)
	}
	if got := chartTree(t); !reflect.DeepEqual(got, fixtureChart) {
		t.Errorf("the chart directory holds %v", got)
	}
	assertNoWorkDirectories(t)
}

// A pulled file that passes the look but cannot be read is refused as an
// archive of the rule CHART_ARCHIVE, with nothing of the system's error in
// the refusal, and nothing is stored or unpacked.
func TestAPulledFileThatCannotBeReadIsRefusedAsAChartArchive(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions are not obeyed by root")
	}
	inGoldenDirectory(t)
	writeFile(t, goldenDir+LastVersionFile, "1.2.2\n")
	r := record(t, func(c command, n int) (runResult, error) {
		for _, a := range c.args {
			if dest, ok := strings.CutPrefix(a, "--destination="); ok {
				putBytes(t, dest+"/shop-1.2.3.tgz", fixtureArchive(t, firstFixture))
				if err := os.Chmod(dest+"/shop-1.2.3.tgz", 0); err != nil {
					t.Fatal(err)
				}
			}
		}
		return runResult{}, nil
	})
	outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256))
	if outcome != ChartUnchanged || RuleOfRefusal(err) != RuleChartArchive || pullsOf(r) != 1 {
		t.Fatalf("%v %v %d", outcome, err, pullsOf(r))
	}
	if strings.Contains(err.Error(), "permission") || strings.Contains(err.Error(), "shop-1.2.3") {
		t.Errorf("the refusal carries the text of the system: %v", err)
	}
	if got := archivesOf(t); len(got) != 0 {
		t.Errorf("the archives are %v", got)
	}
	if _, err := os.Lstat(goldenDir + "shop"); err == nil {
		t.Error("a chart directory was made")
	}
	if got := readFile(t, goldenDir+LastVersionFile); got != "1.2.2\n" {
		t.Errorf("last_version is %q", got)
	}
	assertNoWorkDirectories(t)
}
