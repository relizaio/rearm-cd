package cli

// The call sites that carry a secret: the registry credentials read back,
// the two logins, the watcher's Secret, the ECR path, the hub's answers and
// the failure report.

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestRegistryCredentialsAreReadBackWholeAndThePasswordAsASecret(t *testing.T) {
	withAgentState(t)
	clearSecretSetsForTest()
	login, password := b64(loginMarker), b64("MARKER-04")
	failPassword := false
	r := record(t, func(c command, _ int) (runResult, error) {
		switch c.args[2] {
		case "--output=jsonpath={.data.username}":
			return runResult{Stdout: login}, nil
		case "--output=jsonpath={.data.password}":
			if failPassword {
				return failWith(password, "NotFound")
			}
			return runResult{Stdout: password}, nil
		}
		return runResult{Stdout: b64("registry.example.com/charts")}, nil
	})
	logs := observeLog(t)
	for _, end := range []string{"", "\n", "\r\n", "\r"} {
		login, password = b64(loginMarker+end), b64("MARKER-04"+end)
		r.reset()
		pa, err := ResolveHelmAuthSecret(goldenName, CredentialsCreds, uncheckedAddress(goldenChartUri))
		if err != nil || pa.Login != loginMarker || pa.Password.reveal() != "MARKER-04" || pa.Url != goldenChartUri {
			t.Fatalf("%q: login %q, password %q, %v", end, pa.Login, pa.Password.reveal(), err)
		}
		if !r.cmds[1].SecretOut || r.cmds[0].SecretOut {
			t.Fatalf("%q: only the password is read as a secret: %v", end, r.cmds)
		}
	}
	login, password = b64(loginMarker), b64("MARKER-04")
	failPassword = true
	if pa, err := ResolveHelmAuthSecret(goldenName, CredentialsCreds, uncheckedAddress(goldenChartUri)); err == nil || !pa.Password.IsEmpty() {
		t.Fatal("a failed read gave a password")
	}
	failPassword = false
	password = "MARKER-04 is not base64"
	if pa, err := ResolveHelmAuthSecret(goldenName, CredentialsCreds, uncheckedAddress(goldenChartUri)); err == nil || !pa.Password.IsEmpty() {
		t.Fatal("a text that is not base64 gave a password")
	}
	if logs.Len() != 0 {
		t.Fatalf("the reads logged %v", logs.All())
	}

	run(newCommand(HelmApp, "pull").values("chart").build())
	r.answer = func(command, int) (runResult, error) { return failWith("", "denied for "+loginMarker) }
	run(newCommand(HelmApp, "pull").values("chart").build())
	if held := logHolding(logs, loginMarker); len(held) != 1 {
		t.Fatalf("the login is an identifier and is logged as it is: %v", logs.All())
	}
}

func TestOciLoginTakesThePasswordByItsInputOrStartsNothing(t *testing.T) {
	withAgentState(t)
	r := record(t, nil)
	rd := goldenDeployment()
	hri := GetHelmRepoInfoFromDeployment(rd)
	login := cmdOf(HelmApp, "registry", "login", "--username="+loginMarker, "--password-stdin", "--", "registry.example.com")
	pull := cmdOf(HelmApp, "pull", "--version="+goldenVersion, "--destination="+goldenDir, "--", "oci://registry.example.com/charts/shop")
	creds := func(l, p string) *RegistryCredentials {
		return &RegistryCredentials{Login: l, Password: NewSecret(p), Type: "CREDS"}
	}

	if err := pullHelmChartOci(goldenDir, rd, creds(loginMarker, "MARKER-04"), hri); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r, login, pull)
	if r.cmds[0].SecretInput != "MARKER-04" {
		t.Fatalf("the input %q", r.cmds[0].SecretInput)
	}
	r.reset()
	pullHelmChartOci(goldenDir, rd, &RegistryCredentials{Type: "NOCREDS"}, hri)
	assertCommands(t, r, pull)
	for _, empty := range []*RegistryCredentials{creds(loginMarker, ""), creds("", "MARKER-04")} {
		r.reset()
		if err := pullHelmChartOci(goldenDir, rd, empty, hri); err == nil {
			t.Fatal("an empty login or password is an error")
		}
		assertCommands(t, r)
	}
	r.reset()
	r.answer = func(command, int) (runResult, error) { return failWith("", "denied") }
	if err := pullHelmChartOci(goldenDir, rd, creds(loginMarker, "MARKER-04"), hri); err == nil {
		t.Fatal("a failed login is returned")
	}
	assertCommands(t, r, login)
}

