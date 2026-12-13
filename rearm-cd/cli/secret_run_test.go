package cli

// The runner with secrets: the input, the variables of one process, the
// environment of each program, the failure line, display and the logger.

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"go.uber.org/zap"
)

// countStarts wraps the runner's start so a test can tell whether anything
// started.
func countStarts(t *testing.T) *int {
	t.Helper()
	n := 0
	orig := execCommand
	execCommand = func(c command) (runResult, error) {
		n++
		return orig(c)
	}
	t.Cleanup(func() { execCommand = orig })
	return &n
}

func helperEnv(t *testing.T, res runResult) helperEnvReport {
	t.Helper()
	var rep helperEnvReport
	if err := json.Unmarshal([]byte(res.Stdout), &rep); err != nil {
		t.Fatalf("helper output is not its report: %v: %q", err, res.Stdout)
	}
	return rep
}

func lookupEnv(env []string, name string) (string, bool) {
	value, found := "", false
	for _, e := range env {
		if n, v, _ := strings.Cut(e, "="); n == name {
			value, found = v, true
		}
	}
	return value, found
}

func TestASecretInputReachesTheProgramByteForByte(t *testing.T) {
	p, _ := helperProgram(t, "stdin")
	starts := countStarts(t)
	for _, text := range []string{"MARKER-04", "a b $x"} {
		res, err := run(newCommand(p).secretInput(NewSecret(text), "a password").build())
		if err != nil || res.Stdout != text {
			t.Fatalf("%q: err %v, stdout %q", text, err, res.Stdout)
		}
	}
	if *starts != 2 {
		t.Fatalf("%d starts", *starts)
	}
	_, err := run(newCommand(p).secretInput(Secret{}, "a password").build())
	if err == nil || !strings.Contains(err.Error(), "a password") {
		t.Fatalf("an empty secret: %v", err)
	}
	_, err = run(newCommand(p).input([]byte("abc")).secretInput(NewSecret("MARKER-04"), "a password").build())
	if err == nil || strings.Contains(err.Error(), "MARKER-04") || strings.Contains(err.Error(), "abc") {
		t.Fatalf("an input and a secret input: %v", err)
	}
	if *starts != 2 {
		t.Fatalf("a refused command started: %d starts", *starts)
	}
}

func TestASecretVariableReachesOneProcessOnly(t *testing.T) {
	p, _ := helperProgram(t, "env")
	for _, text := range []string{"MARKER-08", "$x", "a b", "MARKER-08\n", strings.Repeat("s", 2000)} {
		res, err := run(newCommand(p).secretEnv("X_PASS", NewSecret(text)).build())
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		if got, ok := lookupEnv(helperEnv(t, res).Env, "X_PASS"); !ok || got != text {
			t.Fatalf("%q: the helper saw %q", text, got)
		}
		if _, ok := os.LookupEnv("X_PASS"); ok {
			t.Fatal("the test process holds the variable")
		}
	}
	res, err := run(newCommand(p).build())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := lookupEnv(helperEnv(t, res).Env, "X_PASS"); ok {
		t.Fatal("a second command saw the variable")
	}
}

func TestEachProgramGetsOnlyTheVariablesItsRuleGives(t *testing.T) {
	rearm := []string{"REARM_APIKEY", "REARM_APIKEYID", "REARM_API_KEY", "REARM_API_ID", "REARM_URI", "REARM_DEBUG"}
	withheld := []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_REGION", "ENCRYPTION_PASSWORD"}
	open := []string{"HOME", "HTTPS_PROXY", "HELM_CACHE_HOME", "X"}
	listed := map[string]bool{}
	for _, names := range [][]string{rearm, withheld, open} {
		for _, name := range names {
			t.Setenv(name, "value-of-"+name)
			listed[name] = true
		}
	}
	for _, p := range []program{RearmCliApp, KubesealApp, HelmApp, KubectlApp, TarApp, OpensslApp} {
		var got []string
		for _, e := range environmentFor(p) {
			name, value, _ := strings.Cut(e, "=")
			if listed[name] {
				if value != "value-of-"+name {
					t.Fatalf("%s: %s has the value %q", p, name, value)
				}
				got = append(got, name)
			}
		}
		want := append([]string(nil), open...)
		if p == RearmCliApp {
			want = append(want, rearm...)
		}
		sort.Strings(got)
		sort.Strings(want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s\n got: %v\nwant: %v", p, got, want)
		}
	}
	pinned := []environmentRule{
		{name: "REARM_", match: matchPrefix, givenTo: RearmCliApp},
		{name: "AWS_", match: matchPrefix, givenTo: noProgram},
		{name: "ENCRYPTION_PASSWORD", match: matchWhole, givenTo: noProgram},
	}
	if !reflect.DeepEqual(withheldVariables, pinned) {
		t.Fatalf("the rules differ from the pinned ones: %v", withheldVariables)
	}
}

