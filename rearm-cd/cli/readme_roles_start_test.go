package cli_test

// TPF-365, mutation round 6 (mutant coder): the two claims of the README's
// roles bullet that the fix of round 5 wrote, each held against what the agent
// does: the start without the list (since TPF-372 of ConfigMaps), and the read of the watcher's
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
		if !strings.HasPrefix(e, "MODE=") && !strings.HasPrefix(e, "MY_NAMESPACE=") && !strings.HasPrefix(e, "ARGO_NAMESPACE=") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "MODE="+mode, cli.StartWorkDirVariable+"="+dir, cli.StartOnlyChild)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	started := cmd.Run() == nil
	return stderr.String(), started
}

// TPF-372: a role without the cluster-wide list of ConfigMaps, and no
// argoNamespace: the agent in EXISTING_ARGO stops at its start with the
// sentence that says to set the value. With the list it starts; no pod and no
// Secret is listed. The bullet says both the need and this consequence.
func TestTheBulletSaysAStartWithoutTheListOfConfigMapsStopsInExistingArgo(t *testing.T) {
	const lists = `#!/bin/sh
case "$1 $2" in
  "get configmaps") printf 'argo-ns' ; exit 0 ;;
  "get pods"|"get secrets") echo "a listing of $2" >&2 ; exit 1 ;;
esac
exit 0
`
	const noList = `#!/bin/sh
if [ "$1 $2" = "get configmaps" ]; then
  echo "Error from server (Forbidden): configmaps is forbidden" >&2
  exit 1
fi
exit 0
`
	if stderr, started := startInMode(t, "EXISTING_ARGO", lists); !started || strings.Contains(stderr, "a listing of") {
		t.Fatalf("with the list the agent does not start, or lists pods or Secrets: %.3000s", stderr)
	}
	stderr, started := startInMode(t, "EXISTING_ARGO", noList)
	if started || !strings.Contains(stderr, "rearm-cd cannot start") || !strings.Contains(stderr, "may not list ConfigMaps in all namespaces") {
		t.Errorf("without the list the agent does not stop with the sentence (started %v): %.3000s", started, stderr)
	}
	bullet := rolesBullet(t)
	mustHold(t, sentenceOf(t, bullet, "`argocd-cm`"),
		"so a role of your own then needs a cluster-wide `list` on ConfigMaps for the start; without it the agent does not start and its log says to set `argoNamespace`")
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
