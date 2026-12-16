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

// TPF-359 mutation round: the download of a chart into the deployment
// directory, with a chart whose name is not the product's, a version with a
// v and a plus sign, and every state of the directory before and after.

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
)

const (
	dlChart   = "My.Chart-2"
	dlVersion = "v1.2.3+b.1"
)

func downloadRd(address string) *RearmDeployment {
	// The entry names the digest of the archive the pulls of these tests leave.
	rd := uncheckedDeployment("ns-a---web-shop", "ns-a", "web-shop", address, dlVersion, "values.yaml", "2.0.1")
	return withDigestOf(rd, chartArchiveOf(nil, dlChart))
}

// pullTo answers helm pull by writing files into the destination it was given.
func pullTo(t *testing.T, write func(n int, destination string) bool) func(c command, n int) (runResult, error) {
	t.Helper()
	pulls := 0
	return func(c command, n int) (runResult, error) {
		if c.program == HelmApp && len(c.args) > 0 && c.args[0] == "pull" {
			var destination string
			for _, a := range c.args {
				if d, ok := strings.CutPrefix(a, "--destination="); ok {
					destination = d
				}
			}
			k := pulls
			pulls++
			if !write(k, destination) {
				return failWith("", "pull failed: no such chart")
			}
		}
		return runResult{}, nil
	}
}

func chartArchiveOf(t testing.TB, chart string) []byte {
	return buildArchive(t,
		tarEntry{name: chart + "/Chart.yaml", body: "apiVersion: v2\nname: " + chart + "\nversion: 1.2.3\n"},
		tarEntry{name: chart + "/templates/", typeflag: '5'},
		tarEntry{name: chart + "/templates/a.yaml", body: "kind: ConfigMap\n"})
}

func TestADownloadOfAChartWhoseNameIsNotTheProductIsStoredAndUnpackedUnderTheChartName(t *testing.T) {
	withAgentState(t)
	for _, address := range []string{"registry.example.com/charts/" + dlChart, "https://charts.example.com/stable/" + dlChart} {
		t.Run(address, func(t *testing.T) {
			dir, _ := storedIn(t, nil)
			rd := downloadRd(address)
			os.MkdirAll(dir+dlChart+"/templates", 0700)
			os.WriteFile(dir+dlChart+"/old.yaml", []byte("old"), 0600)
			os.WriteFile(dir+dlChart+".tgz", []byte("old stored"), 0600)
			for _, f := range []string{"old.tgz", ".hidden.tgz", "web-shop.tgz", "values.yaml", LastVersionFile, RecordedDeloyedData} {
				os.WriteFile(dir+f, []byte("keep "+f), 0600)
			}
			os.MkdirAll(dir+".pull/pad/out", 0700)
			os.WriteFile(dir+".pull/pad/out/leftover.tgz", []byte("junk"), 0600)
			var seen string
			r := record(t, pullTo(t, func(n int, destination string) bool {
				entries, err := os.ReadDir(destination)
				if err != nil || len(entries) != 0 {
					t.Errorf("the destination %s was not empty and ready: %v %v", destination, entries, err)
				}
				seen = destination
				os.WriteFile(destination+"/"+dlChart+"-2.0.1.tgz", chartArchiveOf(t, dlChart), 0644)
				os.Chmod(destination+"/"+dlChart+"-2.0.1.tgz", 0644)
				return true
			}))
			if err := DownloadHelmChart(dir, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd)); err != nil {
				t.Fatal(err)
			}
			if seen != dir+".pull/pad/out" {
				t.Errorf("the destination was %q, want %q", seen, dir+".pull/pad/out")
			}
			var pull rec
			for _, c := range r.lists() {
				if c.Program == HelmApp && c.Args[0] == "pull" {
					pull = c
				}
			}
			if len(pull.Args) < 3 || pull.Args[1] != "--version="+dlVersion && pull.Args[1] != "--version" {
				t.Errorf("the pull is %v", pull)
			}
			got := strings.Join(dirTreeOf(t, dir), "|")
			want := "My.Chart-2.tgz|My.Chart-2/|My.Chart-2/Chart.yaml|My.Chart-2/templates/|My.Chart-2/templates/a.yaml|last_version|" + RecordedDeloyedData + "|values.yaml"
			if got != want {
				t.Errorf("the tree is\n %q\nwant\n %q", got, want)
			}
			if info, err := os.Lstat(dir + dlChart + ".tgz"); err != nil || info.Mode() != 0600 {
				t.Errorf("the stored archive is %v (%v), want 0600", info, err)
			}
			for _, f := range []string{"values.yaml", RecordedDeloyedData} {
				if got := readFile(t, dir+f); got != "keep "+f {
					t.Errorf("%s holds %q", f, got)
				}
			}
			// The swap writes the version of the chart now in place (TPF-343).
			if got := readFile(t, dir+LastVersionFile); got != dlVersion+"\n" {
				t.Errorf("last_version holds %q", got)
			}
			if got := readFile(t, dir+dlChart+"/Chart.yaml"); !strings.Contains(got, "name: "+dlChart) {
				t.Errorf("Chart.yaml holds %q", got)
			}
			if exists(dir + dlChart + "/old.yaml") {
				t.Error("a file of the old chart directory is still there")
			}
			if !chartUsableIn(t, dir) {
				t.Error("the chart directory is not usable after the download")
			}
		})
	}
}

