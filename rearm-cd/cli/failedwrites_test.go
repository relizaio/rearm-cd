package cli

// TPF-365, child 1 of the hardening of the agent's own objects: every result
// of a write, a wait and a read of the repository secrets is used, and the
// type, the host and the region of the credentials come from the hub's answer
// and the entry's chart address. These tests drive the functions of the
// package with the recorder in place of the runner (T-4101 to T-4113).

import (
	"os"
	"strings"
	"testing"
	"time"
)

const ecrAddressSentence = "refused by rearm-cd before any credentials are used, rule ECR_ADDRESS." +
	" ReARM answers credentials of the type ECR for this chart, and the chart address of this entry is not the address of an ECR registry." +
	" The deployment is left as it runs." +
	" Correct the chart address of the release, or the credential type of the component."

// T-4101: a failed write of the Application is a failure of the phase
// HELM_INSTALL. Since TPF-372 the write removes no file itself: the controller
// removes the values file of the pass so that the install stays due (T-4258).
func TestAFailedWriteOfTheApplicationIsAFailureAndLeavesTheInstallDue(t *testing.T) {
	withAgentState(t)
	dir := t.TempDir() + "/"
	writeFile(t, dir+InstallValues, "a: 1\n")
	writeFile(t, dir+ValuesDiff, "a: 1\n")
	record(t, func(c command, _ int) (runResult, error) {
		if len(c.args) > 0 && c.args[0] == "apply" {
			return failWith("", "Error from server (Forbidden): applications.argoproj.io is forbidden")
		}
		return runResult{}, nil
	})
	err := installArgoApplication(dir, goldenDeployment())
	pe, ok := err.(*PhaseError)
	if !ok || pe.Phase != PhaseHelmInstall || !strings.Contains(pe.Detail, "is forbidden") {
		t.Fatalf("the error %#v", err)
	}
	if _, statErr := os.Stat(dir + ValuesDiff); statErr != nil {
		t.Fatalf("the write removed the values file of the pass: %v", statErr)
	}
	if got := ClassifyFailure(pe.Detail); got != ClassRbacForbidden {
		t.Fatalf("the cause %s", got)
	}

	// With a write that succeeds nothing is removed and there is no error.
	writeFile(t, dir+ValuesDiff, "a: 1\n")
	record(t, nil)
	if err := installArgoApplication(dir, goldenDeployment()); err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(dir + ValuesDiff); statErr != nil {
		t.Fatalf("a good write removed the values file: %v", statErr)
	}
}

// T-4102: the wait for the Secret ends after 60 seconds by the clock of the
// test, with one error that says so, and the cause is TIMEOUT.
func TestTheWaitForTheSecretEndsAfterSixtySecondsWithATimeout(t *testing.T) {
	withAgentState(t)
	r := record(t, func(command, int) (runResult, error) { return failWith("", "NotFound") })
	base := time.Unix(1_700_000_000, 0)
	now := base
	origClock := clockNow
	clockNow = func() time.Time { return now }
	t.Cleanup(func() { clockNow = origClock })
	waitBeforeRetry = func(d time.Duration) { now = now.Add(d) }

	err := WaitUntilSecretCreated(goldenName, goldenAgentNs)
	pe, ok := err.(*PhaseError)
	if !ok || pe.Phase != PhaseSecrets || pe.Error() != "timed out after 60s waiting for the sealed-secrets controller" {
		t.Fatalf("the error %#v", err)
	}
	if now.Sub(base) != 60*time.Second || len(r.cmds) != 60 {
		t.Fatalf("the wait lasted %s with %d tries", now.Sub(base), len(r.cmds))
	}
	if got := ClassifyFailure(err.Error()); got != ClassTimeout {
		t.Fatalf("the cause %s", got)
	}
}

