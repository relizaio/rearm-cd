package cli_test

// TPF-365, mutation round 5 (mutant coder): the order of the two refusals
// that come before anything is written for a deployment: the directory of the
// deployment is looked at first, the hub's type word second.

import (
	"os"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const hubUnknownTypeAnswer = `{"deliverableDownloadSecrets":{"login":"u","password":"p","type":"TOKEN"}}`

func passWithTheHubTypeUnknown(t *testing.T, linkInPlaceOfTheDirectory bool) (*cli.PassRecorder, string) {
	t.Helper()
	inWorkspace(t)
	outside := t.TempDir()
	if linkInPlaceOfTheDirectory {
		if err := os.Symlink(outside, "workspace/ns-a---shop"); err != nil {
			t.Fatal(err)
		}
	}
	e := credsEntry("ns-a---shop", chartAddress)
	p := cli.RecordPass(t, world{export: cli.ExportJSON(e), delsecrets: hubUnknownTypeAnswer, namespaces: "ns-a"}.answer)
	controller.RunPass()
	return p, outside
}

func TestAnUnusableDirectoryIsTheFailureOfADeploymentWhoseHubTypeIsUnknownToo(t *testing.T) {
	p, outside := passWithTheHubTypeUnknown(t, true)
	ev := only(t, p.Events())
	if ev.Phase != "SECRETS" {
		t.Errorf("event %+v", ev)
	}
	if want := `the deployment directory "workspace/ns-a---shop/" is not a real directory`; ev.Message != want {
		t.Errorf("the failure is %q, want %q: the directory comes before the type", ev.Message, want)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("files were written through the link: %v", entries)
	}
}

func TestAnUnknownHubTypeIsTheFailureOfADeploymentWhoseDirectoryIsUsable(t *testing.T) {
	p, _ := passWithTheHubTypeUnknown(t, false)
	ev := only(t, p.Events())
	if ev.Phase != "SECRETS" || ev.Message != "the hub answered a credential type that this rearm-cd does not know" {
		t.Errorf("event %+v", ev)
	}
	for _, c := range p.Commands() {
		if c.Program == cli.KubectlApp && len(c.Args) == 2 && c.Args[0] == "apply" && strings.HasPrefix(c.Args[1], "--filename=workspace/") {
			t.Errorf("a write ran for an unknown type: %v", c)
		}
	}
	entries, err := os.ReadDir("workspace/ns-a---shop")
	if err != nil || len(entries) != 0 {
		t.Errorf("the directory holds %v (%v), want it empty", entries, err)
	}
}