func chartUsableIn(t *testing.T, dir string) bool {
	t.Helper()
	d, err := openDeployment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	return d.chartDirectoryUsable(dlChart)
}

func TestTheFirstTransportIsTheOneTheAddressSaysAndTheOtherIsTheRetry(t *testing.T) {
	withAgentState(t)
	for address, firstArgs := range map[string]string{
		"registry.example.com/charts/" + dlChart:       "pull",
		"https://charts.example.com/stable/" + dlChart: "repo",
	} {
		t.Run(address, func(t *testing.T) {
			dir, _ := storedIn(t, nil)
			rd := downloadRd(address)
			logs := observeLog(t)
			r := record(t, pullTo(t, func(n int, destination string) bool {
				// the first pull leaves a file and fails; the second finds an empty destination
				entries, _ := os.ReadDir(destination)
				if n == 1 && len(entries) != 0 {
					t.Errorf("the second destination holds %d entries", len(entries))
				}
				if n == 0 {
					os.WriteFile(destination+"/partial.tgz", []byte("partial"), 0600)
					return false
				}
				os.WriteFile(destination+"/c.tgz", chartArchiveOf(t, dlChart), 0600)
				return true
			}))
			if err := DownloadHelmChart(dir, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd)); err != nil {
				t.Fatal(err)
			}
			if first := r.lists()[0]; first.Args[0] != firstArgs {
				t.Errorf("the first command is %v, want one that begins with %q", first, firstArgs)
			}
			if got := strings.Join(dirTreeOf(t, dir), "|"); !strings.Contains(got, dlChart+".tgz") || strings.Contains(got, "partial") || strings.Contains(got, ".pull") {
				t.Errorf("the tree is %q", got)
			}
			retries := logs.FilterMessage("Helm chart download failed, retrying with the other transport").All()
			if len(retries) != 1 || retries[0].Level.String() != "info" {
				t.Fatalf("the retry line: %v", retries)
			}
			ctx := retries[0].ContextMap()
			wantTried, wantRetry := "oci", "classic"
			if firstArgs == "repo" {
				wantTried, wantRetry = "classic", "oci"
			}
			if ctx["tried"] != wantTried || ctx["retryingWith"] != wantRetry || ctx["product"] != "web-shop" || ctx["chartName"] != dlChart {
				t.Errorf("the retry line holds %v", ctx)
			}
			for _, msg := range []string{"Failed to download helm chart", "Helm chart download failed on both transports"} {
				if n := len(logs.FilterMessage(msg).All()); n != 0 {
					t.Errorf("%q was logged for a download that passed", msg)
				}
			}
		})
	}
}

