package cli_test

// The sealing certificate check at the start and at the head of a pass under
// DRY_RUN (TPF-356, third mutation round): the certificate is read, the
// registration is one logged line and no command, and the start goes on to
// the first pass after that one check.

import (
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const startedLooping = "the start asked for the certificate again"

// onlyOnceAsked is the answer of the world with the certificate PEM-A that
// stops the start by a panic of its own when kubeseal is asked a second time:
// a start that does not go on after one check would wait and ask again.
func onlyOnceAsked(w world) func(string, []string) (string, bool) {
	asked := 0
	inner := withSealingCertificate(w, "PEM-A", false)
	return func(program string, args []string) (string, bool) {
		if program == string(cli.KubesealApp) {
			if asked++; asked > 1 {
				panic(startedLooping)
			}
		}
		return inner(program, args)
	}
}

func TestUnderDryRunTheStartGoesOnToTheFirstPassAfterOneCheckAndSendsNothing(t *testing.T) {
	w := world{export: cli.ExportJSON(), namespaces: agentNs}
	stopped, cmds := runStartMode(t, onlyOnceAsked(w), true)
	if stopped != firstPassReached {
		t.Fatalf("the start did not reach the first pass: stopped by %q after %v", stopped, cmds)
	}
	want := []cli.Rec{
		cli.CmdOf(cli.KubesealApp, "--fetch-cert"),
		cli.CmdOf(cli.RearmCliApp, "devops", "exportinst"),
	}
	if !reflect.DeepEqual(cmds, want) {
		t.Fatalf("the start made %v, want %v", cmds, want)
	}
}

func TestUnderDryRunTheStartWithNoControllerStopsTheAgentAfterTheFirstCheck(t *testing.T) {
	w := world{export: cli.ExportJSON(), namespaces: agentNs}
	stopped, cmds := runStartMode(t, withSealingCertificate(w, "", true), true)
	if stopped != "exit [1]: the sealed-secrets controller was not found; install it and rearm-cd starts again" {
		t.Fatalf("the start did not stop for a missing controller: stopped by %q after %v", stopped, cmds)
	}
	if want := []cli.Rec{cli.CmdOf(cli.KubesealApp, "--fetch-cert")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("the start made %v, want %v", cmds, want)
	}
}

func TestUnderDryRunAPassBeginsWithTheReadOfTheCertificateAndThePassRightAfterDoesNotCheck(t *testing.T) {
	inWorkspace(t)
	w := world{export: cli.ExportJSON(), namespaces: agentNs}
	p := cli.RecordPass(t, withSealingCertificate(w, "PEM-A", false))
	cli.ForgetSealingCertificateChecks(t)
	cli.DryRun = true
	logs := cli.ObserveLog(t)
	controller.RunPass()
	got := p.Commands()
	want := []cli.Rec{
		cli.CmdOf(cli.KubesealApp, "--fetch-cert"),
		cli.CmdOf(cli.RearmCliApp, "devops", "exportinst"),
	}
	if len(got) < len(want) || !reflect.DeepEqual(got[:len(want)], want) {
		t.Fatalf("the pass begins with %v", got)
	}
	if n := certCommands(got[1:]); n != 0 {
		t.Fatalf("%d more check commands in the pass: %v", n, got)
	}
	lines := 0
	for _, e := range logs.All() {
		if e.Message == "DRY_RUN: would execute: tools/rearm devops setsecretcert --cert=UEVNLUE=" {
			lines++
		}
		if strings.Contains(e.Message, "confirmed by the hub") {
			t.Fatalf("a dry run says what the hub did: %q", e.Message)
		}
	}
	if lines != 1 {
		t.Fatalf("%d registration lines in the pass", lines)
	}
	p.Reset()
	controller.RunPass()
	if n := certCommands(p.Commands()); n != 0 {
		t.Fatalf("the next pass checked again: %v", p.Commands())
	}
}