func TestClassicRepositoryTakesThePasswordByItsInputOrStartsNothing(t *testing.T) {
	withAgentState(t)
	r := record(t, nil)
	rd := classicDeployment()
	hri := GetHelmRepoInfoFromDeployment(rd)
	add := func(creds bool) rec {
		args := []string{"repo", "add", "--force-update"}
		if creds {
			args = append(args, "--username="+loginMarker, "--password-stdin")
		}
		return cmdOf(HelmApp, append(args, "--", "shop", "https://registry.example.com/charts")...)
	}
	update := cmdOf(HelmApp, "repo", "update", "--", "shop")
	pull := cmdOf(HelmApp, "pull", "--version="+goldenVersion, "--destination="+goldenDir, "--", "shop/shop")

	pullHelmChartClassic(goldenDir, rd, &RegistryCredentials{Login: loginMarker, Password: NewSecret("MARKER-04"), Type: "CREDS"}, hri)
	assertCommands(t, r, add(true), update, pull)
	if r.cmds[0].SecretInput != "MARKER-04" || r.cmds[0].InputLabel != "repository password" {
		t.Fatalf("the input %q", r.cmds[0].SecretInput)
	}
	r.reset()
	pullHelmChartClassic(goldenDir, rd, &RegistryCredentials{Type: "NOCREDS"}, hri)
	assertCommands(t, r, add(false), update, pull)
	if r.cmds[0].SecretInput != "" || r.cmds[0].Stdin != nil {
		t.Fatal("without credentials repo add has an input")
	}
	r.reset()
	if err := pullHelmChartClassic(goldenDir, rd, &RegistryCredentials{Password: NewSecret("MARKER-04"), Type: "CREDS"}, hri); err == nil {
		t.Fatal("an empty login with a password is an error")
	}
	assertCommands(t, r)
}

func TestWatcherSecretIsAppliedFromTheInputAndNamedInADryRun(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	withHubKey(t)
	t.Setenv("REARM_URI", "https://hub.example.com")
	withWatcherConfig(t, "", "0.1.25", "oci://registry.example.com/library/rearm-watcher")
	clearSecretSetsForTest()
	r := record(t, nil)
	decoded := func(t *testing.T) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal([]byte(r.cmds[0].SecretInput), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	t.Setenv("REARM_APIKEYID", "MARKER-01")
	t.Setenv("REARM_APIKEY", "MARKER-02")
	readHubKey()
	if err := applyWatcherSecret(); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r, cmdOf(KubectlApp, "apply", "--filename=-"))
	want := map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata":   map[string]any{"name": "rearm-watcher", "namespace": goldenAgentNs},
		"data":       map[string]any{"rearm-api-id": b64("MARKER-01"), "rearm-api-key": b64("MARKER-02")},
	}
	if got := decoded(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got: %v\nwant: %v", got, want)
	}

	t.Setenv("REARM_APIKEYID", "")
	readHubKey()
	r.reset()
	applyWatcherSecret()
	assertCommands(t, r, cmdOf(KubectlApp, "apply", "--filename=-"))
	if got := decoded(t)["data"].(map[string]any)["rearm-api-id"]; got != "" {
		t.Fatalf("no key id gave %q", got)
	}

	t.Setenv("REARM_APIKEYID", "MARKER-01")
	readHubKey()
	r.reset()
	r.answer = func(c command, _ int) (runResult, error) {
		if c.program == KubectlApp {
			return failWith(markersAsPrinted(echoedMarkers[:2]), markersAsPrinted(echoedMarkers[:2]))
		}
		return runResult{}, nil
	}
	buf := logToBuffer(t)
	installWatcherRoutine("a")
	if len(r.cmds) != 1 || r.cmds[0].Program != KubectlApp {
		t.Fatalf("a failed apply must stop the install: %v", r.cmds)
	}
	if failures := DrainDeployFailures(); len(failures) != 1 || failures[0].Phase != PhaseWatcherInstall || failures[0].DeploymentName != "rearm-watcher" {
		t.Fatalf("the failure of the watcher's Secret: %+v", failures)
	}
	errors := 0
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if strings.Contains(line, `"level":"error"`) {
			errors++
		}
		if m := markerIn(line, allMarkers); m != "" {
			t.Fatalf("%s in %s", m, line)
		}
	}
	if errors != 2 {
		t.Fatalf("%d error lines: %s", errors, buf.String())
	}

	r.reset()
	r.answer = nil
	buf.Reset()
	DryRun = true
	applyWatcherSecret()
	assertCommands(t, r)
	var entry struct{ Msg string }
	json.Unmarshal(buf.Bytes(), &entry)
	if entry.Msg != "DRY_RUN: would execute: tools/kubectl apply --filename=- <input not shown: Secret rearm-watcher>" {
		t.Fatalf("the dry run line %q", buf.String())
	}
}

