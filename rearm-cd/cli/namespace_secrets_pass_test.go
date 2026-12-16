package cli_test

// TPF-365, mutation round 5 (mutant coder): the namespace of the registry
// objects. The hub is asked for the credentials of a deployment, and the
// sealed objects are waited for, in the namespace where the agent keeps them
// (Argo CD's in the Argo CD modes), not in the agent's own. The rig of
// readme_roles_derive_test.go gives the two namespaces two names.

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

func namespacesOf(cmds []cli.Rec, head string) []string {
	var out []string
	for _, c := range cmds {
		if c.Program == cli.RearmCliApp && strings.HasPrefix(strings.Join(c.Args, " "), head) {
			out = append(out, optionOf(c.Args, "--namespace="))
		}
	}
	return out
}

func TestTheHubIsAskedInTheNamespaceOfTheRegistryObjectsOfEveryDeployment(t *testing.T) {
	for _, argo := range []bool{false, true} {
		want := rolesSecretsNs
		if argo {
			want = rolesArgoNs
		}
		rig := newRolesRig(t, argo, false)
		cmds := rig.pass(nil).Full()
		got := namespacesOf(cmds, "devops delsecrets")
		// Every deployment names the digest of its chart, so the hub is asked
		// for each of the three: the CREDS, the NOCREDS and the ECR one.
		if len(got) != 3 {
			t.Errorf("argo %v: %d questions to the hub for 3 deployments (%v)", argo, len(got), got)
		}
		for _, ns := range got {
			if ns != want {
				t.Errorf("argo %v: the hub is asked in namespace %q, want %q", argo, ns, want)
			}
		}
	}
}

// Each deployment waits for its sealed repository Secret in the namespace of
// the registry objects: the CREDS and the NOCREDS one for the Secret of the
// deployment, the ECR one for the Secret of the registry too.
func TestTheSealedSecretsAreWaitedForInTheNamespaceOfTheRegistryObjects(t *testing.T) {
	for _, argo := range []bool{false, true} {
		want := rolesSecretsNs
		if argo {
			want = rolesArgoNs
		}
		rig := newRolesRig(t, argo, false)
		waits := map[string][]string{}
		for _, c := range rig.pass(nil).Full() {
			// The watcher's Secret lives in the agent's own namespace.
			if c.Program == cli.KubectlApp && len(c.Args) > 2 && c.Args[0] == "get" && c.Args[1] == "secret" && c.Args[len(c.Args)-1] != "rearm-watcher" {
				name := c.Args[len(c.Args)-1]
				waits[name] = append(waits[name], optionOf(c.Args, "--namespace="))
			}
		}
		for _, name := range []string{"ns-a---app1", "ns-a---app2", "ecr-ns-a---app3"} {
			if len(waits[name]) == 0 {
				t.Errorf("argo %v: no wait for the Secret %s (waits %v)", argo, name, waits)
			}
		}
		for name, nss := range waits {
			for _, ns := range nss {
				if ns != want {
					t.Errorf("argo %v: the Secret %s is read in namespace %q, want %q", argo, name, ns, want)
				}
			}
		}
	}
}

const logChildEnv = "TPF365_LOG_CHILD"

// The debug line of the wait for a sealed Secret names the namespace it waits
// in. The logger of the controller is built at the start from LOG_LEVEL, so a
// child process of this test binary runs the pass with the debug level on and
// writes its lines to stderr.
func TestTheWaitForASealedSecretNamesTheNamespaceItWaitsIn(t *testing.T) {
	if os.Getenv(logChildEnv) != "" {
		newRolesRig(t, true, false).pass(nil)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestTheWaitForASealedSecretNamesTheNamespaceItWaitsIn$", "-test.count=1")
	cmd.Env = append(os.Environ(), "LOG_LEVEL=debug", logChildEnv+"=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the child pass: %v", err)
	}
	var lines []string
	for _, l := range strings.Split(stderr.String(), "\n") {
		var e struct {
			Msg string `json:"msg"`
		}
		if json.Unmarshal([]byte(l), &e) == nil && strings.HasPrefix(e.Msg, "Waiting for the sealed-secrets controller") {
			lines = append(lines, e.Msg)
		}
	}
	// Every deployment says it, for the SealedSecret it waits for (TPF-366:
	// one wait for the three types). As root (the Docker build) the child's
	// TestMain runs the test a second time as an ordinary user, so each line
	// comes once from each run.
	runs := 1
	if os.Geteuid() == 0 {
		runs = 2
	}
	for _, name := range []string{"ns-a---app1", "ns-a---app2", "ecr-ns-a---app3"} {
		want := "Waiting for the sealed-secrets controller: " + name + " in namespace: " + rolesArgoNs
		if strings.Count(strings.Join(lines, "\n"), want) != runs {
			t.Errorf("the lines on the wait are %q, want %q %d times", lines, want, runs)
		}
	}
	if len(lines) != 3*runs {
		t.Errorf("the lines on the wait are %q", lines)
	}
}
