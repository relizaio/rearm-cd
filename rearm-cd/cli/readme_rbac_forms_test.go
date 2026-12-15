package cli

import (
	"os"
	"strings"
	"testing"
)

// TPF-375 (TPF-345 child 4, S21): the README's section "RBAC Configuration"
// opens with the comparison of the two forms and the recommendation of the
// namespace-scoped one, before its first sub-section, and says the chart prints
// which form is installed, which templates/NOTES.txt does. The README and the
// chart lie outside the Docker build context, so the test skips when they are
// absent. The chart's script deploy/rearm-cd-helm/tests/run.sh renders the
// notes (T-4252 to T-4256).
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
	opening := readme[start : start+end]
	for _, want := range []string{
		"ReARM CD can be installed in two forms. The chart's default is the\ncluster-wide form.\n",
		"| | Cluster-wide (the chart's default) | Namespace-scoped (`rbac.namespaces`) |\n",
		"| What ReARM CD may do | everything on every object of the cluster | everything inside the listed namespaces, their Secrets and roles included; nothing outside them, nothing cluster-wide |\n",
		"| Namespaces of deployments | created when missing | must exist and be listed before a deployment is planned; adding one is a `helm upgrade` of ReARM CD by a cluster administrator |\n",
		"| Charts with cluster-wide objects (CRDs, ClusterRoles, webhooks, classes) | installed | cannot be installed |\n",
		"| `mode: EXISTING_ARGO` | works | works when `argoNamespace` is set and that namespace is listed |\n",
		"| `mode: NEW_ARGO` | works | does not work |\n",
		"| Sealing certificate | read directly | needs `deploy/sealed-secrets-rbac.yaml` applied once (below) |\n",
		"| Watcher | watches the planned namespaces that exist | is updated only while every planned namespace exists and is listed |\n",
		"**We recommend the namespace-scoped install wherever these limits fit.** A\n",
		"default stays cluster-wide so that existing installations keep working. After\n`helm install` and `helm upgrade` the chart prints which form is installed.\n",
		"\nYou can customize the RBAC configuration via Helm values:\n",
	} {
		if !strings.Contains(opening, want) {
			t.Errorf("the opening of RBAC Configuration does not say %q", want)
		}
	}
	if strings.Contains(opening, "By default, ReARM CD is installed with cluster-wide permissions") {
		t.Error("the opening still holds the sentence it replaced")
	}
	if strings.Index(opening, "| `mode: NEW_ARGO` |") > strings.Index(opening, "**We recommend") {
		t.Error("the recommendation comes before the comparison")
	}
	notes, err := os.ReadFile("../../deploy/rearm-cd-helm/templates/NOTES.txt")
	if err != nil {
		t.Fatalf("the README says the chart prints the form, but the chart has no NOTES.txt: %v", err)
	}
	if !strings.Contains(string(notes), "https://github.com/relizaio/rearm-cd#rbac-configuration\n") {
		t.Error("NOTES.txt does not point at the section RBAC Configuration")
	}
}