func TestEcrCredentialsReachTheClusterByTheInputAndNoFileHoldsTheToken(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	clearSecretSetsForTest()
	rd := ecrDeployment()
	name := goldenName
	ecrName := "ecr-" + goldenName
	r := record(t, func(c command, _ int) (runResult, error) {
		if len(c.args) > 2 && c.args[1] == "secret" && strings.HasPrefix(c.args[2], "--output=") {
			values := map[string]string{"username": "AWS", "password": "MARKER-07", "url": ecrHost + "/charts"}
			if c.args[len(c.args)-1] == ecrName {
				values = map[string]string{"username": "MARKER-05", "password": "MARKER-06", "url": ecrHost}
			}
			field := strings.TrimSuffix(strings.TrimPrefix(c.args[2], "--output=jsonpath={.data."), "}")
			return runResult{Stdout: b64(values[field])}, nil
		}
		return runResult{}, nil
	})
	reads := func(n string) []rec {
		var out []rec
		for _, f := range []string{"username", "password"} {
			out = append(out, cmdOf(KubectlApp, "get", "secret", "--output=jsonpath={.data."+f+"}", "--namespace="+goldenAgentNs, "--", n))
		}
		return out
	}
	wait := func(n string) rec { return cmdOf(KubectlApp, "get", "secret", "--namespace="+goldenAgentNs, "--", n) }
	applyFile := cmdOf(KubectlApp, "apply", "--filename="+goldenDir+"ecrreposecret.yaml")
	applyInput := cmdOf(KubectlApp, "apply", "--filename=-")

	for _, dry := range []bool{false, true} {
		DryRun = dry
		r.reset()
		writeFile(t, goldenDir+RepositorySecretManifest, "an old file")
		var calls []tokenCall
		pa, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
			GetHelmRepoInfoFromDeployment(rd), markerToken(&calls))
		if err != nil {
			t.Fatal(err)
		}
		want := append([]rec{wait(ecrName)}, reads(ecrName)...)
		if !dry {
			want = append([]rec{applyFile}, want...)
			want = append(want, applyInput)
		}
		assertCommands(t, r, want...)
		if len(calls) != 1 || calls[0] != (tokenCall{region: "eu-west-1", keyID: "MARKER-05", key: "MARKER-06"}) {
			t.Fatalf("the token function was given %v", calls)
		}
		if pa.Login != "AWS" || pa.Password.reveal() != "MARKER-07" {
			t.Fatalf("the result %q", pa.Login)
		}
		if exists(goldenDir + RepositorySecretManifest) {
			t.Fatal("the old repository Secret file is still there")
		}
		if dry {
			continue
		}
		var secret map[string]any
		if err := json.Unmarshal([]byte(r.cmds[4].SecretInput), &secret); err != nil {
			t.Fatal(err)
		}
		wantSecret := map[string]any{
			"apiVersion": "v1",
			"kind":       "Secret",
			"type":       "Opaque",
			"metadata": map[string]any{"name": name, "namespace": goldenAgentNs, "labels": map[string]any{
				"argocd.argoproj.io/secret-type": "repository", "reliza.io/type": "cdresource", "reliza.io/name": name}},
			"data": map[string]any{"type": b64("helm"), "url": b64(ecrHost + "/charts"), "name": b64(name),
				"username": b64("AWS"), "enableOCI": b64("true"), "password": b64("MARKER-07")},
		}
		if !reflect.DeepEqual(secret, wantSecret) || r.cmds[4].InputLabel != "repository Secret" {
			t.Fatalf("the repository Secret\n got: %v\nwant: %v", secret, wantSecret)
		}
	}
}

