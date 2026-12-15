package cli

// TPF-383 (child 1), strict image mode: the setting and its stop (T-5200,
// T-5201), the install step with the check as Helm's post-renderer (T-5203
// to T-5211, T-5216, T-5218), the Argo CD refusal (T-5212) and the agent's own
// release (T-5247 to T-5250). The tests of whole passes are in
// strict_pass_test.go.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// checkDirs counts the calls of makeCheckDir and keeps the paths it gave.
type checkDirs struct {
	paths []string
}

func (c *checkDirs) calls() int { return len(c.paths) }

// countCheckDirs points makeCheckDir at a function that makes the directory
// under the test's temporary directory and counts its calls.
func countCheckDirs(t *testing.T) *checkDirs {
	t.Helper()
	c := &checkDirs{}
	base := t.TempDir()
	orig := makeCheckDir
	makeCheckDir = func() (string, error) {
		dir, err := os.MkdirTemp(base, "check-")
		if err == nil {
			c.paths = append(c.paths, dir)
		}
		return dir, err
	}
	t.Cleanup(func() { makeCheckDir = orig })
	return c
}

// withStrictImages turns the mode on for one test, with the hub address uri
// and a hub key made of example texts, and counts the check directories.
func withStrictImages(t *testing.T, uri string) *checkDirs {
	t.Helper()
	origMode, origURI := strictImages, hubURI
	strictImages, hubURI = strictOn, uri
	t.Cleanup(func() { strictImages, hubURI = origMode, origURI })
	withHubKey(t)
	if hubKeyID.IsEmpty() || hubKey.IsEmpty() {
		t.Setenv("REARM_APIKEYID", "example-key-id")
		t.Setenv("REARM_APIKEY", "example-key")
		readHubKey()
	}
	return countCheckDirs(t)
}

// isStrictUpgrade tells whether a recorded command is a strict install: helm
// upgrade with the check as post-renderer.
func isStrictUpgrade(c rec) bool {
	if c.Program != HelmApp {
		return false
	}
	for _, a := range c.Args {
		if a == "--post-renderer="+checkPlugin {
			return true
		}
	}
	return false
}

// resultPathOf is the result path the install command names, or none.
func resultPathOf(args []string) string {
	for _, a := range args {
		if p, ok := strings.CutPrefix(a, "--post-renderer-args=--resultfile="); ok {
			return p
		}
	}
	return ""
}

const hex64a = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// resultText is a result as the check writes it: PASS with the changes of
// edit applied to its fields.
func resultText(edit func(m map[string]any)) string {
	m := map[string]any{
		"formatVersion": 1, "kind": "IMAGE_CHECK", "result": "PASSED", "listSource": "KEY_INSTANCE",
		"inputBytes": 10, "inputSha256": hex64a, "documents": 2, "images": 2,
		"containersWithoutImage": 0, "patternsNotChecked": 0, "obomEntries": 3, "obomEntriesUnusable": 0,
		"failed": 0, "failuresListed": 0, "failures": []any{},
	}
	if edit != nil {
		edit(m)
	}
	data, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return string(data)
}

// checkPassText is PASS.
var checkPassText = resultText(nil)

// failure is one failure of a result.
func failure(reason, kind, name, container, image string) map[string]any {
	return map[string]any{"reason": reason, "objectKind": kind, "objectName": name, "container": container, "image": image}
}

// checkFailText is FAIL(x): PASS with result FAILED, failed and failuresListed
// set, and the failures x.
func checkFailText(failed int, failures ...map[string]any) string {
	return resultText(func(m map[string]any) {
		m["result"] = "FAILED"
		m["failed"] = failed
		m["failuresListed"] = len(failures)
		m["failures"] = failures
	})
}

var oneCheckFailure = checkFailText(1, failure("NOT_IN_OBOM", "Deployment", "web", "app", "docker.io/library/nginx:1.27"))

// exitWith is a program that ended with the status.
func exitWith(status int, stdout string) (runResult, error) {
	if status == 0 {
		return runResult{Stdout: stdout}, nil
	}
	return runResult{Stdout: stdout, Stderr: "Error: exit " + fmt.Sprint(status), ExitCode: status}, fmt.Errorf("exit status %d", status)
}

// strictRig answers the commands of one strict install.
type strictRig struct {
	crds        string // what helm show crds prints
	crdsFails   bool
	plainStatus int    // the plain form's exit status
	plainOut    string // the plain form's stdout
	status      int    // the install command's exit status
	result      *string
	nsListing   string // the listing of kubectl get ns
}

func textOf(s string) *string { return &s }

func (s *strictRig) answer(c command, _ int) (runResult, error) {
	switch {
	case c.program == KubectlApp && c.args[0] == "get":
		return runResult{Stdout: s.nsListing}, nil
	case c.program == HelmApp && c.args[0] == "show":
		if s.crdsFails {
			return failWith("", "Error: chart not readable")
		}
		return runResult{Stdout: s.crds}, nil
	case c.program == RearmCliApp && len(c.args) > 1 && c.args[1] == "checkimages":
		return exitWith(s.plainStatus, s.plainOut)
	case c.program == HelmApp && c.args[0] == "upgrade":
		if path := resultPathOf(c.args); path != "" && s.result != nil {
			if err := os.WriteFile(path, []byte(*s.result), 0600); err != nil {
				panic(err)
			}
		}
		return exitWith(s.status, "")
	}
	return runResult{}, nil
}

