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
package cli_test

// TPF-359 (child 3 of TPF-340): the chart download goes to a directory of its
// own, what comes out of it is looked at before anything of the deployment
// directory changes, and the archive is unpacked in Go. Tests T-3771 to T-3779
// and T-3785, T-3788, T-3789 and T-3795, by whole passes: rig F stands in for
// helm, which writes into the --destination it was given what the test says.

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const (
	dlDir         = "workspace/ns-a---shop/"
	dlDestination = "workspace/ns-a---shop/.pull/pad/out"
	classicChart  = "https://charts.example.com/stable/shop"
)

// pullScript says what the n-th helm pull (from 0) does: it may write into the
// destination it was given, and it answers whether it fails.
type pullScript func(t *testing.T, n int, destination string) (fail bool)

// scriptedPass runs one pass in which helm pull is the script, every other
// command is answered by the world, and everything is recorded.
func scriptedPass(t *testing.T, w world, script pullScript) *cli.PassRecorder {
	t.Helper()
	pulls := 0
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if program == string(cli.HelmApp) && len(args) > 0 && args[0] == "pull" {
			var destination string
			for _, a := range args {
				if d, ok := strings.CutPrefix(a, "--destination="); ok {
					destination = d
				}
			}
			n := pulls
			pulls++
			return "", script(t, n, destination)
		}
		return w.answer(program, args)
	})
	controller.RunPass()
	return p
}

func putFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func goodArchive(t *testing.T) []byte {
	t.Helper()
	return cli.GoodChartArchive(t, "shop")
}

// snapshot is every entry below dir (without .pull) with its content, or the
// word dir, or the target of a link.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		// The manifests and the record of the agent's objects (TPF-366) are the
		// pass's own, written before the download.
		if rel == "." || rel == "watcher" || strings.HasPrefix(rel, "watcher/") || rel == ".pull" || strings.HasPrefix(rel, ".pull/") || filepath.Base(rel) == "reposecret.yaml" || filepath.Base(rel) == "ecrreposecret.yaml" || filepath.Base(rel) == "objects.json" {
			return nil
		}
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			target, _ := os.Readlink(p)
			out[rel] = "link:" + target
		case e.IsDir():
			out[rel] = "dir"
		default:
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out[rel] = string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func helmCommands(cmds []cli.Rec) []cli.Rec {
	var found []cli.Rec
	for _, c := range cmds {
		// The watcher's install is the pass's own, not the deployment's.
		if c.Program == cli.HelmApp && !strings.Contains(strings.Join(c.Args, " "), "rearm-watcher") {
			found = append(found, c)
		}
	}
	return found
}

func only(t *testing.T, events []cli.DeployFailure) cli.DeployFailure {
	t.Helper()
	if len(events) != 1 {
		t.Fatalf("events %+v, want one", events)
	}
	return events[0]
}

// a deployment directory that an earlier version left: version 1.2.2, an
// unpacked chart with a marker file and the archive under the name helm gave it.
func earlierDirectory(t *testing.T) {
	t.Helper()
	putFile(t, dlDir+"last_version", []byte("1.2.2\n"))
	putFile(t, dlDir+"shop/Chart.yaml", []byte("name: shop\n"))
	putFile(t, dlDir+"shop/marker", []byte("marker"))
	putFile(t, dlDir+"shop-1.2.2.tgz", []byte("old archive"))
}

