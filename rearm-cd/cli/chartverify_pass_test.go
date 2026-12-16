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
package cli_test

// TPF-343 child 1, the tests of the design that run whole passes: the
// refusal of a chart whose archive matches no digest ReARM names and of a
// chart without a usable digest, what each leaves, and the controls that
// install from the same fixtures with the matching digest. The fixture charts
// are the files of testdata/; their digests are what sha256sum printed.

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const (
	cvFirst = "shop-1.2.3.tgz"
	cvOther = "shop-1.2.3-other.tgz"
	// What sha256sum prints for the two fixture charts.
	cvFirstSha256 = "de7066b94a3dfa104329ecfc8b35508bdb92424e0e964cee61fab7b67bdc12e9"
	cvOtherSha256 = "3030fc60cb2c69a36df7a9fd0875218ba1362770eb173a4ae64894d4482238f0"
	cvDir         = "workspace/ns-a---shop/"
	// The sentence of a refusal of the other fixture where the first is named.
	cvDigestSentence   = "refused by rearm-cd before install, rule CHART_DIGEST. The chart archive that was pulled has sha256 3030fc60...482238f0. ReARM names sha256 de7066b9...7bdc12e9 for it (first of 1 usable). The deployment is left as it runs and nothing of this archive was installed. Put a release on the plan that was registered with the sha256 of the chart tgz file, or publish the chart again."
	cvNoDigestSentence = "refused by rearm-cd before any download, rule CHART_NO_DIGEST. ReARM names no sha256, sha384 or sha512 digest of the right length for this chart, and rearm-cd installs only charts that have one. The deployment is left as it runs, with no upgrade and no values change. It can still be uninstalled. Put a release of this chart on the plan that was registered with the sha256 of the chart tgz file."
	// The values of the last install, and a changed value.
	cvValues        = "replicaCount: 1\n"
	cvChangedValues = "replicaCount: 2\n"
)

// cvWorld answers the commands of a pass: the export, no credentials, the
// values the tag replacement writes, a pull that leaves the bytes (or fails
// when they are nil), and a release that is installed or not.
type cvWorld struct {
	export   string
	pull     []byte
	values   string
	released bool
	// namespaces is the listing of kubectl get namespaces.
	namespaces string
}

func (w cvWorld) answer(program string, args []string) (string, bool) {
	joined := strings.Join(args, " ")
	rearm := program == string(cli.RearmCliApp)
	switch {
	case rearm && strings.HasPrefix(joined, "devops exportinst"):
		return w.export, false
	case rearm && strings.HasPrefix(joined, "devops instprops"):
		return `{"properties":[]}`, false
	case rearm && strings.HasPrefix(joined, "devops delsecrets"):
		return noCredsAnswer, false
	case rearm && strings.HasPrefix(joined, "devops replacetags"):
		for _, a := range args {
			if out, ok := strings.CutPrefix(a, "--outfile="); ok {
				if err := os.WriteFile(out, []byte(w.values), 0600); err != nil {
					return err.Error(), true
				}
			}
		}
		return "", false
	case program == string(cli.HelmApp) && len(args) > 0 && args[0] == "pull":
		if w.pull == nil {
			return "", true
		}
		for _, a := range args {
			if dest, ok := strings.CutPrefix(a, "--destination="); ok {
				if err := os.MkdirAll(dest, 0700); err != nil {
					return err.Error(), true
				}
				if err := os.WriteFile(filepath.Join(dest, "shop-1.2.3.tgz"), w.pull, 0600); err != nil {
					return err.Error(), true
				}
			}
		}
		return "", false
	case program == string(cli.HelmApp) && len(args) > 0 && args[0] == "list":
		if w.released {
			return "NAME\nshop\n", false
		}
		return "NAME\n", false
	case program == string(cli.KubectlApp) && strings.HasPrefix(joined, "get namespaces"):
		if w.namespaces == "" {
			return "ns-a", false
		}
		return w.namespaces, false
	case program == string(cli.KubectlApp) && strings.HasPrefix(joined, "get deployment"):
		return "", true
	}
	return "", false
}

func cvPass(t *testing.T, w cvWorld) *cli.PassRecorder {
	t.Helper()
	p := cli.RecordPass(t, w.answer)
	controller.RunPass()
	return p
}

