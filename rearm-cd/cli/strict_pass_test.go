package cli_test

// TPF-383 (child 1), strict image mode in whole passes: the mode off is
// today's (T-5203 (b), (c)); an Argo CD mode writes nothing while it is on
// (T-5212); a refusal of one deployment does not stop the others and stays
// due (T-5213); which outcomes stay due (T-5214); one render per install
// (T-5215); the agent's own chart without the value (T-5248) and the mode off
// for the own release (T-5250).

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
	"go.uber.org/zap/zaptest/observer"
)

const strictHub = "https://hub.example.com"

// upgradeAnswer is what the install command of one release answers: its exit
// status and the result it writes (none when noFile).
type upgradeAnswer struct {
	status int
	result string
	noFile bool
}

// strictWorld answers the commands of a pass in strict mode. Every command it
// does not name is answered by the world.
type strictWorld struct {
	t        *testing.T
	w        world
	answers  map[string]upgradeAnswer // by release
	archives map[string][]byte        // by chart: the archive a pull leaves
	upgrades map[string]int           // installs per release in this pass
}

func newStrictWorld(t *testing.T, export string) *strictWorld {
	return &strictWorld{t: t, w: world{export: export}, answers: map[string]upgradeAnswer{}, archives: map[string][]byte{}}
}

func (s *strictWorld) answer(program string, args []string) (string, string, bool) {
	joined := strings.Join(args, " ")
	for _, a := range args {
		if program == string(cli.HelmApp) && (a == "template" || strings.HasPrefix(a, "--dry-run")) {
			s.t.Errorf("a second render: %s", joined)
		}
	}
	switch {
	case program == string(cli.KubectlApp) && strings.HasPrefix(joined, "get applications.argoproj.io "):
		// No output: the recorder's cluster answers the read (TPF-366), so the
		// Application is written by the checked create of cli/owned.go.
		return "", "", false
	case program == string(cli.RearmCliApp) && strings.HasPrefix(joined, "devops replacetags"):
		// The values of the diff and of the install, the same on every pass.
		for _, a := range args {
			if out, ok := strings.CutPrefix(a, "--outfile="); ok {
				if err := os.WriteFile(out, []byte("a: 1\n"), 0600); err != nil {
					panic(err)
				}
			}
		}
		return "", "", false
	case program == string(cli.HelmApp) && len(args) > 0 && args[0] == "list":
		return "NAME NAMESPACE\nrelease ns\n", "", false
	case program == string(cli.HelmApp) && len(args) > 0 && args[0] == "pull":
		chart := path.Base(args[len(args)-1])
		archive, ok := s.archives[chart]
		if !ok {
			break
		}
		for _, a := range args {
			if d, found := strings.CutPrefix(a, "--destination="); found {
				if err := os.MkdirAll(d, 0700); err != nil {
					panic(err)
				}
				if err := os.WriteFile(filepath.Join(d, chart+"-1.2.3.tgz"), archive, 0600); err != nil {
					panic(err)
				}
			}
		}
		return "", "", false
	case program == string(cli.HelmApp) && len(args) > 2 && args[0] == "upgrade" && args[len(args)-2] != "rearm-watcher":
		release := args[len(args)-2]
		if s.upgrades == nil {
			s.upgrades = map[string]int{}
		}
		s.upgrades[release]++
		if s.upgrades[release] > 1 {
			s.t.Errorf("a second helm upgrade of %s in one pass", release)
		}
		a := s.answers[release]
		if p := cli.ResultPathOf(args); p != "" && !a.noFile {
			if err := os.WriteFile(p, []byte(a.result), 0600); err != nil {
				panic(err)
			}
		}
		if a.status != 0 {
			return "", "Error: UPGRADE FAILED", true
		}
		return "", "", false
	}
	out, failed := s.w.answer(program, args)
	return out, "", failed
}