// T-3771: one pull into the destination below .pull; nothing is removed
// before it; afterwards the archive is stored as shop.tgz, the old one is gone,
// the chart is the new one and last_version is the new version.
func TestTheDownloadPullsIntoItsOwnDirectoryAndStoresTheArchiveUnderTheChartsName(t *testing.T) {
	inWorkspace(t)
	earlierDirectory(t)
	pulled := goodArchive(t)
	var keptWhenPulling [2]bool
	p := scriptedPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress))}, func(t *testing.T, n int, destination string) bool {
		_, markerErr := os.Stat(dlDir + "shop/marker")
		_, oldErr := os.Stat(dlDir + "shop-1.2.2.tgz")
		keptWhenPulling = [2]bool{markerErr == nil, oldErr == nil}
		putFile(t, filepath.Join(destination, "shop-1.2.3.tgz"), pulled)
		return false
	})
	var pullCmds []cli.Rec
	for _, c := range helmCommands(p.Commands()) {
		if len(c.Args) > 0 && c.Args[0] == "pull" {
			pullCmds = append(pullCmds, c)
		}
	}
	want := cli.CmdOf(cli.HelmApp, "pull", "--version=1.2.3", "--destination="+dlDestination, "--", "oci://registry.example.com/charts/shop")
	if !reflect.DeepEqual(pullCmds, []cli.Rec{want}) {
		t.Fatalf("pulls %v, want %v", pullCmds, want)
	}
	if keptWhenPulling != [2]bool{true, true} {
		t.Errorf("when the pull ran, the marker and the old archive were there: %v", keptWhenPulling)
	}
	data, err := os.ReadFile(dlDir + "shop.tgz")
	if err != nil || string(data) != string(pulled) {
		t.Errorf("the stored archive: %v", err)
	}
	if info, err := os.Lstat(dlDir + "shop.tgz"); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("mode of the stored archive: %v %v", info, err)
	}
	if exists(t, dlDir+"shop-1.2.2.tgz") || exists(t, dlDir+".pull") || exists(t, dlDir+"shop/marker") {
		t.Error("the old archive, the download directory or the marker is still there")
	}
	if !exists(t, dlDir+"shop/templates/a.yaml") {
		t.Error("the chart of the new archive was not unpacked")
	}
	if got, _ := os.ReadFile(dlDir + "last_version"); string(got) != "1.2.3\n" {
		t.Errorf("last_version is %q", got)
	}
}

// T-3772: the classic transport; the name of the pulled file is used for
// nothing and is neither logged nor reported.
func TestTheNameOfThePulledFileIsUsedForNothing(t *testing.T) {
	inWorkspace(t)
	logs := cli.ObserveLog(t)
	odd := "a b'c\nd.tgz"
	p := scriptedPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", classicChart))}, func(t *testing.T, n int, destination string) bool {
		putFile(t, filepath.Join(destination, odd), goodArchive(t))
		return false
	})
	want := []cli.Rec{
		cli.CmdOf(cli.HelmApp, "repo", "add", "--force-update", "--", "shop", "https://charts.example.com/stable"),
		cli.CmdOf(cli.HelmApp, "repo", "update", "--", "shop"),
		cli.CmdOf(cli.HelmApp, "pull", "--version=1.2.3", "--destination="+dlDestination, "--", "shop/shop"),
	}
	if got := helmCommands(p.Commands()); len(got) < 3 || !reflect.DeepEqual(got[:3], want) {
		t.Fatalf("helm commands\n got %v\nwant %v first", got, want)
	}
	names, _ := os.ReadDir(dlDir)
	var held []string
	for _, e := range names {
		held = append(held, e.Name())
	}
	for _, n := range held {
		if strings.Contains(n, "a b") {
			t.Errorf("an entry of the pulled name: %q", n)
		}
	}
	if !exists(t, dlDir+"shop.tgz") {
		t.Error("no stored archive")
	}
	for _, e := range logs.All() {
		if strings.Contains(e.Message, "a b") || strings.Contains(strings.Join(fieldsText(e.ContextMap()), " "), "a b") {
			t.Errorf("a log entry holds the pulled name: %+v", e)
		}
	}
	for _, ev := range p.Events() {
		if strings.Contains(ev.Message, "a b") || strings.Contains(ev.Detail, "a b") {
			t.Errorf("an event holds the pulled name: %+v", ev)
		}
	}
}

func fieldsText(m map[string]interface{}) []string {
	var out []string
	for k, v := range m {
		out = append(out, k)
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// T-3773: a download cannot write a record; a refused download leaves the
// deployment directory as it was and does not try the other transport.
func TestADownloadCannotWriteTheRecordsOfTheDeployment(t *testing.T) {
	for _, name := range []string{"recorded-deployed-data.json", "last_version", "values-diff-prev.yaml", "shop"} {
		t.Run(name, func(t *testing.T) {
			inWorkspace(t)
			earlierDirectory(t)
			cli.WriteRecord(t, "ns-a---shop", "ns-a", "shop", chartAddress)
			putFile(t, dlDir+"values-diff-prev.yaml", []byte("prev: 1\n"))
			before := snapshot(t, dlDir)
			var during map[string]string
			p := scriptedPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", classicChart))}, func(t *testing.T, n int, destination string) bool {
				during = snapshot(t, dlDir)
				putFile(t, filepath.Join(destination, name), []byte("x"))
				return false
			})
			ev := only(t, p.Events())
			if ev.Phase != "HELM_INSTALL" || !strings.Contains(ev.Message, "CHART_ARCHIVE") {
				t.Errorf("event %+v", ev)
			}
			if !reflect.DeepEqual(during, before) {
				t.Fatalf("the snapshot taken when the pull started differs from the one before")
			}
			if after := snapshot(t, dlDir); !reflect.DeepEqual(after, before) {
				t.Errorf("the deployment directory changed:\n before %v\n after  %v", before, after)
			}
			if exists(t, dlDir+".pull") {
				t.Error(".pull is still there")
			}
			pulls := 0
			for _, c := range helmCommands(p.Commands()) {
				if c.Args[0] == "pull" {
					pulls++
				}
				if c.Args[0] == "upgrade" {
					t.Errorf("an install ran: %v", c)
				}
			}
			if pulls != 1 {
				t.Errorf("%d pulls, want one: the other transport is not tried after a refused download", pulls)
			}
		})
	}
}