// cvEntry is the deployment ns-a---shop at a version, naming a sha256 (none
// when it is empty).
func cvEntry(version, sha256 string) cli.TestEntry {
	e := entry("ns-a---shop", chartAddress)
	e.Version = version
	e.HashAlg, e.Hash = "", ""
	if sha256 != "" {
		e.HashAlg, e.Hash = "SHA-256", sha256
	}
	return e
}

func cvFixture(t *testing.T, name string) []byte {
	t.Helper()
	return cli.FixtureArchive(t, name)
}

func cvPut(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func cvRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// cvTree is every entry below dir: a file by its content, a directory as dir,
// a link as link.
func cvTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		switch {
		case rel == ".":
		case info.Mode()&os.ModeSymlink != 0:
			out[rel] = "link"
		case info.IsDir():
			out[rel] = "dir"
		default:
			out[rel] = cvRead(t, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// cvArchives are the names of the .tgz files of the deployment directory.
func cvArchives(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(cvDir)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tgz") {
			found = append(found, e.Name())
		}
	}
	return found
}

// cvInstalled is a deployment directory after its first install: the stored
// archive under a name, last_version, a chart directory with a marker file and
// the values of the last install.
func cvInstalled(t *testing.T, stored string, archive []byte, lastVersion string) {
	t.Helper()
	cvPut(t, cvDir+stored, archive)
	cvPut(t, cvDir+"last_version", []byte(lastVersion+"\n"))
	cvPut(t, cvDir+"shop/marker", []byte("marker\n"))
	cvPut(t, cvDir+"values-diff.yaml", []byte(cvValues))
}

// ofTheDeployment are the commands of the pass before the watcher's, after
// the export: those of the deployments.
func ofTheDeployment(cmds []cli.Rec) []cli.Rec {
	var out []cli.Rec
	for i, c := range cmds {
		if i == 0 {
			continue
		}
		if c.Program == cli.KubectlApp && len(c.Args) > 1 && c.Args[0] == "get" && c.Args[1] == "namespaces" {
			break
		}
		out = append(out, c)
	}
	return out
}

// isPull tells whether a command is the pull of a deployment's chart; the pull
// of the watcher's chart is not one.
func isPull(c cli.Rec) bool {
	return c.Program == cli.HelmApp && len(c.Args) > 0 && c.Args[0] == "pull" && !cli.IsWatcherPull(c)
}

func pullsIn(cmds []cli.Rec) int {
	n := 0
	for _, c := range cmds {
		if isPull(c) {
			n++
		}
	}
	return n
}

// upgradesIn are the helm upgrade commands of the deployments (the watcher's
// is not one).
func upgradesIn(cmds []cli.Rec) []cli.Rec {
	var found []cli.Rec
	for _, c := range cmds {
		if c.Program == cli.HelmApp && len(c.Args) > 0 && c.Args[0] == "upgrade" && !strings.Contains(strings.Join(c.Args, " "), "rearm-watcher") {
			found = append(found, c)
		}
	}
	return found
}

// shopUpgrade is the install of the deployment as TPF-339 builds it.
var shopUpgrade = cli.CmdOf(cli.HelmApp, "upgrade", "--install", "--namespace=ns-a", "--values=workspace/ns-a---shop/install-values.yaml", "--", "shop", "workspace/ns-a---shop/shop")

// assertRefusedAtThePull asserts the refusal as 4.1 of the design says: the
// helm pull is the last command of the deployment and no command is a helm
// upgrade of a deployment.
func assertRefusedAtThePull(t *testing.T, p *cli.PassRecorder) {
	t.Helper()
	mine := ofTheDeployment(p.Commands())
	if len(mine) == 0 || !isPull(mine[len(mine)-1]) {
		t.Errorf("the pull is not the last command of the deployment: %v", mine)
	}
	if got := upgradesIn(p.Commands()); len(got) != 0 {
		t.Errorf("upgrades ran: %v", got)
	}
}

func assertOneEvent(t *testing.T, p *cli.PassRecorder, sentence string) {
	t.Helper()
	events := p.Events()
	if len(events) != 1 || events[0].DeploymentName != "ns-a---shop" || events[0].Namespace != "ns-a" || events[0].Phase != "HELM_INSTALL" || events[0].Message != sentence {
		t.Errorf("events %+v", events)
	}
}

func assertNoWorkDirs(t *testing.T) {
	t.Helper()
	for _, name := range []string{".pull", ".unpack"} {
		if exists(t, cvDir+name) {
			t.Errorf("%s is still there", name)
		}
	}
}

// withObsolete adds an obsolete deployment whose removal runs only when no
// deployment of the pass failed, so that its uninstall shows that the refusal
// was no error of the pass.
func withObsolete(t *testing.T) {
	t.Helper()
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
}

func assertObsoleteRemoved(t *testing.T, p *cli.PassRecorder) {
	t.Helper()
	if !holds(p.Commands(), uninstallGone) || exists(t, "workspace/ns-a---gone") {
		t.Errorf("the cleanup did not run, so the pass had an error: %v", p.Commands())
	}
}

// T-4005: the stored archive is the other fixture, the entry names the first,
// the pull leaves the other again, and one custom value changed.
func TestAnArchiveThatMatchesNoNamedDigestIsNotInstalledOnAValuesChange(t *testing.T) {
	inWorkspace(t)
	cvInstalled(t, "shop.tgz", cvFixture(t, cvOther), "1.2.3")
	withObsolete(t)
	before := cvTree(t, cvDir+"shop")
	p := cvPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", cvFirstSha256)), pull: cvFixture(t, cvOther), values: cvChangedValues, released: true})
	assertRefusedAtThePull(t, p)
	assertOneEvent(t, p, cvDigestSentence)
	if cvRead(t, cvDir+"shop.tgz") != string(cvFixture(t, cvOther)) {
		t.Error("the stored archive changed")
	}
	if got := cvTree(t, cvDir+"shop"); !reflect.DeepEqual(got, before) {
		t.Errorf("the chart directory changed: %v", got)
	}
	if got := cvRead(t, cvDir+"last_version"); got != "1.2.3\n" {
		t.Errorf("last_version is %q", got)
	}
	assertNoWorkDirs(t)
	assertObsoleteRemoved(t, p)
}

// T-4076: the same on a version change.
func TestAnArchiveThatMatchesNoNamedDigestIsNotInstalledOnAVersionChange(t *testing.T) {
	inWorkspace(t)
	cvInstalled(t, "shop-1.2.2.tgz", []byte("old-chart"), "1.2.2")
	withObsolete(t)
	before := cvTree(t, cvDir+"shop")
	p := cvPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", cvFirstSha256)), pull: cvFixture(t, cvOther), values: cvValues, released: true})
	assertRefusedAtThePull(t, p)
	assertOneEvent(t, p, cvDigestSentence)
	if got := cvArchives(t); !reflect.DeepEqual(got, []string{"shop-1.2.2.tgz"}) || cvRead(t, cvDir+"shop-1.2.2.tgz") != "old-chart" {
		t.Errorf("the archives are %v", got)
	}
	if got := cvTree(t, cvDir+"shop"); !reflect.DeepEqual(got, before) {
		t.Errorf("the chart directory changed: %v", got)
	}
	if got := cvRead(t, cvDir+"last_version"); got != "1.2.2\n" {
		t.Errorf("last_version is %q", got)
	}
	assertNoWorkDirs(t)
	assertObsoleteRemoved(t, p)
}

// T-4077: the same for a chart that was never installed.
func TestAnArchiveThatMatchesNoNamedDigestIsNotInstalledTheFirstTime(t *testing.T) {
	inWorkspace(t)
	withObsolete(t)
	p := cvPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", cvFirstSha256)), pull: cvFixture(t, cvOther), values: cvValues})
	assertRefusedAtThePull(t, p)
	assertOneEvent(t, p, cvDigestSentence)
	if got := cvArchives(t); len(got) != 0 {
		t.Errorf("the archives are %v", got)
	}
	for _, name := range []string{"shop", "last_version"} {
		if exists(t, cvDir+name) {
			t.Errorf("%s is there", name)
		}
	}
	assertNoWorkDirs(t)
	assertObsoleteRemoved(t, p)
}

// T-4078: the control. The fixtures of T-4005, T-4076 and T-4077, each with
// the entry naming the digest of the bytes that are stored or pulled.
func TestTheSameFixturesWithTheMatchingDigestRunTheUpgrade(t *testing.T) {
	afterTheMerge := func(t *testing.T, cmds []cli.Rec) {
		t.Helper()
		mine := ofTheDeployment(cmds)
		merge := -1
		for i, c := range mine {
			if c.Program == cli.RearmCliApp && len(c.Args) > 1 && c.Args[1] == "helmvalues" {
				merge = i
			}
		}
		ups := upgradesIn(cmds)
		if len(ups) != 1 || !reflect.DeepEqual(ups[0], shopUpgrade) {
			t.Fatalf("the upgrades are %v", ups)
		}
		at := -1
		for i, c := range mine {
			if reflect.DeepEqual(c, shopUpgrade) {
				at = i
			}
		}
		if merge < 0 || at < merge {
			t.Errorf("the upgrade is not after the values merge: %v", mine)
		}
	}
	t.Run("the values change", func(t *testing.T) {
		inWorkspace(t)
		cvInstalled(t, "shop.tgz", cvFixture(t, cvOther), "1.2.3")
		p := cvPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", cvOtherSha256)), pull: cvFixture(t, cvOther), values: cvChangedValues, released: true})
		if n := pullsIn(p.Commands()); n != 0 {
			t.Errorf("%d pulls", n)
		}
		afterTheMerge(t, p.Commands())
	})
	t.Run("the version change", func(t *testing.T) {
		inWorkspace(t)
		cvInstalled(t, "shop-1.2.2.tgz", []byte("old-chart"), "1.2.2")
		p := cvPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", cvOtherSha256)), pull: cvFixture(t, cvOther), values: cvValues, released: true})
		if n := pullsIn(p.Commands()); n != 1 {
			t.Errorf("%d pulls", n)
		}
		afterTheMerge(t, p.Commands())
		if got := cvRead(t, cvDir+"last_version"); got != "1.2.3\n" {
			t.Errorf("last_version is %q", got)
		}
		if got := cvArchives(t); !reflect.DeepEqual(got, []string{"shop.tgz"}) || cvRead(t, cvDir+"shop.tgz") != string(cvFixture(t, cvOther)) {
			t.Errorf("the archives are %v", got)
		}
	})
	t.Run("the first install", func(t *testing.T) {
		inWorkspace(t)
		p := cvPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", cvOtherSha256)), pull: cvFixture(t, cvOther), values: cvValues})
		if n := pullsIn(p.Commands()); n != 1 {
			t.Errorf("%d pulls", n)
		}
		afterTheMerge(t, p.Commands())
		if got := cvRead(t, cvDir+"last_version"); got != "1.2.3\n" {
			t.Errorf("last_version is %q", got)
		}
		if got := cvArchives(t); !reflect.DeepEqual(got, []string{"shop.tgz"}) || cvRead(t, cvDir+"shop.tgz") != string(cvFixture(t, cvOther)) {
			t.Errorf("the archives are %v", got)
		}
	})
}

// T-4007: verification changes no release. Two passes with the stored
// archive matching and nothing changed, a third with a changed value, a
// fourth with nothing changed again.
func TestVerificationAloneInstallsNothingAndAValuesChangeInstallsFromTheStoredChart(t *testing.T) {
	inWorkspace(t)
	cvInstalled(t, "shop.tgz", cvFixture(t, cvFirst), "1.2.3")
	e := cvEntry("1.2.3", cvFirstSha256)
	// The agent writes this into Chart.yaml at an install.
	e.AppVersion = "9.9.9"
	w := cvWorld{export: cli.ExportJSON(e), pull: cvFixture(t, cvFirst), values: cvValues, released: true}
	p := cvPass(t, w)
	if n, ups := pullsIn(p.Commands()), upgradesIn(p.Commands()); n != 0 || len(ups) != 0 {
		t.Fatalf("pass 1: %d pulls, upgrades %v", n, ups)
	}
	if cvRead(t, cvDir+"shop/templates/configmap.yaml") != "kind: ConfigMap\nmetadata:\n  name: shop-a\n" || exists(t, cvDir+"shop/marker") {
		t.Fatal("pass 1 did not unpack the stored archive")
	}
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	files := []string{"shop/Chart.yaml", "shop/values.yaml", "shop/templates/configmap.yaml"}
	for _, f := range files {
		if err := os.Chtimes(cvDir+f, old, old); err != nil {
			t.Fatal(err)
		}
	}
	p = cvPass(t, w)
	if n, ups := pullsIn(p.Commands()), upgradesIn(p.Commands()); n != 0 || len(ups) != 0 {
		t.Fatalf("pass 2: %d pulls, upgrades %v", n, ups)
	}
	for _, f := range files {
		if info, err := os.Stat(cvDir + f); err != nil || !info.ModTime().Equal(old) {
			t.Errorf("pass 2 wrote %s", f)
		}
	}
	w.values = cvChangedValues
	p = cvPass(t, w)
	if n, ups := pullsIn(p.Commands()), upgradesIn(p.Commands()); n != 0 || len(ups) != 1 || !reflect.DeepEqual(ups[0], shopUpgrade) {
		t.Fatalf("pass 3: %d pulls, upgrades %v", n, ups)
	}
	p = cvPass(t, w)
	if n, ups := pullsIn(p.Commands()), upgradesIn(p.Commands()); n != 0 || len(ups) != 0 {
		t.Fatalf("pass 4: %d pulls, upgrades %v", n, ups)
	}
	if len(p.Events()) != 0 {
		t.Errorf("events %+v", p.Events())
	}
}

// T-4012: after the refusal of T-4005, with the changed value still waiting,
// the refusal is given again without a pull for ten minutes, unless the named
// digests change.
func TestARefusedPullIsRepeatedOnlyAfterTenMinutesOrForOtherDigests(t *testing.T) {
	inWorkspace(t)
	cvInstalled(t, "shop.tgz", cvFixture(t, cvOther), "1.2.3")
	start := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	now := start
	cli.SetChartClock(t, func() time.Time { return now })
	w := cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", cvFirstSha256)), pull: cvFixture(t, cvOther), values: cvChangedValues, released: true}
	p := cvPass(t, w)
	assertRefusedAtThePull(t, p)
	for _, c := range []struct {
		after  time.Duration
		sha256 string
		pulls  int
	}{
		{time.Minute, cvFirstSha256, 0},
		{9*time.Minute + 59*time.Second, cvFirstSha256, 0},
		{10 * time.Minute, cvFirstSha256, 1},
		{11 * time.Minute, strings.Repeat("0", 64), 1},
	} {
		now = start.Add(c.after)
		w.export = cli.ExportJSON(cvEntry("1.2.3", c.sha256))
		p := cvPass(t, w)
		if n := pullsIn(p.Commands()); n != c.pulls {
			t.Errorf("after %v: %d pulls, want %d", c.after, n, c.pulls)
		}
		if ups := upgradesIn(p.Commands()); len(ups) != 0 {
			t.Errorf("after %v: upgrades %v", c.after, ups)
		}
		if events := p.Events(); len(events) != 1 || !strings.Contains(events[0].Message, "rule CHART_DIGEST.") {
			t.Errorf("after %v: events %+v", c.after, events)
		}
	}
}

// T-4013: a refused entry and one after it in one pass, and an obsolete
// directory.
func TestARefusedEntryLeavesTheNextEntryAndTheCleanupRunning(t *testing.T) {
	inWorkspace(t)
	cvInstalled(t, "shop.tgz", cvFixture(t, cvOther), "1.2.3")
	withObsolete(t)
	second := entry("ns-b---shop", chartAddress)
	second.HashAlg, second.Hash = "SHA-256", cvOtherSha256
	p := cvPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", cvFirstSha256), second), pull: cvFixture(t, cvOther), values: cvChangedValues, released: true, namespaces: "ns-a ns-b"})
	want := cli.CmdOf(cli.HelmApp, "upgrade", "--install", "--namespace=ns-b", "--values=workspace/ns-b---shop/install-values.yaml", "--", "shop", "workspace/ns-b---shop/shop")
	if ups := upgradesIn(p.Commands()); len(ups) != 1 || !reflect.DeepEqual(ups[0], want) {
		t.Errorf("the upgrades are %v", ups)
	}
	assertObsoleteRemoved(t, p)
	if !exists(t, cvDir+"shop.tgz") || holds(p.Commands(), cli.CmdOf(cli.HelmApp, "uninstall", "--namespace=ns-a", "--ignore-not-found", "--", "shop")) {
		t.Error("the refused deployment was cleaned up")
	}
	if got := p.WatcherLists(); !reflect.DeepEqual(got, []string{"ns-a,ns-b"}) {
		t.Errorf("the watcher namespaces %q", got)
	}
}

// T-4014: in an Argo mode a refused chart is not handed to Argo CD; with the
// matching digest the same fixture writes the changed application.
func TestInAnArgoModeARefusedChartWritesNoApplication(t *testing.T) {
	for _, c := range []struct {
		name    string
		sha256  string
		refused bool
	}{{"refused", cvFirstSha256, true}, {"the control", cvOtherSha256, false}} {
		t.Run(c.name, func(t *testing.T) {
			inWorkspace(t)
			cli.WithArgo(t)
			cvInstalled(t, "shop.tgz", cvFixture(t, cvOther), "1.2.3")
			cvPut(t, cvDir+"argo-app.yaml", []byte("the application of the last install\n"))
			// The Application of the last install is in the cluster with its
			// uid: the write of this pass is an apply carrying it.
			p := cli.RecordPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", c.sha256)), pull: cvFixture(t, cvOther), values: cvChangedValues, released: true}.answer)
			p.Cluster().Put(appR, "rearm-cd", "ns-a---shop", strings.Replace(appLeft, `"namespace":"argocd"`, `"namespace":"rearm-cd"`, 1))
			controller.RunPass()
			apply := cli.CmdOf(cli.KubectlApp, "apply", "--filename=workspace/ns-a---shop/argo-app.yaml", "--output=jsonpath={.metadata.uid}")
			if c.refused {
				assertRefusedAtThePull(t, p)
				assertOneEvent(t, p, cvDigestSentence)
				if cvRead(t, cvDir+"argo-app.yaml") != "the application of the last install\n" || holds(p.Commands(), apply) {
					t.Error("the application was written")
				}
				return
			}
			if n := pullsIn(p.Commands()); n != 0 {
				t.Errorf("%d pulls", n)
			}
			if !strings.Contains(cvRead(t, cvDir+"argo-app.yaml"), "replicaCount: 2") {
				t.Errorf("the application does not hold the changed value: %q", cvRead(t, cvDir+"argo-app.yaml"))
			}
			mine := ofTheDeployment(p.Commands())
			merge, at := -1, -1
			for i, c := range mine {
				if c.Program == cli.RearmCliApp && len(c.Args) > 1 && c.Args[1] == "helmvalues" {
					merge = i
				}
				if reflect.DeepEqual(c, apply) {
					at = i
				}
			}
			if merge < 0 || at < merge {
				t.Errorf("the application was not applied after the values merge: %v", mine)
			}
		})
	}
}

// T-4019: a stored archive that matches and that the unpacking refuses fails
// the deployment on every pass and pulls nothing.
func TestAStoredArchiveTheUnpackingRefusesFailsTheDeploymentAndIsKept(t *testing.T) {
	inWorkspace(t)
	bad := cli.LinkChartArchive(t, "shop")
	cvInstalled(t, "shop.tgz", bad, "1.2.3")
	w := cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", cli.Sha256Hex(bad))), pull: cvFixture(t, cvFirst), values: cvChangedValues, released: true}
	for pass := 1; pass <= 2; pass++ {
		p := cvPass(t, w)
		events := p.Events()
		if len(events) != 1 || events[0].Phase != "HELM_INSTALL" || !strings.Contains(events[0].Message+events[0].Detail, "CHART_ARCHIVE") {
			t.Errorf("pass %d: events %+v", pass, events)
		}
		if cvRead(t, cvDir+"shop.tgz") != string(bad) || cvRead(t, cvDir+"shop/marker") != "marker\n" {
			t.Errorf("pass %d: the stored archive or the marker changed", pass)
		}
		assertNoWorkDirs(t)
		// After the credentials step nothing runs: no pull, no values merge,
		// no install.
		for _, c := range ofTheDeployment(p.Commands()) {
			joined := strings.Join(c.Args, " ")
			if c.Program == cli.HelmApp || strings.HasPrefix(joined, "devops helmvalues") || strings.HasPrefix(joined, "devops replacetags") || strings.HasPrefix(joined, "devops instprops") {
				t.Errorf("pass %d: a command ran after the refusal: %v", pass, c)
			}
		}
	}
}

// T-4075: a pulled archive that matches and that the unpacking refuses leaves
// everything in place, and is pulled again only after ten minutes.
func TestAPulledArchiveTheUnpackingRefusesLeavesEverythingInPlace(t *testing.T) {
	for _, c := range []struct {
		name    string
		archive func(t *testing.T) []byte
	}{
		{"a link entry", func(t *testing.T) []byte { return cli.LinkChartArchive(t, "shop") }},
		{"one entry over the limit", func(t *testing.T) []byte {
			cli.SetArchiveEntryLimit(t, 5)
			return cli.ChartArchiveOfEmptyFiles(t, "shop", 6)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			inWorkspace(t)
			bad := c.archive(t)
			cvInstalled(t, "shop-1.2.2.tgz", []byte("old-chart"), "1.2.2")
			start := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
			now := start
			cli.SetChartClock(t, func() time.Time { return now })
			w := cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", cli.Sha256Hex(bad))), pull: bad, values: cvValues, released: true}
			check := func(when string, p *cli.PassRecorder, pulls int) {
				t.Helper()
				events := p.Events()
				if len(events) != 1 || events[0].Phase != "HELM_INSTALL" || !strings.Contains(events[0].Message+events[0].Detail, "CHART_ARCHIVE") {
					t.Errorf("%s: events %+v", when, events)
				}
				if got := cvArchives(t); !reflect.DeepEqual(got, []string{"shop-1.2.2.tgz"}) || cvRead(t, cvDir+"shop-1.2.2.tgz") != "old-chart" {
					t.Errorf("%s: the archives are %v", when, got)
				}
				if cvRead(t, cvDir+"shop/marker") != "marker\n" || cvRead(t, cvDir+"last_version") != "1.2.2\n" {
					t.Errorf("%s: the chart directory or last_version changed", when)
				}
				assertNoWorkDirs(t)
				if ups := upgradesIn(p.Commands()); len(ups) != 0 {
					t.Errorf("%s: upgrades %v", when, ups)
				}
				if n := pullsIn(p.Commands()); n != pulls {
					t.Errorf("%s: %d pulls, want %d", when, n, pulls)
				}
			}
			check("the first pass", cvPass(t, w), 1)
			now = start.Add(time.Minute)
			check("a minute later", cvPass(t, w), 0)
			now = start.Add(10 * time.Minute)
			check("ten minutes later", cvPass(t, w), 1)
		})
	}
}

// cvRefusedWithoutDigest is the fixture of T-4035: a deployment directory with
// a record, a stored archive, a chart directory and last_version; the custom
// values changed and a newer version is on the plan.
func cvRefusedWithoutDigest(t *testing.T) {
	t.Helper()
	cvInstalled(t, "shop.tgz", cvFixture(t, cvFirst), "1.2.2")
	cli.WriteRecord(t, "ns-a---shop", "ns-a", "shop", chartAddress)
}

// T-4035: an entry without a digest is refused before any command.
func TestAnEntryWithoutADigestIsRefusedBeforeAnyCommand(t *testing.T) {
	inWorkspace(t)
	cvRefusedWithoutDigest(t)
	withObsolete(t)
	before := cvTree(t, cvDir)
	p := cvPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", "")), pull: cvFixture(t, cvFirst), values: cvChangedValues, released: true})
	if mine := ofTheDeployment(p.Commands()); len(mine) != 0 {
		t.Errorf("commands for the entry: %v", mine)
	}
	if got := cvTree(t, cvDir); !reflect.DeepEqual(got, before) {
		t.Errorf("the directory changed: %v", got)
	}
	assertOneEvent(t, p, cvNoDigestSentence)
	assertObsoleteRemoved(t, p)

	// Without a directory none is made.
	if err := os.RemoveAll(cvDir); err != nil {
		t.Fatal(err)
	}
	p = cvPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", "")), pull: cvFixture(t, cvFirst), values: cvChangedValues, released: true})
	if exists(t, cvDir) {
		t.Error("a directory was made")
	}
	if mine := ofTheDeployment(p.Commands()); len(mine) != 0 {
		t.Errorf("commands for the entry: %v", mine)
	}
}

// T-4036: a chart refused for a missing digest is still uninstalled, by its
// integration type and when it leaves the plan.
func TestARefusedChartIsStillUninstalledBothWays(t *testing.T) {
	removal := removalsOf("ns-a", "ns-a---shop", "shop")
	for _, c := range []struct {
		name   string
		export func() string
	}{
		{"the type UNINSTALL", func() string {
			e := cvEntry("1.2.3", "")
			e.Integration = "UNINSTALL"
			return cli.ExportJSON(e)
		}},
		{"off the plan", func() string {
			other := entry("ns-b---shop", chartAddress)
			other.HashAlg, other.Hash = "SHA-256", cvFirstSha256
			return cli.ExportJSON(other)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			inWorkspace(t)
			cvRefusedWithoutDigest(t)
			p := cvPass(t, cvWorld{export: c.export(), pull: cvFixture(t, cvFirst), values: cvValues, released: true, namespaces: "ns-a ns-b"})
			for _, r := range removal {
				if !holds(p.Commands(), r) {
					t.Errorf("no %v in %v", r, p.Commands())
				}
			}
			if exists(t, cvDir) {
				t.Error("the directory is still there")
			}
			for _, e := range p.Events() {
				if strings.Contains(e.Message, "CHART_NO_DIGEST") {
					t.Errorf("an event of the refusal: %+v", e)
				}
			}
		})
	}
}

// T-4038: only md5, only sha1, or a sha256 of 63 characters is no usable
// digest.
func TestAWeakOrShortDigestIsNoDigest(t *testing.T) {
	for _, c := range []struct{ alg, value, reason string }{
		{"MD5", strings.Repeat("a", 32), "only md5 or sha1"},
		{"SHA-1", strings.Repeat("a", 40), "only md5 or sha1"},
		{"SHA-256", cvFirstSha256[:63], "wrong length"},
	} {
		t.Run(c.alg, func(t *testing.T) {
			inWorkspace(t)
			logs := cli.ObserveLog(t)
			cvRefusedWithoutDigest(t)
			before := cvTree(t, cvDir)
			e := cvEntry("1.2.3", "")
			e.HashAlg, e.Hash = c.alg, c.value
			p := cvPass(t, cvWorld{export: cli.ExportJSON(e), pull: cvFixture(t, cvFirst), values: cvChangedValues, released: true})
			if mine := ofTheDeployment(p.Commands()); len(mine) != 0 {
				t.Errorf("commands for the entry: %v", mine)
			}
			if got := cvTree(t, cvDir); !reflect.DeepEqual(got, before) {
				t.Errorf("the directory changed")
			}
			assertOneEvent(t, p, cvNoDigestSentence)
			lines := logs.FilterMessage("chart refused").All()
			if len(lines) != 1 || lines[0].ContextMap()["reason"] != c.reason || lines[0].ContextMap()["rule"] != "CHART_NO_DIGEST" {
				t.Errorf("the lines are %v", lines)
			}
		})
	}
}

// T-4039: the summary line counts the entries without a digest and those
// refused by their digest.
func TestTheSummaryCountsTheChartsWithoutADigestAndTheRefusedOnes(t *testing.T) {
	inWorkspace(t)
	logs := cli.ObserveLog(t)
	verified := func(group string) cli.TestEntry {
		e := entry(group, chartAddress)
		e.HashAlg, e.Hash = "SHA-256", cvFirstSha256
		return e
	}
	without := entry("ns-c---shop", chartAddress)
	without.HashAlg, without.Hash = "", ""
	mismatch := entry("ns-d---shop", chartAddress)
	mismatch.HashAlg, mismatch.Hash = "SHA-256", cvOtherSha256
	skipped := verified("ns-e---shop")
	skipped.Integration = "NONE"
	cvPass(t, cvWorld{export: cli.ExportJSON(verified("ns-a---shop"), verified("ns-b---shop"), without, mismatch, skipped),
		pull: cvFixture(t, cvFirst), values: cvValues, namespaces: "ns-a ns-b ns-c ns-d ns-e"})
	all := logs.All()
	summary, lastRefusal := -1, -1
	for i, l := range all {
		switch l.Message {
		case "export checked":
			summary = i
		case "chart refused":
			lastRefusal = i
		}
	}
	if summary < 0 || summary < lastRefusal {
		t.Fatalf("the summary is not after the loop: %d %d", summary, lastRefusal)
	}
	ctx := all[summary].ContextMap()
	for field, want := range map[string]int64{"entries": 5, "accepted": 4, "skipped": 1, "refused": 0, "withoutDigest": 1, "digestMismatch": 1} {
		if ctx[field] != want {
			t.Errorf("%s is %v, want %d", field, ctx[field], want)
		}
	}
}