// strictPass runs one pass against the world.
func strictPass(t *testing.T, s *strictWorld) *cli.PassRecorder {
	t.Helper()
	s.upgrades = nil
	p := cli.RecordPassErr(t, s.answer)
	controller.RunPass()
	return p
}

// deploymentUpgrades are the helm upgrades of deployments (not the watcher's).
func deploymentUpgrades(cmds []cli.Rec) []cli.Rec {
	var found []cli.Rec
	for _, c := range cmds {
		if c.Program == cli.HelmApp && len(c.Args) > 2 && c.Args[0] == "upgrade" && c.Args[len(c.Args)-2] != "rearm-watcher" {
			found = append(found, c)
		}
	}
	return found
}

func releaseOf(c cli.Rec) string { return c.Args[len(c.Args)-2] }

// checkCommands are the commands of the check: helm show crds and devops
// checkimages.
func checkCommands(cmds []cli.Rec) []cli.Rec {
	var found []cli.Rec
	for _, c := range cmds {
		if (c.Program == cli.HelmApp && c.Args[0] == "show") || (c.Program == cli.RearmCliApp && len(c.Args) > 1 && c.Args[1] == "checkimages") {
			found = append(found, c)
		}
	}
	return found
}

func hasArgPrefix(c cli.Rec, prefix string) bool {
	for _, a := range c.Args {
		if strings.HasPrefix(a, prefix) {
			return true
		}
	}
	return false
}

// strictStillDue are the lines "install stays due" since the last call, by the
// word of their field after.
func strictStillDue(logs *observer.ObservedLogs) []string {
	var words []string
	for _, e := range logs.TakeAll() {
		if e.Message == stillDueMsg {
			words = append(words, fmt.Sprint(e.ContextMap()["deploymentName"], " ", e.ContextMap()["after"]))
		}
	}
	return words
}

// createApp is the write of the Application of ns-a---shop: the create of
// cli/owned.go, as no Application of that name is in the cluster (TPF-366).
var createApp = cli.CmdOf(cli.KubectlApp, "create", "--filename=workspace/ns-a---shop/argo-app.yaml",
	"--save-config=true", "--output=jsonpath={.metadata.uid}")

func recorded(t *testing.T, group string) bool {
	t.Helper()
	return exists(t, filepath.Join("workspace", group, "recorded-deployed-data.json"))
}

// T-5203 (b), (c)
func TestWithTheModeOffAPassIsTodays(t *testing.T) {
	for _, argo := range []bool{false, true} {
		t.Run(fmt.Sprint("argo ", argo), func(t *testing.T) {
			inWorkspace(t)
			if argo {
				cli.WithArgo(t)
			}
			dirs := cli.CountCheckDirs(t)
			s := newStrictWorld(t, cli.ExportJSON(entry("ns-a---shop", chartAddress)))
			p := strictPass(t, s)
			for _, c := range p.Commands() {
				if hasArgPrefix(c, "--post-renderer") {
					t.Errorf("a post-renderer argument in %v", c)
				}
			}
			if got := checkCommands(p.Commands()); len(got) != 0 {
				t.Errorf("commands of the check: %v", got)
			}
			if dirs.Calls() != 0 {
				t.Errorf("makeCheckDir called %d times", dirs.Calls())
			}
			if argo {
				if !holds(p.Commands(), createApp) {
					t.Errorf("the Application was not created: %v", p.Commands())
				}
			} else if ups := deploymentUpgrades(p.Commands()); len(ups) != 1 {
				t.Errorf("upgrades: %v", ups)
			}
			if !recorded(t, "ns-a---shop") {
				t.Error("not recorded")
			}
		})
	}
}