func TestTheHubsAnswersAndFailedToolsAreLoggedWithoutSecrets(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	clearSecretSetsForTest()
	NewSecret("MARKER-04")
	const unregistered = "UNREGISTERED-TEXT-1"
	failing := "MARKER-04\npassword: " + unregistered + "\n"
	answer := "MARKER-02 is not JSON"
	r := record(t, func(c command, _ int) (runResult, error) {
		switch {
		case c.program == RearmCliApp && (c.args[1] == "delsecrets" || c.args[1] == "instprops"):
			return runResult{Stdout: answer}, nil
		}
		return failWith(failing, failing)
	})
	_ = r
	logs := observeLog(t)
	noSecret := func(t *testing.T) {
		t.Helper()
		for _, text := range []string{"MARKER", unregistered, answer} {
			if held := logHolding(logs, text); len(held) > 0 {
				t.Fatalf("%q is logged: %v", text, held)
			}
		}
	}
	lengthLogged := func(t *testing.T, message string) {
		t.Helper()
		for _, e := range logs.All() {
			if e.Message == message && e.ContextMap()["responseBytes"] == int64(len(answer)) {
				return
			}
		}
		t.Fatalf("no entry %q with the length: %v", message, logs.All())
	}

	GetComponentAuthByDeliverableDigest(goldenDigest, goldenNs)
	noSecret(t)
	lengthLogged(t, "Failed to unmarshal delsecrets response")

	rd := goldenDeployment()
	os.MkdirAll(goldenDir+goldenChart, 0o755)
	for _, a := range []string{`{"properties":[{"key":"CUSTOM_VALUES","value":"adminPassword: MARKER-02"}]}`, "MARKER-02 is not JSON"} {
		answer = a
		logs.TakeAll()
		resolveCustomValuesFromHub(goldenDir, rd)
		noSecret(t)
		if strings.HasPrefix(a, "{") {
			lengthLogged(t, "custValues response")
		} else {
			lengthLogged(t, "Failed to unmarshal CUSTOM_VALUES response")
		}
	}

	answer = `{"properties":[]}`
	logs.TakeAll()
	MergeHelmValues(goldenDir, rd)
	ReplaceTagsForInstall(goldenDir, goldenNs)
	InstallHelmChart(goldenDir, rd)
	noSecret(t)
	shownLines := 0
	for _, e := range logs.FilterLevelExact(zapcore.ErrorLevel).All() {
		if strings.Contains(e.Message, "[REDACTED]") {
			shownLines++
		}
	}
	if shownLines < 3 {
		t.Fatalf("the three failures are not logged through the output rule: %v", logs.All())
	}
}

func TestAPhaseErrorHoldsNoSecretAndIsCutAsBefore(t *testing.T) {
	clearSecretSetsForTest()
	NewSecret("MARKER-04")
	DrainDeployFailures()
	output := "MARKER-04\npassword: UNREGISTERED-TEXT-1\n" + strings.Repeat("x", 3*4096)
	err := NewPhaseError(PhaseHelmInstall, errFor("exit status 1"), output, output)
	RecordDeployFailure(goldenName, goldenNs, PhaseHelmInstall, err)
	failures := DrainDeployFailures()
	if len(failures) != 1 {
		t.Fatalf("%d failures", len(failures))
	}
	f := failures[0]
	if len(f.Detail) != 4096 || strings.Contains(f.Detail, "MARKER") || strings.Contains(f.Detail, "UNREGISTERED") {
		t.Fatalf("the detail (%d bytes) %q", len(f.Detail), f.Detail[:64])
	}
	if !strings.HasPrefix(f.Detail, "[REDACTED]\n[REDACTED]\n") || f.Message != "exit status 1" {
		t.Fatalf("the detail %q, the message %q", f.Detail[:32], f.Message)
	}
}