// T-3774: what the pulled destination may hold.
func TestOnlyOneRegularArchiveInTheDestinationIsAGoodDownload(t *testing.T) {
	outside := t.TempDir()
	good := func(t *testing.T) []byte { return goodArchive(t) }
	rows := []struct {
		name  string
		leave func(t *testing.T, dest string)
	}{
		{"nothing", func(t *testing.T, dest string) {}},
		{"two archives", func(t *testing.T, dest string) {
			putFile(t, dest+"/a.tgz", good(t))
			putFile(t, dest+"/b.tgz", good(t))
		}},
		{"an archive and its provenance file", func(t *testing.T, dest string) {
			putFile(t, dest+"/shop-1.2.3.tgz", good(t))
			putFile(t, dest+"/shop-1.2.3.tgz.prov", []byte("prov"))
		}},
		{"a link to an archive outside", func(t *testing.T, dest string) {
			putFile(t, outside+"/real.tgz", good(t))
			if err := os.Symlink(outside+"/real.tgz", dest+"/x.tgz"); err != nil {
				t.Fatal(err)
			}
		}},
		{"a directory named like an archive", func(t *testing.T, dest string) {
			if err := os.Mkdir(dest+"/x.tgz", 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"a tar.gz ending", func(t *testing.T, dest string) { putFile(t, dest+"/shop-1.2.3.tar.gz", good(t)) }},
		{"an upper-case ending", func(t *testing.T, dest string) { putFile(t, dest+"/shop-1.2.3.TGZ", good(t)) }},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			inWorkspace(t)
			earlierDirectory(t)
			before := snapshot(t, dlDir)
			p := scriptedPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", classicChart))}, func(t *testing.T, n int, destination string) bool {
				row.leave(t, destination)
				return false
			})
			ev := only(t, p.Events())
			if ev.Phase != "HELM_INSTALL" || !strings.Contains(ev.Message, "CHART_ARCHIVE") {
				t.Errorf("event %+v", ev)
			}
			if after := snapshot(t, dlDir); !reflect.DeepEqual(after, before) {
				t.Errorf("the deployment directory changed:\n before %v\n after  %v", before, after)
			}
			if exists(t, dlDir+".pull") {
				t.Error(".pull is still there")
			}
			if data, err := os.ReadFile(outside + "/real.tgz"); err == nil && len(data) == 0 {
				t.Error("the archive outside was emptied")
			}
		})
	}
}

// T-3776: a failed download leaves what is in place.
func TestAFailedDownloadLeavesTheDeploymentDirectoryAsItWas(t *testing.T) {
	inWorkspace(t)
	earlierDirectory(t)
	before := snapshot(t, dlDir)
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if program == string(cli.HelmApp) {
			return "", true
		}
		return world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress))}.answer(program, args)
	})
	controller.RunPass()
	want := []cli.Rec{
		cli.CmdOf(cli.HelmApp, "pull", "--version=1.2.3", "--destination="+dlDestination, "--", "oci://registry.example.com/charts/shop"),
		cli.CmdOf(cli.HelmApp, "repo", "add", "--force-update", "--", "shop", "https://registry.example.com/charts"),
	}
	if got := helmCommands(p.Commands()); !reflect.DeepEqual(got, want) {
		t.Errorf("helm commands\n got %v\nwant %v", got, want)
	}
	if ev := only(t, p.Events()); ev.Phase != "HELM_INSTALL" {
		t.Errorf("event %+v", ev)
	}
	if after := snapshot(t, dlDir); !reflect.DeepEqual(after, before) {
		t.Errorf("the deployment directory changed:\n before %v\n after  %v", before, after)
	}
	if exists(t, dlDir+".pull") {
		t.Error(".pull is still there")
	}
}

