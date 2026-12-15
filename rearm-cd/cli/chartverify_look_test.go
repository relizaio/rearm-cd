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

// TPF-343 child 1, mutation round: the step that pulls the chart gives the
// refusal of the look at what the pull left (CHART_ARCHIVE) itself, and the
// name of the one archive when there is one; each row leaves another state in
// the destination.

import (
	"os"
	"strings"
	"testing"
)

func TestThePullStepRefusesWhatTheLookRefusesAndGivesTheNameOfTheGoodArchive(t *testing.T) {
	good := goodArchive(t, "shop")
	outside := t.TempDir()
	for _, row := range []struct {
		name  string
		leave func(t *testing.T, dest string)
		want  string
	}{
		{"one archive", func(t *testing.T, dest string) { putBytes(t, dest+"/shop-1.2.3.tgz", good) }, "shop-1.2.3.tgz"},
		{"an archive of a long name", func(t *testing.T, dest string) {
			putBytes(t, dest+"/"+strings.Repeat("Caf\u00e9-", 20)+"1.2.3+build.5.tgz", good)
		}, strings.Repeat("Caf\u00e9-", 20) + "1.2.3+build.5.tgz"},
		{"nothing", func(t *testing.T, dest string) {}, ""},
		{"two archives", func(t *testing.T, dest string) {
			putBytes(t, dest+"/a.tgz", good)
			putBytes(t, dest+"/b.tgz", good)
		}, ""},
		{"an archive and its provenance file", func(t *testing.T, dest string) {
			putBytes(t, dest+"/shop-1.2.3.tgz", good)
			putBytes(t, dest+"/shop-1.2.3.tgz.prov", []byte("prov"))
		}, ""},
		{"a link to an archive outside", func(t *testing.T, dest string) {
			putBytes(t, outside+"/real.tgz", good)
			if err := os.Symlink(outside+"/real.tgz", dest+"/x.tgz"); err != nil {
				t.Fatal(err)
			}
		}, ""},
		{"a directory named like an archive", func(t *testing.T, dest string) {
			if err := os.Mkdir(dest+"/x.tgz", 0700); err != nil {
				t.Fatal(err)
			}
		}, ""},
		{"a tar.gz ending", func(t *testing.T, dest string) { putBytes(t, dest+"/shop-1.2.3.tar.gz", good) }, ""},
		{"an upper-case ending", func(t *testing.T, dest string) { putBytes(t, dest+"/shop-1.2.3.TGZ", good) }, ""},
		{"a file of one byte more than the limit", func(t *testing.T, dest string) {
			putBytes(t, dest+"/shop-1.2.3.tgz", archiveOfSize(t, int(maxArchiveBytes)+1))
		}, ""},
		{"a file of the limit", func(t *testing.T, dest string) {
			putBytes(t, dest+"/shop-1.2.3.tgz", archiveOfSize(t, int(maxArchiveBytes)))
		}, "shop-1.2.3.tgz"},
	} {
		t.Run(row.name, func(t *testing.T) {
			_, d := storedIn(t, nil)
			record(t, func(c command, n int) (runResult, error) {
				if c.program == HelmApp && len(c.args) > 0 && c.args[0] == "pull" {
					for _, a := range c.args {
						if dest, ok := strings.CutPrefix(a, "--destination="); ok {
							row.leave(t, dest)
						}
					}
				}
				return runResult{}, nil
			})
			rd := fixtureDeployment("1.2.3", "sha256", firstSha256)
			name, err := d.pullChart(rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
			if row.want == "" {
				if RuleOfRefusal(err) != RuleChartArchive || name != "" {
					t.Errorf("the step gave %q and %v, want the refusal CHART_ARCHIVE and no name", name, err)
				}
				return
			}
			if err != nil || name != row.want {
				t.Errorf("the step gave %q and %v, want %q", name, err, row.want)
			}
		})
	}
}
