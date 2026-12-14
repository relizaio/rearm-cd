package cli

// TPF-359 mutation round 7: the cleanup of an obsolete directory, the owners of a pass and
// HasRecord after the merge with TPF-398. Every test names the change of the code that fails it.

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

// triples writes the owners as name|namespace|chart.
func triples(o ReleaseOwners) []string {
	var out []string
	for _, w := range o.list {
		out = append(out, fmt.Sprintf("%s|%s|%s", w.name, w.namespace, w.chart))
	}
	return out
}

func sameList(got, want []string) bool { return strings.Join(got, "\n") == strings.Join(want, "\n") }

const agentOwners1, agentOwners2 = "rearm-cd|rearm-cd|rearm-cd", "rearm-cd|rearm-cd|rearm-watcher"

// A directory that cannot be opened (no read or no search permission) is not a directory the cleanup can look
// into: it is left, nothing runs, and the cleanup gives no error. Fails when the not-exist test also
// takes a permission error as a missing directory, and when the not-usable branch gives its error back.
func TestAnObsoleteDirectoryThatCannotBeOpenedIsLeftAloneAndGivesNoError(t *testing.T) {
	notRoot(t)
	for _, mode := range []os.FileMode{0000, 0100, 0300} {
		withAgentState(t)
		t.Chdir(t.TempDir())
		name := obsoleteWithRecord(t, goldenName, goldenNs, goldenChartUri)
		if err := os.Chmod(name.Dir(), mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(name.Dir(), 0700) })
		logs := observeLog(t)
		r := record(t, nil)
		if err := DeleteObsoleteDeployment(name, ReleaseOwners{}); err != nil {
			t.Errorf("mode %o: the cleanup gave %v", mode, err)
		}
		assertCommands(t, r)
		lines := logs.FilterLevelExact(zapcore.WarnLevel).All()
		if len(lines) != 1 || lines[0].Message != "obsolete deployment directory is not usable" || lines[0].ContextMap()["key"] != goldenName {
			t.Errorf("mode %o: the warning lines are %v", mode, lines)
		}
		os.Chmod(name.Dir(), 0700)
		if !exists(goldenDir + RecordedDeloyedData) {
			t.Errorf("mode %o: the record went", mode)
		}
	}
}

// A link in the place of the directory gives no error either (nothing is followed, nothing runs).
func TestAnObsoleteDirectoryThatIsALinkGivesNoError(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	os.MkdirAll("workspace", 0700)
	os.MkdirAll("elsewhere", 0700)
	os.Symlink("../elsewhere", "workspace/"+obsoleteKey)
	r := record(t, nil)
	if err := DeleteObsoleteDeployment(obsoleteWebShop(t), ReleaseOwners{}); err != nil {
		t.Errorf("the cleanup gave %v", err)
	}
	assertCommands(t, r)
}

// The two lines that say what is uninstalled, with the chart and the namespace (the text is the code's:
// the line of Argo CD has no blank before the name).
func TestTheUninstallOfAnObsoleteDeploymentIsAnnouncedByOneInfoLine(t *testing.T) {
	for argo, want := range map[bool]string{
		false: "Uninstalling chart shop from namespace ns-a",
		true:  "Uninstalling argo application for releasens-a---shop from namespace ns-a",
	} {
		withAgentState(t)
		argoInfo = ArgoInfo{IsArgoEnabled: argo}
		t.Chdir(t.TempDir())
		name := obsoleteWithRecord(t, goldenName, goldenNs, goldenChartUri)
		logs := observeLog(t)
		record(t, nil)
		if err := DeleteObsoleteDeployment(name, ReleaseOwners{}); err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, e := range logs.FilterLevelExact(zapcore.InfoLevel).All() {
			lines = append(lines, e.Message)
		}
		if !sameList(lines, []string{want}) {
			t.Errorf("argo %v: the info lines are %q, want %q", argo, lines, want)
		}
	}
}

// The directory is closed before the first program starts: a program of the cleanup runs with no
// descriptor of the directory held open. Fails when the closing is moved to the end of the function.
func TestTheCleanupHoldsNoDescriptorOfTheDirectoryWhileAProgramRuns(t *testing.T) {
	for _, withRecord := range []bool{true, false} {
		withAgentState(t)
		t.Chdir(t.TempDir())
		var name DeploymentName
		if withRecord {
			name = obsoleteWithRecord(t, goldenName, goldenNs, goldenChartUri)
		} else {
			name = uncheckedName(goldenName)
			os.MkdirAll(name.Dir(), 0700)
		}
		before := countOpenDescriptors(t)
		var during []int
		record(t, func(c command, n int) (runResult, error) {
			during = append(during, countOpenDescriptors(t))
			return runResult{}, nil
		})
		if err := DeleteObsoleteDeployment(name, ReleaseOwners{}); err != nil {
			t.Fatal(err)
		}
		if len(during) == 0 {
			t.Fatal("no program ran")
		}
		for i, n := range during {
			if n > before {
				t.Errorf("record %v: %d descriptors before the cleanup, %d while program %d ran", withRecord, before, n, i)
			}
		}
	}
}

