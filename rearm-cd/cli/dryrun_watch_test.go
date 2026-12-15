package cli_test

// TPF-365, mutation round 4 (mutant coder): under a dry run an entry is
// previewed and not entered, and its namespace stays in the list of the
// watcher: the line of the changed list says so.

import (
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

func TestUnderDryRunEveryPreviewedEntryKeepsItsNamespaceInTheWatchersList(t *testing.T) {
	inWorkspace(t)
	cli.DryRun = true
	logs := cli.ObserveLog(t)
	creds := credsEntry("ns-a---shop", chartAddress)
	plain := entry("ns-b---cart", "registry.example.com/charts/cart")
	ecr := credsEntry("ns-c---vault", ecrChartAddress)
	w := world{export: cli.ExportJSON(creds, plain, ecr), delsecrets: hubCredsAnswer, namespaces: "ns-a ns-b ns-c"}
	cli.RecordPass(t, w.answer)
	controller.RunPass()
	found := 0
	for _, e := range logs.All() {
		if e.Message == "Watcher namespace config changed" {
			found++
			if got := e.ContextMap()["desired"]; got != "ns-a,ns-b,ns-c" {
				t.Errorf("the watcher is to watch %v, want ns-a,ns-b,ns-c", got)
			}
		}
	}
	if found != 1 {
		t.Errorf("%d lines of a changed watcher list", found)
	}
}