// T-5212 (W)
func TestInAnArgoModeEveryInstallWaitsWhileTheModeIsOn(t *testing.T) {
	inWorkspace(t)
	cli.WithArgo(t)
	cli.WithStrictImages(t, strictHub)
	logs := cli.ObserveLog(t)
	s := newStrictWorld(t, cli.ExportJSON(entry("ns-a---shop", chartAddress)))
	for i := 1; i <= 2; i++ {
		p := strictPass(t, s)
		if holds(p.Commands(), createApp) {
			t.Errorf("pass %d: the Application was created", i)
		}
		events := p.Events()
		if len(events) != 1 || events[0].Phase != cli.PhaseHelmInstall || events[0].Message != cli.ModeNotSupportedMessage {
			t.Errorf("pass %d: events %#v", i, events)
		}
		if exists(t, "workspace/ns-a---shop/values-diff.yaml") {
			t.Errorf("pass %d: values-diff.yaml is there", i)
		}
		if got := strictStillDue(logs); len(got) != 1 || got[0] != "ns-a---shop APPLICATION_NOT_WRITTEN" {
			t.Errorf("pass %d: %v", i, got)
		}
		if recorded(t, "ns-a---shop") {
			t.Errorf("pass %d: recorded", i)
		}
	}
	cli.SetStrictImagesOff()
	p := strictPass(t, s)
	if !holds(p.Commands(), createApp) || !recorded(t, "ns-a---shop") {
		t.Errorf("pass 3: created %v, recorded %v", holds(p.Commands(), createApp), recorded(t, "ns-a---shop"))
	}
}

// twoDeployments is a world of A (ns-a---a) and B (ns-a---b), both due.
func twoDeployments(t *testing.T) *strictWorld {
	t.Helper()
	return newStrictWorld(t, cli.ExportJSON(
		entry("ns-a---a", "registry.example.com/charts/a"),
		entry("ns-a---b", "registry.example.com/charts/b")))
}

var nginxRefused = upgradeAnswer{status: 1, result: cli.CheckFailText(1, cli.CheckFailure("NOT_IN_OBOM", "Deployment", "web", "app", "docker.io/library/nginx:1.27"))}

// T-5213
func TestARefusalStaysDueAndStopsNoOtherDeployment(t *testing.T) {
	inWorkspace(t)
	cli.WithStrictImages(t, strictHub)
	logs := cli.ObserveLog(t)
	s := twoDeployments(t)
	s.answers["a"] = nginxRefused
	s.answers["b"] = upgradeAnswer{result: cli.CheckPassText}

	p := strictPass(t, s)
	if !recorded(t, "ns-a---b") || recorded(t, "ns-a---a") {
		t.Fatalf("pass 1: a recorded %v, b recorded %v", recorded(t, "ns-a---a"), recorded(t, "ns-a---b"))
	}
	var forA []cli.DeployFailure
	for _, e := range p.Events() {
		if e.DeploymentName == "ns-a---a" {
			forA = append(forA, e)
		}
	}
	if len(forA) != 1 || !strings.Contains(forA[0].Detail, "image docker.io/library/nginx tag 1.27") || len(p.Events()) != 1 {
		t.Errorf("pass 1: events %#v", p.Events())
	}
	if got := strictStillDue(logs); len(got) != 1 || got[0] != "ns-a---a CHECK_REFUSED" {
		t.Errorf("pass 1: %v", got)
	}
	first := cli.ResultPathOf(onlyRelease(t, deploymentUpgrades(p.Commands()), "a").Args)

	p = strictPass(t, s)
	ups := deploymentUpgrades(p.Commands())
	if len(ups) != 1 || releaseOf(ups[0]) != "a" {
		t.Fatalf("pass 2: upgrades %v", ups)
	}
	if cli.ResultPathOf(ups[0].Args) == first {
		t.Errorf("pass 2: the result path of pass 1 again")
	}
	for _, c := range checkCommands(p.Commands()) {
		if strings.Contains(strings.Join(c.Args, " "), "ns-a---b") {
			t.Errorf("pass 2: a check for b: %v", c)
		}
	}

	s.answers["a"] = upgradeAnswer{result: cli.CheckPassText}
	strictPass(t, s)
	if !recorded(t, "ns-a---a") {
		t.Fatal("pass 3: a is not recorded")
	}

	p = strictPass(t, s)
	if ups := deploymentUpgrades(p.Commands()); len(ups) != 0 {
		t.Errorf("pass 4: upgrades %v", ups)
	}
	if got := checkCommands(p.Commands()); len(got) != 0 {
		t.Errorf("pass 4: commands of the check %v", got)
	}
}