// T-4103: a read that fails, a login that is empty and a password that is
// empty are errors of the phase SECRETS before any program of helm starts.
func TestAReadThatFailsOrHoldsNoLoginOrPasswordIsAnError(t *testing.T) {
	withAgentState(t)
	t.Cleanup(clearSecretSetsForTest)
	address := uncheckedAddress(goldenChartUri)
	for name, answer := range map[string]func(c command) (runResult, error){
		"the read of the password fails": func(c command) (runResult, error) {
			if strings.Contains(c.args[2], ".data.password") {
				return failWith("", "Error from server (Forbidden): secrets is forbidden")
			}
			return runResult{Stdout: b64("user")}, nil
		},
		"the read of the login fails": func(c command) (runResult, error) {
			return failWith("", "Error from server (NotFound)")
		},
		"the login is empty": func(c command) (runResult, error) {
			if strings.Contains(c.args[2], ".data.username") {
				return runResult{Stdout: ""}, nil
			}
			return runResult{Stdout: b64("pass")}, nil
		},
		"the password is empty": func(c command) (runResult, error) {
			if strings.Contains(c.args[2], ".data.password") {
				return runResult{Stdout: ""}, nil
			}
			return runResult{Stdout: b64("user")}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := record(t, func(c command, _ int) (runResult, error) { return answer(c) })
			creds, err := ResolveHelmAuthSecret(goldenName, CredentialsCreds, address)
			pe, ok := err.(*PhaseError)
			if !ok || pe.Phase != PhaseSecrets {
				t.Fatalf("the error %#v", err)
			}
			if creds.Login != "" || !creds.Password.IsEmpty() || creds.Url != "" {
				t.Fatalf("credentials came with the error: %+v", creds)
			}
			for _, c := range r.cmds {
				if c.Program == HelmApp {
					t.Fatalf("helm was started: %v", c)
				}
			}
		})
	}
	// The one sentence of an empty login or password.
	record(t, func(c command, _ int) (runResult, error) { return runResult{}, nil })
	if _, err := ResolveHelmAuthSecret(goldenName, CredentialsEcr, address); err == nil || err.Error() != "the Secret holds no login or no password" {
		t.Fatalf("the error %v", err)
	}
}

// T-4105: the hub's answer is read once into an enum; a word that is not one
// of the three, and the empty word, are failures with one sentence.
func TestTheCredentialTypeIsTheHubsAnswerAsAnEnum(t *testing.T) {
	for word, want := range map[string]CredentialType{"CREDS": CredentialsCreds, "ECR": CredentialsEcr, "NOCREDS": CredentialsNone} {
		if got, err := ParseCredentialType(word); err != nil || got != want {
			t.Fatalf("%s gave %q %v", word, got, err)
		}
	}
	for _, word := range []string{"OTHER", "", "creds", "ECR ", "NOCREDS\n"} {
		got, err := ParseCredentialType(word)
		pe, ok := err.(*PhaseError)
		if got != "" || !ok || pe.Phase != PhaseSecrets || pe.Error() != "the hub answered a credential type that this rearm-cd does not know" {
			t.Fatalf("%q gave %q %v", word, got, err)
		}
	}
}