// strictUpgradeOf is the install command of a strict install of the golden
// deployment's shape: upgradeOf with the post-renderer arguments before "--".
func strictUpgradeOf(dir, ns, chart, resultPath, uri string, set bool) rec {
	args := []string{"upgrade", "--install", "--namespace=" + ns, "--values=" + dir + InstallValues}
	if set {
		args = append(args, "--set=strictImages=true")
	}
	args = append(args, "--post-renderer=rearm-checkimages",
		"--post-renderer-args=--namespace="+ns,
		"--post-renderer-args=--resultfile="+resultPath,
		"--post-renderer-args=--uri="+uri,
		"--", chart, dir+chart)
	return cmdOf(HelmApp, args...)
}

const exampleHub = "https://hub.example.com"

// checkErrorKind is the kind of a CheckError, or 0.
func checkErrorKind(err error) CheckErrorKind {
	var ce *CheckError
	if errors.As(err, &ce) {
		return ce.Kind
	}
	return 0
}

// T-5200
func TestTheStrictSettingIsTrueOrFalseAndNothingElse(t *testing.T) {
	for _, off := range []string{"", "false", "FALSE", "False"} {
		if m, err := parseStrictImages(off); m != strictOff || err != nil {
			t.Errorf("%q: %v %v", off, m, err)
		}
	}
	for _, on := range []string{"true", "TRUE", "True"} {
		if m, err := parseStrictImages(on); m != strictOn || err != nil {
			t.Errorf("%q: %v %v", on, m, err)
		}
	}
	for _, bad := range []string{"yes", "on", "1", "0", "no", "tru", " true", "true ", "true\n"} {
		m, err := parseStrictImages(bad)
		if err == nil || err.Error() != "STRICT_IMAGES must be true or false" || m != strictOff {
			t.Errorf("%q: %v %v", bad, m, err)
		}
	}
}

// startWithStrictImages starts this test binary, running no test, with the
// value for STRICT_IMAGES (nil: unset), and gives its exit code and stderr.
func startWithStrictImages(t *testing.T, value *string) (int, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "STRICT_IMAGES=") && !strings.HasPrefix(e, helperModeEnv+"=") && !strings.HasPrefix(e, "MODE=") {
			env = append(env, e)
		}
	}
	if value != nil {
		env = append(env, "STRICT_IMAGES="+*value)
	}
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return 0, stderr.String()
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), stderr.String()
	}
	t.Fatal(err)
	return -1, ""
}

func linesWith(text string, parts ...string) int {
	n := 0
	for _, line := range strings.Split(text, "\n") {
		all := line != ""
		for _, p := range parts {
			all = all && strings.Contains(line, p)
		}
		if all {
			n++
		}
	}
	return n
}

// T-5201
func TestAStrictSettingThatIsNeitherTrueNorFalseStopsTheStart(t *testing.T) {
	code, stderr := startWithStrictImages(t, textOf("MARKER-STRICT-TEXT"))
	if code != 1 {
		t.Errorf("exit %d: %.400s", code, stderr)
	}
	if n := linesWith(stderr, "rearm-cd cannot start", "STRICT_IMAGES must be true or false"); n != 1 {
		t.Errorf("%d stop lines: %.400s", n, stderr)
	}
	if strings.Contains(stderr, "MARKER-STRICT-TEXT") {
		t.Errorf("the value is written: %.400s", stderr)
	}
	for _, c := range []struct {
		value *string
		on    bool
	}{{nil, false}, {textOf(""), false}, {textOf("false"), false}, {textOf("true"), true}} {
		code, stderr := startWithStrictImages(t, c.value)
		if code != 0 {
			t.Errorf("%v: exit %d: %.400s", c.value, code, stderr)
		}
		// One line per start of the agent: run as root, the test binary
		// starts itself once more as an ordinary user, and both start lines
		// are in stderr.
		starts := linesWith(stderr, `"Running ReARM CD in STANDALONE mode."`)
		want := 0
		if c.on {
			want = starts
		}
		if n := linesWith(stderr, `"strict image mode is on"`); starts < 1 || n != want {
			t.Errorf("%v: %d lines strict image mode is on, %d starts: %.400s", c.value, n, starts, stderr)
		}
	}
}

// T-5203 (a)
func TestWithTheModeOffTheInstallIsTodays(t *testing.T) {
	withAgentState(t)
	dirs := countCheckDirs(t)
	r := record(t, (&strictRig{}).answer)
	if err := InstallHelmChart(goldenDir, goldenDeployment()); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r,
		cmdOf(KubectlApp, "get", "ns", "--", goldenNs),
		cmdOf(KubectlApp, "create", "ns", goldenNs),
		upgradeOf(goldenNs, goldenChart, false))
	assertNoStrictCommand(t, r.cmds)
	if dirs.calls() != 0 {
		t.Errorf("makeCheckDir called %d times", dirs.calls())
	}
}

// assertNoStrictCommand fails on a post-renderer argument, a helm show or a
// devops checkimages.
func assertNoStrictCommand(t *testing.T, cmds []rec) {
	t.Helper()
	for _, c := range cmds {
		for _, a := range c.Args {
			if strings.HasPrefix(a, "--post-renderer") {
				t.Errorf("a post-renderer argument in %v", c)
			}
		}
		if (c.Program == HelmApp && c.Args[0] == "show") || (c.Program == RearmCliApp && len(c.Args) > 1 && c.Args[1] == "checkimages") {
			t.Errorf("a command of the check: %v", c)
		}
	}
}

