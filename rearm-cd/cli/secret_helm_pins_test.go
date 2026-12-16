package cli

// Pins for helm.go: the read-back of the credentials, the login lines, the
// log lines about the hub's answers and the failure lines of the three steps.

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"go.uber.org/zap"
)

// displays wraps the runner so a test also sees the line each command would
// print.
func displays(t *testing.T) *[]string {
	t.Helper()
	var lines []string
	orig := execCommand
	execCommand = func(c command) (runResult, error) {
		lines = append(lines, c.display())
		return orig(c)
	}
	t.Cleanup(func() { execCommand = orig })
	return &lines
}

func TestTheRegistryLoginNeverShowsTheLoginOrTheSecretOnAnyLine(t *testing.T) {
	withAgentState(t)
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	record(t, nil)
	lines := displays(t)
	creds := &RegistryCredentials{Login: "LOGIN-NOT-SECRET", Password: NewSecret("MARKER-PW-0001"), Type: "CREDS"}
	rd := goldenDeployment()
	hri := GetHelmRepoInfoFromDeployment(rd)
	if err := pullHelmChartOci(goldenDir, rd, creds, hri); err != nil {
		t.Fatal(err)
	}
	hri.RepoUri = "https://registry.example.com/charts"
	if err := pullHelmChartClassic(goldenDir, rd, creds, hri); err != nil {
		t.Fatal(err)
	}
	var withUser int
	for _, l := range *lines {
		if strings.Contains(l, "LOGIN-NOT-SECRET") || strings.Contains(l, "MARKER-PW-0001") {
			t.Fatalf("a line shows the login or the password: %s", l)
		}
		if strings.Contains(l, "--username=[REDACTED]") {
			withUser++
		}
	}
	if withUser != 2 {
		t.Fatalf("%d lines hide a login of 2: %v", withUser, *lines)
	}
}

func TestAFailedLoginIsLoggedOnceAndStopsThePull(t *testing.T) {
	withAgentState(t)
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	creds := &RegistryCredentials{Login: "login-1", Password: NewSecret("MARKER-PW-0002"), Type: "CREDS"}
	rd := goldenDeployment()
	for _, name := range []string{"oci", "classic"} {
		r := record(t, func(cm command, n int) (runResult, error) { return failWith("out-1", "err-1") })
		logs := observeLog(t)
		hri := GetHelmRepoInfoFromDeployment(rd)
		var err error
		if name == "oci" {
			err = pullHelmChartOci(goldenDir, rd, creds, hri)
		} else {
			err = pullHelmChartClassic(goldenDir, rd, creds, hri)
		}
		if err == nil {
			t.Fatalf("%s: a failed login was no error", name)
		}
		if len(r.cmds) != 1 {
			t.Fatalf("%s: %d commands after a failed login", name, len(r.cmds))
		}
		errs := logs.FilterLevelExact(zap.ErrorLevel).All()
		if len(errs) != 1 || errs[0].Message != "stdout: out-1stderr: err-1error: exit status 1" {
			t.Fatalf("%s: the failure of the login is logged as %v", name, logs.All())
		}
	}
}

func TestTheAnswersOfTheHubForCustomValuesAreLoggedByLengthAndNamesOnly(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	rd := goldenDeployment()
	os.MkdirAll(goldenDir+goldenChart, 0o755)
	answer := `{"properties":[{"key":"alpha","value":"VALUE-ONE-0001"},{"key":"beta","value":"VALUE-TWO-0002"},{"key":"gamma","value":"v3"}]}`
	record(t, func(cm command, n int) (runResult, error) { return runResult{Stdout: answer}, nil })
	logs := observeLog(t)
	if _, err := resolveCustomValuesFromHub(goldenDir, rd); err != nil {
		t.Fatal(err)
	}
	var found int
	for _, e := range logs.All() {
		if e.Message != "custValues response" {
			continue
		}
		found++
		ctx := e.ContextMap()
		if e.Level != zap.DebugLevel || len(ctx) != 2 || ctx["responseBytes"] != int64(len(answer)) ||
			!reflect.DeepEqual(ctx["properties"], []interface{}{"alpha", "beta", "gamma"}) {
			t.Fatalf("the line %s %v", e.Level, ctx)
		}
	}
	if found != 1 {
		t.Fatalf("%d lines about the answer", found)
	}
	if held := logHolding(logs, "VALUE-"); len(held) != 0 {
		t.Fatalf("a value is logged: %v", held)
	}
	bad := "  MARKER-BAD-ANSWER \n"
	record(t, func(cm command, n int) (runResult, error) { return runResult{Stdout: bad}, nil })
	logs.TakeAll()
	if _, err := resolveCustomValuesFromHub(goldenDir, rd); err == nil {
		t.Fatal("a bad answer was accepted")
	}
	errs := logs.FilterMessage("Failed to unmarshal CUSTOM_VALUES response").All()
	if len(errs) != 1 {
		t.Fatalf("%v", logs.All())
	}
	ctx := errs[0].ContextMap()
	if len(ctx) != 4 || ctx["product"] != goldenProduct || ctx["namespace"] != goldenNs || ctx["responseBytes"] != int64(len(bad)) {
		t.Fatalf("the fields %v", ctx)
	}
	if held := logHolding(logs, "MARKER"); len(held) != 0 {
		t.Fatalf("the answer is logged: %v", held)
	}
	if got := propertyKeys(nil); got == nil || len(got) != 0 {
		t.Fatalf("no properties give %#v", got)
	}
	if got := propertyKeys([]ResolvedProperty{{Key: "b"}, {Key: "a"}, {Key: "c"}, {Key: "b"}}); !reflect.DeepEqual(got, []string{"b", "a", "c", "b"}) {
		t.Fatalf("the names %v", got)
	}
}

