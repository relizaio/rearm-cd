package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap/zapcore"
)

func helperArgs(t *testing.T, res runResult) helperReport {
	t.Helper()
	var rep helperReport
	if err := json.Unmarshal([]byte(res.Stdout), &rep); err != nil {
		t.Fatalf("helper output is not its report: %v: %q", err, res.Stdout)
	}
	return rep
}

// A real process gets every argument exactly as given: no shell reads a
// blank, a quote, a semicolon, a dollar sign, a redirection or a pattern.
func TestRunHandsEveryArgumentToTheProgramUntouched(t *testing.T) {
	p, dir := helperProgram(t, "args")
	args := append(append([]string{}, shapes...), "", "a>b", "*", "line1\nline2")
	res, err := run(command{program: p, args: args})
	if err != nil {
		t.Fatalf("run: %v (stderr %q)", err, res.Stderr)
	}
	rep := helperArgs(t, res)
	if !reflect.DeepEqual(rep.Args, args) {
		t.Fatalf("arguments differ\n got: %q\nwant: %q", rep.Args, args)
	}
	if _, err := os.Stat(filepath.Join(dir, "b")); !os.IsNotExist(err) {
		t.Fatalf("a file b was made in the working directory: %v", err)
	}
}

func TestRunKeepsStdoutStderrAndExitStatusApart(t *testing.T) {
	p, _ := helperProgram(t, "outerr")
	t.Setenv("REARM_CD_RUN_EXIT", "3")
	res, err := run(command{program: p, failure: quietFailure})
	if err == nil {
		t.Fatal("status 3 must be an error")
	}
	if res.Stdout != "out" || withoutAgentLog(res.Stderr) != "err" || res.ExitCode != 3 || res.TimedOut {
		t.Fatalf("unexpected result %+v", res)
	}
	t.Setenv("REARM_CD_RUN_EXIT", "0")
	res, err = run(command{program: p})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("status 0: err %v, result %+v", err, res)
	}
}

func TestRunGivesTheProgramItsInputOrNone(t *testing.T) {
	p, _ := helperProgram(t, "stdin")
	res, err := run(newCommand(p).input([]byte("abc")).build())
	if err != nil || res.Stdout != "abc" {
		t.Fatalf("with input: err %v, stdout %q", err, res.Stdout)
	}
	done := make(chan struct{})
	go func() {
		res, err = run(newCommand(p).build())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("without input the program blocked on its input")
	}
	if err != nil || res.Stdout != "" {
		t.Fatalf("without input: err %v, stdout %q", err, res.Stdout)
	}
}

func TestRunKillsAProgramAtTheTimeLimit(t *testing.T) {
	p, _ := helperProgram(t, "sleep")
	start := time.Now()
	res, err := run(newCommand(p).words("arg-marker").limit(300 * time.Millisecond).quiet().build())
	if time.Since(start) > 5*time.Second {
		t.Fatalf("took %s", time.Since(start))
	}
	if err == nil || !res.TimedOut || res.ExitCode != -1 {
		t.Fatalf("expected a timeout: err %v, result %+v", err, res)
	}
	msg := err.Error()
	if !strings.Contains(msg, "timed out") || !strings.Contains(msg, string(p)) || strings.Contains(msg, "arg-marker") {
		t.Fatalf("unexpected error text %q", msg)
	}
	if got := ClassifyFailure(msg); got != ClassTimeout {
		t.Fatalf("classified as %s", got)
	}
}

// The whole process group is killed: a child that holds the output pipes
// must not keep run waiting (the ten-second pipe wait alone would).
func TestRunKillsTheProgramsChildrenAtTheTimeLimit(t *testing.T) {
	p, _ := helperProgram(t, "child")
	start := time.Now()
	_, err := run(newCommand(p).limit(300 * time.Millisecond).quiet().build())
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("took %s", elapsed)
	}
	if err == nil {
		t.Fatal("expected a timeout")
	}
}

func TestRunGivesTheAgentsEnvironmentAndWorkingDirectoryWithKubectlPreferencesOff(t *testing.T) {
	p, dir := helperProgram(t, "args")
	t.Setenv("REARM_CD_RUN_MARKER", "env-marker")
	check := func() {
		t.Helper()
		res, err := run(newCommand(p).build())
		if err != nil {
			t.Fatal(err)
		}
		rep := helperArgs(t, res)
		realDir, _ := filepath.EvalSymlinks(dir)
		gotDir, _ := filepath.EvalSymlinks(rep.Dir)
		if rep.Marker != "env-marker" || gotDir != realDir || rep.KubectlKuberc != "false" {
			t.Fatalf("unexpected report %+v (dir %s)", rep, dir)
		}
	}
	check()
	t.Setenv("KUBECTL_KUBERC", "true")
	check()
}