// T-5204
func TestAStrictInstallChecksTheCrdsThenRunsTheCheckAsPostRenderer(t *testing.T) {
	withAgentState(t)
	dirs := withStrictImages(t, exampleHub)
	r := record(t, (&strictRig{result: textOf(checkPassText)}).answer)
	if err := InstallHelmChart(goldenDir, goldenDeployment()); err != nil {
		t.Fatal(err)
	}
	if dirs.calls() != 1 {
		t.Fatalf("makeCheckDir called %d times", dirs.calls())
	}
	assertCommands(t, r,
		cmdOf(HelmApp, "show", "crds", "workspace/ns-a---shop/shop"),
		cmdOf(KubectlApp, "get", "ns", "--", goldenNs),
		cmdOf(KubectlApp, "create", "ns", goldenNs),
		strictUpgradeOf(goldenDir, goldenNs, goldenChart, dirs.paths[0]+"/result.json", exampleHub, false))
	for _, c := range r.cmds {
		for _, a := range c.Args {
			for _, refused := range []string{"--skip-crds", "--rollback-on-failure", "--atomic", "--dry-run"} {
				if strings.HasPrefix(a, refused) {
					t.Errorf("%s in %v", a, c)
				}
			}
		}
	}
}

// T-5205
func TestTheHubKeyReachesTheStrictInstallByItsTwoVariablesOnly(t *testing.T) {
	withAgentState(t)
	withHubKey(t)
	t.Setenv("REARM_APIKEYID", "MARKER-ID-5205")
	t.Setenv("REARM_APIKEY", "MARKER-KEY-5205")
	readHubKey()
	dirs := withStrictImages(t, exampleHub)
	logs := observeLog(t)
	r := record(t, (&strictRig{result: textOf(checkPassText)}).answer)
	if err := InstallHelmChart(goldenDir, goldenDeployment()); err != nil {
		t.Fatal(err)
	}
	_ = dirs
	var upgrade rec
	for _, c := range r.cmds {
		if isStrictUpgrade(c) {
			upgrade = c
		}
		if c.Program == HelmApp && c.Args[0] == "show" && len(c.SecretEnvs) != 0 {
			t.Errorf("helm show crds has secret variables %v", c.SecretEnvs)
		}
		for _, a := range c.Args {
			if strings.Contains(a, "MARKER-") {
				t.Errorf("a marker in the argument %q", a)
			}
		}
	}
	if !reflect.DeepEqual(upgrade.SecretEnvs, []string{"REARM_APIKEYID", "REARM_APIKEY"}) {
		t.Fatalf("the upgrade's secret variables: %v", upgrade.SecretEnvs)
	}
	id, _ := lookupEnv(upgrade.Env, "REARM_APIKEYID")
	key, _ := lookupEnv(upgrade.Env, "REARM_APIKEY")
	if id != "MARKER-ID-5205" || key != "MARKER-KEY-5205" {
		t.Errorf("the upgrade's variables hold %q %q", id, key)
	}
	for _, e := range logs.All() {
		if strings.Contains(fmt.Sprint(e.Message, e.Context), "MARKER-") {
			t.Errorf("a marker in the log line %s", e.Message)
		}
	}
	if len(logHolding(logs, "<variable REARM_APIKEY not shown>")) != 1 {
		t.Errorf("no logged install line names the key's variable")
	}

	strictImages = strictOff
	r.reset()
	if err := InstallHelmChart(goldenDir, goldenDeployment()); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.cmds {
		if len(c.SecretEnvs) != 0 {
			t.Errorf("with the mode off %v has secret variables %v", c, c.SecretEnvs)
		}
	}
}

// bigCheckPass is a file of 1048577 bytes that begins with PASS.
var bigCheckPass = checkPassText + strings.Repeat(" ", 1048577-len(checkPassText))

// noResultTexts are the contents of rows (e) and (f) of T-5206.
var noResultTexts = map[string]string{
	"empty":                  "",
	"brace":                  "{",
	"array":                  "[]",
	"two objects":            checkPassText + checkPassText,
	"1048577 bytes":          bigCheckPass,
	"kind OTHER":             resultText(func(m map[string]any) { m["kind"] = "OTHER" }),
	"formatVersion 2":        resultText(func(m map[string]any) { m["formatVersion"] = 2 }),
	"listSource tag source":  resultText(func(m map[string]any) { m["listSource"] = "TAG_SOURCE_FILE" }),
	"documents 0":            resultText(func(m map[string]any) { m["documents"] = 0 }),
	"failed 1":               resultText(func(m map[string]any) { m["failed"] = 1 }),
	"one entry in failures":  resultText(func(m map[string]any) { m["failures"] = []any{failure("NOT_IN_OBOM", "Pod", "p", "c", "x:1")} }),
	"result MAYBE":           resultText(func(m map[string]any) { m["result"] = "MAYBE" }),
	"FAIL listSource INST":   checkFailTextWith(func(m map[string]any) { m["listSource"] = "INSTANCE" }),
	"FAIL failed 0":          checkFailTextWith(func(m map[string]any) { m["failed"] = 0 }),
	"FAIL formatVersion 2":   checkFailTextWith(func(m map[string]any) { m["formatVersion"] = 2 }),
	"FAIL then text":         oneCheckFailure + "x",
	"PASS with leading text": "x" + checkPassText,
}

