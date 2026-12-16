package cli_test

// TPF-372 (TPF-345 child 1), whole passes: one namespace everywhere (T-4211);
// an installed Application is found and not applied again (T-4214 to T-4217);
// an install that became due and did not succeed stays due, and a healthy one
// is left alone (T-4257 to T-4262, T-4264); the destination namespace is made
// at an install only (T-4265).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
	"go.uber.org/zap/zaptest/observer"
)

const (
	dueGroup    = "ns-a---shop"
	dueUid      = "11111111-1111-4111-8111-111111111111"
	dueOne      = "replicas: 1\n"
	dueTwo      = "replicas: 2\n"
	stillDueMsg = "install stays due"
)

// dueRig answers the commands of a pass for the tests of this file. Every
// command it does not name is answered by the world.
type dueRig struct {
	w                  world
	diffText           map[string]string // per deployment: what the diff call writes
	mergeFails         bool
	installValuesFails bool
	writeFails         bool
	helmFails          bool
	appState           string // "uid" (default), "absent" or "fail"
	nsMissing          bool
	// cluster holds the Application (TPF-366): with appState "uid" an
	// Application of the agent's labels and the uid dueUid is put in when
	// none is there, with "absent" it is taken out; both reads of it, the
	// install state and the checked read before a write, go to the cluster.
	cluster *cli.FakeCluster
}

// syncApplication puts the cluster's Application in line with appState
// before a read of it.
func (d *dueRig) syncApplication(args []string) {
	if d.cluster == nil {
		return
	}
	ns, name := "", args[len(args)-1]
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "--namespace="); ok {
			ns = v
		}
	}
	switch d.appState {
	case "absent":
		d.cluster.Remove("applications.argoproj.io", ns, name)
	case "", "uid":
		if d.cluster.Get("applications.argoproj.io", ns, name) == nil {
			d.cluster.Put("applications.argoproj.io", ns, name, labelledApplication(ns, name, dueUid))
		}
	}
}

// labelledApplication is an Application with the agent's two labels.
func labelledApplication(ns, name, uid string) string {
	return `{"apiVersion":"argoproj.io/v1alpha1","kind":"Application","metadata":{"name":"` + name + `","namespace":"` + ns + `","uid":"` + uid + `",` +
		`"labels":{"reliza.io/type":"cdresource","reliza.io/name":"` + name + `"}}}`
}

// isApplicationWrite: a create or an apply of the Application's manifest.
func isApplicationWrite(args []string) bool {
	return len(args) > 1 && (args[0] == "create" || args[0] == "apply") && strings.HasPrefix(args[1], "--filename=") && strings.HasSuffix(args[1], "/argo-app.yaml")
}

func (d *dueRig) answer(program string, args []string) (string, string, bool) {
	joined := strings.Join(args, " ")
	switch {
	case program == string(cli.RearmCliApp) && strings.HasPrefix(joined, "devops helmvalues"):
		if d.mergeFails {
			return "", "the hub did not answer", true
		}
	case program == string(cli.RearmCliApp) && strings.HasPrefix(joined, "devops replacetags") && strings.Contains(joined, "--fordiff=true"):
		for _, a := range args {
			if out, ok := strings.CutPrefix(a, "--outfile="); ok {
				group := filepath.Base(filepath.Dir(out))
				if err := os.WriteFile(out, []byte(d.diffText[group]), 0600); err != nil {
					panic(err)
				}
			}
		}
		return "", "", false
	case program == string(cli.RearmCliApp) && strings.HasPrefix(joined, "devops replacetags"):
		if d.installValuesFails {
			return "", "the hub did not answer", true
		}
	case program == string(cli.KubectlApp) && strings.HasPrefix(joined, "get applications.argoproj.io "):
		if d.appState == "fail" {
			return "", "Error from server (Forbidden): applications.argoproj.io is forbidden", true
		}
		d.syncApplication(args)
		return "", "", false
	case program == string(cli.KubectlApp) && isApplicationWrite(args):
		if d.writeFails {
			return "", "Error from server (Forbidden): applications.argoproj.io is forbidden", true
		}
	case program == string(cli.KubectlApp) && strings.HasPrefix(joined, "get ns "):
		if d.nsMissing {
			return "", "", false
		}
		return "NAME STATUS\nns-a Active\n", "", false
	case program == string(cli.HelmApp) && len(args) > 0 && args[0] == "list":
		return "NAME NAMESPACE\nshop ns-a\n", "", false
	case program == string(cli.HelmApp) && len(args) > 0 && args[0] == "upgrade" && d.helmFails:
		return "", "Error: UPGRADE FAILED", true
	}
	out, failed := d.w.answer(program, args)
	return out, "", failed
}

