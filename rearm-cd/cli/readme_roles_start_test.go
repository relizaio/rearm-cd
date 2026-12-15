package cli_test

// TPF-365, mutation round 6 (mutant coder): the two claims of the README's
// roles bullet that the fix of round 5 wrote, each held against what the agent
// does: the start without the list of pods, and the read of the watcher's
// Deployment on every pass. The README lies outside the Docker build context,
// so both tests skip when it is absent.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

// startInMode runs the start of the agent, and no test, in a child of this
// test binary, with a kubectl of its own in the working directory. It gives
// what the child wrote to stderr and whether it started.
func startInMode(t *testing.T, mode, kubectl string) (string, bool) {
	t.Helper()
	self, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "tools"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tools", "kubectl"), []byte(kubectl), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "-test.run=^$")
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "MODE=") && !strings.HasPrefix(e, "MY_NAMESPACE=") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "MODE="+mode, cli.StartWorkDirVariable+"="+dir, cli.StartOnlyChild)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	started := cmd.Run() == nil
	return stderr.String(), started
}

// A role without the cluster-wide list of pods: Argo CD is there and is not
// found, so an agent in EXISTING_ARGO stops at its start. With the list it
// starts. The bullet says both the need and this consequence.
func TestTheBulletSaysAStartWithoutTheListOfPodsStopsInExistingArgo(t *testing.T) {
	const lists = `#!/bin/sh
if [ "$1 $2" = "get pods" ]; then
  echo "argo-ns argocd-server-1"
  exit 0
fi
echo "argo-ns argocd-initial-admin-secret Opaque"
`
	const noPods = `#!/bin/sh
if [ "$1 $2" = "get pods" ]; then
  echo "Error from server (Forbidden): pods is forbidden" >&2
  exit 1
fi
echo "argo-ns argocd-initial-admin-secret Opaque"
`
	if stderr, started := startInMode(t, "EXISTING_ARGO", lists); !started {
		t.Fatalf("with both lists the agent does not start: %.3000s", stderr)
	}
	stderr, started := startInMode(t, "EXISTING_ARGO", noPods)
	if started || !strings.Contains(stderr, "no argo installation detected") {
		t.Errorf("without the list of pods the agent does not stop for Argo CD (started %v): %.3000s", started, stderr)
	}
	bullet := rolesBullet(t)
	mustHold(t, sentenceOf(t, bullet, "lists pods"),
		"With Argo CD the agent also lists pods and Secrets in all namespaces once at start to find Argo CD, so a role of your own then needs a cluster-wide `list` on pods and on Secrets for the start; without the list on pods Argo CD is not found, and `EXISTING_ARGO` stops at the start")
}

// The watcher's Deployment is read on every pass, in the agent's own
// namespace, also when the watcher is current.
func TestTheBulletSaysTheWatchersDeploymentIsReadOnEveryPass(t *testing.T) {
	// Read first: the rig moves into a workspace of its own.
	bullet := rolesBullet(t)
	rig := newRolesRig(t, false, false)
	rig.deployment = watcherDeploymentJ
	for pass := 1; pass <= 3; pass++ {
		reads := 0
		for _, c := range rig.pass(nil).Full() {
			joined := strings.Join(c.Args, " ")
			if c.Program == "tools/kubectl" && strings.HasPrefix(joined, "get deployment rearm-watcher-deployment ") && strings.Contains(joined, rolesAgentNs) {
				reads++
			}
		}
		if reads == 0 {
			t.Errorf("pass %d does not read the watcher's Deployment in the agent's namespace", pass)
		}
	}
	mustHold(t, sentenceOf(t, bullet, "`rearm-watcher-deployment`"),
		"Every pass the agent also reads the Deployment `rearm-watcher-deployment` (`get` on Deployments in that namespace) to see whether the watcher is current; a role without `get` there has the watcher upgraded on every pass")
}
