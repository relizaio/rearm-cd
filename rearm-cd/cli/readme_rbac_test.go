package cli

import (
	"os"
	"strings"
	"testing"
)

// F-4 of the tester's run 5 (what remains of F-1): the bullet names the verbs of
// the cleanup (list, delete) and of Helm's release storage for the watcher next
// to the writes' get, create and patch. F-1 of the tester's run 3: the README must name the verbs the agent really sends
// (kubectl apply: get, create, patch), not `update`. The README lies outside the
// Docker build context, so the test skips when it is absent.
func TestTheReadmeNamesPatchAndNotUpdateForTheKindsApplyWrites(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Skip("README.md is outside the build context")
	}
	var bullet string
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.Contains(line, "roles of your own") && strings.Contains(line, "SealedSecrets") {
			bullet = line
		}
	}
	if bullet == "" {
		t.Fatal("the README has no bullet on roles of your own")
	}
	if !strings.Contains(bullet, "`get`, `create` and `patch` on Secrets, SealedSecrets and Applications") {
		t.Errorf("the bullet does not name get, create and patch on all three kinds: %s", bullet)
	}
	if strings.Contains(bullet, "and `update`") || strings.Contains(bullet, "uses all three") {
		t.Errorf("the bullet still names update as needed: %s", bullet)
	}
	for _, want := range []string{
		"`list` and `delete` on Secrets, SealedSecrets and Applications",
		"`get`, `list`, `create`, `update` and `delete` on Secrets (Helm's release storage)",
		"kubectl delete --selector",
		"HELM_UNINSTALL",
		// F-10 of the tester's run 7: the namespaces differ in the Argo CD modes.
		"it is Argo CD's namespace, and the agent's own namespace is a second one",
		"lives in the agent's own namespace, which is the same as the namespace above only in standalone mode",
		"the Secret `rearm-watcher` (`get`, `create` and `patch`)",
		"a missing `patch` on Applications fails every deployment, of any credential type, whose Application is to be written again, with `HELM_INSTALL` and `RBAC_FORBIDDEN`",
		"also sends `watch`",
		"`pending-upgrade`",
		// TPF-372: without argoNamespace the start lists ConfigMaps in all
		// namespaces; the watcher's Deployment is read on every pass.
		"cluster-wide `list` on ConfigMaps",
		"the Deployment `rearm-watcher-deployment` (`get` on Deployments in that namespace)",
	} {
		if !strings.Contains(bullet, want) {
			t.Errorf("the bullet does not say %q: %s", want, bullet)
		}
	}
}
