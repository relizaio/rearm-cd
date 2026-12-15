package cli_test

// TPF-365, what a refused ECR address logs. The controller has a logger of its
// own, so the line is read from the standard error of the pass.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

// The refusal of an ECR address is one warning that names the deployment and
// the rule.
func TestARefusedEcrAddressIsLoggedWithTheDeploymentAndTheRule(t *testing.T) {
	cleanupWorld(t)
	w := world{export: cli.ExportJSON(credsEntry("ns-a---shop", chartAddress)), delsecrets: refusedEcr, namespaces: "ns-a"}
	lines := r2Refusals(r2Stderr(t, w.answer))
	if len(lines) != 1 {
		t.Fatalf("%d lines deployment refused: %q", len(lines), lines)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &fields); err != nil {
		t.Fatalf("%q: %v", lines[0], err)
	}
	if fields["level"] != "warn" || fields["key"] != "ns-a---shop" || fields["namespace"] != "ns-a" || fields["rules"] != "ECR_ADDRESS" {
		t.Errorf("the line is %s", lines[0])
	}
}

// A failed step of the ECR path is logged as a step of the repository secret,
// not as a manifest that could not be written.
func TestAFailedStepOfTheEcrPathIsLoggedAsAStepOfTheRepositorySecret(t *testing.T) {
	cleanupWorld(t)
	w := world{export: cli.ExportJSON(credsEntry("ns-a---shop", ecrChartAddress)), delsecrets: refusedEcr, namespaces: "ns-a"}
	lines := r2Stderr(t, func(program string, args []string) (string, bool) {
		if program == string(cli.KubectlApp) && args[0] == "apply" {
			return "", true
		}
		return w.answer(program, args)
	})
	steps, manifests := 0, 0
	for _, line := range lines {
		if strings.Contains(line, `"msg":"A step of the repository secret failed"`) {
			steps++
		}
		if strings.Contains(line, `"msg":"Failed to write a manifest of the deployment"`) {
			manifests++
		}
	}
	if steps != 1 || manifests != 0 {
		t.Fatalf("%d lines of a failed step, %d of a manifest", steps, manifests)
	}
}