func checkFailTextWith(edit func(m map[string]any)) string {
	return resultText(func(m map[string]any) {
		m["result"] = "FAILED"
		m["failed"] = 1
		m["failuresListed"] = 1
		m["failures"] = []any{failure("NOT_IN_OBOM", "Deployment", "web", "app", "docker.io/library/nginx:1.27")}
		edit(m)
	})
}

// verdictRow is one row of the table of 3.6.
type verdictRow struct {
	name   string
	status int
	result *string
	want   CheckErrorKind // 0: no CheckError
	ok     bool           // no error at all
}

func verdictRows() []verdictRow {
	rows := []verdictRow{
		{"(a) 0 PASS", 0, textOf(checkPassText), 0, true},
		{"(b) 1 PASS", 1, textOf(checkPassText), 0, false},
		{"(c) 1 FAIL", 1, textOf(oneCheckFailure), CheckRefused, false},
		{"(d) 1 no file", 1, nil, CheckNotRun, false},
		{"(h) 0 no file", 0, nil, InstalledUnchecked, false},
		{"(i) 0 FAIL", 0, textOf(oneCheckFailure), InstalledUnchecked, false},
	}
	for name, content := range noResultTexts {
		rows = append(rows,
			verdictRow{"(e-g) 1 " + name, 1, textOf(content), CheckNotRun, false},
			verdictRow{"(j) 0 " + name, 0, textOf(content), InstalledUnchecked, false})
	}
	return rows
}

// T-5206
func TestTheVerdictIsReadFromTheResultFileAndHelmsExit(t *testing.T) {
	for _, row := range verdictRows() {
		t.Run(row.name, func(t *testing.T) {
			withAgentState(t)
			withStrictImages(t, exampleHub)
			record(t, (&strictRig{status: row.status, result: row.result}).answer)
			err := InstallHelmChart(goldenDir, goldenDeployment())
			if row.ok != (err == nil) {
				t.Fatalf("error %v", err)
			}
			if got := checkErrorKind(err); got != row.want {
				t.Fatalf("kind %v, want %v (%v)", got, row.want, err)
			}
			if row.name == "(b) 1 PASS" {
				var pe *PhaseError
				if !errors.As(err, &pe) || pe.Phase != PhaseHelmInstall || pe.Detail != "Error: exit 1" {
					t.Fatalf("not today's PhaseError: %#v", err)
				}
			}
		})
	}
}

// T-5207
func TestTheResultDirectoryIsFreshForEachInstallAndGoneAfterIt(t *testing.T) {
	withAgentState(t)
	dirs := withStrictImages(t, exampleHub)
	rows := verdictRows()
	for i, row := range rows {
		record(t, (&strictRig{status: row.status, result: row.result}).answer)
		InstallHelmChart(goldenDir, goldenDeployment())
		if dirs.calls() != i+1 {
			t.Fatalf("%s: makeCheckDir called %d times", row.name, dirs.calls())
		}
		dir := dirs.paths[i]
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Errorf("%s: the directory %s is still there: %v", row.name, dir, err)
		}
		if strings.HasPrefix(dir, "workspace") {
			t.Errorf("%s: the directory is in the workspace: %s", row.name, dir)
		}
	}
	seen := map[string]bool{}
	for _, p := range dirs.paths {
		if seen[p] {
			t.Errorf("the path %s was given twice", p)
		}
		seen[p] = true
	}

	hubURI = ""
	r := record(t, (&strictRig{result: textOf(checkPassText)}).answer)
	err := InstallHelmChart(goldenDir, goldenDeployment())
	if checkErrorKind(err) != CheckNotRun {
		t.Errorf("an empty hub address: %v", err)
	}
	if len(r.cmds) != 0 {
		t.Errorf("commands with an empty hub address: %v", r.cmds)
	}
}

// T-5208
func TestARefusalIsReportedWithTheImagesInParts(t *testing.T) {
	withAgentState(t)
	withStrictImages(t, exampleHub)
	logs := observeLog(t)
	DrainDeployFailures()
	result := checkFailText(3,
		failure("NOT_IN_OBOM", "Deployment", "web", "app", "ghcr.io/external-secrets/external-secrets:v0.9"),
		failure("NO_DIGEST_IN_REFERENCE", "Job", "migrate", "run", "docker.io/library/nginx:1.27"),
		failure("DIGEST_MISMATCH", "Deployment", "api", "api", "registry.example.com:5000/team/api@sha256:"+strings.Repeat("5", 64)))
	result = strings.Replace(result, `"images":2`, `"images":7`, 1)
	record(t, (&strictRig{status: 1, result: textOf(result)}).answer)
	err := InstallHelmChart(goldenDir, goldenDeployment())
	if checkErrorKind(err) != CheckRefused {
		t.Fatalf("%v", err)
	}
	RecordDeployFailure(goldenName, goldenNs, PhaseHelmInstall, err)
	failures := DrainDeployFailures()
	if len(failures) != 1 {
		t.Fatalf("%d failures", len(failures))
	}
	f := failures[0]
	lines := []string{
		"NOT_IN_OBOM Deployment web container app image ghcr.io/external-secrets/external-secrets tag v0.9",
		"NO_DIGEST_IN_REFERENCE Job migrate container run image docker.io/library/nginx tag 1.27",
		"DIGEST_MISMATCH Deployment api container api image registry.example.com:5000/team/api digest sha256 " + strings.Repeat("5", 64),
	}
	wantDetail := "checked text the manifests of this install\n" + strings.Join(lines, "\n")
	wantMessage := "Strict image mode refused this deployment and nothing was installed. Failures 3, images read 7." +
		" Register each image on ReARM with its digest, or make the chart write the image with its digest."
	if f.Phase != PhaseHelmInstall || f.FailureClass != ClassUnknown || f.Message != wantMessage || f.Detail != wantDetail {
		t.Fatalf("the failure: %#v", f)
	}
	if strings.ContainsAny(f.Message, ":=") || strings.Contains(f.Detail, "=") || strings.Count(f.Detail, ":") != 1 {
		t.Errorf("a colon or an equals sign: %q %q", f.Message, f.Detail)
	}
	held := logHolding(logs, "image check refused")
	if len(held) != 1 {
		t.Fatalf("%d lines image check refused", len(held))
	}
	if got := fmt.Sprint(held[0].ContextMap()["failures"]); got != strings.Join(lines, "\n") {
		t.Errorf("the log's failures: %q", got)
	}
}