// dueFixture writes what a successful install leaves in the directory of a
// deployment and gives the bytes of its record.
func dueFixture(t *testing.T, group, chart, lastVersion string) []byte {
	t.Helper()
	installed(t, group, chart, lastVersion)
	dir := filepath.Join("workspace", group)
	for name, text := range map[string]string{
		"work-values.yaml":      "a: 1\n",
		"values-diff.yaml":      dueOne,
		"values-diff-prev.yaml": dueOne,
		"install-values.yaml":   "a: 1\n",
		"argo-app.yaml":         "{}\n",
		"reposecret.yaml":       "{}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cli.WriteRecord(t, group, "ns-a", chart, "registry.example.com/charts/"+chart)
	record, err := os.ReadFile(filepath.Join(dir, "recorded-deployed-data.json"))
	if err != nil {
		t.Fatal(err)
	}
	return record
}

// dueWorld is one Argo CD deployment ns-a---shop, resolved to argocd.
func dueWorld(t *testing.T, argo bool, lastVersion, diff string) (*dueRig, []byte, *observer.ObservedLogs) {
	t.Helper()
	inWorkspace(t)
	if argo {
		cli.WithArgo(t)
		cli.SecretsNamespace = "argocd"
	}
	record := dueFixture(t, dueGroup, "shop", lastVersion)
	d := &dueRig{w: world{export: cli.ExportJSON(entry(dueGroup, chartAddress)), namespaces: "ns-a"},
		diffText: map[string]string{dueGroup: diff}}
	return d, record, cli.ObserveLog(t)
}

// passes of a rig: each run gives the commands of one pass.
type duePasses struct {
	t *testing.T
	p *cli.PassRecorder
	d *dueRig
}

func startPasses(t *testing.T, d *dueRig) *duePasses {
	t.Helper()
	p := cli.RecordPassErr(t, d.answer)
	d.cluster = p.Cluster()
	return &duePasses{t: t, p: p, d: d}
}

func (dp *duePasses) run() []cli.Rec {
	dp.p.Reset()
	controller.RunPass()
	return dp.p.Commands()
}

func writesOf(cmds []cli.Rec, group string) int {
	n := 0
	for _, c := range cmds {
		if c.Program == cli.KubectlApp && len(c.Args) >= 2 && (c.Args[0] == "apply" || c.Args[0] == "create") &&
			c.Args[1] == "--filename=workspace/"+group+"/argo-app.yaml" {
			n++
		}
	}
	return n
}

func installValuesCalls(cmds []cli.Rec) int {
	n := 0
	for _, c := range cmds {
		j := strings.Join(c.Args, " ")
		if c.Program == cli.RearmCliApp && strings.HasPrefix(j, "devops replacetags") && !strings.Contains(j, "--fordiff=true") {
			n++
		}
	}
	return n
}

func diffCalls(cmds []cli.Rec) int {
	n := 0
	for _, c := range cmds {
		if c.Program == cli.RearmCliApp && strings.Contains(strings.Join(c.Args, " "), "--fordiff=true") {
			n++
		}
	}
	return n
}

// reported says whether the pass sent the chart report, which it does only
// after it deployed something.
func reported(cmds []cli.Rec) bool {
	for _, c := range cmds {
		if c.Program == cli.RearmCliApp && len(c.Args) > 1 && c.Args[1] == "instdata" {
			return true
		}
	}
	return false
}

func helmUpgrades(cmds []cli.Rec) int {
	n := 0
	for _, c := range cmds {
		if c.Program == cli.HelmApp && len(c.Args) > 0 && c.Args[0] == "upgrade" && !strings.Contains(strings.Join(c.Args, " "), "rearm-watcher") {
			n++
		}
	}
	return n
}

func fileText(t *testing.T, path string) (string, bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data), true
}