func TestOwnersOfPassLooksAtEveryMarkedDirectoryAndCountsOnlyAGoodRecord(t *testing.T) {
	good := func(t *testing.T) DeploymentName {
		return obsoleteWithRecord(t, "ns-a---new-shop", goldenNs, goldenChartUri)
	}
	wantGood := "ns-a---new-shop|ns-a|shop"
	for _, c := range []struct {
		name  string
		build func(t *testing.T) ([]RearmDeployment, []DeploymentName)
		want  []string
		logs  int
	}{
		{"a missing directory does not end the list", func(t *testing.T) ([]RearmDeployment, []DeploymentName) {
			return nil, []DeploymentName{uncheckedName("ns-a---gone"), good(t)}
		}, []string{wantGood}, 0},
		{"a record that is a link is no owner and is one error line", func(t *testing.T) ([]RearmDeployment, []DeploymentName) {
			n := good(t)
			other := uncheckedName("ns-a---linked")
			os.MkdirAll(other.Dir(), 0700)
			os.Symlink("../new-shop-record.json", other.Dir()+RecordedDeloyedData)
			os.WriteFile("workspace/new-shop-record.json", []byte(goldenRecord), 0600)
			return nil, []DeploymentName{other, n}
		}, []string{wantGood}, 1},
		{"a record that is a dangling link is no owner and is one error line", func(t *testing.T) ([]RearmDeployment, []DeploymentName) {
			n := good(t)
			other := uncheckedName("ns-a---dangling")
			os.MkdirAll(other.Dir(), 0700)
			os.Symlink("nowhere.json", other.Dir()+RecordedDeloyedData)
			return nil, []DeploymentName{other, n}
		}, []string{wantGood}, 1},
		{"a record of another name is no owner and logs nothing", func(t *testing.T) ([]RearmDeployment, []DeploymentName) {
			n := good(t)
			other := uncheckedName("ns-a---not-mine")
			os.MkdirAll(other.Dir(), 0700)
			os.WriteFile(other.Dir()+RecordedDeloyedData, []byte(goldenRecord), 0600)
			return nil, []DeploymentName{other, n}
		}, []string{wantGood}, 0},
		{"a record in a directory of the agent's namespace is an owner", func(t *testing.T) ([]RearmDeployment, []DeploymentName) {
			return nil, []DeploymentName{obsoleteWithRecord(t, "rearm-cd---extra", goldenAgentNs, "registry.example.com/charts/extra")}
		}, []string{"rearm-cd---extra|rearm-cd|extra"}, 0},
		{"an UNINSTALL entry is skipped and the next one counts", func(t *testing.T) ([]RearmDeployment, []DeploymentName) {
			gone := uncheckedDeployment("ns-a---gone", goldenNs, "p", goldenChartUri, goldenVersion, goldenValues, goldenAppVer)
			gone.IntegrationType = TypeUninstall
			next := uncheckedDeployment("ns-a---next", goldenNs, "p", "registry.example.com/charts/next", goldenVersion, goldenValues, goldenAppVer)
			return []RearmDeployment{*gone, *next}, nil
		}, []string{"ns-a---next|ns-a|next"}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			os.MkdirAll("workspace", 0700)
			managed, marked := c.build(t)
			logs := observeLog(t)
			got := triples(OwnersOfPass(managed, marked))
			want := append(append([]string{}, c.want...), agentOwners1, agentOwners2)
			if !sameList(got, want) {
				t.Errorf("owners %q, want %q", got, want)
			}
			if n := len(logs.FilterLevelExact(zapcore.ErrorLevel).All()); n != c.logs {
				t.Errorf("%d error lines, want %d: %v", n, c.logs, logs.All())
			}
		})
	}
}

// A marked directory closes its descriptor whether it holds a record or not, and so does HasRecord.
func TestOwnersOfPassAndHasRecordCloseEveryDirectoryTheyOpen(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	with := obsoleteWithRecord(t, "ns-a---with", goldenNs, goldenChartUri)
	without := uncheckedName("ns-a---without")
	os.MkdirAll(without.Dir(), 0700)
	missing := uncheckedName("ns-a---missing")
	noLeak(t, "the owners of a pass", func(int) { OwnersOfPass(nil, []DeploymentName{with, without, missing}) })
	noLeak(t, "a record that is there", func(int) { HasRecord(with) })
	noLeak(t, "no record", func(int) { HasRecord(without) })
	noLeak(t, "no directory", func(int) { HasRecord(missing) })
}

// HasRecord says whether the directory holds anything at the name of the record: a file, a link (a
// dangling one too) or a directory counts, a missing directory and a link in the place of the directory do not.
func TestHasRecordSaysWhatIsAtTheNameOfTheRecord(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	os.MkdirAll("workspace", 0700)
	mk := func(name string, f func(dir string)) DeploymentName {
		n := uncheckedName(name)
		os.MkdirAll(n.Dir(), 0700)
		f(n.Dir())
		return n
	}
	os.MkdirAll("elsewhere", 0700)
	os.WriteFile("elsewhere/"+RecordedDeloyedData, []byte(goldenRecord), 0600)
	os.Symlink("../elsewhere", "workspace/ns-a---dirlink")
	for _, c := range []struct {
		what string
		name DeploymentName
		want bool
	}{
		{"no directory", uncheckedName("ns-a---missing"), false},
		{"a link in the place of the directory", uncheckedName("ns-a---dirlink"), false},
		{"an empty directory", mk("ns-a---empty", func(string) {}), false},
		{"another file", mk("ns-a---other", func(d string) { os.WriteFile(d+LastVersionFile, []byte("1.0.0"), 0600) }), false},
		{"a file", mk("ns-a---file", func(d string) { os.WriteFile(d+RecordedDeloyedData, []byte("x"), 0600) }), true},
		{"a link to a file", mk("ns-a---link", func(d string) { os.Symlink("../../elsewhere/"+RecordedDeloyedData, d+RecordedDeloyedData) }), true},
		{"a dangling link", mk("ns-a---dangling", func(d string) { os.Symlink("nowhere", d+RecordedDeloyedData) }), true},
		{"a directory", mk("ns-a---isdir", func(d string) { os.MkdirAll(d+RecordedDeloyedData, 0700) }), true},
	} {
		if got := HasRecord(c.name); got != c.want {
			t.Errorf("%s: HasRecord is %v, want %v", c.what, got, c.want)
		}
	}
}