// T-5209
func TestTheTextsOfAResultAreUntrusted(t *testing.T) {
	withAgentState(t)
	withStrictImages(t, exampleHub)
	logs := observeLog(t)
	DrainDeployFailures()
	var many []map[string]any
	many = append(many, failure("X Y", "Deployment", "web", strings.Repeat("c", 5000),
		"evil\nimage\x1b"+strings.Repeat("i", 5000)))
	for i := 1; i < 100; i++ {
		many = append(many, failure("NOT_IN_OBOM", "Deployment", fmt.Sprint("d", i), "app", "example/app:1"))
	}
	record(t, (&strictRig{status: 1, result: textOf(checkFailText(5000, many...))}).answer)
	err := InstallHelmChart(goldenDir, goldenDeployment())
	RecordDeployFailure(goldenName, goldenNs, PhaseHelmInstall, err)
	f := DrainDeployFailures()[0]
	if len(f.Detail) > 4096 {
		t.Errorf("a detail of %d bytes", len(f.Detail))
	}
	lines := strings.Split(f.Detail, "\n")
	if len(lines) != 10 || lines[9] != "and 4992 more" {
		t.Fatalf("the detail's lines: %d, last %q", len(lines), lines[len(lines)-1])
	}
	for _, line := range lines {
		if len(line) > 400 {
			t.Errorf("a line of %d bytes", len(line))
		}
	}
	if !strings.HasPrefix(lines[1], "OTHER Deployment web container ") {
		t.Errorf("the odd reason: %.60q", lines[1])
	}
	printable := func(what, s string, lineFeeds bool) {
		for i := 0; i < len(s); i++ {
			if (s[i] < 0x20 && !(lineFeeds && s[i] == '\n')) || s[i] > 0x7e {
				t.Errorf("%s holds the byte %#x", what, s[i])
				return
			}
		}
	}
	printable("the message", f.Message, false)
	printable("the detail", f.Detail, true)
	for _, e := range logHolding(logs, "image check refused") {
		printable("the log", fmt.Sprint(e.Message, e.ContextMap()), true)
	}
}

// T-5210
func TestAPassLogsTheCountsThatDoNotRefuse(t *testing.T) {
	withAgentState(t)
	withStrictImages(t, exampleHub)
	logs := observeLog(t)
	result := resultText(func(m map[string]any) {
		m["containersWithoutImage"] = 2
		m["patternsNotChecked"] = 3
	})
	record(t, (&strictRig{result: textOf(result)}).answer)
	if err := InstallHelmChart(goldenDir, goldenDeployment()); err != nil {
		t.Fatal(err)
	}
	held := logHolding(logs, "image check passed")
	if len(held) != 1 {
		t.Fatalf("%d lines image check passed", len(held))
	}
	m := held[0].ContextMap()
	if fmt.Sprint(m["containersWithoutImage"]) != "2" || fmt.Sprint(m["patternsNotChecked"]) != "3" {
		t.Errorf("the line's fields: %v", m)
	}
}