func TestRunRefusesAProgramThatIsNotTheAgents(t *testing.T) {
	r := record(t, nil)
	_, err := run(command{program: KubectlApp + "x"})
	if err == nil || !strings.Contains(err.Error(), "command refused:") || !strings.Contains(err.Error(), "is not a program of the agent") {
		t.Fatalf("unexpected error %v", err)
	}
	assertCommands(t, r)
}

func TestTheAgentRunsExactlySixPrograms(t *testing.T) {
	want := map[program]bool{
		"tools/rearm": true, "tools/kubeseal": true, "tools/helm": true, "tools/kubectl": true, "tar": true, "openssl": true,
	}
	if !reflect.DeepEqual(agentPrograms, want) {
		t.Fatalf("the set of programs is %v", agentPrograms)
	}
}

func TestRunLogsAFailureWithItsOutputButNeverItsArguments(t *testing.T) {
	record(t, func(command, int) (runResult, error) { return failWith("out-marker", "err-marker") })
	logs := observeLog(t)
	run(newCommand(KubectlApp, "get").plain("arg-marker").build())
	errs := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(errs) != 1 || !strings.Contains(errs[0].Message, "out-marker") || !strings.Contains(errs[0].Message, "err-marker") {
		t.Fatalf("expected one error entry with the output, got %v", logs.All())
	}
	if len(logHolding(logs, "arg-marker")) != 0 {
		t.Fatal("an argument reached the log")
	}

	logs = observeLog(t)
	run(newCommand(KubectlApp, "get").plain("arg-marker").quiet().build())
	if logs.Len() != 0 {
		t.Fatalf("a quiet command logged %v", logs.All())
	}
}

func TestRunMutatingLogsAndStartsNothingInDryRun(t *testing.T) {
	withAgentState(t)
	r := record(t, nil)
	logs := observeLog(t)
	c := newCommand(HelmApp, "uninstall").opt("--namespace", "ns-a").values("shop").build()
	DryRun = true
	res, err := runMutating(c)
	if err != nil || res.Stdout != "" {
		t.Fatalf("dry run: %v %+v", err, res)
	}
	assertCommands(t, r)
	infos := logs.FilterLevelExact(zapcore.InfoLevel).All()
	if len(infos) != 1 || infos[0].Message != "DRY_RUN: would execute: "+c.display() {
		t.Fatalf("unexpected log %v", logs.All())
	}
	DryRun = false
	runMutating(c)
	assertCommands(t, r, cmdOf(HelmApp, "uninstall", "--namespace=ns-a", "--", "shop"))
}

func TestDisplayQuotesArgumentsSoTheirBordersShow(t *testing.T) {
	c := command{program: HelmApp, args: []string{"--namespace=ns-a", "a b", `a"b`, "a\nb", "a;b"}}
	got := c.display()
	want := `tools/helm --namespace=ns-a "a b" "a\"b" "a\nb" a;b`
	if got != want {
		t.Fatalf("display\n got: %s\nwant: %s", got, want)
	}
	if strings.Contains(got, "\n") {
		t.Fatal("display holds a line break")
	}
}

func TestOptKeepsEveryValueInOneArgument(t *testing.T) {
	for _, s := range append(append([]string{}, shapes...), "a=b") {
		c := newCommand(HelmApp, "pull").opt("--version", s).build()
		if c.buildErr != nil || !reflect.DeepEqual(c.args, []string{"pull", "--version=" + s}) {
			t.Fatalf("%q: %v %q", s, c.buildErr, c.args)
		}
	}
}

func TestValuesStandLastBehindOneDash(t *testing.T) {
	forShapes(t, func(t *testing.T, s string) {
		c := newCommand(HelmApp, "pull").opt("--version", "1.2.3").opt("--destination", "d").
			values(s, s+"2").opt("--username", "u").build()
		want := []string{"pull", "--version=1.2.3", "--destination=d", "--username=u", "--", s, s + "2"}
		if c.buildErr != nil || !reflect.DeepEqual(c.args, want) {
			t.Fatalf("%v %q", c.buildErr, c.args)
		}
	})
}

func TestPlainRefusesALeadingDashAndKeepsEveryOtherValueWhole(t *testing.T) {
	r := record(t, nil)
	for _, b := range []*commandBuilder{newCommand(TarApp, "-xzvf"), newCommand(KubectlApp, "create", "ns")} {
		prefix := append([]string{}, b.args...)
		p := b.program
		for _, s := range shapes {
			c := (&commandBuilder{program: p, args: append([]string{}, prefix...)}).plain(s).build()
			if s == "-x" {
				_, err := run(c)
				want := `command refused: an argument of ` + string(p) + ` begins with "-"`
				if c.buildErr == nil || err == nil || err.Error() != want {
					t.Fatalf("%s -x: %v", p, err)
				}
				continue
			}
			want := append(append([]string{}, prefix...), s)
			if c.buildErr != nil || !reflect.DeepEqual(c.args, want) {
				t.Fatalf("%s %q: %v %q", p, s, c.buildErr, c.args)
			}
		}
	}
	assertCommands(t, r)
}

