package cli

// Shared rigs for the tests of the runner and its call sites:
//   - a helper process: the test binary started again, which prints its
//     arguments, copies its input, writes to stderr, exits or sleeps as told;
//   - a recorder that stands in for execCommand and starts nothing;
//   - a log observer that stands in for sugar.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// helperModeEnv selects what the helper process does; unset, the test binary
// runs the tests. The helper's variables are outside the families the runner
// withholds (REARM_, AWS_), so every program the runner starts gets them.
const helperModeEnv = "CD_RUN_HELPER"

func TestMain(m *testing.M) {
	if mode := os.Getenv(helperModeEnv); mode != "" {
		os.Exit(helperMain(mode))
	}
	code := m.Run()
	if os.Geteuid() == 0 {
		// The tests that need a permission to be obeyed skipped above.
		if userCode := runAsOrdinaryUser(); code == 0 {
			code = userCode
		}
	}
	os.Exit(code)
}

// helperEnvReport is what the helper prints in the mode env.
type helperEnvReport struct {
	Env   []string `json:"env"`
	Stdin string   `json:"stdin"`
}

type helperReport struct {
	Args          []string `json:"args"`
	Dir           string   `json:"dir"`
	Marker        string   `json:"marker"`
	KubectlKuberc string   `json:"kubectlKuberc"`
}

func helperMain(mode string) int {
	switch mode {
	case "args":
		dir, _ := os.Getwd()
		out, _ := json.Marshal(helperReport{
			Args:          os.Args[1:],
			Dir:           dir,
			Marker:        os.Getenv("CD_RUN_MARKER"),
			KubectlKuberc: os.Getenv("KUBECTL_KUBERC"),
		})
		os.Stdout.Write(out)
		return 0
	case "outerr":
		os.Stdout.WriteString("out")
		os.Stderr.WriteString("err")
		code, _ := strconv.Atoi(os.Getenv("CD_RUN_EXIT"))
		return code
	case "print":
		// The text of CD_RUN_PRINT on both streams, then the status CD_RUN_EXIT.
		os.Stdout.WriteString(os.Getenv("CD_RUN_PRINT"))
		os.Stderr.WriteString(os.Getenv("CD_RUN_PRINT"))
		code, _ := strconv.Atoi(os.Getenv("CD_RUN_EXIT"))
		return code
	case "env":
		// The names and values of the environment, and what was read from stdin.
		data, _ := io.ReadAll(os.Stdin)
		out, _ := json.Marshal(helperEnvReport{Env: os.Environ(), Stdin: string(data)})
		os.Stdout.Write(out)
		return 0
	case "stdin":
		data, _ := io.ReadAll(os.Stdin)
		os.Stdout.Write(data)
		return 0
	case "sleep":
		time.Sleep(30 * time.Second)
		return 0
	case "child":
		// A child of its own that holds the output pipe, then sleep.
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), helperModeEnv+"=sleep")
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			return 9
		}
		time.Sleep(30 * time.Second)
		return 0
	}
	return 8
}

// helperProgram makes the test binary a program of the agent for one test,
// points the runner's working directory at a temporary directory and selects
// the helper's mode.
func helperProgram(t *testing.T, mode string) (program, string) {
	t.Helper()
	self, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	p := program(self)
	agentPrograms[p] = true
	dir := t.TempDir()
	origDir := workDir
	workDir = dir
	t.Cleanup(func() {
		delete(agentPrograms, p)
		workDir = origDir
	})
	t.Setenv(helperModeEnv, mode)
	return p, dir
}

// withoutAgentLog drops the lines the package's own start-up logs to stderr
// in the helper process (the helper is this test binary, so the package's
// init runs in it too).
func withoutAgentLog(stderr string) string {
	var kept []string
	for _, line := range strings.SplitAfter(stderr, "\n") {
		if strings.HasPrefix(line, "{\"level\"") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "")
}

// rec is one recorded command: its argument list, its input, its secret
// input and the label it is shown by, the names of its secret variables, and
// the environment the runner would give its process.
type rec struct {
	Program     program
	Args        []string
	Stdin       []byte
	SecretInput string
	InputLabel  word
	SecretEnvs  []string
	Env         []string
	SecretOut   bool
}

func (r rec) String() string {
	return fmt.Sprintf("%s %q", r.Program, r.Args)
}

type recorder struct {
	cmds   []rec
	answer func(c command, n int) (runResult, error)
	// cluster answers the reads and writes of the agent's own objects
	// (cli/owned.go) that answer leaves without an output.
	cluster *fakeCluster
}

