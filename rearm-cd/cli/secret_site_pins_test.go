package cli

// Pins for the call sites of the typed secrets in cli.go: applySecretManifest,
// the ECR path, the log line of a bad hub answer and the read of the hub key
// when the package starts.

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"go.uber.org/zap"
)

// ecrAnswers answers the reads of the two Secrets the ECR path reads.
func ecrAnswers(ecrName string) func(c command, n int) (runResult, error) {
	return func(c command, _ int) (runResult, error) {
		if len(c.args) > 2 && c.args[1] == "secret" && strings.HasPrefix(c.args[2], "--output=") {
			values := map[string]string{"username": "AWS", "password": "MARKER-E-7", "url": ecrHost + "/charts"}
			if c.args[len(c.args)-1] == ecrName {
				values = map[string]string{"username": "MARKER-E-5", "password": "MARKER-E-6", "url": ecrHost}
			}
			field := strings.TrimSuffix(strings.TrimPrefix(c.args[2], "--output=jsonpath={.data."), "}")
			return runResult{Stdout: b64(values[field])}, nil
		}
		return runResult{}, nil
	}
}

func TestTheEcrPathRefusesANameThatIsTooLongBeforeItDoesAnything(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	name := strings.Repeat("a", 60)
	rd := uncheckedDeployment(name, goldenNs, goldenProduct, ecrHost+"/charts/shop", goldenVersion, goldenValues, goldenAppVer)
	r := record(t, nil)
	logs := observeLog(t)
	var calls []tokenCall
	creds, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), markerToken(&calls))
	if err == nil {
		t.Fatal("a name that is too long was accepted")
	}
	if creds.Login != "" || creds.Url != "" || creds.Type != "" || !creds.Password.IsEmpty() {
		t.Fatalf("the credentials of a refusal are not empty: %q %q %q", creds.Login, creds.Url, creds.Type)
	}
	if len(r.cmds) != 0 || len(calls) != 0 || logs.Len() != 0 {
		t.Fatalf("a refused name did something: %d commands, %d token calls, %d log entries", len(r.cmds), len(calls), logs.Len())
	}
	if _, statErr := os.Stat("workspace/" + name); statErr == nil {
		t.Fatal("a refused name made its directory")
	}
}

