package cli

// TPF-359 mutation round 8: the removal of the old repository Secret file in ResolveEcrCredentials goes
// through the helper, which opens the deployment directory. When the directory is gone at that moment (the
// token function of the pass removes it), the removal fails with a not-exist error and that is logged like
// any other failure of the removal: one error line, the pass goes on.

import (
	"os"
	"strings"
	"testing"

	"go.uber.org/zap"
)

func TestADeploymentDirectoryThatIsGoneBeforeTheOldSecretFileIsRemovedIsLoggedAsAFailure(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	rd := ecrDeployment()
	record(t, ecrAnswers("ecr-"+goldenName))
	logs := observeLog(t)
	removing := func(region, keyID string, key Secret) (Secret, error) {
		if err := os.RemoveAll(goldenDir); err != nil {
			t.Fatal(err)
		}
		return NewSecret("MARKER-07"), nil
	}
	creds, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), removing)
	if err != nil || creds.Login != "AWS" {
		t.Fatalf("%v %q", err, creds.Login)
	}
	errs := logs.FilterLevelExact(zap.ErrorLevel).All()
	if len(errs) != 1 || !strings.HasPrefix(errs[0].Message, "Failed to remove the old repository Secret file: ") || !strings.Contains(errs[0].Message, "no such file or directory") {
		t.Fatalf("the failed removal is logged as %v", logs.All())
	}
}
