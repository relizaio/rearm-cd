package cli_test

// TPF-373 (TPF-345 child 2), whole passes: an internal error fails the
// deployment (T-4232) or the pass (T-4233), and the process runs on; the
// secrets namespace unset is an error of the deployment (T-4236); a file that
// cannot be created (T-4239) and a short ECR address (T-4240) fail that
// deployment and the next one is processed. Rig X is in place in each test,
// and none calls it.

import (
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

const boomMarker = "boom-marker"

// upgraded says whether the commands hold the helm install of the release.
func upgraded(cmds []cli.Rec, release string) bool {
	for _, c := range cmds {
		if c.Program == cli.HelmApp && len(c.Args) > 1 && c.Args[0] == "upgrade" && c.Args[1] == "--install" &&
			strings.Contains(strings.Join(c.Args, " "), "-- "+release+" ") {
			return true
		}
	}
	return false
}

// T-4232: the step of the second of three deployments panics; the first and
// the third are processed, the second fails with one fixed failure, and the
// log holds one error line with its name and a stack.
func TestAPanicInOneDeploymentFailsThatDeploymentAndThePassGoesOn(t *testing.T) {
	inWorkspace(t)
	x := cli.RecordStops(t)
	w := world{
		export:     cli.ExportJSON(entry("ns-a---shop", chartAddress), entry("ns-b---shop", chartAddress), entry("ns-c---shop", chartAddress)),
		namespaces: "ns-a ns-b ns-c",
	}
	panicked := 0
	p, lines := passWithLog(t, func(program string, args []string) (string, bool) {
		if program == string(cli.RearmCliApp) && strings.HasPrefix(strings.Join(args, " "), "devops delsecrets") {
			for _, a := range args {
				if a == "--instanceuri=ns-b" && panicked == 0 {
					panicked++
					panic(boomMarker)
				}
			}
		}
		return w.answer(program, args)
	})
	cmds := p.Commands()
	if !upgraded(cmds, "shop") || len(naming(cmds, "--namespace=ns-a")) == 0 || len(naming(cmds, "--namespace=ns-c")) == 0 {
		t.Fatalf("the first and the third were not processed: %v", cmds)
	}
	// The digest report of the pass names every planned namespace; no other
	// command of the second runs after its panic.
	for _, c := range naming(cmds, "ns-b") {
		if !(c.Program == cli.RearmCliApp && len(c.Args) > 1 && (c.Args[1] == "instdata" || c.Args[1] == "delsecrets")) {
			t.Errorf("the second went on after its panic: %v", c)
		}
	}
	var failures []cli.DeployFailure
	for _, ev := range p.Events() {
		if ev.DeploymentName == "ns-b---shop" {
			failures = append(failures, ev)
		}
	}
	if len(failures) != 1 || failures[0].Namespace != "ns-b" || failures[0].Phase != "UNKNOWN" || failures[0].FailureClass != "UNKNOWN" ||
		failures[0].Message != "rearm-cd met an internal error for this deployment in this pass. See the pod log." || failures[0].Detail != "" {
		t.Fatalf("failures of the second %+v (all events %+v)", failures, p.Events())
	}
	for _, ev := range p.Events() {
		if ev.DeploymentName == "ns-a---shop" || ev.DeploymentName == "ns-c---shop" || ev.DeploymentName == "rearm-cd" {
			t.Errorf("an event for %s: %+v", ev.DeploymentName, ev)
		}
	}
	ended := logged(lines, "deployment ended by an internal error")
	if len(ended) != 1 || ended[0]["level"] != "error" || ended[0]["deploymentName"] != "ns-b---shop" || ended[0]["namespace"] != "ns-b" ||
		ended[0]["panic"] != boomMarker || !strings.Contains(ended[0]["stack"].(string), "goroutine") {
		t.Fatalf("lines %v", ended)
	}
	if len(logged(lines, "pass ended by an internal error")) != 0 {
		t.Error("the pass was ended")
	}
	if len(x.Codes()) != 0 {
		t.Errorf("exitProcess was called: %v", x.Codes())
	}
}

// T-4233: a panic in the watcher's step ends the pass: no cleanup, one event
// for the agent, the report is sent; the next pass runs whole and cleans up.
func TestAPanicInThePassEndsThatPassWithoutCleanupAndTheNextPassRuns(t *testing.T) {
	cleanupWorld(t)
	installed(t, "ns-a---shop", "shop", "1.2.3")
	x := cli.RecordStops(t)
	w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress)), namespaces: "ns-a"}
	p, lines := passWithLog(t, func(program string, args []string) (string, bool) {
		if program == string(cli.KubectlApp) && strings.HasPrefix(strings.Join(args, " "), "get namespaces") {
			panic(boomMarker)
		}
		return w.answer(program, args)
	})
	if got := removals(p.Commands()); len(got) != 0 {
		t.Fatalf("the pass that was cut short cleaned up: %v", got)
	}
	if !exists(t, "workspace/ns-a---gone") {
		t.Fatal("the obsolete directory was removed")
	}
	events := p.Events()
	if len(events) != 1 || events[0].DeploymentName != "rearm-cd" || events[0].Namespace != "rearm-cd" || events[0].Phase != "UNKNOWN" ||
		events[0].Message != "a pass of rearm-cd ended early by an internal error. See the pod log." || events[0].Detail != "" {
		t.Fatalf("events %+v", events)
	}
	reported := 0
	for _, c := range p.Commands() {
		if c.Program == cli.RearmCliApp && len(c.Args) > 1 && c.Args[1] == "instevent" {
			reported++
		}
	}
	if reported != 1 {
		t.Fatalf("the report was started %d times: %v", reported, p.Commands())
	}
	ended := logged(lines, "pass ended by an internal error")
	if len(ended) != 1 || ended[0]["level"] != "error" || ended[0]["panic"] != boomMarker || !strings.Contains(ended[0]["stack"].(string), "goroutine") {
		t.Fatalf("lines %v", ended)
	}

	p, _ = passWithLog(t, w.answer)
	if !holds(p.Commands(), uninstallGone) || exists(t, "workspace/ns-a---gone") {
		t.Fatalf("the next pass did not run whole: %v", p.Commands())
	}
	if len(x.Codes()) != 0 {
		t.Errorf("exitProcess was called: %v", x.Codes())
	}
}