// T-4106: the region is the bracket of the host name of the entry's chart
// address, in lower case, without scheme and port; any other address is
// refused with ECR_ADDRESS, and the refusal holds nothing of the address.
func TestTheRegionComesFromTheChartAddressOnly(t *testing.T) {
	for _, c := range []struct{ address, region string }{
		{"123456789012.dkr.ecr.us-east-1.amazonaws.com/charts/shop", "us-east-1"},
		{"oci://123456789012.dkr.ecr.eu-central-1.amazonaws.com/shop", "eu-central-1"},
		{"123456789012.dkr.ecr-fips.us-gov-west-1.amazonaws.com/shop", "us-gov-west-1"},
		{"123456789012.dkr.ecr.cn-north-1.amazonaws.com.cn/shop", "cn-north-1"},
		{"123456789012.dkr.ecr.us-east-1.amazonaws.com:443/charts/shop", "us-east-1"},
		{"123456789012.DKR.ECR.US-EAST-1.AMAZONAWS.COM/charts/shop", "us-east-1"},
		{"registry.example.com/charts/shop", ""},
		{"a.b.c.d/shop", ""},
		{"123456789012.dkr.ecr.us-east-1.amazonaws.com.example.net/shop", ""},
		{"12345678901.dkr.ecr.us-east-1.amazonaws.com/shop", ""},
		{"123456789012.dkr.ecr.us-east-1.amazonaws.com", "us-east-1"},
		{"", ""},
	} {
		got, err := ecrRegion(uncheckedAddress(c.address))
		if c.region == "" {
			re, ok := err.(*RuleError)
			if err == nil || !ok || re.Rule != RuleEcrAddress || got != "" || strings.Contains(err.Error(), c.address) && c.address != "" {
				t.Errorf("%q: %q %v", c.address, got, err)
			}
			continue
		}
		if err != nil || got != c.region {
			t.Errorf("%q: %q %v", c.address, got, err)
		}
	}
	if got := refusalMessage([]Rule{RuleEcrAddress}); got != ecrAddressSentence {
		t.Fatalf("the sentence of ECR_ADDRESS is\n%s", got)
	}
	if len(ecrAddressSentence) > 400 || strings.ContainsAny(ecrAddressSentence, ":=") {
		t.Fatal("the sentence is too long or holds a colon or an equals sign, which the CLI would mask")
	}
}

// ResolveEcrCredentials refuses an address that is not ECR's before anything
// is written, read or asked.
func TestTheEcrPathRefusesAnAddressThatIsNotEcrsBeforeAnything(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Cleanup(clearSecretSetsForTest)
	rd := goldenDeployment()
	os.MkdirAll(goldenDir, 0o755)
	r := record(t, nil)
	var calls []tokenCall
	_, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), markerToken(&calls))
	if re, ok := err.(*RuleError); !ok || re.Rule != RuleEcrAddress {
		t.Fatalf("the error %v", err)
	}
	if len(r.cmds) != 0 || len(calls) != 0 || exists(goldenDir+EcrSecretManifest) {
		t.Fatalf("something was done: %d commands, %d token calls", len(r.cmds), len(calls))
	}
}

// T-4107: an error of the token function is a failure of the phase SECRETS
// with one sentence; the text of the error is the detail after the output
// rule, and the plain Secret is not written.
func TestAnErrorOfTheTokenFunctionIsAFailureAndNothingIsWrittenAfterIt(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	NewSecret("MARKER-ERR-AWS")
	rd := ecrDeployment()
	r := record(t, ecrAnswers("ecr-"+goldenName))
	creds, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), func(string, string, Secret) (Secret, error) {
			return Secret{}, errorOf("operation error ECR: GetAuthorizationToken, AccessDeniedException MARKER-ERR-AWS")
		})
	pe, ok := err.(*PhaseError)
	if !ok || pe.Phase != PhaseSecrets || pe.Error() != "the ECR token request failed" {
		t.Fatalf("the error %#v", err)
	}
	if !strings.Contains(pe.Detail, "AccessDeniedException") || strings.Contains(pe.Detail, "MARKER-ERR-AWS") {
		t.Fatalf("the detail %q", pe.Detail)
	}
	if creds.Login != "" || !creds.Password.IsEmpty() {
		t.Fatalf("credentials came with the error: %+v", creds)
	}
	for _, c := range r.cmds {
		if c.InputLabel == "repository Secret" {
			t.Fatalf("the plain Secret was written: %v", c)
		}
	}
}