func TestOnlyTheCliProcessSeesTheHubKey(t *testing.T) {
	self, _ := helperProgram(t, "env")
	if err := os.MkdirAll(filepath.Join(workDir, "tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []program{HelmApp, RearmCliApp} {
		if err := os.Symlink(string(self), filepath.Join(workDir, string(p))); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("REARM_APIKEY", "MARKER-02")
	t.Setenv("KUBECTL_KUBERC", "true")
	for _, p := range []program{HelmApp, RearmCliApp} {
		res, err := run(newCommand(p).build())
		if err != nil {
			t.Fatalf("%s: %v (stderr %q)", p, err, res.Stderr)
		}
		env := helperEnv(t, res).Env
		key, seen := lookupEnv(env, "REARM_APIKEY")
		if seen != (p == RearmCliApp) || (seen && key != "MARKER-02") {
			t.Fatalf("%s: the key seen %v", p, seen)
		}
		if kuberc, _ := lookupEnv(env, "KUBECTL_KUBERC"); kuberc != "false" || env[len(env)-1] != kubectlPreferencesOff {
			t.Fatalf("%s: KUBECTL_KUBERC %q, last entry %q", p, kuberc, env[len(env)-1])
		}
	}
}

func TestAFailureLogsNoSecretAndASecretOutputIsNeverShown(t *testing.T) {
	p, _ := helperProgram(t, "print")
	clearSecretSetsForTest()
	for _, m := range echoedMarkers {
		NewSecret(m)
	}
	printed := markersAsPrinted(echoedMarkers)
	t.Setenv("CD_RUN_PRINT", printed)
	t.Setenv("CD_RUN_EXIT", "3")
	logs := observeLog(t)
	res, err := run(newCommand(p).build())
	if err == nil || logs.Len() != 1 {
		t.Fatalf("err %v, %d entries", err, logs.Len())
	}
	if m := markerIn(logs.All()[0].Message, echoedMarkers); m != "" {
		t.Fatalf("the failure entry holds %s", m)
	}
	if m := markerIn(res.Stderr, echoedMarkers); m != "" {
		t.Fatalf("Stderr holds %s", m)
	}
	if res.Stdout != printed {
		t.Fatalf("Stdout is data and is kept: %q", res.Stdout)
	}

	logs.TakeAll()
	res, err = run(newCommand(p).secretOutput().build())
	if err == nil || logs.Len() != 1 {
		t.Fatalf("err %v, %d entries", err, logs.Len())
	}
	entry := logs.All()[0].Message
	if !strings.HasPrefix(entry, "stdout: <not shown>stderr: ") || markerIn(entry, echoedMarkers) != "" {
		t.Fatalf("the failure entry %q", entry)
	}
	if res.Stdout != "" || res.Secret.reveal() != printed {
		t.Fatalf("Stdout %q, the secret %q", res.Stdout, res.Secret.reveal())
	}
}

func TestDisplayNamesEachSecretAndShowsNone(t *testing.T) {
	clearSecretSetsForTest()
	login := newCommand(HelmApp, "registry", "login").hidden("--username", "MARKER-03").words("--password-stdin").
		values("registry.example.com").secretInput(NewSecret("MARKER-04"), "registry password").build()
	backup := newCommand(OpensslApp, "enc").words("-pass", "env:X_PASS").secretEnv("X_PASS", NewSecret("MARKER-08")).build()
	ordinary := newCommand(KubectlApp, "get").values(NewSecret("MARKER-01").reveal()).build()
	cases := map[*command]string{
		&login:    "tools/helm registry login --username=[REDACTED] --password-stdin -- registry.example.com <input not shown: registry password>",
		&backup:   "openssl enc -pass env:X_PASS <variable X_PASS not shown>",
		&ordinary: "tools/kubectl get -- [REDACTED]",
	}
	for c, want := range cases {
		got := c.display()
		if got != want {
			t.Fatalf("display\n got: %s\nwant: %s", got, want)
		}
		if m := markerIn(got, allMarkers); m != "" {
			t.Fatalf("%s holds %s", got, m)
		}
	}
}

func TestTheMaskAsAnArgumentAndAnEmptyHiddenValueAreRefused(t *testing.T) {
	r := record(t, nil)
	for _, c := range []command{
		newCommand(KubectlApp, "get").values("a[REDACTED]b").build(),
		newCommand(HelmApp, "registry", "login").hidden("--username", "").words("--password-stdin").values("host").build(),
	} {
		if c.buildErr == nil {
			t.Fatalf("%s was not refused", c.display())
		}
		if _, err := run(c); err == nil {
			t.Fatal("a refused command ran")
		}
	}
	if len(r.cmds) != 0 {
		t.Fatalf("recorded %v", r.cmds)
	}
}

// logEntries writes the same entries to a logger from the same lines, so two
// loggers give the same caller.
func logEntries(l interface {
	Infow(string, ...any)
	Errorw(string, ...any)
}) {
	l.Infow("a line without a secret", "k", "v", "n", 3)
	l.Infow("the message MARKER-02", "k", "v")
	l.Infow("a text field", "k", "x MARKER-02 y")
	l.Errorw("an error field", "error", errorOf("failed: MARKER-02"))
	l.Infow(`the quoted MARK"ER-11`, "k", `MARK"ER-11`)
	l.Errorw("a line without a secret, at error level", "k", "v")
}

type errorText string

func (e errorText) Error() string { return string(e) }

func errorOf(text string) error { return errorText(text) }

func TestTheLoggerMasksEveryFieldAndChangesNoOtherLine(t *testing.T) {
	clearSecretSetsForTest()
	NewSecret("MARKER-02")
	NewSecret(`MARK"ER-11`)
	agent, buf := bufferLogger(t)
	plainPath := filepath.Join(t.TempDir(), "plain.log")
	config := testLoggerConfig()
	config.OutputPaths = []string{plainPath}
	plain, err := config.Build()
	if err != nil {
		t.Fatal(err)
	}
	// One call site for both, so the stack traces are the same.
	for _, l := range []*zap.SugaredLogger{agent, plain.Sugar()} {
		logEntries(l)
		l.Sync()
	}
	plainOut, err := os.ReadFile(plainPath)
	if err != nil {
		t.Fatal(err)
	}

	agentLines := linesWithoutTime(t, buf.String())
	plainLines := linesWithoutTime(t, string(plainOut))
	if len(agentLines) != 6 || len(plainLines) != 6 {
		t.Fatalf("%d and %d lines", len(agentLines), len(plainLines))
	}
	for i, line := range agentLines {
		for _, m := range []string{"MARKER-02", `MARK\"ER-11`, `MARK"ER-11`, "TUFSS0VSLTAy"} {
			if strings.Contains(line, m) {
				t.Fatalf("line %d holds %s: %s", i, m, line)
			}
		}
		if !strings.Contains(plainLines[i], "MARK") && line != plainLines[i] {
			t.Fatalf("a line without a secret changed\n agent: %s\n plain: %s", line, plainLines[i])
		}
	}
}

// linesWithoutTime splits a log into lines and blanks the time of each, the
// one field two loggers cannot share.
func linesWithoutTime(t *testing.T, out string) []string {
	t.Helper()
	var lines []string
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		start := strings.Index(line, `"ts":"`)
		if start < 0 {
			t.Fatalf("a line without a time: %s", line)
		}
		end := strings.Index(line[start+6:], `"`)
		lines = append(lines, line[:start+6]+line[start+6+end:])
	}
	return lines
}