func TestEmptyValuesAreRefusedButComposedValuesPass(t *testing.T) {
	r := record(t, nil)
	refused := map[string]command{
		"empty value for --version of tools/helm":      newCommand(HelmApp, "pull").opt("--version", "").build(),
		"empty value for an argument of tools/helm":    newCommand(HelmApp, "pull").values("").build(),
		"empty value for an argument of tools/kubectl": newCommand(KubectlApp, "create", "ns").plain("").build(),
	}
	for text, c := range refused {
		_, err := run(c)
		if err == nil || err.Error() != "command refused: "+text {
			t.Fatalf("expected %q, got %v", text, err)
		}
	}
	assertCommands(t, r)
	passed := []struct {
		c    command
		want string
	}{
		{newCommand(RearmCliApp, "devops", "instprops").optEmptyOk("--product", "").build(), "--product="},
		{newCommand(HelmApp, "upgrade").opt("--set", "namespace=").build(), "--set=namespace="},
		{newCommand(KubectlApp, "delete", "secret").opt("--selector", "reliza.io/name=").build(), "--selector=reliza.io/name="},
		{newCommand(OpensslApp, "enc").plain("pass:").build(), "pass:"},
	}
	for _, p := range passed {
		if p.c.buildErr != nil || p.c.args[len(p.c.args)-1] != p.want {
			t.Fatalf("expected %q to pass: %v %q", p.want, p.c.buildErr, p.c.args)
		}
	}
}

// The sub-commands at which values() may put a value behind "--": each was
// read in the tool's source at the shipped version to take it there.
func TestTheSubcommandsThatTakeValuesAfterTheDash(t *testing.T) {
	want := []dashSubcommand{
		{HelmApp, []word{"registry", "login"}},
		{HelmApp, []word{"pull"}},
		{HelmApp, []word{"repo", "add"}},
		{HelmApp, []word{"repo", "update"}},
		{HelmApp, []word{"upgrade"}},
		{HelmApp, []word{"uninstall"}},
		{KubectlApp, []word{"get"}},
		{RearmCliApp, []word{"devops", "helmvalues"}},
	}
	if !reflect.DeepEqual(subcommandsTakingDash, want) {
		t.Fatalf("the list is %v", subcommandsTakingDash)
	}
}

func TestValuesAreRefusedAtEverySubcommandOffTheList(t *testing.T) {
	r := record(t, nil)
	refused := []*commandBuilder{
		newCommand(KubectlApp, "create", "ns"),
		newCommand(KubectlApp, "create", "secret", "generic"),
		newCommand(KubectlApp, "delete", "secret"),
		newCommand(KubectlApp, "apply"),
		newCommand(HelmApp, "list"),
		newCommand(RearmCliApp, "devops", "instdata"),
		newCommand(TarApp, "-xzvf"),
		newCommand(OpensslApp, "enc"),
	}
	for _, b := range refused {
		first := b.args[0]
		c := b.values("ns-a").build()
		_, err := run(c)
		if c.buildErr == nil || err == nil {
			t.Fatalf("%s %s: values were taken", b.program, first)
		}
		msg := err.Error()
		if !strings.Contains(msg, string(b.program)+" "+first+" is not on the list") || strings.Contains(msg, "ns-a") {
			t.Fatalf("unexpected text %q", msg)
		}
	}
	assertCommands(t, r)
	for _, s := range subcommandsTakingDash {
		c := newCommand(s.program, s.words...).values("ns-a").build()
		if c.buildErr != nil || !reflect.DeepEqual(c.args[len(c.args)-2:], []string{"--", "ns-a"}) {
			t.Fatalf("%s %v: %v %q", s.program, s.words, c.buildErr, c.args)
		}
	}
}

// A wait runs again until the command succeeds, and gives up once at the limit.
func TestRunUntilRetriesAndGivesUpOnceAtTheLimit(t *testing.T) {
	r := record(t, func(_ command, n int) (runResult, error) {
		if n < 2 {
			return failWith("", "not yet")
		}
		return runResult{}, nil
	})
	c := newCommand(KubectlApp, "get", "secret").values("s").quiet().build()
	if err := runUntil(c, succeeded, "s"); err != nil || len(r.cmds) != 3 {
		t.Fatalf("err %v after %d tries", err, len(r.cmds))
	}
}
