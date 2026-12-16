package cli_test

// TPF-373 (TPF-345 child 2), the pins the mutants asked for: what the pass
// does with the error of a deployment, the namespace the agent's own event
// stands in, the output rule on a caught panic's text, and a loop that goes on
// after a pass an internal error ended.

import (
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

// The secrets namespace unset is an error of the deployment, and an error of a
// deployment holds the cleanup of the pass back: the obsolete directory stays
// and no uninstall is made.
func TestTheSecretsNamespaceUnsetHoldsTheCleanupOfThePass(t *testing.T) {
	cleanupWorld(t)
	installed(t, "ns-a---shop", "shop", "1.2.3")
	x := cli.RecordStops(t)
	cli.SecretsNamespace = ""
	w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress)), namespaces: "ns-a"}
	p := pass(t, w)
	if got := removals(p.Commands()); len(got) != 0 {
		t.Fatalf("the pass cleaned up: %v", got)
	}
	if holds(p.Commands(), uninstallGone) || !exists(t, "workspace/ns-a---gone") {
		t.Fatalf("the obsolete deployment was removed: %v", p.Commands())
	}
	if len(x.Codes()) != 0 {
		t.Errorf("exitProcess was called: %v", x.Codes())
	}
}

// The namespace is checked before the chart's digest: an entry that has both
// faults is an error of the deployment in the phase SECRETS, not a refusal of
// the chart.
func TestTheSecretsNamespaceUnsetIsCheckedBeforeTheChartDigest(t *testing.T) {
	inWorkspace(t)
	cli.RecordStops(t)
	cli.SecretsNamespace = ""
	e := entry("ns-a---shop", chartAddress)
	e.HashAlg, e.Hash = "", ""
	p := pass(t, world{export: cli.ExportJSON(e), namespaces: "ns-a"})
	events := p.Events()
	if len(events) != 1 || events[0].DeploymentName != "ns-a---shop" || events[0].Phase != "SECRETS" ||
		events[0].Message != "the secrets namespace is not set" {
		t.Fatalf("events %+v", events)
	}
}

// The event of a pass that an internal error ended stands in the agent's own
// namespace, whatever the namespace of the secrets is.
func TestTheEventOfAPassAnInternalErrorEndedStandsInTheAgentsNamespace(t *testing.T) {
	inWorkspace(t)
	cli.RecordStops(t)
	cli.SecretsNamespace = "argocd-elsewhere"
	w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress)), namespaces: "ns-a"}
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if program == string(cli.KubectlApp) && strings.HasPrefix(strings.Join(args, " "), "get namespaces") {
			panic(boomMarker)
		}
		return w.answer(program, args)
	})
	controller.RunPass()
	events := p.Events()
	if len(events) != 1 || events[0].DeploymentName != "rearm-cd" || events[0].Namespace != cli.RearmCdNamespace ||
		cli.RearmCdNamespace == cli.SecretsNamespace {
		t.Fatalf("events %+v, agent namespace %q, secrets namespace %q", events, cli.RearmCdNamespace, cli.SecretsNamespace)
	}
}

// A deployment that an internal error ended did not deploy: a pass whose only
// deployment panics sends no data of installed charts to the hub.
func TestAPassWhoseOnlyDeploymentPanicsReportsNoInstalledData(t *testing.T) {
	inWorkspace(t)
	cli.RecordStops(t)
	w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress)), namespaces: "ns-a"}
	p, _ := passWithLog(t, func(program string, args []string) (string, bool) {
		if program == string(cli.RearmCliApp) && strings.HasPrefix(strings.Join(args, " "), "devops delsecrets") {
			panic(boomMarker)
		}
		return w.answer(program, args)
	})
	for _, c := range p.Commands() {
		if c.Program == cli.RearmCliApp && len(c.Args) > 1 && c.Args[1] == "instdata" {
			t.Errorf("the data of installed charts was sent: %v", c)
		}
	}
	if events := p.Events(); len(events) != 1 || events[0].DeploymentName != "ns-a---shop" || events[0].Phase != "UNKNOWN" {
		t.Fatalf("events %+v", p.Events())
	}
}