// T-5211
func TestTheCrdsFilesAreCheckedBeforeTheInstall(t *testing.T) {
	crds := "---\nkind: CustomResourceDefinition\n---\nkind: Pod\n"
	plainOf := func(c rec) bool { return c.Program == RearmCliApp && len(c.Args) > 1 && c.Args[1] == "checkimages" }
	cases := []struct {
		name string
		rig  strictRig
		want CheckErrorKind
		ok   bool
	}{
		{"(a) blanks", strictRig{crds: " \n\t\n"}, 0, true},
		{"(b) pass", strictRig{crds: crds, plainOut: checkPassText}, 0, true},
		{"(c) refusal", strictRig{crds: crds, plainStatus: 3, plainOut: oneCheckFailure}, CheckRefused, false},
		{"(d) nothing", strictRig{crds: crds}, CheckNotRun, false},
		{"(d) brace", strictRig{crds: crds, plainOut: "{"}, CheckNotRun, false},
		{"(d) tag source", strictRig{crds: crds, plainOut: resultText(func(m map[string]any) { m["listSource"] = "TAG_SOURCE_FILE" })}, CheckNotRun, false},
		{"(d) documents 0", strictRig{crds: crds, plainOut: resultText(func(m map[string]any) { m["documents"] = 0 })}, CheckNotRun, false},
		{"(e) status 1", strictRig{crds: crds, plainStatus: 1, plainOut: "Error: the hub did not answer"}, CheckNotRun, false},
		{"(e) status 3 no result", strictRig{crds: crds, plainStatus: 3, plainOut: "x"}, CheckNotRun, false},
		{"(e) status 1 with FAIL", strictRig{crds: crds, plainStatus: 1, plainOut: oneCheckFailure}, CheckNotRun, false},
		{"(f) show fails", strictRig{crdsFails: true}, CheckNotRun, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withAgentState(t)
			withStrictImages(t, exampleHub)
			DrainDeployFailures()
			rig := c.rig
			rig.result = textOf(checkPassText)
			r := record(t, rig.answer)
			err := InstallHelmChart(goldenDir, goldenDeployment())
			if c.ok != (err == nil) || checkErrorKind(err) != c.want {
				t.Fatalf("%v", err)
			}
			var plain []rec
			for _, cmd := range r.cmds {
				if plainOf(cmd) {
					plain = append(plain, cmd)
				}
			}
			switch c.name {
			case "(a) blanks":
				if len(plain) != 0 {
					t.Errorf("the plain form ran: %v", plain)
				}
			case "(b) pass":
				if len(plain) != 1 || !reflect.DeepEqual(plain[0].Args, []string{"devops", "checkimages", "--rendered=-", "--format=json", "--namespace=ns-a"}) || string(plain[0].Stdin) != crds {
					t.Errorf("the plain form: %v", plain)
				}
			}
			if c.ok {
				if !isStrictUpgrade(r.cmds[len(r.cmds)-1]) {
					t.Errorf("no install followed: %v", r.cmds)
				}
				return
			}
			for _, cmd := range r.cmds {
				if cmd.Program == KubectlApp || (cmd.Program == HelmApp && cmd.Args[0] == "upgrade") {
					t.Errorf("%v after a crds step that did not pass", cmd)
				}
			}
			if c.want == CheckRefused {
				RecordDeployFailure(goldenName, goldenNs, PhaseHelmInstall, err)
				f := DrainDeployFailures()[0]
				if first, _, _ := strings.Cut(f.Detail, "\n"); first != "checked text the crds directory of the chart" {
					t.Errorf("the detail's first line: %q", first)
				}
			}
		})
	}
}

// T-5212 (F)
func TestInAnArgoModeNothingIsWrittenWhileTheModeIsOn(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(goldenDir, 0700); err != nil {
		t.Fatal(err)
	}
	argoInfo = ArgoInfo{IsArgoEnabled: true, ArgoNamespace: "argocd"}
	dirs := withStrictImages(t, exampleHub)
	r := record(t, nil)
	err := InstallApplication(goldenDir, goldenDeployment())
	if checkErrorKind(err) != ModeNotSupported {
		t.Fatalf("%v", err)
	}
	if len(r.cmds) != 0 || dirs.calls() != 0 {
		t.Errorf("commands %v, directories %d", r.cmds, dirs.calls())
	}
	if _, err := os.Lstat(goldenDir + ArgoApplicationManifest); !os.IsNotExist(err) {
		t.Errorf("an Application file: %v", err)
	}
	DrainDeployFailures()
	RecordDeployFailure(goldenName, goldenNs, PhaseHelmInstall, err)
	f := DrainDeployFailures()[0]
	want := "Strict image mode is on and its image check is not available in an Argo CD mode." +
		" No Application was written, so this deployment is not installed or updated while strictImages is true." +
		" Set strictImages to false, or run the agent in mode STANDALONE."
	if f.Message != want || f.Phase != PhaseHelmInstall || f.FailureClass != ClassUnknown || f.Detail != "" {
		t.Errorf("%#v", f)
	}
}

// T-5216
func TestADryRunStartsNothingAndChecksNothing(t *testing.T) {
	withAgentState(t)
	dirs := withStrictImages(t, exampleHub)
	DryRun = true
	logs := observeLog(t)
	r := record(t, (&strictRig{result: textOf(checkPassText)}).answer)
	if err := InstallHelmChart(goldenDir, goldenDeployment()); err != nil {
		t.Fatal(err)
	}
	if len(r.cmds) != 0 {
		t.Errorf("commands in a dry run: %v", r.cmds)
	}
	var dry []string
	for _, e := range logHolding(logs, "DRY_RUN") {
		dry = append(dry, e.Message)
	}
	if len(dry) != 1 || !strings.Contains(dry[0], "--post-renderer=rearm-checkimages") || !strings.Contains(dry[0], "<variable REARM_APIKEY not shown>") {
		t.Errorf("the dry-run lines: %q", dry)
	}
	if dirs.calls() != 1 {
		t.Fatalf("makeCheckDir called %d times", dirs.calls())
	}
	if _, err := os.Lstat(dirs.paths[0]); !os.IsNotExist(err) {
		t.Errorf("the directory is still there: %v", err)
	}
}

