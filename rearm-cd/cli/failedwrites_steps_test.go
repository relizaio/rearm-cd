package cli_test

// TPF-365, whole passes: every step of every branch of the repository secret
// fails the deployment at that step, with one event, and the pass counts it:
// the cleanup of obsolete deployments waits.

import (
	"os"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

func TestEveryFailedStepOfTheRepositorySecretFailsTheDeploymentAndThePass(t *testing.T) {
	const (
		group     = "ns-a---shop"
		forbidden = "Error from server (Forbidden): sealedsecrets.bitnami.com is forbidden"
		waited    = "timed out after 60s waiting for the sealed-secrets controller"
		unread    = "the repository secret could not be read"
	)
	sealed := func(args []string) bool {
		return len(args) > 1 && args[0] == "apply" && strings.HasSuffix(args[1], "reposecret.yaml")
	}
	plain := func(args []string) bool { return len(args) > 1 && args[0] == "apply" && args[1] == "--filename=-" }
	wait := func(args []string) bool {
		return len(args) > 2 && args[0] == "get" && args[1] == "secret" && !strings.HasPrefix(args[2], "--output=")
	}
	read := func(args []string) bool {
		return len(args) > 2 && args[0] == "get" && args[1] == "secret" && strings.HasPrefix(args[2], "--output=")
	}
	for _, row := range []struct {
		name, hubType, address string
		fails                  func([]string) bool
		class, message, detail string
	}{
		{"CREDS, the write", "CREDS", chartAddress, sealed, "RBAC_FORBIDDEN", "exit status 1", forbidden},
		{"CREDS, the wait", "CREDS", chartAddress, wait, "TIMEOUT", waited, ""},
		{"CREDS, the read", "CREDS", chartAddress, read, "RBAC_FORBIDDEN", unread, forbidden},
		{"NOCREDS, the write", "NOCREDS", chartAddress, sealed, "RBAC_FORBIDDEN", "exit status 1", forbidden},
		{"NOCREDS, the wait", "NOCREDS", chartAddress, wait, "TIMEOUT", waited, ""},
		{"ECR, the sealed Secret", "ECR", ecrChartAddress, sealed, "RBAC_FORBIDDEN", "exit status 1", forbidden},
		{"ECR, the wait", "ECR", ecrChartAddress, wait, "TIMEOUT", waited, ""},
		{"ECR, the read", "ECR", ecrChartAddress, read, "RBAC_FORBIDDEN", unread, forbidden},
		{"ECR, the plain Secret", "ECR", ecrChartAddress, plain, "RBAC_FORBIDDEN", "exit status 1", forbidden},
	} {
		t.Run(row.name, func(t *testing.T) {
			inWorkspace(t)
			r2EcrServer(t)
			cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
			answer := `{"deliverableDownloadSecrets":{"login":"u","password":"p","type":"` + row.hubType + `"}}`
			w := world{export: cli.ExportJSON(credsEntry(group, row.address)), delsecrets: answer, namespaces: "ns-a"}
			var seen []string
			failedAt, after := false, []string(nil)
			p := cli.RecordPassErr(t, func(program string, args []string) (string, string, bool) {
				line := program + " " + strings.Join(args, " ")
				seen = append(seen, line)
				if failedAt && strings.Contains(line, group) {
					// The tries of a wait that runs out are the failing step itself.
					if !row.fails(args) {
						after = append(after, line)
					}
				}
				ofThisEntry := strings.Contains(line, group) || (plain(args) && !failedAt)
				if program == string(cli.KubectlApp) && ofThisEntry && row.fails(args) {
					failedAt = true
					return "", forbidden, true
				}
				if program == string(cli.KubectlApp) && read(args) {
					return r2Base64("value"), "", false
				}
				out, failed := w.answer(program, args)
				return out, "", failed
			})
			cli.FakeWaitClock(t)
			controller.RunPass()
			if !failedAt {
				t.Fatalf("the step was not reached: %v", seen)
			}
			if len(after) != 0 {
				t.Errorf("commands after the failed step: %v", after)
			}
			message := row.message
			want := cli.DeployFailure{DeploymentName: group, Namespace: "ns-a", Phase: "SECRETS", FailureClass: row.class,
				Message: message, Detail: row.detail}
			if got := eventsOf(p, group); len(got) != 1 || got[0] != want {
				t.Errorf("events\n got %+v\nwant %+v", got, want)
			}
			if holds(p.Commands(), uninstallGone) {
				t.Error("the cleanup ran in a pass that had a failure")
			}
		})
	}
}

// An error of the request for the token fails the deployment with its one
// sentence, the library's text as the detail, and the plain Secret is not
// written.
func TestAFailedRequestForTheTokenFailsTheDeployment(t *testing.T) {
	const group = "ns-a---shop"
	inWorkspace(t)
	r2EcrServer(t)
	t.Setenv("AWS_PROFILE", "a-profile-that-is-not-there")
	w := world{export: cli.ExportJSON(credsEntry(group, ecrChartAddress)), delsecrets: refusedEcr, namespaces: "ns-a"}
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if program == string(cli.KubectlApp) && len(args) > 2 && args[1] == "secret" && strings.HasPrefix(args[2], "--output=") {
			return r2Base64("value"), false
		}
		return w.answer(program, args)
	})
	controller.RunPass()
	got := eventsOf(p, group)
	if len(got) != 1 || got[0].Phase != "SECRETS" || got[0].Message != "the ECR token request failed" ||
		!strings.Contains(got[0].Detail, "a-profile-that-is-not-there") {
		t.Fatalf("events %+v", got)
	}
	for _, c := range p.Commands() {
		if c.Program == cli.HelmApp && strings.Contains(strings.Join(c.Args, " "), group) {
			t.Errorf("helm was started for the entry: %v", c)
		}
	}
}

// The failure of one deployment is an error of the whole pass: an entry that
// succeeds after it does not clear it, and the cleanup still waits.
func TestAGoodEntryAfterAFailedOneDoesNotLetTheCleanupRun(t *testing.T) {
	const first, second = "ns-a---aaa", "ns-a---zzz"
	inWorkspace(t)
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
	// The two entries have two chart names: in standalone mode the chart name
	// is the Helm release name, and rule SHARED_RELEASE refuses two names in
	// one namespace that share it.
	installed(t, second, "pets", "1.2.3")
	if err := os.WriteFile("workspace/"+second+"/install-values.yaml", []byte("a: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	w := world{export: cli.ExportJSON(credsEntry(first, chartAddress), entry(second, "registry.example.com/charts/pets")),
		delsecrets: hubCredsAnswer, namespaces: "ns-a",
		byDigest: map[string]string{"sha256:" + cli.DigestOfGoodChart("pets"): noCredsAnswer}}
	p := cli.RecordPassErr(t, func(program string, args []string) (string, string, bool) {
		if program == string(cli.KubectlApp) && strings.Join(args, " ") == "apply --filename=workspace/"+first+"/reposecret.yaml" {
			return "", "Error from server (Forbidden): sealedsecrets.bitnami.com is forbidden", true
		}
		out, failed := w.answer(program, args)
		return out, "", failed
	})
	controller.RunPass()
	if got := eventsOf(p, first); len(got) != 1 {
		t.Fatalf("events of the failed entry %+v", got)
	}
	if got := eventsOf(p, second); len(got) != 0 || !exists(t, "workspace/"+second+"/recorded-deployed-data.json") {
		t.Fatalf("the second entry did not succeed after the first: %+v", got)
	}
	if holds(p.Commands(), uninstallGone) {
		t.Error("a good entry after a failed one let the cleanup run")
	}
}
