package cli

import (
	"os"
	"strings"
	"testing"
)

// T-5961 (TPF-375, S25): deploy/sealed-secrets-rbac.yaml, which the README
// recommends for the sealing certificate in the namespace-scoped form, grants
// get on the controller's Service only and no Secret: ReARM CD fetches the
// certificate with kubeseal --fetch-cert, which reads no Secret. The README's
// section on the file says how an install that applied an earlier version,
// which granted the Secret sealed-secrets-key, checks and removes that rule.
// Both files lie outside the Docker build context, so the test skips when they
// are absent. Every expected line is a literal.
func TestTheSealingManifestGrantsTheControllerServiceOnlyAndNoSecret(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/sealed-secrets-rbac.yaml")
	if err != nil {
		t.Skip("deploy/sealed-secrets-rbac.yaml is outside the build context")
	}
	manifest := string(raw)
	const role = "kind: Role\n" +
		"metadata:\n" +
		"  labels:\n" +
		"    app.kubernetes.io/name: rearm-cd-sealed-secrets\n" +
		"  name: rearm-cd-sealed-secrets\n" +
		"  namespace: kube-system\n" +
		"rules:\n" +
		"- apiGroups: [\"\"]\n" +
		"  resources: [\"services\"]\n" +
		"  resourceNames: [\"sealed-secrets-controller\"]\n" +
		"  verbs: [\"get\"]\n" +
		"---\n"
	if strings.Count(manifest, "\nkind: Role\n") != 1 {
		t.Fatal("the manifest does not hold exactly one Role")
	}
	if !strings.Contains(manifest, "\n"+role) {
		t.Error("the Role rearm-cd-sealed-secrets in kube-system does not hold exactly the one rule on the Service sealed-secrets-controller")
	}
	if strings.Contains(manifest, "secrets\"") {
		t.Error("the manifest names secrets as a resource")
	}
	if strings.Contains(manifest, "sealed-secrets-key") {
		t.Error("the manifest names the Secret sealed-secrets-key")
	}

	readmeRaw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Skip("README.md is outside the build context")
	}
	readme := string(readmeRaw)
	start := strings.Index(readme, "\n### Sealed Secrets RBAC for Namespace-Scoped Mode\n")
	if start < 0 {
		t.Fatal("the README has no section Sealed Secrets RBAC for Namespace-Scoped Mode")
	}
	end := strings.Index(readme[start+1:], "\n#")
	if end < 0 {
		t.Fatal("the section Sealed Secrets RBAC for Namespace-Scoped Mode has no end")
	}
	section := readme[start : start+1+end+1]
	for _, want := range []string{
		"Earlier versions of `deploy/sealed-secrets-rbac.yaml` also let ReARM CD read",
		"`kubectl auth can-i get secrets/sealed-secrets-key -n kube-system --as=system:serviceaccount:rearm-cd:rearm-cd-rearm-cd-rearm-cd`",
	} {
		if !strings.Contains(section, "\n"+want+"\n") {
			t.Errorf("the section Sealed Secrets RBAC for Namespace-Scoped Mode has no line %q", want)
		}
	}
}