func TestTheEcrPathWorksInTheSecretsNamespaceAndTouchesOnlyTheOldFile(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	SecretsNamespace = "pin-secrets-ns"
	rd := ecrDeployment()
	ecrName := "ecr-" + goldenName
	r := record(t, ecrAnswers(ecrName))
	logs := observeLog(t)
	writeFile(t, goldenDir+"keep.txt", "kept")
	writeFile(t, goldenDir+"reposecret.yaml", "an old file with a token")
	fdsBefore := openFiles(t)

	// No old file: nothing is said about it.
	var calls []tokenCall
	creds, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), markerToken(&calls))
	if err != nil || creds.Login != "AWS" {
		t.Fatalf("%v %q", err, creds.Login)
	}
	if fdsAfter := openFiles(t); fdsAfter > fdsBefore {
		t.Fatalf("the pass left %d files open", fdsAfter-fdsBefore)
	}
	if _, err := os.Stat(goldenDir + "reposecret.yaml"); err == nil {
		t.Fatal("the old repository Secret file is still there")
	}
	if n := logs.FilterLevelExact(zap.ErrorLevel).Len(); n != 0 {
		t.Fatalf("the removal of the old file is logged as an error: %v", logs.All())
	}

	// Four reads (TPF-366): the sealed Secret, its poll, the controller's
	// Secret and the plain Secret, all in the namespace of the Secrets.
	reads := 0
	for _, c := range r.cmds {
		for _, a := range c.Args {
			if strings.HasPrefix(a, "--namespace=") {
				if a != "--namespace=pin-secrets-ns" {
					t.Fatalf("%v is not in the namespace of the Secrets", c.Args)
				}
				reads++
			}
		}
	}
	if reads != 4 {
		t.Fatalf("%d reads of the Secrets", reads)
	}
	sealed, err := os.ReadFile(goldenDir + "ecrreposecret.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// The agent's own namespace is named by its annotation only (TPF-366).
	if !strings.Contains(string(sealed), `"namespace": "pin-secrets-ns"`) || strings.Contains(string(sealed), `"namespace": "rearm-cd"`) {
		t.Fatalf("the sealed Secret is not in the namespace of the Secrets:\n%s", sealed)
	}
	if !strings.Contains(labelledInput(t, r, "repository Secret"), `"namespace":"pin-secrets-ns"`) {
		t.Fatalf("the repository Secret %q", labelledInput(t, r, "repository Secret"))
	}

	// No old file now: nothing is said about it.
	logs.TakeAll()
	if _, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), markerToken(&calls)); err != nil {
		t.Fatal(err)
	}
	if n := logs.FilterLevelExact(zap.ErrorLevel).Len(); n != 0 {
		t.Fatalf("a missing old file is logged as an error: %v", logs.All())
	}

	// An old file that cannot be removed is logged, and the pass goes on.
	logs.TakeAll()
	if err := os.MkdirAll(goldenDir+"reposecret.yaml/inner", 0o755); err != nil {
		t.Fatal(err)
	}
	creds, err = ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), markerToken(&calls))
	if err != nil || creds.Login != "AWS" {
		t.Fatalf("%v %q", err, creds.Login)
	}
	errs := logs.FilterLevelExact(zap.ErrorLevel).All()
	if len(errs) != 1 || !strings.HasPrefix(errs[0].Message, "Failed to remove the old repository Secret file: ") {
		t.Fatalf("the failed removal is logged as %v", logs.All())
	}
	for _, path := range []string{goldenDir + "keep.txt", goldenDir + "ecrreposecret.yaml", goldenDir + "reposecret.yaml/inner"} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s was removed: %v", path, err)
		}
	}
}

func TestABadAnswerOfTheHubIsLoggedByItsLengthAndNothingElseOfIt(t *testing.T) {
	withAgentState(t)
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	answer := "  MARKER-RESP-1 is not json \n "
	record(t, func(c command, n int) (runResult, error) { return runResult{Stdout: answer}, nil })
	logs := observeLog(t)
	auth, err := GetComponentAuthByDeliverableDigest(goldenDigest, goldenNs)
	if err == nil || auth != (ComponentAuth{}) {
		t.Fatalf("%v %+v", err, auth)
	}
	all := logs.All()
	if len(all) != 1 || all[0].Level != zap.ErrorLevel || all[0].Message != "Failed to unmarshal delsecrets response" {
		t.Fatalf("the log %v", all)
	}
	ctx := all[0].ContextMap()
	if len(ctx) != 4 || ctx["deliverableDigest"] != goldenDigest || ctx["namespace"] != goldenNs || ctx["responseBytes"] != int64(len(answer)) {
		t.Fatalf("the fields %v", ctx)
	}
	if text, _ := ctx["error"].(string); text == "" || strings.Contains(text, "MARKER") {
		t.Fatalf("the error field %q", text)
	}
	if !strings.HasPrefix(err.Error(), "unmarshal delsecrets for "+goldenDigest+": ") || strings.Contains(err.Error(), "MARKER") {
		t.Fatalf("the error %q", err)
	}
	// A failed command is logged with its digest, namespace and shown stderr.
	record(t, func(c command, n int) (runResult, error) { return runResult{Stderr: "stderr-1"}, errors.New("exit 1") })
	logs.TakeAll()
	if _, err := GetComponentAuthByDeliverableDigest(goldenDigest, goldenNs); err == nil || err.Error() != "fetch delsecrets for "+goldenDigest+": exit 1" {
		t.Fatalf("the error of a failed command %v", err)
	}
}