// T-3777: the download directory is empty before every pull.
func TestEveryPullStartsInAnEmptyDestination(t *testing.T) {
	inWorkspace(t)
	var emptyAt []bool
	p := scriptedPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress))}, func(t *testing.T, n int, destination string) bool {
		left, err := os.ReadDir(destination)
		emptyAt = append(emptyAt, err == nil && len(left) == 0)
		if n == 0 {
			putFile(t, destination+"/left.tgz", []byte("left"))
			return true
		}
		putFile(t, destination+"/shop-1.2.3.tgz", goodArchive(t))
		return false
	})
	if len(p.Events()) != 0 {
		t.Fatalf("events %+v", p.Events())
	}
	if !reflect.DeepEqual(emptyAt, []bool{true, true}) {
		t.Errorf("empty destinations: %v", emptyAt)
	}
	if data, err := os.ReadFile(dlDir + "shop.tgz"); err != nil || string(data) != string(goodArchive(t)) {
		t.Errorf("shop.tgz is not the bytes of the second file: %v", err)
	}
}

// T-3778: a download directory that a stopped process left is removed, and a
// link in it is not followed.
func TestALeftoverDownloadDirectoryIsRemovedAndItsLinksAreNotFollowed(t *testing.T) {
	inWorkspace(t)
	outside := t.TempDir()
	putFile(t, outside+"/marker", []byte("marker"))
	putFile(t, dlDir+".pull/file", []byte("f"))
	putFile(t, dlDir+".pull/dir/file", []byte("f"))
	if err := os.Symlink(outside, dlDir+".pull/link"); err != nil {
		t.Fatal(err)
	}
	p := scriptedPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress))}, func(t *testing.T, n int, destination string) bool {
		putFile(t, destination+"/shop-1.2.3.tgz", goodArchive(t))
		return false
	})
	if len(p.Events()) != 0 {
		t.Fatalf("events %+v", p.Events())
	}
	if exists(t, dlDir+".pull") {
		t.Error(".pull is still there")
	}
	if data, err := os.ReadFile(outside + "/marker"); err != nil || string(data) != "marker" {
		t.Errorf("the marker file outside: %v", err)
	}
}

// T-3779: the places where helm leaves a temporary file for a name that is . or ..
func TestATemporaryFileOfHelmBesideTheDestinationFailsTheDownloadAndGoesWithTheDirectory(t *testing.T) {
	rows := []struct {
		name    string
		extra   string
		success bool
	}{
		{"beside the destination, failing", ".pull/pad/out123", false},
		{"in the pad, failing", ".pull/pad123", false},
		{"beside the destination, reporting success", ".pull/pad/out123", true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			inWorkspace(t)
			earlierDirectory(t)
			before := snapshot(t, dlDir)
			wsBefore := snapshot(t, "workspace")
			p := scriptedPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", classicChart))}, func(t *testing.T, n int, destination string) bool {
				putFile(t, dlDir+row.extra, []byte("tmp"))
				if row.success {
					putFile(t, destination+"/shop-1.2.3.tgz", goodArchive(t))
				}
				return !row.success
			})
			ev := only(t, p.Events())
			if ev.Phase != "HELM_INSTALL" {
				t.Errorf("event %+v", ev)
			}
			if row.success && !strings.Contains(ev.Message, "CHART_ARCHIVE") {
				t.Errorf("event %+v", ev)
			}
			if after := snapshot(t, dlDir); !reflect.DeepEqual(after, before) {
				t.Errorf("the deployment directory changed")
			}
			if after := snapshot(t, "workspace"); !reflect.DeepEqual(after, wsBefore) {
				t.Errorf("the workspace changed: %v %v", wsBefore, after)
			}
			if exists(t, dlDir+".pull") {
				t.Error(".pull is still there")
			}
		})
	}
}