func wantValuesDiff(t *testing.T, group, want string) {
	t.Helper()
	got, ok := fileText(t, "workspace/"+group+"/values-diff.yaml")
	if want == "" && ok {
		t.Errorf("values-diff.yaml exists and holds %q", got)
	}
	if want != "" && got != want {
		t.Errorf("values-diff.yaml holds %q (exists %v), want %q", got, ok, want)
	}
}

// stillDue are the lines "install stays due" logged since the mark.
func stillDue(logs *observer.ObservedLogs, mark int) []string {
	var after []string
	for _, e := range logs.All()[mark:] {
		if e.Message == stillDueMsg {
			for _, f := range e.Context {
				if f.Key == "after" {
					after = append(after, f.String)
				}
			}
		}
	}
	return after
}

func eventsSince(p *cli.PassRecorder, mark int, group string) []cli.DeployFailure {
	var out []cli.DeployFailure
	for _, e := range p.Events()[mark:] {
		if e.DeploymentName == group {
			out = append(out, e)
		}
	}
	return out
}

func targetRevision(t *testing.T, group string) string {
	t.Helper()
	data, err := os.ReadFile("workspace/" + group + "/argo-app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var app struct {
		Metadata struct {
			Namespace string `json:"namespace"`
		} `json:"metadata"`
		Spec struct {
			Source struct {
				TargetRevision string `json:"targetRevision"`
			} `json:"source"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(data, &app); err != nil {
		t.Fatalf("argo-app.yaml: %v", err)
	}
	return app.Spec.Source.TargetRevision
}

func wantRecord(t *testing.T, group string, want []byte) {
	t.Helper()
	if got, _ := fileText(t, "workspace/"+group+"/recorded-deployed-data.json"); got != string(want) {
		t.Errorf("the record changed: %q", got)
	}
}

// T-4211: one namespace everywhere: the credentials, the Application and the
// cleanup's delete.
func TestTheResolvedArgoNamespaceIsUsedEverywhere(t *testing.T) {
	inWorkspace(t)
	cli.StartArgoForPasses(t, "EXISTING_ARGO", "gitops")
	if cli.SecretsNamespace != "gitops" || !cli.IsArgoEnabled() {
		t.Fatalf("the start gave %q", cli.SecretsNamespace)
	}
	dueFixture(t, dueGroup, "shop", "1.2.3")
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
	d := &dueRig{w: world{export: cli.ExportJSON(credsEntry(dueGroup, chartAddress)), namespaces: "ns-a", delsecrets: hubCredsAnswer},
		diffText: map[string]string{dueGroup: dueTwo}}
	// The Secret of the credentials is the one the cluster's controller makes
	// from the agent's SealedSecret (TPF-366: one checked read of it as JSON).
	p := cli.RecordPassErr(t, d.answer)
	d.cluster = p.Cluster()
	controller.RunPass()
	cmds := p.Commands()
	creds, deletes := 0, 0
	for _, c := range cmds {
		j := strings.Join(c.Args, " ")
		if c.Program == cli.RearmCliApp && strings.HasPrefix(j, "devops delsecrets") {
			creds++
			if !strings.Contains(j, "--namespace=gitops") {
				t.Errorf("the credentials are asked for another namespace: %v", c.Args)
			}
		}
		if c.Program == cli.KubectlApp && len(c.Args) > 1 && c.Args[0] == "delete" && c.Args[1] == "application" {
			deletes++
			if !strings.Contains(j, "--namespace=gitops") {
				t.Errorf("the Application is deleted in another namespace: %v", c.Args)
			}
		}
	}
	if creds != 1 || deletes != 1 || writesOf(cmds, dueGroup) != 1 {
		t.Fatalf("%d credential calls, %d deletes, %d writes: %v", creds, deletes, writesOf(cmds, dueGroup), cmds)
	}
	data, _ := os.ReadFile("workspace/" + dueGroup + "/argo-app.yaml")
	var app struct {
		Metadata struct {
			Namespace string `json:"namespace"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(data, &app); err != nil || app.Metadata.Namespace != "gitops" {
		t.Errorf("the Application's namespace %q (%v)", app.Metadata.Namespace, err)
	}
}

// T-4214: an installed Application is not applied again; no helm list.
func TestAnInstalledApplicationIsNotAppliedAgain(t *testing.T) {
	d, record, logs := dueWorld(t, true, "1.2.3", dueOne)
	dp := startPasses(t, d)
	for pass := 1; pass <= 2; pass++ {
		cmds := dp.run()
		if writesOf(cmds, dueGroup) != 0 || installValuesCalls(cmds) != 0 || reported(cmds) {
			t.Errorf("pass %d: a write, an install-values call or a report: %v", pass, cmds)
		}
		for _, c := range cmds {
			if c.Program == cli.HelmApp && len(c.Args) > 0 && c.Args[0] == "list" {
				t.Errorf("pass %d: helm list in an Argo mode", pass)
			}
		}
		if len(eventsSince(dp.p, 0, dueGroup)) != 0 {
			t.Errorf("pass %d: events %v", pass, dp.p.Events())
		}
		wantRecord(t, dueGroup, record)
		wantValuesDiff(t, dueGroup, dueOne)
	}
	if got := stillDue(logs, 0); len(got) != 0 {
		t.Errorf("lines %s: %v", stillDueMsg, got)
	}
}

// T-4215: a missing Application is made again.
func TestAMissingApplicationIsMadeAgain(t *testing.T) {
	d, _, _ := dueWorld(t, true, "1.2.3", dueOne)
	d.appState = "absent"
	cmds := startPasses(t, d).run()
	if writesOf(cmds, dueGroup) != 1 || !reported(cmds) {
		t.Errorf("the install did not run once: %v", cmds)
	}
}

// T-4216: a read that fails is a failure, no install, and nothing removed.
func TestAFailedFirstInstallReadFailsTheDeploymentAndRemovesNothing(t *testing.T) {
	d, _, logs := dueWorld(t, true, "1.2.3", dueOne)
	d.appState = "fail"
	dp := startPasses(t, d)
	cmds := dp.run()
	if writesOf(cmds, dueGroup) != 0 {
		t.Errorf("a write: %v", cmds)
	}
	got := eventsSince(dp.p, 0, dueGroup)
	if len(got) != 1 || got[0].Phase != "HELM_INSTALL" {
		t.Errorf("events %+v", got)
	}
	wantValuesDiff(t, dueGroup, dueOne)
	if len(stillDue(logs, 0)) != 0 {
		t.Error("a line install stays due")
	}
}

// T-4217: standalone is unchanged.
func TestStandaloneAsksHelmListAndNoApplication(t *testing.T) {
	d, _, _ := dueWorld(t, false, "1.2.3", dueOne)
	cmds := startPasses(t, d).run()
	if !holds(cmds, cli.CmdOf(cli.HelmApp, "list", "--filter=^shop$", "--namespace=ns-a")) {
		t.Errorf("no helm list: %v", cmds)
	}
	if len(naming(cmds, "applications")) != 0 {
		t.Errorf("an Application command: %v", naming(cmds, "applications"))
	}
}

// T-4257: the install-values call fails once: due until an install succeeded,
// then not again.
func TestAnInstallWhoseValuesCallFailedIsDueUntilOneSucceeded(t *testing.T) {
	d, record, logs := dueWorld(t, true, "1.2.2", dueOne)
	dp := startPasses(t, d)
	d.installValuesFails = true
	cmds := dp.run()
	if writesOf(cmds, dueGroup) != 0 {
		t.Errorf("pass 1: a write")
	}
	if got := eventsSince(dp.p, 0, dueGroup); len(got) != 1 || got[0].Phase != "TAG_REPLACE" {
		t.Errorf("pass 1: events %+v", got)
	}
	if v, _ := fileText(t, "workspace/"+dueGroup+"/last_version"); strings.TrimSpace(v) != "1.2.3" {
		t.Errorf("pass 1: last_version %q", v)
	}
	wantValuesDiff(t, dueGroup, "")
	if got := stillDue(logs, 0); len(got) != 1 || got[0] != "NOT_REACHED" {
		t.Errorf("pass 1: lines %v", got)
	}
	wantRecord(t, dueGroup, record)

	d.installValuesFails = false
	mark, logMark := len(dp.p.Events()), len(logs.All())
	cmds = dp.run()
	if writesOf(cmds, dueGroup) != 1 || targetRevision(t, dueGroup) != "1.2.3" || !reported(cmds) {
		t.Errorf("pass 2: not one write of 1.2.3: %v", cmds)
	}
	wantValuesDiff(t, dueGroup, dueOne)
	if len(eventsSince(dp.p, mark, dueGroup)) != 0 || len(stillDue(logs, logMark)) != 0 {
		t.Error("pass 2: an event or a line install stays due")
	}

	cmds = dp.run()
	if writesOf(cmds, dueGroup) != 0 || installValuesCalls(cmds) != 0 || reported(cmds) {
		t.Errorf("pass 3: %v", cmds)
	}
}

// T-4258: the Application's write fails once.
func TestAnApplicationWhoseWriteFailedIsDueUntilItIsWritten(t *testing.T) {
	d, record, logs := dueWorld(t, true, "1.2.3", dueTwo)
	dp := startPasses(t, d)
	d.writeFails = true
	dp.run()
	if got := eventsSince(dp.p, 0, dueGroup); len(got) != 1 || got[0].Phase != "HELM_INSTALL" {
		t.Errorf("pass 1: events %+v", got)
	}
	wantValuesDiff(t, dueGroup, "")
	if got := stillDue(logs, 0); len(got) != 1 || got[0] != "APPLICATION_NOT_WRITTEN" {
		t.Errorf("pass 1: lines %v", got)
	}
	wantRecord(t, dueGroup, record)

	d.writeFails = false
	cmds := dp.run()
	if writesOf(cmds, dueGroup) != 1 || !reported(cmds) {
		t.Errorf("pass 2: %v", cmds)
	}
	wantValuesDiff(t, dueGroup, dueTwo)
	cmds = dp.run()
	if writesOf(cmds, dueGroup) != 0 || installValuesCalls(cmds) != 0 {
		t.Errorf("pass 3: %v", cmds)
	}
}

// T-4259: a values step fails in the pass that brought a new version.
func TestAFailedMergeInThePassOfANewVersionKeepsTheInstallDue(t *testing.T) {
	d, _, logs := dueWorld(t, true, "1.2.2", dueOne)
	dp := startPasses(t, d)
	d.mergeFails = true
	cmds := dp.run()
	if v, _ := fileText(t, "workspace/"+dueGroup+"/last_version"); strings.TrimSpace(v) != "1.2.3" {
		t.Errorf("pass 1: last_version %q", v)
	}
	if diffCalls(cmds) != 0 || installValuesCalls(cmds) != 0 || writesOf(cmds, dueGroup) != 0 {
		t.Errorf("pass 1: %v", cmds)
	}
	if got := eventsSince(dp.p, 0, dueGroup); len(got) != 1 || got[0].Phase != "VALUES_MERGE" {
		t.Errorf("pass 1: events %+v", got)
	}
	wantValuesDiff(t, dueGroup, "")
	if got := stillDue(logs, 0); len(got) != 1 || got[0] != "NOT_REACHED" {
		t.Errorf("pass 1: lines %v", got)
	}
	d.mergeFails = false
	cmds = dp.run()
	if writesOf(cmds, dueGroup) != 1 || targetRevision(t, dueGroup) != "1.2.3" {
		t.Errorf("pass 2: %v", cmds)
	}
	if cmds = dp.run(); writesOf(cmds, dueGroup) != 0 {
		t.Errorf("pass 3: %v", cmds)
	}
}

// T-4260: the control: a healthy deployment is not applied again.
func TestAHealthyDeploymentIsNotAppliedAgain(t *testing.T) {
	d, _, logs := dueWorld(t, true, "1.2.3", dueTwo)
	dp := startPasses(t, d)
	if cmds := dp.run(); writesOf(cmds, dueGroup) != 1 {
		t.Errorf("pass 1: %v", cmds)
	}
	wantValuesDiff(t, dueGroup, dueTwo)
	if len(stillDue(logs, 0)) != 0 {
		t.Error("pass 1: a line install stays due")
	}
	for pass := 2; pass <= 3; pass++ {
		cmds := dp.run()
		if writesOf(cmds, dueGroup) != 0 || installValuesCalls(cmds) != 0 || reported(cmds) {
			t.Errorf("pass %d: %v", pass, cmds)
		}
		wantValuesDiff(t, dueGroup, dueTwo)
	}
}

// T-4261: a failure with nothing due removes nothing.
func TestAFailureWithNothingDueRemovesNothing(t *testing.T) {
	d, _, logs := dueWorld(t, true, "1.2.3", dueOne)
	dp := startPasses(t, d)
	d.mergeFails = true
	if cmds := dp.run(); writesOf(cmds, dueGroup) != 0 {
		t.Error("pass 1: a write")
	}
	wantValuesDiff(t, dueGroup, dueOne)
	d.mergeFails = false
	d.appState = "fail"
	if cmds := dp.run(); writesOf(cmds, dueGroup) != 0 {
		t.Error("pass 2: a write")
	}
	wantValuesDiff(t, dueGroup, dueOne)
	if len(stillDue(logs, 0)) != 0 {
		t.Error("a line install stays due")
	}
	d.appState = "uid"
	if cmds := dp.run(); writesOf(cmds, dueGroup) != 0 || installValuesCalls(cmds) != 0 {
		t.Errorf("pass 3: %v", cmds)
	}
}

// T-4262: the first pass after the upgrade: no file of this change is needed
// and no deployment is installed because of it.
func TestTheFirstPassAfterTheUpgradeInstallsNothing(t *testing.T) {
	inWorkspace(t)
	cli.WithArgo(t)
	cli.SecretsNamespace = "argocd"
	written := map[string][]string{}
	for group, chart := range map[string]string{"ns-a---shop": "shop", "ns-a---cart": "cart"} {
		dueFixture(t, group, chart, "1.2.3")
		// The pass adds the record of the agent's objects (TPF-366) and
		// nothing else.
		written[group] = append(entryNames(t, group), "objects.json")
		sort.Strings(written[group])
	}
	d := &dueRig{w: world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress), entry("ns-a---cart", "registry.example.com/charts/cart")), namespaces: "ns-a"},
		diffText: map[string]string{"ns-a---shop": dueOne, "ns-a---cart": dueOne}}
	dp := startPasses(t, d)
	for pass := 1; pass <= 2; pass++ {
		cmds := dp.run()
		if writesOf(cmds, "ns-a---shop")+writesOf(cmds, "ns-a---cart") != 0 || installValuesCalls(cmds) != 0 || reported(cmds) {
			t.Errorf("pass %d: %v", pass, cmds)
		}
		for group, names := range written {
			if got := entryNames(t, group); strings.Join(got, ",") != strings.Join(names, ",") {
				t.Errorf("pass %d, %s: entries %v, want %v", pass, group, got, names)
			}
		}
	}
}