// T-5218
func TestTheHubAddressStaysOneArgument(t *testing.T) {
	withAgentState(t)
	withStrictImages(t, exampleHub)
	r := record(t, (&strictRig{result: textOf(checkPassText)}).answer)
	InstallHelmChart(goldenDir, goldenDeployment())
	want := len(r.cmds[len(r.cmds)-1].Args)
	forShapes(t, func(t *testing.T, s string) {
		hubURI = s
		r := record(t, (&strictRig{result: textOf(checkPassText)}).answer)
		InstallHelmChart(goldenDir, goldenDeployment())
		upgrade := r.cmds[len(r.cmds)-1]
		n := 0
		for _, a := range upgrade.Args {
			if strings.HasPrefix(a, "--post-renderer-args=--uri=") {
				n++
				if a != "--post-renderer-args=--uri="+s {
					t.Errorf("%q", a)
				}
			}
		}
		if n != 1 || len(upgrade.Args) != want {
			t.Errorf("%d address arguments, %d arguments: %q", n, len(upgrade.Args), upgrade.Args)
		}
	})
}

// ownDeployment is a deployment in the namespace ns with the chart part
// chart, whose product is named Other Product, so that its derived name is
// not the one of the agent's own entry.
func ownDeployment(ns, chart string) *RearmDeployment {
	return uncheckedDeployment(ns+"---other-product", ns, "Other Product", "registry.example.com/charts/"+chart, goldenVersion, goldenValues, goldenAppVer)
}

// writeOwnValues writes the chart's values file of the deployment, and its
// install-values.yaml, under the test's workspace.
func writeOwnValues(t *testing.T, rd *RearmDeployment, chartValues, installValues string) {
	t.Helper()
	dir := rd.Name.Dir() + rd.ArtUri.Part().String()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir+"/values.yaml", chartValues)
	writeFile(t, rd.Name.Dir()+InstallValues, installValues)
}

const ownValuesWithLine = "mode: STANDALONE\nstrictImages: false\nstorageSize: 1G\n"

// T-5247
func TestTheOwnReleaseKeepsTheModeWhateverTheValuesSay(t *testing.T) {
	for _, installValues := range []string{"strictImages: false\n", "", "strictImages: true\n", "strictImages: \"off\"\n"} {
		t.Run(fmt.Sprintf("%q", installValues), func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			rd := ownDeployment(goldenAgentNs, "rearm-cd")
			writeOwnValues(t, rd, ownValuesWithLine, installValues)
			dirs := withStrictImages(t, exampleHub)
			logs := observeLog(t)
			r := record(t, (&strictRig{result: textOf(checkPassText)}).answer)
			if err := InstallHelmChart(rd.Name.Dir(), rd); err != nil {
				t.Fatal(err)
			}
			dir := rd.Name.Dir()
			assertCommands(t, r,
				cmdOf(HelmApp, "show", "crds", dir+"rearm-cd"),
				cmdOf(KubectlApp, "get", "ns", "--", goldenAgentNs),
				cmdOf(KubectlApp, "create", "ns", goldenAgentNs),
				strictUpgradeOf(dir, goldenAgentNs, "rearm-cd", dirs.paths[0]+"/result.json", exampleHub, true))
			for _, c := range r.cmds {
				for _, a := range c.Args {
					if strings.HasPrefix(a, "--set") && a != "--set=strictImages=true" {
						t.Errorf("%q", a)
					}
				}
			}
			if len(logHolding(logs, "strict image mode is kept on for the own release")) != 1 {
				t.Error("no line strict image mode is kept on for the own release")
			}
		})
	}
}

// ownChartTurns are the values files of the agent's own chart that do not
// declare the value (T-5248).
var ownChartTurns = []struct {
	name  string
	write func(t *testing.T, chartDir string)
}{
	{"(a) without the line", func(t *testing.T, d string) { writeFile(t, d+"/values.yaml", "mode: STANDALONE\n") }},
	{"(b) missing", func(t *testing.T, d string) {}},
	{"(c) near misses", func(t *testing.T, d string) {
		writeFile(t, d+"/values.yaml", "  strictImages: true\n# strictImages: true\nstrictImagesOn: true\nstrictimages: true\n")
	}},
	{"(d) too large", func(t *testing.T, d string) {
		writeFile(t, d+"/values.yaml", strings.Repeat("#"+strings.Repeat("x", 1023)+"\n", 1024)+"#\nstrictImages: false\n")
	}},
	{"(e) a link", func(t *testing.T, d string) {
		writeFile(t, d+"/../beside.yaml", "strictImages: false\n")
		if err := os.Symlink("../beside.yaml", d+"/values.yaml"); err != nil {
			t.Fatal(err)
		}
	}},
}