// T-3785: a deployment whose archive is refused by the unpacking.
func TestARefusedArchiveFailsTheDeploymentInTheInstallPhaseAndInstallsNothing(t *testing.T) {
	inWorkspace(t)
	bad := cli.LinkChartArchive(t, "shop")
	// The entry names the archive, so that it passes the comparison and is
	// refused by the unpacking.
	e := entry("ns-a---shop", chartAddress)
	e.Hash = cli.Sha256Hex(bad)
	p := scriptedPass(t, world{export: cli.ExportJSON(e)}, func(t *testing.T, n int, destination string) bool {
		putFile(t, destination+"/shop-1.2.3.tgz", bad)
		return false
	})
	ev := only(t, p.Events())
	if ev.Phase != "HELM_INSTALL" || !strings.Contains(ev.Message, "CHART_ARCHIVE") {
		t.Errorf("event %+v", ev)
	}
	if exists(t, dlDir+"last_version") {
		t.Error("last_version was written")
	}
	if exists(t, dlDir+"shop") {
		t.Error("the chart directory is there")
	}
	for _, c := range helmCommands(p.Commands()) {
		if c.Args[0] == "upgrade" {
			t.Errorf("an install ran: %v", c)
		}
	}
}

// T-3788: the deployment directory is a real directory.
func TestADeploymentDirectoryThatIsALinkIsNotWrittenThrough(t *testing.T) {
	inWorkspace(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, "workspace/ns-a---shop"); err != nil {
		t.Fatal(err)
	}
	p := cli.RecordPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress))}.answer)
	controller.RunPass()
	entries, _ := os.ReadDir(outside)
	if len(entries) != 0 {
		t.Errorf("files were written through the link: %v", entries)
	}
	only(t, p.Events())
	for _, c := range helmCommands(p.Commands()) {
		t.Errorf("a helm command ran: %v", c)
	}
}

// T-3789, as TPF-343 changed it: a chart directory that holds a link is
// unpacked again from the stored archive the entry names, without a pull; a
// clean one is not pulled either.
func TestAChartDirectoryWithALinkIsUnpackedAgainFromTheStoredArchive(t *testing.T) {
	pulls := func(p *cli.PassRecorder) int {
		n := 0
		for _, c := range helmCommands(p.Commands()) {
			if c.Args[0] == "pull" {
				n++
			}
		}
		return n
	}
	t.Run("with a link", func(t *testing.T) {
		inWorkspace(t)
		installed(t, "ns-a---shop", "shop", "1.2.3")
		if err := os.Symlink(t.TempDir(), dlDir+"shop/link"); err != nil {
			t.Fatal(err)
		}
		p := scriptedPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress))}, func(t *testing.T, n int, destination string) bool {
			putFile(t, destination+"/shop-1.2.3.tgz", goodArchive(t))
			return false
		})
		if pulls(p) != 0 {
			t.Errorf("%d pulls, want none", pulls(p))
		}
		if exists(t, dlDir+"shop/link") {
			t.Error("the link is still there")
		}
		if !exists(t, dlDir+"shop/templates/a.yaml") {
			t.Error("the chart was not unpacked from the stored archive")
		}
	})
	t.Run("clean", func(t *testing.T) {
		inWorkspace(t)
		installed(t, "ns-a---shop", "shop", "1.2.3")
		p := scriptedPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress))}, func(t *testing.T, n int, destination string) bool {
			return false
		})
		if pulls(p) != 0 {
			t.Errorf("%d pulls, want none", pulls(p))
		}
	})
}

// T-3795: no program is handed the deployment directory as a place to write to.
func TestNoProgramIsHandedTheDeploymentDirectoryItself(t *testing.T) {
	inWorkspace(t)
	e := entry("ns-a---shop", chartAddress)
	e.HelmAppVer = "2.0.1"
	p := scriptedPass(t, world{export: cli.ExportJSON(e)}, func(t *testing.T, n int, destination string) bool {
		putFile(t, destination+"/shop-1.2.3.tgz", goodArchive(t))
		return false
	})
	installs := 0
	for _, c := range p.Commands() {
		if c.Program == cli.HelmApp && c.Args[0] == "upgrade" && c.Args[len(c.Args)-2] == "shop" {
			installs++
		}
		for _, a := range c.Args {
			for _, bad := range []string{"workspace/ns-a---shop", "workspace/ns-a---shop/"} {
				if a == bad || strings.HasSuffix(a, "="+bad) {
					t.Errorf("an argument is the deployment directory: %v", c)
				}
			}
		}
	}
	if installs != 1 {
		t.Errorf("%d installs, want a whole pass with one", installs)
	}
}