func entryNames(t *testing.T, group string) []string {
	t.Helper()
	entries, err := os.ReadDir("workspace/" + group)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// T-4264: standalone mode: one rule in front of the Helm command; the Helm
// command itself runs once per due install.
func TestStandaloneKeepsAnInstallDueInFrontOfHelmOnly(t *testing.T) {
	t.Run("a: the install-values call fails", func(t *testing.T) {
		d, _, logs := dueWorld(t, false, "1.2.2", dueOne)
		dp := startPasses(t, d)
		d.installValuesFails = true
		if cmds := dp.run(); helmUpgrades(cmds) != 0 {
			t.Errorf("pass 1: %v", cmds)
		}
		wantValuesDiff(t, dueGroup, "")
		if got := stillDue(logs, 0); len(got) != 1 || got[0] != "NOT_REACHED" {
			t.Errorf("pass 1: lines %v", got)
		}
		d.installValuesFails = false
		if cmds := dp.run(); helmUpgrades(cmds) != 1 {
			t.Errorf("pass 2: %v", cmds)
		}
		if cmds := dp.run(); helmUpgrades(cmds) != 0 {
			t.Errorf("pass 3: %v", cmds)
		}
	})
	t.Run("b: the helm upgrade fails", func(t *testing.T) {
		d, _, logs := dueWorld(t, false, "1.2.3", dueTwo)
		dp := startPasses(t, d)
		d.helmFails = true
		if cmds := dp.run(); helmUpgrades(cmds) != 1 {
			t.Errorf("pass 1: %v", cmds)
		}
		if got := eventsSince(dp.p, 0, dueGroup); len(got) != 1 || got[0].Phase != "HELM_INSTALL" {
			t.Errorf("pass 1: events %+v", got)
		}
		wantValuesDiff(t, dueGroup, dueTwo)
		if len(stillDue(logs, 0)) != 0 {
			t.Error("pass 1: a line install stays due")
		}
		d.helmFails = false
		if cmds := dp.run(); helmUpgrades(cmds) != 0 {
			t.Errorf("pass 2: %v", cmds)
		}
	})
}

// T-4265: the destination namespace is made at an install that is due, and
// not looked at otherwise.
func TestTheDestinationNamespaceIsMadeAtAnInstallOnly(t *testing.T) {
	t.Run("a: nothing due", func(t *testing.T) {
		d, _, _ := dueWorld(t, true, "1.2.3", dueOne)
		d.nsMissing = true
		dp := startPasses(t, d)
		for pass := 1; pass <= 2; pass++ {
			for _, c := range dp.run() {
				for _, a := range c.Args {
					if a == "ns" {
						t.Errorf("pass %d: %v", pass, c)
					}
				}
			}
		}
	})
	t.Run("b: due by a values change", func(t *testing.T) {
		d, _, _ := dueWorld(t, true, "1.2.3", dueTwo)
		d.nsMissing = true
		var seq []cli.Rec
		for _, c := range startPasses(t, d).run() {
			if c.Program == cli.KubectlApp && (len(c.Args) > 1 && c.Args[1] == "ns" || writesOf([]cli.Rec{c}, dueGroup) == 1) {
				seq = append(seq, c)
			}
		}
		want := []cli.Rec{
			cli.CmdOf(cli.KubectlApp, "get", "ns", "--", "ns-a"),
			cli.CmdOf(cli.KubectlApp, "create", "ns", "ns-a"),
			cli.CmdOf(cli.KubectlApp, "apply", "--filename=workspace/ns-a---shop/argo-app.yaml", "--output=jsonpath={.metadata.uid}"),
		}
		if len(seq) != len(want) {
			t.Fatalf("got %v", seq)
		}
		for i := range want {
			if !holds([]cli.Rec{seq[i]}, want[i]) {
				t.Fatalf("got %v, want %v", seq, want)
			}
		}
	})
}