func TestADownloadThatFailsOnBothTransportsReturnsTheFirstErrorAndChangesNothing(t *testing.T) {
	withAgentState(t)
	dir, _ := storedIn(t, nil)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	os.MkdirAll(dir+dlChart, 0700)
	os.WriteFile(dir+dlChart+"/Chart.yaml", []byte("old chart"), 0600)
	os.WriteFile(dir+dlChart+".tgz", []byte("old stored"), 0600)
	os.WriteFile(dir+"other.tgz", []byte("other"), 0600)
	before := strings.Join(dirTreeOf(t, dir), "|")
	logs := observeLog(t)
	n := 0
	record(t, func(c command, k int) (runResult, error) {
		if c.program == HelmApp && c.args[0] == "pull" {
			n++
			return runResult{ExitCode: 1}, errors.New("pull number " + string(rune('0'+n)))
		}
		return runResult{}, nil
	})
	err := DownloadHelmChart(dir, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
	if err == nil {
		t.Fatal("no error")
	}
	both := logs.FilterMessage("Helm chart download failed on both transports").All()
	if len(both) != 1 || both[0].Level.String() != "error" {
		t.Fatalf("the both-transports line: %v", both)
	}
	ctx := both[0].ContextMap()
	if ctx["ociError"] != "pull number 1" || ctx["classicError"] != "pull number 2" {
		t.Errorf("the line holds %v", ctx)
	}
	if err.Error() != "pull number 1" {
		t.Errorf("the error is %q, want the error of the first transport %q", err, ctx["ociError"])
	}
	final := logs.FilterMessage("Failed to download helm chart").All()
	if len(final) != 1 || final[0].Level.String() != "error" {
		t.Fatalf("the final line: %v", final)
	}
	fctx := final[0].ContextMap()
	if fctx["product"] != "web-shop" || fctx["version"] != dlVersion || fctx["chartName"] != dlChart || fctx["namespace"] != "ns-a" ||
		fctx["repoUri"] != "oci://registry.example.com/charts" || fctx["error"] == nil {
		t.Errorf("the final line holds %v", fctx)
	}
	if after := strings.Join(dirTreeOf(t, dir), "|"); after != before {
		t.Errorf("the tree changed:\n %q\n %q", before, after)
	}
	if got := readFile(t, dir+dlChart+"/Chart.yaml"); got != "old chart" {
		t.Errorf("the chart holds %q", got)
	}
	if got := readFile(t, dir+dlChart+".tgz"); got != "old stored" {
		t.Errorf("the stored archive holds %q", got)
	}
}

func TestAPullThatLeavesSomethingElseIsRefusedAndTheDirectoryIsAsItWas(t *testing.T) {
	withAgentState(t)
	dir, _ := storedIn(t, nil)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	os.MkdirAll(dir+dlChart, 0700)
	os.WriteFile(dir+dlChart+"/Chart.yaml", []byte("old chart"), 0600)
	os.WriteFile(dir+dlChart+".tgz", []byte("old stored"), 0600)
	before := strings.Join(dirTreeOf(t, dir), "|")
	record(t, pullTo(t, func(n int, destination string) bool {
		os.WriteFile(destination+"/a.tgz", chartArchiveOf(t, dlChart), 0600)
		os.WriteFile(destination+"/b.tgz", chartArchiveOf(t, dlChart), 0600)
		return true
	}))
	err := DownloadHelmChart(dir, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
	if err == nil || err.Error() != fixedRefusal {
		t.Errorf("the error is %v, want %q", err, fixedRefusal)
	}
	if after := strings.Join(dirTreeOf(t, dir), "|"); after != before {
		t.Errorf("the tree changed:\n %q\n %q", before, after)
	}
}

// An archive that passes the check and matches its digest, and is then refused
// by the unpacking: it is unpacked beside before anything is stored (TPF-343),
// so the stored archive and the chart directory stay as they were, the
// download and unpack directories are gone, and the refusal is the error.
func TestAnArchiveThatPassesTheCheckAndIsRefusedLeavesTheChartDirectoryAsItWas(t *testing.T) {
	withAgentState(t)
	dir, _ := storedIn(t, nil)
	bad := buildArchive(t, tarEntry{name: dlChart + "/Chart.yaml", body: "x"}, tarEntry{name: dlChart + "/evil", typeflag: '2', link: "/etc/passwd"})
	rd := withDigestOf(downloadRd("registry.example.com/charts/"+dlChart), bad)
	os.MkdirAll(dir+dlChart, 0700)
	os.WriteFile(dir+dlChart+"/Chart.yaml", []byte("old chart"), 0600)
	os.WriteFile(dir+"other.tgz", []byte("other"), 0600)
	logs := observeLog(t)
	record(t, pullTo(t, func(n int, destination string) bool {
		os.WriteFile(destination+"/c.tgz", bad, 0600)
		return true
	}))
	err := DownloadHelmChart(dir, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
	if err == nil || err.Error() != fixedRefusal {
		t.Errorf("the error is %v, want %q", err, fixedRefusal)
	}
	if got := strings.Join(dirTreeOf(t, dir), "|"); got != dlChart+"/|"+dlChart+"/Chart.yaml|other.tgz" {
		t.Errorf("the tree is %q", got)
	}
	if got := readFile(t, dir+dlChart+"/Chart.yaml"); got != "old chart" {
		t.Errorf("the chart file holds %q", got)
	}
	if lines := logs.FilterMessage("Failed to download helm chart").All(); len(lines) != 1 {
		t.Errorf("the final line was logged %d times", len(lines))
	}
}

func TestADownloadIntoADirectoryThatIsNotARealDirectoryRunsNothing(t *testing.T) {
	withAgentState(t)
	base := t.TempDir()
	outside := t.TempDir()
	os.Symlink(outside, base+"/ns-a---web-shop")
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	r := record(t, nil)
	err := DownloadHelmChart(base+"/ns-a---web-shop/", rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
	if err == nil || !strings.Contains(err.Error(), "is not a real directory") {
		t.Errorf("the error is %v", err)
	}
	assertCommands(t, r)
	if got := dirTreeOf(t, outside); len(got) != 0 {
		t.Errorf("something was made through the link: %q", got)
	}
	err = DownloadHelmChart(base+"/missing/", rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the error is %v", err)
	}
	assertCommands(t, r)
}

// A download whose old chart directory cannot be removed fails, and the
// directory is not trusted afterwards: what this process unpacked there is
// forgotten before the removal starts, so the next pass unpacks afresh.
func TestAChartDirectoryThatCannotBeRemovedIsNotTrustedAfterTheFailedDownload(t *testing.T) {
	notRoot(t)
	withAgentState(t)
	dir, _ := storedIn(t, nil)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	os.MkdirAll(dir+dlChart+"/locked", 0700)
	os.WriteFile(dir+dlChart+"/Chart.yaml", []byte("old chart"), 0600)
	os.WriteFile(dir+dlChart+"/locked/a.yaml", []byte("a"), 0600)
	markUnpackedIn(t, dir)
	if !chartUsableIn(t, dir) {
		t.Fatal("the clean chart is not usable")
	}
	// A link appears where no walk looks, and the directory cannot be emptied.
	if err := os.Symlink("/etc", dir+dlChart+"/locked/ln"); err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir+dlChart+"/locked", 0500)
	t.Cleanup(func() { os.Chmod(dir+dlChart+"/locked", 0700) })
	record(t, pullTo(t, func(n int, destination string) bool {
		os.WriteFile(destination+"/c.tgz", chartArchiveOf(t, dlChart), 0600)
		return true
	}))
	err := DownloadHelmChart(dir, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
	if err == nil {
		t.Fatal("the download passed over a directory that cannot be removed")
	}
	os.Chmod(dir+dlChart+"/locked", 0700)
	os.WriteFile(dir+dlChart+"/Chart.yaml", []byte("old chart"), 0600)
	if chartUsableIn(t, dir) {
		t.Error("the chart directory with a link in it is still trusted")
	}
}

func markUnpackedIn(t *testing.T, dir string) {
	t.Helper()
	d, err := openDeployment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.markChartUnpacked(dlChart)
}
