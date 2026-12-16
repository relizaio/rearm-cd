package cli

// TPF-366, mutation round 8 (mutant coder): a refused Application is a
// refusal, not a failed write: the write logs no error of its own for it, as
// the one line of a refusal is "object refused".

import (
	"testing"

	"go.uber.org/zap/zapcore"
)

func TestARefusedApplicationIsNotLoggedAsAFailedWrite(t *testing.T) {
	withObjectState(t)
	logs := observeLog(t)
	writeEvidence(t, goldenDir, LastVersionFile)
	writeFile(t, goldenDir+InstallValues, "a: 1\n")
	SecretsNamespace = "argocd"
	r := record(t, nil)
	// An Application of the deployment's name that the agent has no record of.
	r.cluster.put(appRes, "argocd", goldenName, `{"apiVersion":"argoproj.io/v1alpha1","kind":"Application","metadata":{"name":"ns-a---shop","namespace":"argocd","uid":"22222222-2222-4222-8222-222222222222",`+
		`"labels":{"reliza.io/type":"other","reliza.io/name":"ns-a---shop"}}}`)
	err := installArgoApplication(goldenDir, goldenDeployment())
	if !IsObjectRefusal(err) {
		t.Fatalf("not a refusal: %v", err)
	}
	for _, e := range logs.All() {
		if e.Level >= zapcore.ErrorLevel {
			t.Errorf("an error line for a refusal: %q %v", e.Message, e.ContextMap())
		}
	}
}
