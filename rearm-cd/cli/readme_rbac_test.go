package cli

import (
	"os"
	"strings"
	"testing"
)

// F-1 of the tester's run 3: the README must name the verbs the agent really sends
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
}
