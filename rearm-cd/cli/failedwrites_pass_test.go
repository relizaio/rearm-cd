package cli_test

// TPF-365, whole passes: a failed write, wait or read of a repository secret
// fails the deployment with one event and nothing after it for the entry; the
// type of the credentials is the hub's answer; the address of an ECR registry
// decides the region and a chart address that is not one is refused (T-4100 to
// T-4111, T-4113).

import (
	"os"
	"path"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const (
	forbiddenWrite = "Error from server (Forbidden): sealedsecrets.bitnami.com is forbidden: User cannot update resource"
	hubCredsAnswer = `{"deliverableDownloadSecrets":{"login":"u","password":"p","type":"CREDS"}}`
)

func credsEntry(group, address string) cli.TestEntry {
	e := entry(group, address)
	e.HashAlg, e.Hash = "SHA-256", cli.DigestOfGoodChart(path.Base(address))
	return e
}

// eventsOf are the events of a pass for one deployment.
func eventsOf(p *cli.PassRecorder, name string) []cli.DeployFailure {
	var out []cli.DeployFailure
	for _, e := range p.Events() {
		if e.DeploymentName == name {
			out = append(out, e)
		}
	}
	return out
}

// T-4100: the write of the SealedSecret is refused: no read and no helm
// command for the entry, one event whole, and the error holds back the
// cleanup of the obsolete deployment.
func TestAFailedWriteOfTheSealedSecretFailsTheDeploymentAtOnce(t *testing.T) {
	inWorkspace(t)
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
	w := world{export: cli.ExportJSON(credsEntry("ns-a---shop", chartAddress)), delsecrets: hubCredsAnswer, namespaces: "ns-a"}
	p := cli.RecordPassErr(t, func(program string, args []string) (string, string, bool) {
		if program == string(cli.KubectlApp) && strings.Join(args, " ") == "create --filename=workspace/ns-a---shop/reposecret.yaml --output=jsonpath={.metadata.uid}/{.metadata.generation}" {
			return "", forbiddenWrite, true
		}
		out, failed := w.answer(program, args)
		return out, "", failed
	})
	controller.RunPass()
	for _, c := range naming(p.Commands(), "ns-a---shop") {
		if c.Program == cli.HelmApp || len(c.Args) > 0 && c.Args[0] == "get" && c.Args[1] == "secret" {
			t.Errorf("a command after the failed write: %v", c)
		}
	}
	want := []cli.DeployFailure{{DeploymentName: "ns-a---shop", Namespace: "ns-a", Phase: "SECRETS", FailureClass: "RBAC_FORBIDDEN",
		Message: "the SealedSecret could not be created: exit status 1", Detail: forbiddenWrite}}
	if got := eventsOf(p, "ns-a---shop"); len(got) != 1 || got[0] != want[0] {
		t.Fatalf("events\n got %+v\nwant %+v", got, want)
	}
	if holds(p.Commands(), uninstallGone) {
		t.Error("the cleanup ran in a pass that had a failure")
	}
}

// T-4101: the write of the Application fails: the phase HELM_INSTALL, no
// record, the values file of the pass gone; the next pass writes it again.
func TestAFailedWriteOfTheApplicationIsNotRecordedAndIsDoneAgainOnTheNextPass(t *testing.T) {
	const group = "ns-a---shop"
	inWorkspace(t)
	cli.WithArgo(t)
	installed(t, group, "shop", "1.2.3")
	if err := os.WriteFile("workspace/"+group+"/install-values.yaml", []byte("a: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("workspace/"+group+"/values-diff.yaml", []byte("a: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	w := world{export: cli.ExportJSON(entry(group, chartAddress)), namespaces: "ns-a"}
	createApp := "create --filename=workspace/" + group + "/argo-app.yaml --save-config=true --output=jsonpath={.metadata.uid}"
	failing := true
	p := cli.RecordPassErr(t, func(program string, args []string) (string, string, bool) {
		if failing && program == string(cli.KubectlApp) && strings.Join(args, " ") == createApp {
			return "", "Error from server (Forbidden): applications.argoproj.io is forbidden", true
		}
		out, failed := w.answer(program, args)
		return out, "", failed
	})
	controller.RunPass()
	got := eventsOf(p, group)
	if len(got) != 1 || got[0].Phase != "HELM_INSTALL" || got[0].FailureClass != "RBAC_FORBIDDEN" {
		t.Fatalf("events %+v", got)
	}
	if exists(t, "workspace/"+group+"/recorded-deployed-data.json") {
		t.Error("a deployment whose Application was not written was recorded")
	}
	if exists(t, "workspace/"+group+"/values-diff.yaml") {
		t.Error("the values file of the pass is still there")
	}

	failing = false
	p.Reset()
	controller.RunPass()
	if !holds(p.Commands(), cli.CmdOf(cli.KubectlApp, "create", "--filename=workspace/"+group+"/argo-app.yaml", "--save-config=true", "--output=jsonpath={.metadata.uid}")) {
		t.Errorf("the Application was not written on the next pass: %v", p.Commands())
	}
	if !exists(t, "workspace/"+group+"/recorded-deployed-data.json") {
		t.Error("the deployment was not recorded after a good write")
	}
}

// T-4103 and T-4104: a read that fails, and a login that is empty, end the
// entry before helm; the url of the Secret is never read, whatever it holds,
// and the login goes to the host of the chart address.
func TestTheSecretIsReadForLoginAndPasswordOnlyAndAFailedReadStopsTheEntry(t *testing.T) {
	for _, row := range []struct {
		name  string
		field string // the field whose read goes wrong
		fail  bool
	}{
		{"all reads good", "", false},
		{"the read of the Secret fails", "password", true},
		{"an empty login", "username", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			inWorkspace(t)
			w := world{export: cli.ExportJSON(credsEntry("ns-a---shop", chartAddress)), delsecrets: hubCredsAnswer, namespaces: "ns-a"}
			p := cli.RecordPassErr(t, func(program string, args []string) (string, string, bool) {
				if row.fail && program == string(cli.KubectlApp) && len(args) > 1 && args[0] == "get" && args[1] == "secret" && args[len(args)-1] == "ns-a---shop" {
					return "", "Error from server (Forbidden): secrets is forbidden", true
				}
				out, failed := w.answer(program, args)
				return out, "", failed
			})
			// The controller's Secret holds a url that names another host.
			unsealed := map[string]string{"username": "user", "password": "pass", "url": "other.example.net"}
			if row.field == "username" {
				unsealed["username"] = ""
			}
			p.Cluster().SetUnsealed(unsealed)
			controller.RunPass()
			for _, c := range p.Commands() {
				if strings.Contains(strings.Join(c.Args, " "), "{.data.url}") {
					t.Errorf("the url of the Secret was read: %v", c)
				}
			}
			login := cli.CmdOf(cli.HelmApp, "registry", "login", "--username=user", "--password-stdin", "--", "registry.example.com")
			events := eventsOf(p, "ns-a---shop")
			if row.field == "" {
				if !holds(p.Commands(), login) {
					t.Errorf("no login to the host of the chart address: %v", p.Commands())
				}
				return
			}
			if len(events) != 1 || events[0].Phase != "SECRETS" {
				t.Errorf("events %+v", events)
			}
			for _, c := range p.Commands() {
				if c.Program == cli.HelmApp && len(c.Args) > 0 && (c.Args[0] == "registry" || c.Args[0] == "repo") {
					t.Errorf("a login or repo add after the failed read: %v", c)
				}
			}
		})
	}
}

// T-4105: the branch taken is the hub's type; a type that is not one of the
// three, and an empty one, write nothing and fail with one sentence.
func TestTheBranchTakenIsTheHubsTypeAndAnotherTypeWritesNothing(t *testing.T) {
	const sentence = "the hub answered a credential type that this rearm-cd does not know"
	for _, row := range []struct {
		hubType, address, file string
	}{
		{"CREDS", chartAddress, "reposecret.yaml"},
		{"NOCREDS", chartAddress, "reposecret.yaml"},
		{"ECR", ecrChartAddress, "ecrreposecret.yaml"},
		{"OTHER", chartAddress, ""},
		{"", chartAddress, ""},
	} {
		t.Run("the type "+row.hubType, func(t *testing.T) {
			inWorkspace(t)
			r2EcrServer(t)
			answer := `{"deliverableDownloadSecrets":{"login":"AWS","password":"x","type":"` + row.hubType + `"}}`
			p := pass(t, world{export: cli.ExportJSON(credsEntry("ns-a---shop", row.address)), delsecrets: answer, namespaces: "ns-a"})
			applies := naming(p.Commands(), "--filename=workspace/")
			events := eventsOf(p, "ns-a---shop")
			if row.file == "" {
				if len(applies) != 0 || len(events) != 1 || events[0].Message != sentence || events[0].Phase != "SECRETS" {
					t.Fatalf("applies %v, events %+v", applies, events)
				}
				return
			}
			if !holds(p.Commands(), cli.CmdOf(cli.KubectlApp, "create", "--filename=workspace/ns-a---shop/"+row.file, "--output=jsonpath={.metadata.uid}/{.metadata.generation}")) {
				t.Errorf("the file %s was not applied: %v", row.file, applies)
			}
			for _, e := range events {
				if e.Message == sentence {
					t.Errorf("a known type was refused: %+v", e)
				}
			}
		})
	}
}

// T-4106: a chart address that is not ECR's, with the type ECR, is refused
// before anything is written, with one event of the fixed sentence; the pass
// goes on to the next entry and the refusal is not an error of the pass.
func TestAnEcrTypeWithAnAddressThatIsNotEcrsIsRefusedAndThePassGoesOn(t *testing.T) {
	inWorkspace(t)
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
	bad := credsEntry("ns-a---shop", chartAddress)
	next := entry("ns-a---cart", "registry.example.com/charts/cart")
	p := pass(t, world{export: cli.ExportJSON(bad, next), delsecrets: refusedEcr, namespaces: "ns-a",
		byDigest: map[string]string{"sha256:" + cli.DigestOfGoodChart("cart"): noCredsAnswer}})
	if got := naming(p.Commands(), "ns-a---shop"); len(got) != 0 {
		t.Errorf("commands for the refused entry: %v", got)
	}
	events := eventsOf(p, "ns-a---shop")
	const sentence = "refused by rearm-cd before any credentials are used, rule ECR_ADDRESS." +
		" ReARM answers credentials of the type ECR for this chart, and the chart address of this entry is not the address of an ECR registry." +
		" The deployment is left as it runs." +
		" Correct the chart address of the release, or the credential type of the component."
	if len(events) != 1 || events[0].Message != sentence || events[0].Phase != "SECRETS" || events[0].FailureClass != "UNKNOWN" || events[0].Detail != "" {
		t.Fatalf("events %+v", events)
	}
	if len(naming(p.Commands(), "ns-a---cart")) == 0 {
		t.Error("the pass did not go on to the next entry")
	}
	// A refusal is not an error of the pass: the cleanup of the obsolete
	// deployment runs in the first pass, which the refusal and the next entry
	// share (the base's workspace rules no longer fail "cart" there), and again
	// with the refused entry alone once the obsolete record is back.
	if !holds(p.Commands(), uninstallGone) {
		t.Error("a refusal held back the cleanup of the first pass")
	}
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
	p2 := pass(t, world{export: cli.ExportJSON(bad), delsecrets: refusedEcr, namespaces: "ns-a"})
	if !holds(p2.Commands(), uninstallGone) {
		t.Error("a refusal held back the cleanup")
	}
}

// T-4109: the write of the watcher's Secret fails: no upgrade, no version
// file, one event WATCHER_INSTALL for the deployment name rearm-watcher.
func TestAFailedWriteOfTheWatchersSecretEndsTheWatcherStepForThePass(t *testing.T) {
	inWorkspace(t)
	w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress)), namespaces: "ns-a"}
	p := cli.RecordPassErr(t, func(program string, args []string) (string, string, bool) {
		if program == string(cli.KubectlApp) && strings.Join(args, " ") == "create --filename=- --output=jsonpath={.metadata.uid}/{.metadata.generation}" {
			return "", "Error from server (Forbidden): secrets is forbidden", true
		}
		out, failed := w.answer(program, args)
		return out, "", failed
	})
	// The agent's only Secret from the standard input in the pass is made for
	// the watcher (no credentials here), so the failing create is the watcher's.
	controller.RunPass()
	for _, c := range p.Commands() {
		if c.Program == cli.HelmApp && len(c.Args) > 0 && c.Args[0] == "upgrade" && strings.Contains(strings.Join(c.Args, " "), "rearm-watcher") {
			t.Errorf("the watcher was upgraded: %v", c)
		}
	}
	if exists(t, "workspace/watcher/lastKnownWatcherHelmVersion") {
		t.Error("the version file was written")
	}
	var got []cli.DeployFailure
	for _, e := range p.Events() {
		if e.Phase == "WATCHER_INSTALL" {
			got = append(got, e)
		}
	}
	if len(got) != 1 || got[0].DeploymentName != "rearm-watcher" || got[0].Namespace != "rearm-cd" || got[0].FailureClass != "RBAC_FORBIDDEN" {
		t.Fatalf("events %+v", p.Events())
	}
}