// The text of a caught panic goes through the output rule, bound included: a
// panic text of 40,000 bytes is shown as its first and last 8 KiB, in a pass
// and in a deployment.
func TestThePanicTextOfAPassAndOfADeploymentIsShownThroughTheOutputRule(t *testing.T) {
	long := strings.Repeat("x", 40000)
	bounded := regexp.MustCompile(`\n\[[0-9]+ bytes not shown\]\n`)
	for _, c := range []struct{ name, message, at string }{
		{"deployment", "deployment ended by an internal error", "delsecrets"},
		{"pass", "pass ended by an internal error", "get namespaces"},
	} {
		t.Run(c.name, func(t *testing.T) {
			inWorkspace(t)
			cli.RecordStops(t)
			w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress)), namespaces: "ns-a"}
			_, lines := passWithLog(t, func(program string, args []string) (string, bool) {
				if strings.Contains(program+" "+strings.Join(args, " "), c.at) {
					panic(long)
				}
				return w.answer(program, args)
			})
			ended := logged(lines, c.message)
			if len(ended) != 1 {
				t.Fatalf("lines %v", ended)
			}
			text, _ := ended[0]["panic"].(string)
			if len(text) >= 20000 || !bounded.MatchString(text) {
				t.Fatalf("the panic text of %d bytes was not bounded", len(text))
			}
		})
	}
}

// Loop goes through runPass: a panic in a pass does not leave Loop. The first
// pass panics at the export read; Loop reports it, and the test ends Loop's
// goroutine at that report. A Loop that ran the pass itself would let the
// panic out.
func TestTheLoopGoesOnAfterAPassAnInternalErrorEnded(t *testing.T) {
	inWorkspace(t)
	t.Setenv("BACKUP_ENABLED", "false")
	logs := cli.ObserveLog(t)
	cli.RecordStops(t)
	panicked, reported := false, false
	w := world{export: cli.ExportJSON(), namespaces: agentNs}
	hub := withSealingCertificate(w, "PEM-A", false)
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if program == string(cli.RearmCliApp) && len(args) > 1 && args[1] == "exportinst" && !panicked {
			panicked = true
			panic(boomMarker)
		}
		if panicked && program == string(cli.RearmCliApp) && len(args) > 1 && args[1] == "instevent" {
			reported = true
			runtime.Goexit()
		}
		return hub(program, args)
	})
	cli.ForgetSealingCertificateChecks(t)
	done := make(chan string)
	go func() {
		out := ""
		defer func() {
			if v := recover(); v != nil {
				out = fmt.Sprint(v)
			}
			done <- out
		}()
		controller.Loop()
	}()
	select {
	case out := <-done:
		if out != "" || !reported {
			t.Fatalf("Loop ended with %q (reported %v), commands %v", out, reported, p.Commands())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Loop did not report the pass")
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(logs.FilterMessage("Backup is disabled").All()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the backup scheduler did not report that backup is disabled")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A panic in a pass does not leave RunPass: the catch is an assertion of the
// test, not a crash of it.
func TestAPanicInAPassDoesNotLeaveRunPass(t *testing.T) {
	inWorkspace(t)
	cli.RecordStops(t)
	w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress)), namespaces: "ns-a"}
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if program == string(cli.KubectlApp) && strings.HasPrefix(strings.Join(args, " "), "get namespaces") {
			panic(boomMarker)
		}
		return w.answer(program, args)
	})
	func() {
		defer func() {
			if v := recover(); v != nil {
				t.Errorf("RunPass let the panic out: %v", v)
			}
		}()
		controller.RunPass()
	}()
	if events := p.Events(); len(events) != 1 || events[0].DeploymentName != "rearm-cd" {
		t.Errorf("events %+v", events)
	}
}

// A panic in the step of one deployment is caught for that deployment: the
// event is the deployment's own, not the agent's event of an ended pass.
func TestAPanicInADeploymentIsNotAnEndedPass(t *testing.T) {
	inWorkspace(t)
	cli.RecordStops(t)
	w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress)), namespaces: "ns-a"}
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if program == string(cli.RearmCliApp) && strings.HasPrefix(strings.Join(args, " "), "devops delsecrets") {
			panic(boomMarker)
		}
		return w.answer(program, args)
	})
	controller.RunPass()
	events := p.Events()
	if len(events) != 1 || events[0].DeploymentName != "ns-a---shop" {
		t.Fatalf("events %+v", events)
	}
}
