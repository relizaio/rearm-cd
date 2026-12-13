package cli

import (
	"os"
	"strings"
	"testing"
)

// The two workspace files of the repository Secrets have one name each, the
// constants of manifests.go. The ECR path in cli.go must use them, not a
// literal or a second constant (TPF-363 tester F-2).
func TestTheEcrPathNamesItsFilesByTheManifestConstants(t *testing.T) {
	src, err := os.ReadFile("cli.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	for _, literal := range []string{`"reposecret.yaml"`, `"ecrreposecret.yaml"`} {
		if strings.Contains(text, literal) {
			t.Errorf("cli.go names a manifest file by the literal %s; use the constant of manifests.go", literal)
		}
	}
	for _, constant := range []string{"EcrSecretManifest", "RepositorySecretManifest"} {
		if !strings.Contains(text, constant) {
			t.Errorf("cli.go does not use %s", constant)
		}
	}
	if strings.Contains(text, "repositorySecretFile") {
		t.Error("cli.go has the duplicate constant repositorySecretFile again")
	}
}