func onlyRelease(t *testing.T, ups []cli.Rec, release string) cli.Rec {
	t.Helper()
	for _, c := range ups {
		if releaseOf(c) == release {
			return c
		}
	}
	t.Fatalf("no upgrade of %s in %v", release, ups)
	return cli.Rec{}
}

// T-5214
func TestOnlyARefusalAndACheckThatDidNotRunStayDue(t *testing.T) {
	inWorkspace(t)
	cli.WithStrictImages(t, strictHub)
	logs := cli.ObserveLog(t)
	for _, chart := range []string{"c", "d", "e"} {
		installed(t, "ns-a---"+chart, chart, "1.2.3")
		// The earlier values differ from what this pass's diff call writes.
		if err := os.WriteFile(filepath.Join("workspace", "ns-a---"+chart, "values-diff.yaml"), []byte("a: 0\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := newStrictWorld(t, cli.ExportJSON(
		entry("ns-a---c", "registry.example.com/charts/c"),
		entry("ns-a---d", "registry.example.com/charts/d"),
		entry("ns-a---e", "registry.example.com/charts/e")))
	s.answers["c"] = upgradeAnswer{status: 1, noFile: true}
	s.answers["d"] = upgradeAnswer{status: 1, result: cli.CheckPassText}
	s.answers["e"] = upgradeAnswer{noFile: true}

	p := strictPass(t, s)
	messages := map[string]string{}
	for _, e := range p.Events() {
		messages[e.DeploymentName] = e.Message
	}
	if len(p.Events()) != 3 ||
		messages["ns-a---c"] != "Strict image mode could not check this deployment and nothing was installed. The install is tried again on the next pass." ||
		messages["ns-a---d"] != "exit status 1" ||
		messages["ns-a---e"] != "Strict image mode is on and Helm ended with success without a passed image check. The release was installed and is NOT checked." {
		t.Errorf("pass 1: events %#v", p.Events())
	}
	for _, chart := range []string{"c", "d", "e"} {
		if recorded(t, "ns-a---"+chart) {
			t.Errorf("pass 1: %s is recorded", chart)
		}
	}
	if got := strictStillDue(logs); len(got) != 1 || got[0] != "ns-a---c CHECK_NOT_RUN" {
		t.Errorf("pass 1: %v", got)
	}

	for _, release := range []string{"c", "d", "e"} {
		s.answers[release] = upgradeAnswer{result: cli.CheckPassText}
	}
	p = strictPass(t, s)
	if ups := deploymentUpgrades(p.Commands()); len(ups) != 1 || releaseOf(ups[0]) != "c" {
		t.Errorf("pass 2: upgrades %v", ups)
	}
}

// T-5215
func TestEachStrictInstallRendersOnceAndIsJudgedByItsOwnFile(t *testing.T) {
	inWorkspace(t)
	dirs := cli.WithStrictImages(t, strictHub)
	s := twoDeployments(t)
	s.answers["a"] = nginxRefused
	s.answers["b"] = upgradeAnswer{result: cli.CheckPassText}
	p := strictPass(t, s)
	ups := deploymentUpgrades(p.Commands())
	if len(ups) != 2 || dirs.Calls() != 2 {
		t.Fatalf("upgrades %v, directories %d", ups, dirs.Calls())
	}
	for _, c := range ups {
		path := cli.ResultPathOf(c.Args)
		if path == "" || exists(t, path) || exists(t, filepath.Dir(path)) {
			t.Errorf("%s: the result %q was not read from a directory of its own that is gone", releaseOf(c), path)
		}
	}
	if !recorded(t, "ns-a---b") || recorded(t, "ns-a---a") {
		t.Error("the verdicts are not those of the files")
	}
}

// ownEntry is the agent's own entry as ReARM adds it, with the archive given.
func ownEntry(archive []byte) cli.TestEntry {
	e := entry("rearm-cd---ReARM CD", "registry.example.com/library/rearm-cd")
	e.Hash = cli.Sha256Hex(archive)
	return e
}

const ownGroup = "rearm-cd---rearm-cd"

// T-5248 (W)
func TestTheOwnChartWithoutTheValueIsNotInstalledAndTheOthersGoOn(t *testing.T) {
	inWorkspace(t)
	cli.WithStrictImages(t, strictHub)
	logs := cli.ObserveLog(t)
	without := cli.StrictChartArchive(t, "rearm-cd", "mode: STANDALONE\n")
	s := newStrictWorld(t, cli.ExportJSON(ownEntry(without), entry("ns-a---b", "registry.example.com/charts/b")))
	s.archives["rearm-cd"] = without
	s.answers["rearm-cd"] = upgradeAnswer{result: cli.CheckPassText}
	s.answers["b"] = upgradeAnswer{result: cli.CheckPassText}

	p := strictPass(t, s)
	if !recorded(t, "ns-a---b") || recorded(t, ownGroup) {
		t.Fatalf("pass 1: b recorded %v, own recorded %v", recorded(t, "ns-a---b"), recorded(t, ownGroup))
	}
	if ev := p.Events(); len(ev) != 1 || ev[0].DeploymentName != ownGroup || ev[0].Message != cli.OwnChartWithoutModeMessage {
		t.Errorf("pass 1: events %#v", ev)
	}
	if got := strictStillDue(logs); len(got) != 1 || got[0] != ownGroup+" CHECK_REFUSED" {
		t.Errorf("pass 1: %v", got)
	}

	p = strictPass(t, s)
	if ev := p.Events(); len(ev) != 1 || ev[0].Message != cli.OwnChartWithoutModeMessage {
		t.Errorf("pass 2: events %#v", ev)
	}
	if ups := deploymentUpgrades(p.Commands()); len(ups) != 0 {
		t.Errorf("pass 2: upgrades %v", ups)
	}

	// ReARM lists a chart that has the value.
	with := cli.StrictChartArchive(t, "rearm-cd", "mode: STANDALONE\nstrictImages: false\n")
	s.w.export = cli.ExportJSON(ownEntry(with), entry("ns-a---b", "registry.example.com/charts/b"))
	s.archives["rearm-cd"] = with
	p = strictPass(t, s)
	up := onlyRelease(t, deploymentUpgrades(p.Commands()), "rearm-cd")
	if !hasArgPrefix(up, "--set=strictImages=true") {
		t.Errorf("pass 3: %v", up)
	}
	if !recorded(t, ownGroup) {
		t.Error("pass 3: the own release is not recorded")
	}
}

// T-5250 (W)
func TestWithTheModeOffTheOwnReleaseIsInstalledAsToday(t *testing.T) {
	inWorkspace(t)
	without := cli.StrictChartArchive(t, "rearm-cd", "mode: STANDALONE\n")
	s := newStrictWorld(t, cli.ExportJSON(ownEntry(without)))
	s.archives["rearm-cd"] = without
	p := strictPass(t, s)
	if !recorded(t, ownGroup) || len(p.Events()) != 0 {
		t.Errorf("recorded %v, events %#v", recorded(t, ownGroup), p.Events())
	}
	for _, c := range deploymentUpgrades(p.Commands()) {
		if hasArgPrefix(c, "--set") || hasArgPrefix(c, "--post-renderer") {
			t.Errorf("%v", c)
		}
	}
}
