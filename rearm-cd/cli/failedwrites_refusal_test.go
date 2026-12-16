package cli_test

// TPF-365, a whole pass: a failed write of the Application is an error of the
// pass.

import (
	"os"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

// A failed write of the Application holds back the cleanup of the pass, as
// every failure does.
func TestAFailedWriteOfTheApplicationHoldsBackTheCleanup(t *testing.T) {
	const group = "ns-a---shop"
	inWorkspace(t)
	cli.WithArgo(t)
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
	installed(t, group, "shop", "1.2.3")
	if err := os.WriteFile("workspace/"+group+"/install-values.yaml", []byte("a: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	w := world{export: cli.ExportJSON(entry(group, chartAddress)), namespaces: "ns-a"}
	p := cli.RecordPassErr(t, func(program string, args []string) (string, string, bool) {
		if program == string(cli.KubectlApp) && strings.HasPrefix(strings.Join(args, " "), "create --filename=workspace/"+group+"/argo-app.yaml ") {
			return "", "Error from server (Forbidden): applications.argoproj.io is forbidden", true
		}
		out, failed := w.answer(program, args)
		return out, "", failed
	})
	controller.RunPass()
	if got := eventsOf(p, group); len(got) != 1 || got[0].Phase != "HELM_INSTALL" {
		t.Fatalf("events %+v", got)
	}
	// Argo mode asks Argo CD to delete the Application of a deployment that is gone.
	for _, c := range p.Commands() {
		if strings.Contains(strings.Join(c.Args, " "), "ns-a---gone") {
			t.Errorf("the cleanup ran in a pass that had a failure: %v", c)
		}
	}
}