// T-4108: with the plain Secret written the path ends: no wait and no read
// after it, the login is AWS and the token is the one from memory, and the
// region the function was given is the address's.
func TestNothingIsWaitedForOrReadAfterThePlainSecretOfTheEcrPath(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	rd := uncheckedDeployment(goldenName, goldenNs, goldenProduct, "123456789012.dkr.ecr.us-east-1.amazonaws.com/charts/shop", goldenVersion, goldenValues, goldenAppVer)
	os.MkdirAll(goldenDir, 0o755)
	r := record(t, ecrAnswers("ecr-"+goldenName))
	var calls []tokenCall
	creds, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), markerToken(&calls))
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0] != (tokenCall{region: "us-east-1", keyID: "MARKER-E-5", key: "MARKER-E-6"}) {
		t.Fatalf("the token function was given %v", calls)
	}
	if last := r.cmds[len(r.cmds)-1]; last.InputLabel != "repository Secret" {
		t.Fatalf("the last command is %v", last)
	}
	if creds.Login != "AWS" || creds.Password.reveal() != "MARKER-07" || creds.Type != "ECR" || creds.Url != "123456789012.dkr.ecr.us-east-1.amazonaws.com/charts/shop" {
		t.Fatalf("the credentials %q %q %q", creds.Login, creds.Type, creds.Url)
	}
}

// T-4110: the detail of a failed write passes the output rule: kubectl prints
// the patch it tried to send, which holds the values file.
func TestTheDetailOfAFailedWritePassesTheOutputRule(t *testing.T) {
	withAgentState(t)
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	NewSecret("MARKER-04")
	dir := t.TempDir() + "/"
	writeFile(t, dir+InstallValues, "a: 1\n")
	record(t, func(c command, _ int) (runResult, error) {
		if len(c.args) > 0 && c.args[0] == "apply" {
			return failWith("", "Error from server (Invalid): error when patching: patch: {\"spec\":{\"source\":{\"helm\":{\"values\":\"password: MARKER-04\"}}}}\n"+
				"for: applications.argoproj.io is invalid")
		}
		return runResult{}, nil
	})
	logs := observeLog(t)
	err := installArgoApplication(dir, goldenDeployment())
	pe, ok := err.(*PhaseError)
	if !ok || strings.Contains(pe.Detail, "MARKER-04") || !strings.Contains(pe.Detail, "is invalid") {
		t.Fatalf("the detail %#v", err)
	}
	if held := logHolding(logs, "MARKER-04"); len(held) != 0 {
		t.Fatalf("a log line holds the marker: %v", held)
	}
}

// T-4112: what kubectl answers when the CRD of the SealedSecret or of the
// Application is not installed is a missing precondition.
func TestAMissingResourceTypeIsAMissingPrecondition(t *testing.T) {
	for _, text := range []string{
		`error: the server doesn't have a resource type "sealedsecrets"`,
		`error: the server doesn't have a resource type "applications"`,
	} {
		if got := ClassifyFailure(text); got != ClassPreconditionMissing {
			t.Errorf("%q gave %s", text, got)
		}
	}
}

// T-4113: under dry run the write is not run and not an error, and the wait
// and the reads run: the download gets the login.
func TestUnderDryRunTheWriteIsNotRunAndTheReadsAre(t *testing.T) {
	withAgentState(t)
	t.Cleanup(clearSecretSetsForTest)
	DryRun = true
	r := record(t, func(c command, _ int) (runResult, error) {
		if len(c.args) > 2 && strings.HasPrefix(c.args[2], "--output=jsonpath={.data.password}") {
			return runResult{Stdout: b64("pass")}, nil
		}
		return runResult{Stdout: b64("user")}, nil
	})
	logs := observeLog(t)
	if err := KubectlApply(goldenDir + "reposecret.yaml"); err != nil {
		t.Fatal(err)
	}
	if len(r.cmds) != 0 || len(logHolding(logs, "DRY_RUN: would execute: tools/kubectl apply --filename="+goldenDir+"reposecret.yaml")) != 1 {
		t.Fatalf("%d commands, log %v", len(r.cmds), logs.All())
	}
	if err := WaitUntilSecretCreated(goldenName, goldenAgentNs); err != nil {
		t.Fatal(err)
	}
	creds, err := ResolveHelmAuthSecret(goldenName, CredentialsCreds, uncheckedAddress(goldenChartUri))
	if err != nil || creds.Login != "user" || creds.Password.reveal() != "pass" {
		t.Fatalf("%+v %v", creds, err)
	}
}
