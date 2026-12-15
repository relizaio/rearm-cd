package cli

// The README section "Argo CD modes" and the dry run bullet for NEW_ARGO
// (TPF-372), held whole as literal text: an operator reads them to know what
// to set, what stops the start and what the roles need. The behaviour they
// state is pinned by the tests of the start, the stops and the install; these
// tie the words to it, so a sentence that is dropped, changed or added fails.

import (
	"strings"
	"testing"
)

func TestTheReadmeSectionOnArgoCDModesSaysOnlyThis(t *testing.T) {
	holdsSection(t, "Argo CD modes", []string{
		"The chart value `mode` (variable `MODE`) is one of three words. `STANDALONE`, the default, installs each chart with `helm upgrade --install`. `EXISTING_ARGO` writes one Argo CD Application per chart for an Argo CD that is already installed. `NEW_ARGO` does the same and first installs Argo CD when it is not there. Any other text runs as `EXISTING_ARGO`, with the warning `unknown MODE, running as EXISTING_ARGO` at start.",
		"ReARM CD in the modes `EXISTING_ARGO` and `NEW_ARGO` finds Argo CD by its settings ConfigMap `argocd-cm`, not by texts in listings of pods and Secrets.",
		"- The chart value `argoNamespace` (variable `ARGO_NAMESPACE`) is the namespace Argo CD runs in. Set it. When it is empty in `EXISTING_ARGO`, ReARM CD uses the one namespace of the cluster that holds a ConfigMap `argocd-cm` and logs a warning; when there is none or more than one, it does not start and its log says why. When it is empty in `NEW_ARGO`, ReARM CD uses the namespace `argocd`, where it installs Argo CD, and never a namespace it found: if `argocd` holds no Argo CD and another namespace holds a ConfigMap `argocd-cm`, it installs nothing and does not start until `argoNamespace` is set. If your `NEW_ARGO` installation uses an Argo CD outside `argocd`, set `argoNamespace` to its namespace before the upgrade.",
		"- In `EXISTING_ARGO` with `argoNamespace` empty, ReARM CD takes the one namespace that holds a ConfigMap `argocd-cm`, whoever made it; set the value so that nothing in the cluster takes part in the choice.",
		"- When ReARM CD does not start because another namespace holds a ConfigMap `argocd-cm`, look at what that namespace holds before you name it: a ConfigMap of that name is not an Argo CD.",
		"- A value of `argoNamespace` that is not a namespace name stops ReARM CD at start. Every stop at start is one log line `rearm-cd cannot start` whose field `reason` says why it stops.",
		"- `NEW_ARGO` installs Argo CD into `argoNamespace` when it is set (default `argocd`, as before).",
		"- ReARM CD does not depend on the Secret `argocd-initial-admin-secret`. You can remove it as Argo CD's documentation advises.",
		"- ReARM CD keeps the SealedSecrets and Secrets of the registry credentials and the Applications in Argo CD's namespace.",
		"- `EXISTING_ARGO` works with `rbac.namespaces`: set `argoNamespace` and list that namespace. `NEW_ARGO` needs the cluster-wide form, because Argo CD's chart holds cluster-wide objects.",
		"- If you install ReARM CD with roles of your own: it needs `get` on `configmaps` and on `applications.argoproj.io` in Argo CD's namespace, and no longer needs to list pods or Secrets in all namespaces. With `argoNamespace` empty it needs `list` on `configmaps` in all namespaces (in `NEW_ARGO`: `get` on `configmaps` in `argocd`, and the listing only at a start that finds no Argo CD there).",
		"- ReARM CD applies an Application when the chart version or the values change, when the Application is missing, or when an install it had started did not succeed. A hand edit of an Application is therefore not reverted within seconds; it stays until the next change of the plan.",
		"- An install that did not succeed is tried again on every pass until it succeeds, and the failure stays on the instance's page for as long as it lasts. This holds for an Application that could not be written or was refused, and in every mode for an install whose values could not be resolved, for example while ReARM could not be reached. In the mode `STANDALONE` a `helm upgrade` that itself failed is not repeated until the version or the values change.",
		"- ReARM CD creates a missing destination namespace when it installs, not on every pass. If you delete a destination namespace by hand while nothing is to be installed, create it again and sync the Application in Argo CD; otherwise ReARM CD makes it at the next change of the plan. In the mode `STANDALONE` nothing changes.",
		"- Changing `argoNamespace` moves nothing. The SealedSecrets and Secrets labelled `reliza.io/type=cdresource` stay in the old namespace, and those Secrets hold the registry logins: delete them by hand once ReARM CD runs with the new namespace. Do not delete an old Application as it is: it carries Argo CD's resources finalizer, and deleting it removes what it deployed. Remove the finalizer first with `kubectl patch applications.argoproj.io <name> -n <old namespace> --type=merge -p '{\"metadata\":{\"finalizers\":null}}'`, then delete it.",
	})
}

// The bullet stands once in "Dry Run Mode", after the bullet on the chart
// rules and before the bullet on the backup.
func TestTheDryRunSectionSaysANewArgoCDIsNotInstalled(t *testing.T) {
	const bullet = "- In `NEW_ARGO` an Argo CD that is not there is not installed under dry run: the install is logged, Argo CD is then not found, and the agent stops at start."
	var bullets []string
	for _, line := range strings.Split(readmeSection(t, "Dry Run Mode"), "\n") {
		if strings.HasPrefix(line, "- ") {
			bullets = append(bullets, line)
		}
	}
	at := -1
	for i, b := range bullets {
		if b == bullet {
			if at >= 0 {
				t.Fatalf("the bullet stands twice")
			}
			at = i
		}
	}
	if at < 1 || at+1 >= len(bullets) {
		t.Fatalf("the bullet is not between two others: at %d of %d\n%q", at, len(bullets), bullets)
	}
	if !strings.HasPrefix(bullets[at-1], "- Nothing reaches ReARM:") {
		t.Errorf("the bullet before it is %q", bullets[at-1])
	}
	if !strings.HasPrefix(bullets[at+1], "- The backup, when enabled,") {
		t.Errorf("the bullet after it is %q", bullets[at+1])
	}
}