// T-4236: with the secrets namespace unset the deployment fails in the phase
// SECRETS with a fixed message, before any command of its own.
func TestTheSecretsNamespaceUnsetIsAnErrorOfTheDeployment(t *testing.T) {
	inWorkspace(t)
	x := cli.RecordStops(t)
	cli.SecretsNamespace = ""
	w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress)), namespaces: "ns-a"}
	p := pass(t, w)
	if got := naming(p.Commands(), "ns-a"); len(got) != 0 {
		t.Fatalf("commands of the deployment: %v", got)
	}
	events := p.Events()
	if len(events) != 1 || events[0].DeploymentName != "ns-a---shop" || events[0].Namespace != "ns-a" || events[0].Phase != "SECRETS" ||
		events[0].Message != "the secrets namespace is not set" {
		t.Fatalf("events %+v", events)
	}
	if len(x.Codes()) != 0 {
		t.Errorf("exitProcess was called: %v", x.Codes())
	}
}

// T-4239 (the task's point 3): a directory stands where the first
// deployment's manifest is to be written, which no user can replace; the
// first fails with a report and the second is processed.
func TestAFileThatCannotBeCreatedFailsThatDeploymentAndTheNextIsProcessed(t *testing.T) {
	inWorkspace(t)
	x := cli.RecordStops(t)
	blocked := blockManifest(t, "ns-a---shop", "reposecret.yaml")
	w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress), entry("ns-b---cart", "registry.example.com/charts/cart")), namespaces: "ns-a ns-b"}
	p := pass(t, w)
	events := p.Events()
	if len(events) != 1 || events[0].DeploymentName != "ns-a---shop" || events[0].Phase != "SECRETS" || !strings.Contains(events[0].Message, "reposecret.yaml") {
		t.Fatalf("events %+v", events)
	}
	if holds(p.Commands(), cli.CmdOf(cli.KubectlApp, "apply", "--filename="+blocked)) || upgraded(p.Commands(), "shop") {
		t.Errorf("the first went on: %v", p.Commands())
	}
	if !upgraded(p.Commands(), "cart") {
		t.Fatalf("the second was not processed: %v", p.Commands())
	}
	if len(x.Codes()) != 0 {
		t.Errorf("exitProcess was called: %v", x.Codes())
	}
}

// T-4240 (the task's point 4): the first deployment has ECR credentials and
// the chart address a.b/shop, which names no region; it is refused or failed
// without a call to AWS, and the second is processed.
func TestAShortEcrAddressFailsThatDeploymentWithoutAwsAndTheNextIsProcessed(t *testing.T) {
	inWorkspace(t)
	x := cli.RecordStops(t)
	mu, calls := r2EcrServer(t)
	w := world{
		export:     cli.ExportJSON(entry("ns-a---shop", "a.b/shop"), entry("ns-b---cart", "registry.example.com/charts/cart")),
		namespaces: "ns-a ns-b",
		byDigest:   map[string]string{"sha256:" + cli.DigestOfGoodChart("shop"): refusedEcr},
	}
	p := pass(t, w)
	mu.Lock()
	aws := len(*calls)
	mu.Unlock()
	if aws != 0 {
		t.Fatalf("%d calls to AWS", aws)
	}
	events := p.Events()
	if len(events) != 1 || events[0].DeploymentName != "ns-a---shop" || events[0].Namespace != "ns-a" {
		t.Fatalf("events %+v", events)
	}
	if upgraded(p.Commands(), "shop") {
		t.Errorf("the first was installed: %v", p.Commands())
	}
	if !upgraded(p.Commands(), "cart") {
		t.Fatalf("the second was not processed: %v", p.Commands())
	}
	if len(x.Codes()) != 0 {
		t.Errorf("exitProcess was called: %v", x.Codes())
	}
}