func TestThePackageReadsTheHubKeyWhenItStarts(t *testing.T) {
	if os.Getenv("PIN_INIT_CHILD") == "1" {
		// The child: the package has started with the key in its environment.
		if hubKey.reveal() != "MARKER-HUB-KEY-1" || hubKeyID.reveal() != "MARKER-HUB-ID-1" {
			t.Fatal("the hub key and its id were not read when the package started")
		}
		if maskValues("a MARKER-HUB-KEY-1 b") != "a [REDACTED] b" {
			t.Fatal("the hub key is not masked")
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestThePackageReadsTheHubKeyWhenItStarts$", "-test.count=1", "-test.v")
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "REARM_") && !strings.HasPrefix(e, helperModeEnv+"=") {
			env = append(env, e)
		}
	}
	cmd.Env = append(env, "PIN_INIT_CHILD=1", "REARM_APIKEY=MARKER-HUB-KEY-1", "REARM_APIKEYID=MARKER-HUB-ID-1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the package did not read the hub key at start: %v\n%s", err, withoutAgentLog(string(out)))
	}
	if !strings.Contains(string(out), "--- PASS: TestThePackageReadsTheHubKeyWhenItStarts") {
		t.Fatalf("the child ran nothing: %q", out)
	}
}

func TestTheEcrRepositorySecretFollowsTheAddressAndKeepsTheTokenAsIs(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	token := " \tTOKEN-TWO-AAAA\n"
	ecrName := "ecr-" + goldenName
	for _, c := range []struct {
		address, wantUrl, wantOci string
	}{
		{ecrHost + "/charts/shop", ecrHost + "/charts", "true"},
		{"oci://" + ecrHost + "/charts/shop", ecrHost + "/charts", "true"},
		{"https://" + ecrHost + "/charts/shop", "https://" + ecrHost + "/charts", "false"},
		{ecrHost + "/chartrepo/shop", "https://" + ecrHost + "/chartrepo", "false"},
	} {
		rd := uncheckedDeployment(goldenName, goldenNs, goldenProduct, c.address, goldenVersion, goldenValues, goldenAppVer)
		os.MkdirAll(goldenDir, 0o755)
		r := record(t, ecrAnswers(ecrName))
		creds, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
			GetHelmRepoInfoFromDeployment(rd), func(string, string, Secret) (Secret, error) { return NewSecret(token), nil })
		if err != nil {
			t.Fatal(err)
		}
		var manifest struct {
			Data map[string][]byte `json:"data"`
		}
		if err := json.Unmarshal([]byte(labelledInput(t, r, "repository Secret")), &manifest); err != nil {
			t.Fatal(err)
		}
		if got := string(manifest.Data["url"]); got != c.wantUrl {
			t.Fatalf("%s: the url of the repository Secret is %q, want %q", c.address, got, c.wantUrl)
		}
		if got := string(manifest.Data["enableOCI"]); got != c.wantOci {
			t.Fatalf("%s: enableOCI is %q, want %q", c.address, got, c.wantOci)
		}
		if got := string(manifest.Data["password"]); got != token {
			t.Fatalf("%s: the password of the repository Secret is %q, want %q", c.address, got, token)
		}
		// What comes back is the token from memory and the entry's address: the
		// repository Secret is not read back.
		if creds.Password.reveal() != strings.TrimSpace(token) && creds.Password.reveal() != token || creds.Login != "AWS" || creds.Type != "ECR" || creds.Url != c.address {
			t.Fatalf("%s: the credentials read back: %q %q %q", c.address, creds.Login, creds.Type, creds.Url)
		}
	}
}

// openFiles is the number of files the process holds open.
func openFiles(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skip("no /proc/self/fd")
	}
	return len(entries)
}