// record replaces execCommand with a recorder for one test. answer gives the
// result of the n-th command (from 0); nil answers success with no output. A
// read or a write of an object of the agent (cli/owned.go) that answer lets
// succeed without an output is answered by the recorder's cluster. The pause
// between tries does not sleep.
func record(t *testing.T, answer func(c command, n int) (runResult, error)) *recorder {
	t.Helper()
	r := &recorder{answer: answer, cluster: newFakeCluster(t)}
	origExec, origWait := execCommand, waitBeforeRetry
	execCommand = func(c command) (runResult, error) {
		n := len(r.cmds)
		var secretEnvs []string
		for _, v := range c.secretEnvs {
			secretEnvs = append(secretEnvs, string(v.name))
		}
		r.cmds = append(r.cmds, rec{
			Program:     c.program,
			Args:        append([]string(nil), c.args...),
			Stdin:       c.stdin,
			SecretInput: c.secretIn.reveal(),
			InputLabel:  c.secretInLabel,
			SecretEnvs:  secretEnvs,
			Env:         c.environment(),
			SecretOut:   c.secretOut,
		})
		if watcherPullLeaves != nil && isWatcherPull(c) {
			return leaveWatcherChart(c)
		}
		res, err := runResult{}, error(nil)
		if r.answer != nil {
			res, err = r.answer(c, n)
		}
		if err == nil && res.Stdout == "" {
			if cres, cerr, ok := r.cluster.answer(c); ok {
				return cres, cerr
			}
		}
		return res, err
	}
	waitBeforeRetry = func(time.Duration) {}
	t.Cleanup(func() {
		execCommand = origExec
		waitBeforeRetry = origWait
	})
	return r
}

func (r *recorder) reset() {
	r.cmds = nil
}

// lists gives the recorded commands without their input.
func (r *recorder) lists() []rec {
	out := make([]rec, len(r.cmds))
	for i, c := range r.cmds {
		out[i] = rec{Program: c.Program, Args: c.Args}
	}
	return out
}

func cmdOf(p program, args ...string) rec {
	return rec{Program: p, Args: args}
}

func assertCommands(t *testing.T, r *recorder, want ...rec) {
	t.Helper()
	got := r.lists()
	if len(want) == 0 {
		want = []rec{}
	}
	if len(got) == 0 {
		got = []rec{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("recorded commands differ\n got: %v\nwant: %v", got, want)
	}
}

// succeeded is the done test of a wait for a command that must end with
// status 0. (TPF-366 took the last such wait out of the agent.)
func succeeded(_ runResult, err error) bool {
	return err == nil
}

// failWith is a scripted failure of a program.
func failWith(stdout, stderr string) (runResult, error) {
	return runResult{Stdout: stdout, Stderr: stderr, ExitCode: 1}, fmt.Errorf("exit status 1")
}

// observeLog replaces the agent's logger with an observer for one test.
func observeLog(t *testing.T) *observer.ObservedLogs {
	t.Helper()
	core, logs := observer.New(zap.DebugLevel)
	orig := sugar
	sugar = zap.New(core).Sugar()
	t.Cleanup(func() { sugar = orig })
	return logs
}

func logHolding(logs *observer.ObservedLogs, text string) []observer.LoggedEntry {
	var held []observer.LoggedEntry
	for _, e := range logs.All() {
		if strings.Contains(e.Message, text) {
			held = append(held, e)
			continue
		}
		for _, f := range e.Context {
			if strings.Contains(f.String, text) || strings.Contains(fmt.Sprint(f.Interface), text) {
				held = append(held, e)
				break
			}
		}
	}
	return held
}

// shapes are the forms of a value the tests hand to every call site: a blank,
// a single quote, a double quote, a semicolon, a dollar sign, a leading dash.
// They do nothing; they only show that a value stays one argument.
var shapes = []string{"a b", "a'b", `a"b`, "a;b", "$x", "-x"}

// forShapes runs check once per shape, each in a subtest.
func forShapes(t *testing.T, check func(t *testing.T, s string)) {
	t.Helper()
	for _, s := range shapes {
		t.Run(fmt.Sprintf("%q", s), func(t *testing.T) { check(t, s) })
	}
}

// The golden values of the call-site tests.
const (
	goldenNs        = "ns-a"
	goldenProduct   = "shop"
	goldenName      = "ns-a---shop"
	goldenChartUri  = "registry.example.com/charts/shop"
	goldenVersion   = "1.2.3"
	goldenValues    = "values-prod.yaml"
	goldenAppVer    = "2.0.1"
	goldenAgentNs   = "rearm-cd"
	goldenChart     = "shop"
	goldenDir       = "workspace/ns-a---shop/"
	goldenDigestAlg = "sha256"
	goldenDigest    = "sha256:" + goodShopSha256
	// goodShopSha256 is the SHA-256 of goodArchive(t, "shop"), the archive the
	// pass rig pulls for the chart shop, as sha256sum prints it.
	goodShopSha256 = "93fe2885bcdc703ec8f350225d9589f236595b833a06e32b81d42f6a390e45c9"
)

// withAgentState sets the agent's namespaces, dry run, force conflicts and
// Argo state for one test and restores them after it.
func withAgentState(t *testing.T) {
	t.Helper()
	origSecrets, origAgent, origDry, origForce, origArgo := SecretsNamespace, RearmCdNamespace, DryRun, ForceConflicts, argoInfo
	SecretsNamespace = goldenAgentNs
	RearmCdNamespace = goldenAgentNs
	DryRun = false
	ForceConflicts = false
	argoInfo = ArgoInfo{}
	resetWalkedCharts()
	withWatcherChartRig(t)
	t.Cleanup(func() {
		SecretsNamespace, RearmCdNamespace, DryRun, ForceConflicts, argoInfo = origSecrets, origAgent, origDry, origForce, origArgo
	})
}

// goldenDeployment names the SHA-256 of the good archive of its chart.
func goldenDeployment() *RearmDeployment {
	return withDigestOf(uncheckedDeployment(goldenName, goldenNs, goldenProduct, goldenChartUri, goldenVersion, goldenValues, goldenAppVer), goodArchive(nil, goldenProduct))
}
