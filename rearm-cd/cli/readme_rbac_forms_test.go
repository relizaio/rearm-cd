package cli

import (
	"os"
	"strings"
	"testing"
)

// T-5960 (TPF-375, TPF-345 child 4, S21): the README's section "RBAC
// Configuration" opens with the comparison of the two forms and the
// recommendation of the namespace-scoped one, before its first sub-section. The
// limits it states hold where Argo CD applies the Applications
// (mode EXISTING_ARGO), the bound holds only while no listed namespace is a way
// out of it, the AppProject advice names the destination server and leaves out
// ReARM CD's own namespace and Argo CD's, and the hub's upgrade of ReARM CD in
// the namespace-scoped form is done by hand. The chart prints which form is
// installed, which templates/NOTES.txt does. The README and the chart lie
// outside the Docker build context, so the test skips when they are absent.
// The chart's script deploy/rearm-cd-helm/tests/run.sh renders the notes
// (T-4252 to T-4256). Every expected line is a literal.
func TestTheReadmeComparesTheTwoInstallFormsAndRecommendsTheNamespaceScopedOne(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Skip("README.md is outside the build context")
	}
	readme := string(raw)
	start := strings.Index(readme, "\n## RBAC Configuration\n")
	if start < 0 {
		t.Fatal("the README has no section RBAC Configuration")
	}
	if strings.Count(readme, "\n## RBAC Configuration\n") != 1 {
		t.Fatal("the README has more than one section RBAC Configuration")
	}
	end := strings.Index(readme[start:], "\n### Disable RBAC Resource Creation\n")
	if end < 0 {
		t.Fatal("the section RBAC Configuration has no sub-section Disable RBAC Resource Creation")
	}
	opening := readme[start : start+end+1]

	// whole lines of the opening, each once at least
	for _, want := range []string{
		"ReARM CD can be installed in two forms. The chart's default is the",
		"cluster-wide form.",
		"| | Cluster-wide (the chart's default) | Namespace-scoped (`rbac.namespaces`) |",
		"| What ReARM CD may do | everything on every object of the cluster | everything inside the listed namespaces, their Secrets and roles included; nothing outside them, nothing cluster-wide. With `mode: EXISTING_ARGO` this limits ReARM CD's own service account, not what Argo CD applies for it (below) |",
		"| Namespaces of deployments | created when missing | must exist and be listed before a deployment is planned; adding one is a `helm upgrade` of ReARM CD by a cluster administrator. With `mode: EXISTING_ARGO`, Argo CD deploys into any existing namespace its project allows (below) |",
		"| Charts with cluster-wide objects (CRDs, ClusterRoles, webhooks, classes) | installed | cannot be installed by ReARM CD. With `mode: EXISTING_ARGO`, Argo CD installs them unless its project forbids cluster-scoped kinds (below) |",
		"| `mode: EXISTING_ARGO` | works | works when `argoNamespace` is set and that namespace is listed; Argo CD applies the Applications with its own rights (below) |",
		"| `mode: NEW_ARGO` | works | does not work |",
		"| Sealing certificate | read directly | needs `deploy/sealed-secrets-rbac.yaml` applied once (below) |",
		"| Watcher | watches the planned namespaces that exist | is updated only while every planned namespace exists and is listed |",
		"| Upgrades of ReARM CD by ReARM | applied by ReARM CD itself in the mode `STANDALONE` | fail in the mode `STANDALONE`; upgrade ReARM CD by hand with `helm upgrade` (below) |",
		"**We recommend the namespace-scoped install wherever these limits fit.** A",
		"and a misuse of ReARM CD's service account is not bounded by the project",
		"**The bound is only as strong as the listed namespaces.** ReARM CD holds",
		"watcher's do not meet `restricted`, so ReARM CD's own namespace takes",
		"installs can start privileged Pods, which reach the node.",
		"**With `mode: EXISTING_ARGO`.** ReARM CD writes one Argo CD Application per",
		"not replace it, so that its other fields, `spec.sourceRepos` among them, stay.",
		"Give `spec.destinations` one entry per namespace ReARM CD deploys into, each with",
		"the server `https://kubernetes.default.svc`, which ReARM CD's Applications",
		"name; leave out `rearm-cd`, the destination of ReARM's own entry wherever",
		"`spec.clusterResourceWhitelist` no entry, so that no cluster-scoped kind is",
		"  clusterResourceWhitelist: []",
		"plans and charts. It does not bound a misuse of ReARM CD's service account:",
		"**Upgrades of ReARM CD in the namespace-scoped form.** ReARM lists ReARM CD's",
		"`helm upgrade -n rearm-cd rearm-cd oci://registry.relizahub.com/library/rearm-cd --version <version> -f <values file>`.",
		"You can customize the RBAC configuration via Helm values:",
	} {
		if !strings.Contains(opening, "\n"+want+"\n") {
			t.Errorf("the opening of RBAC Configuration has no line %q", want)
		}
	}
	if n := strings.Count(opening, "\n    - server: https://kubernetes.default.svc\n"); n != 2 {
		t.Errorf("the AppProject example names the server %d times, want 2", n)
	}
	if strings.Contains(readme, "By default, ReARM CD is installed with cluster-wide permissions") {
		t.Error("the README still holds the sentence the opening replaced")
	}

	// the order: the table, the recommendation, the bound, the Argo CD paragraph, the upgrades
	order := []string{
		"\n| Upgrades of ReARM CD by ReARM |",
		"\n**We recommend the namespace-scoped install",
		"\n**The bound is only as strong as the listed namespaces.**",
		"\n**With `mode: EXISTING_ARGO`.**",
		"\n**Upgrades of ReARM CD in the namespace-scoped form.**",
	}
	for i := 1; i < len(order); i++ {
		if a, b := strings.Index(opening, order[i-1]), strings.Index(opening, order[i]); a < 0 || b < 0 || a > b {
			t.Errorf("%q does not come before %q", order[i-1], order[i])
		}
	}

	// the first bullet of Security Considerations, whole
	sec := strings.Index(readme, "\n### Security Considerations\n")
	if sec < 0 {
		t.Fatal("the README has no sub-section Security Considerations")
	}
	secEnd := strings.Index(readme[sec+1:], "\n#")
	if secEnd < 0 {
		t.Fatal("the sub-section Security Considerations has no end")
	}
	security := readme[sec : sec+1+secEnd+1]
	const bullet = "- Namespace-scoped RBAC keeps ReARM CD's service account from creating ClusterRoles or granting itself access to other namespaces. With `mode: EXISTING_ARGO` it does not: Argo CD's namespace is listed, so the service account may change Argo CD's AppProjects and have Argo CD create ClusterRoles for it; a restricted project bounds only what plans and charts deploy (see \"With `mode: EXISTING_ARGO`\" above). In every mode it holds only while no listed namespace is a way out of it (see \"The bound is only as strong as the listed namespaces\" above)"
	if !strings.Contains(security, "\n\n"+bullet+"\n") {
		t.Error("Security Considerations does not open with the bullet on what the namespace-scoped form bounds")
	}
	if strings.Contains(security, "prevents privilege escalation") {
		t.Error("Security Considerations still says the namespace-scoped form prevents privilege escalation")
	}

	notes, err := os.ReadFile("../../deploy/rearm-cd-helm/templates/NOTES.txt")
	if err != nil {
		t.Fatalf("the README says the chart prints the form, but the chart has no NOTES.txt: %v", err)
	}
	if !strings.Contains(string(notes), "\nhttps://github.com/relizaio/rearm-cd#rbac-configuration\n") {
		t.Error("NOTES.txt does not point at the section RBAC Configuration")
	}
}