// The key id of the ECR Secret is a text a machine made: it is registered for
// masking when it has been read back and before AWS is asked for a token, so
// that an error of the AWS library that names the id is masked on its way to
// the log. The function that asks sees it masked, and the commands that came
// before are the apply of the sealed Secret, the wait and the three reads.
func TestTheEcrKeyIdIsMaskedWhileAwsIsAskedForTheTokenAndNotBefore(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	rd := ecrDeployment()
	r := record(t, ecrAnswers("ecr-"+goldenName))
	observeLog(t)
	if got := maskValues("the library failed for MARKER-E-5"); got != "the library failed for MARKER-E-5" {
		t.Fatalf("before the path the key id is masked: %q", got)
	}
	var seenWhileAsked, given string
	before := -1
	var applies []string
	creds, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), func(_ string, keyID string, key Secret) (Secret, error) {
			seenWhileAsked = maskValues("the library failed for " + keyID + " and " + key.reveal())
			given = keyID
			before = len(r.cmds)
			for _, c := range r.cmds {
				applies = append(applies, strings.Join(c.Args, " "))
			}
			return NewSecret("MARKER-P-TOKEN"), nil
		})
	if err != nil || creds.Login != "AWS" {
		t.Fatalf("%v %q", err, creds.Login)
	}
	if given != "MARKER-E-5" || seenWhileAsked != "the library failed for [REDACTED] and [REDACTED]" {
		t.Fatalf("the key id given %q, a line with it and the key while the token was asked for: %q", given, seenWhileAsked)
	}
	if before != 4 || strings.Join(applies, "|") != "get sealedsecrets.bitnami.com --namespace="+SecretsNamespace+" --ignore-not-found --output=json -- ecr-"+goldenName+
		"|create --filename="+goldenDir+"ecrreposecret.yaml --output=jsonpath={.metadata.uid}/{.metadata.generation}"+
		"|get sealedsecrets.bitnami.com --namespace="+SecretsNamespace+" --ignore-not-found --output=json -- ecr-"+goldenName+
		"|get secret --namespace="+SecretsNamespace+" --ignore-not-found --output=json -- ecr-"+goldenName {
		t.Fatalf("%d commands ran before AWS was asked: %v", before, applies)
	}
	if got := maskValues("after: MARKER-E-5"); got != "after: [REDACTED]" {
		t.Fatalf("after the path the key id is not masked: %q", got)
	}
	// What is not a secret is not registered: the address of the registry and
	// the sealed texts of the hub stay as they are in a log line.
	if got := maskValues("from " + ecrHost + " and sealed-login and sealed-password"); got != "from "+ecrHost+" and sealed-login and sealed-password" {
		t.Fatalf("after the path a text that is no secret is masked: %q", got)
	}
}

// T-4107 (the apply of the repository Secret): a failed apply of the plain
// Secret ends the path with an error: nothing is waited for or read after it,
// and the credentials are empty.
func TestAFailedApplyOfTheRepositorySecretEndsTheEcrPath(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	rd := ecrDeployment()
	base := ecrAnswers("ecr-" + goldenName)
	applied := 0
	r := record(t, func(c command, n int) (runResult, error) {
		if c.secretInLabel == "repository Secret" {
			applied++
			return failWith("", "Error from server (Forbidden): secrets is forbidden")
		}
		return base(c, n)
	})
	observeLog(t)
	var calls []tokenCall
	creds, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), markerToken(&calls))
	if err == nil {
		t.Fatal("a failed apply did not stop the path")
	}
	if applied != 1 || len(calls) != 1 {
		t.Fatalf("%d applies of the repository Secret, %d token calls", applied, len(calls))
	}
	if creds.Login != "" || !creds.Password.IsEmpty() || creds.Url != "" {
		t.Fatalf("the credentials after a failed apply: %q %q", creds.Login, creds.Url)
	}
	if last := r.cmds[len(r.cmds)-1]; last.InputLabel != "repository Secret" {
		t.Fatalf("a command ran after the failed apply: %v", last)
	}
}