// T-4111: in standalone mode a failed create of the namespace is not fatal:
// the install goes on and no event comes from the namespace step.
func TestAFailedCreateOfTheNamespaceDoesNotStopTheInstall(t *testing.T) {
	const group = "ns-a---shop"
	inWorkspace(t)
	installed(t, group, "shop", "1.2.3")
	if err := os.WriteFile("workspace/"+group+"/install-values.yaml", []byte("a: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	w := world{export: cli.ExportJSON(entry(group, chartAddress)), namespaces: "ns-a"}
	p := cli.RecordPassErr(t, func(program string, args []string) (string, string, bool) {
		if program == string(cli.KubectlApp) && len(args) > 1 && args[0] == "create" && args[1] == "ns" {
			return "", "Error from server (Forbidden): namespaces is forbidden", true
		}
		out, failed := w.answer(program, args)
		return out, "", failed
	})
	controller.RunPass()
	if !holds(p.Commands(), cli.CmdOf(cli.KubectlApp, "create", "ns", "ns-a")) {
		t.Fatalf("no create of the namespace: %v", p.Commands())
	}
	started := false
	for _, c := range p.Commands() {
		if c.Program == cli.HelmApp && len(c.Args) > 1 && c.Args[0] == "upgrade" && c.Args[1] == "--install" && strings.Contains(strings.Join(c.Args, " "), "--namespace=ns-a") {
			started = true
		}
	}
	if !started {
		t.Errorf("the helm upgrade was not started: %v", p.Commands())
	}
	if events := eventsOf(p, group); len(events) != 0 {
		t.Errorf("events from the namespace step: %+v", events)
	}
}

// T-4113 as TPF-399 (a dry run stops at the preview and never reaches the
// secrets step) changes it: under dry run the pass asks the hub for no
// credentials, runs no write and no wait for the repository Secret, and logs
// the preview line instead of a line for the write.
func TestUnderDryRunThePassNeitherAsksForCredentialsNorWritesNorWaitsForTheSecret(t *testing.T) {
	inWorkspace(t)
	cli.DryRun = true
	logs := cli.ObserveLog(t)
	w := world{export: cli.ExportJSON(credsEntry("ns-a---shop", chartAddress)), delsecrets: hubCredsAnswer, namespaces: "ns-a"}
	p := cli.RecordPass(t, w.answer)
	controller.RunPass()
	// No object of the deployment is read: the watcher's Secret is read, as
	// reads run under dry run, and nothing is written.
	for _, c := range naming(p.Commands(), "ns-a---shop") {
		if c.Program == cli.KubectlApp {
			t.Errorf("a secret step ran under dry run: %v", c)
		}
	}
	for _, c := range p.Commands() {
		if c.Program == cli.KubectlApp && len(c.Args) > 0 && (c.Args[0] == "apply" || c.Args[0] == "create" || c.Args[0] == "replace") {
			t.Errorf("a write ran under dry run: %v", c)
		}
		if c.Program == cli.RearmCliApp && len(c.Args) > 1 && c.Args[1] == "delsecrets" {
			t.Errorf("credentials were requested under dry run: %v", c)
		}
	}
	preview := 0
	for _, e := range logs.All() {
		if strings.Contains(e.Message, "DRY_RUN: would download and install") {
			preview++
		}
	}
	if preview != 1 {
		t.Errorf("%d preview lines for the deployment", preview)
	}
}
