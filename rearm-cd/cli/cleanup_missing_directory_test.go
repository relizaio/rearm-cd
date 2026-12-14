package cli

import "testing"

// TestAnObsoleteNameWhoseDirectoryIsGoneStillLosesItsRepositoryObjects pins the merge of TPF-359
// with TPF-398: the cleanup opens the deployment directory through the helper, and a directory
// that is not there is no reason to skip the labelled objects (it is the same as a directory
// without a record). A link in its place is left alone (TestADirectoryThatIsALinkIsLeftAndNothingRuns).
func TestAnObsoleteNameWhoseDirectoryIsGoneStillLosesItsRepositoryObjects(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	r := record(t, nil)
	if err := DeleteObsoleteDeployment(obsoleteWebShop(t), ReleaseOwners{}); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r,
		cmdOf(KubectlApp, "delete", "sealedsecret", "--selector=reliza.io/type=cdresource,reliza.io/name="+obsoleteKey, "--namespace=rearm-cd"),
		cmdOf(KubectlApp, "delete", "sealedsecret", "--selector=reliza.io/type=cdresource,reliza.io/name=ecr-"+obsoleteKey, "--namespace=rearm-cd"),
		cmdOf(KubectlApp, "delete", "secret", "--selector=reliza.io/type=cdresource,reliza.io/name="+obsoleteKey, "--namespace=rearm-cd"),
	)
}