// T-5248 (F)
func TestTheOwnChartWithoutTheValueIsRefusedBeforeAnyCommand(t *testing.T) {
	for _, turn := range ownChartTurns {
		for _, dry := range []bool{false, true} {
			t.Run(fmt.Sprint(turn.name, " dry run ", dry), func(t *testing.T) {
				withAgentState(t)
				t.Chdir(t.TempDir())
				rd := ownDeployment(goldenAgentNs, "rearm-cd")
				chartDir := rd.Name.Dir() + "rearm-cd"
				if err := os.MkdirAll(chartDir, 0700); err != nil {
					t.Fatal(err)
				}
				writeFile(t, rd.Name.Dir()+InstallValues, "strictImages: true\n")
				turn.write(t, chartDir)
				dirs := withStrictImages(t, exampleHub)
				DryRun = dry
				logs := observeLog(t)
				DrainDeployFailures()
				r := record(t, (&strictRig{result: textOf(checkPassText)}).answer)
				err := InstallHelmChart(rd.Name.Dir(), rd)
				if checkErrorKind(err) != OwnChartWithoutMode {
					t.Fatalf("%v", err)
				}
				if len(r.cmds) != 0 || len(logHolding(logs, "DRY_RUN")) != 0 || dirs.calls() != 0 {
					t.Errorf("commands %v, dry-run lines %d, directories %d", r.cmds, len(logHolding(logs, "DRY_RUN")), dirs.calls())
				}
				if len(logHolding(logs, "own chart has no strictImages value, install refused")) != 1 {
					t.Error("no warning line")
				}
				RecordDeployFailure(rd.Name.String(), goldenAgentNs, PhaseHelmInstall, err)
				f := DrainDeployFailures()
				if len(f) != 1 || f[0].Phase != PhaseHelmInstall || f[0].FailureClass != ClassUnknown || f[0].Detail != "" ||
					f[0].Message != ownChartWithoutModeMessage || strings.ContainsAny(f[0].Message, ":=") {
					t.Errorf("%#v", f)
				}
			})
		}
	}
}

// T-5249
func TestTheOwnReleaseIsBothTextsEachAsAWhole(t *testing.T) {
	for _, c := range []struct{ name, ns, chart string }{
		{"(a)", goldenAgentNs, "rearm-cd-app"},
		{"(b)", goldenAgentNs, "rearm"},
		{"(c)", goldenAgentNs + "-2", "rearm-cd"},
		{"(d)", goldenNs, "rearm-cd"},
	} {
		t.Run(c.name, func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			rd := ownDeployment(c.ns, c.chart)
			writeOwnValues(t, rd, "mode: STANDALONE\n", "")
			dirs := withStrictImages(t, exampleHub)
			r := record(t, (&strictRig{result: textOf(checkPassText)}).answer)
			if err := InstallHelmChart(rd.Name.Dir(), rd); err != nil {
				t.Fatal(err)
			}
			dir := rd.Name.Dir()
			assertCommands(t, r,
				cmdOf(HelmApp, "show", "crds", dir+c.chart),
				cmdOf(KubectlApp, "get", "ns", "--", c.ns),
				cmdOf(KubectlApp, "create", "ns", c.ns),
				strictUpgradeOf(dir, c.ns, c.chart, dirs.paths[0]+"/result.json", exampleHub, false))
		})
	}
	t.Run("(e)", func(t *testing.T) {
		withAgentState(t)
		RearmCdNamespace = "tools"
		t.Chdir(t.TempDir())
		rd := ownDeployment("tools", "rearm-cd")
		writeOwnValues(t, rd, ownValuesWithLine, "")
		dirs := withStrictImages(t, exampleHub)
		r := record(t, (&strictRig{result: textOf(checkPassText)}).answer)
		if err := InstallHelmChart(rd.Name.Dir(), rd); err != nil {
			t.Fatal(err)
		}
		if got, want := r.lists()[3], strictUpgradeOf(rd.Name.Dir(), "tools", "rearm-cd", dirs.paths[0]+"/result.json", exampleHub, true); !reflect.DeepEqual(got, want) {
			t.Errorf("\n got %v\nwant %v", got, want)
		}
	})
}

// T-5250 (F)
func TestWithTheModeOffTheOwnInstallIsTodays(t *testing.T) {
	for _, values := range []string{"mode: STANDALONE\n", ownValuesWithLine} {
		t.Run(fmt.Sprintf("%q", values), func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			rd := ownDeployment(goldenAgentNs, "rearm-cd")
			writeOwnValues(t, rd, values, "strictImages: false\n")
			r := record(t, (&strictRig{}).answer)
			if err := InstallHelmChart(rd.Name.Dir(), rd); err != nil {
				t.Fatal(err)
			}
			dir := rd.Name.Dir()
			assertCommands(t, r,
				cmdOf(KubectlApp, "get", "ns", "--", goldenAgentNs),
				cmdOf(KubectlApp, "create", "ns", goldenAgentNs),
				cmdOf(HelmApp, "upgrade", "--install", "--namespace="+goldenAgentNs, "--values="+dir+InstallValues, "--", "rearm-cd", dir+"rearm-cd"))
			for _, c := range r.cmds {
				for _, a := range c.Args {
					if strings.HasPrefix(a, "--set") || strings.HasPrefix(a, "--post-renderer") {
						t.Errorf("%q", a)
					}
				}
			}
		})
	}
}

// The parts of an image, by text alone.
func TestAnImageIsCutAtTheFirstAtAndTheLastColonAfterTheLastSlash(t *testing.T) {
	for _, c := range []struct{ image, name, tag, digest string }{
		{"nginx", "nginx", "", ""},
		{"nginx:1.27", "nginx", "1.27", ""},
		{"registry.example.com:5000/team/api", "registry.example.com:5000/team/api", "", ""},
		{"registry.example.com:5000/team/api:v1@sha256:ab", "registry.example.com:5000/team/api", "v1", "sha256:ab"},
		{"a/b@sha256:c@d", "a/b", "", "sha256:c@d"},
	} {
		name, tag, digest := imageInParts(c.image)
		if name != c.name || tag != c.tag || digest != c.digest {
			t.Errorf("%q: %q %q %q", c.image, name, tag, digest)
		}
	}
}