func TestTheFailureLinesOfTheMergeTheTagsAndTheInstallSayStdoutAndStderrAsTheyAre(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	NewSecret("MARKER-FL-0001")
	rd := goldenDeployment()
	if err := os.MkdirAll(goldenDir, 0o755); err != nil {
		t.Fatal(err)
	}
	record(t, func(cm command, n int) (runResult, error) {
		if cm.program == RearmCliApp && len(cm.args) > 1 && cm.args[1] == "instprops" {
			return runResult{Stdout: `{"properties":[]}`}, nil
		}
		if cm.program == HelmApp && len(cm.args) > 0 && cm.args[0] == "upgrade" {
			return runResult{Stdout: "install-out MARKER-FL-0001", Stderr: "install-err"}, errorOf("install failed")
		}
		if cm.program == KubectlApp {
			return runResult{}, nil
		}
		return runResult{Stdout: "step-out MARKER-FL-0001 password=abc1", Stderr: "step-err MARKER-FL-0001"}, errorOf("step failed")
	})
	for _, c := range []struct {
		name   string
		call   func() error
		lines  []string
		phase  string
		detail string
	}{
		{"merge", func() error { return MergeHelmValues(goldenDir, rd) },
			[]string{"stdout: step-out [REDACTED] [REDACTED]stderr: step-err [REDACTED]error: step failed", "Failed to merge helm values: step failed", "stdout: step-out [REDACTED] [REDACTED]", "stderr: step-err [REDACTED]"}, PhaseValuesMerge, "step-err [REDACTED]"},
		{"tags", func() error { return ReplaceTagsForInstall(goldenDir, goldenNs) },
			[]string{"stdout: step-out [REDACTED] [REDACTED]stderr: step-err [REDACTED]error: step failed", "Failed to replace tags: step failed", "stdout: step-out [REDACTED] [REDACTED]", "stderr: step-err [REDACTED]"}, PhaseTagReplace, "step-err [REDACTED]"},
		{"install", func() error { return InstallHelmChart(goldenDir, rd) },
			[]string{"stdout: install-out [REDACTED]stderr: install-errerror: install failed", "Failed to install chart: install failed", "stdout: install-out [REDACTED]", "stderr: install-err"}, PhaseHelmInstall, "install-err"},
	} {
		logs := observeLog(t)
		err := c.call()
		pe, ok := err.(*PhaseError)
		if !ok || pe.Phase != c.phase || pe.Detail != c.detail {
			t.Fatalf("%s: %v", c.name, err)
		}
		var got []string
		for _, e := range logs.FilterLevelExact(zap.ErrorLevel).All() {
			got = append(got, e.Message)
		}
		if !reflect.DeepEqual(got, c.lines) {
			t.Fatalf("%s\n got: %q\nwant: %q", c.name, got, c.lines)
		}
	}
}

func TestThePasswordOfTheLoginIsHandedOnAsItIsAndNothingElseIsOnTheInput(t *testing.T) {
	withAgentState(t)
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	creds := &RegistryCredentials{Login: "login-1", Password: NewSecret(" \tPW-BLANKS-0001\n "), Type: "CREDS"}
	rd := goldenDeployment()
	r := record(t, nil)
	hri := GetHelmRepoInfoFromDeployment(rd)
	if err := pullHelmChartOci(goldenDir, rd, creds, hri); err != nil {
		t.Fatal(err)
	}
	hri.RepoUri = "https://registry.example.com/charts"
	if err := pullHelmChartClassic(goldenDir, rd, creds, hri); err != nil {
		t.Fatal(err)
	}
	var inputs []string
	for _, c := range r.cmds {
		if c.InputLabel != "" {
			inputs = append(inputs, string(c.InputLabel)+"="+c.SecretInput)
		} else if c.SecretInput != "" || c.Stdin != nil {
			t.Fatalf("a command with an input and no label: %+v", c)
		}
	}
	want := []string{"registry password= \tPW-BLANKS-0001\n ", "repository password= \tPW-BLANKS-0001\n "}
	if !reflect.DeepEqual(inputs, want) {
		t.Fatalf("the inputs %q, want %q", inputs, want)
	}
}
