package cli

// Mutation pins of TPF-363, round 6: the statements of the ECR path that the
// merge with the manifests encoder rewrote.

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// The sealed ecr-<name> Secret is written by the encoder, which gives an error
// and no panic. The path ends there: the error comes back as it is, with no
// credentials, nothing is applied or read from the cluster and AWS is not asked.
func TestAnEcrSealedSecretThatCannotBeWrittenEndsThePathWithItsError(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	rd := ecrDeployment()
	blocked := goldenDir + "ecrreposecret.yaml"
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	r := record(t, nil)
	var calls []tokenCall
	var creds RegistryCredentials
	var err error
	func() {
		defer func() {
			if p := recover(); p != nil {
				t.Fatalf("the path panicked: %v", p)
			}
		}()
		creds, err = ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
			GetHelmRepoInfoFromDeployment(rd), markerToken(&calls))
	}()
	want := "write the manifest " + blocked + ": open " + blocked + ": is a directory"
	if err == nil || err.Error() != want {
		t.Fatalf("the error of the path is %v, want %s", err, want)
	}
	if !reflect.DeepEqual(creds, RegistryCredentials{}) {
		t.Fatalf("a failed path gave credentials: %q %q %q", creds.Login, creds.Url, creds.Type)
	}
	// The read of the sealed Secret comes first; nothing is written.
	if len(r.cmds) != 1 || r.cmds[0].Args[0] != "get" || len(calls) != 0 {
		t.Fatalf("after the failed write: %d commands, %d token calls", len(r.cmds), len(calls))
	}
}

// With DRY_RUN the two writes of the path over the agent's own objects are
// logged and not run, in their order: the sealed Secret by its file, the
// repository Secret by its label, its content not shown.
func TestTheDryRunOfTheEcrPathLogsBothApplies(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	rd := ecrDeployment()
	r := record(t, ecrAnswers("ecr-"+goldenName))
	var calls []tokenCall
	// A pass that is not dry made both objects the agent's own (TPF-366).
	if _, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), markerToken(&calls)); err != nil {
		t.Fatal(err)
	}
	r.reset()
	DryRun = true
	logs := observeLog(t)
	if _, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), markerToken(&calls)); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.cmds {
		if isObjectWrite(c) {
			t.Fatalf("a write ran under dry run: %v", c)
		}
	}
	var dry []string
	for _, e := range logs.All() {
		if strings.HasPrefix(e.Message, "DRY_RUN: ") {
			dry = append(dry, e.Message)
		}
	}
	want := []string{
		"DRY_RUN: would execute: " + string(KubectlApp) + " replace --filename=" + goldenDir + "ecrreposecret.yaml --output=jsonpath={.metadata.uid}/{.metadata.generation}",
		"DRY_RUN: would execute: " + string(KubectlApp) + " replace --filename=- --output=jsonpath={.metadata.uid}/{.metadata.generation} <input not shown: repository Secret>",
	}
	if !reflect.DeepEqual(dry, want) {
		t.Fatalf("the dry run lines\n got: %q\nwant: %q", dry, want)
	}
}
