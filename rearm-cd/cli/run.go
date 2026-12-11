/*
The MIT License (MIT)

Copyright (c) 2022-2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package cli

// The runner: the one place of the agent that starts a program. A program is
// started directly with a list of arguments, never through a shell, so a name,
// a version or an address is always one argument and is never read as shell
// text. This is the only file of the module that may import os/exec; the test
// in noshell_test.go fails the build otherwise.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// program is one of the programs the agent runs. Only the typed constants
// below exist; a conversion to this type is refused by the guard.
type program string

const (
	RearmCliApp program = "tools/rearm"
	KubesealApp program = "tools/kubeseal"
	HelmApp     program = "tools/helm"
	KubectlApp  program = "tools/kubectl"
	TarApp      program = "tar"
	OpensslApp  program = "openssl"
)

// agentPrograms is the set of programs run accepts. Anything else is refused
// at run time, before anything starts.
var agentPrograms = map[program]bool{
	RearmCliApp: true,
	KubesealApp: true,
	HelmApp:     true,
	KubectlApp:  true,
	TarApp:      true,
	OpensslApp:  true,
}

// word is a piece of an argument list that is written in the code. Go accepts
// a text written in the code where a word is wanted and refuses a string
// variable there, so a value can reach an argument list only through opt,
// optEmptyOk, values or plain.
type word string

// failureLog says whether run logs a failed program.
type failureLog int

const (
	logFailure failureLog = iota
	quietFailure
)

// kubectlPreferencesOff switches kubectl's preferences file (kuberc) off.
// kubectl 1.36 looks inside its raw arguments for the option that names such
// a file, outside its flag library; with this setting it neither registers
// the option nor looks. Added to the environment of every program, last, so
// it also wins over a value set on the pod.
const kubectlPreferencesOff = "KUBECTL_KUBERC=false"

// workDir is the working directory of every program: /app, where the tools
// are. A variable so tests can point it elsewhere.
var workDir = "/app"

type command struct {
	program  program
	args     []string // the complete argument list
	stdin    []byte   // nil: no input
	failure  failureLog
	timeout  time.Duration // 0: the agent's time limit
	buildErr error         // set by the builder when it refused a value
}

type runResult struct {
	Stdout, Stderr string
	ExitCode       int // the program's exit status; -1 when it did not start or was killed
	TimedOut       bool
}

// execCommand starts a built command. A variable so tests can record commands
// instead of starting them.
var execCommand = startProgram

// waitBeforeRetry is the pause between two tries of a wait or a retry. A
// variable so tests do not sleep.
var waitBeforeRetry = time.Sleep

// commandTimeout caps how long any program the agent starts (rearm CLI, helm,
// kubectl, kubeseal, tar, openssl) may run. Without a cap, a single network
// call that never returns (for example `rearm devops exportinst` against a hub
// connection that stalls without a TCP reset) blocks the controller's
// single-threaded reconcile loop indefinitely: no syncs, no logs, while the
// pod stays Ready, so Kubernetes never restarts it. Observed in the field as
// multi-hour silent reconciliation gaps. Override with
// REARM_CD_SHELL_TIMEOUT_SECONDS; default 10 minutes (long enough for slow
// helm upgrades and workspace backups). A variable so tests can shorten it.
var commandTimeout = func() time.Duration {
	if v := os.Getenv("REARM_CD_SHELL_TIMEOUT_SECONDS"); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
		sugar.Warn("Invalid REARM_CD_SHELL_TIMEOUT_SECONDS value, using default: ", v)
	}
	return 10 * time.Minute
}

// run starts the command and waits for it. The error is nil only when the
// program started and ended with status 0. A failure is logged with the
// program's output, never with its arguments, unless the command is quiet.
func run(c command) (runResult, error) {
	if c.buildErr != nil {
		sugar.Error(c.buildErr.Error())
		return runResult{ExitCode: -1}, c.buildErr
	}
	if !agentPrograms[c.program] {
		err := fmt.Errorf("command refused: %s is not a program of the agent", c.program)
		sugar.Error(err.Error())
		return runResult{ExitCode: -1}, err
	}
	res, err := execCommand(c)
	if err != nil && c.failure != quietFailure {
		sugar.Error("stdout: ", res.Stdout, "stderr: ", res.Stderr, "error: ", err.Error())
	}
	return res, err
}

// runMutating is run for a command that changes the cluster: with DRY_RUN set
// it logs the command and starts nothing. A command the builder refused is
// refused in dry run too.
func runMutating(c command) (runResult, error) {
	if c.buildErr == nil && DryRun {
		sugar.Info("DRY_RUN: would execute: ", c.display())
		return runResult{}, nil
	}
	return run(c)
}

// runUntil runs the command again, one second apart, until done says so or
// the agent's time limit has passed since the first try. Each try gets what is
// left of the limit. A wait that runs out is logged once, not per try.
func runUntil(c command, done func(runResult, error) bool, what string) error {
	if c.buildErr != nil {
		_, err := run(c)
		return err
	}
	limit := commandTimeout()
	start := time.Now()
	var last runResult
	for {
		remaining := limit - time.Since(start)
		if remaining <= 0 {
			err := fmt.Errorf("timed out after %s waiting for %s", limit, what)
			sugar.Error(err.Error(), "; last stderr: ", last.Stderr)
			return err
		}
		c.timeout = remaining
		res, err := run(c)
		if done(res, err) {
			return nil
		}
		last = res
		waitBeforeRetry(time.Second)
	}
}

// succeeded is the done test of a wait for a command that must end with status 0.
func succeeded(_ runResult, err error) bool {
	return err == nil
}

func startProgram(c command) (runResult, error) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	timeout := c.timeout
	if timeout <= 0 {
		timeout = commandTimeout()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, string(c.program), c.args...)
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(), kubectlPreferencesOff)
	if c.stdin != nil {
		cmd.Stdin = bytes.NewReader(c.stdin)
	}
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// Run the program in its own process group and, on timeout, kill the
	// whole group: children of the tools (credential helpers, plugins) would
	// otherwise survive and keep the inherited stdout/stderr pipes open, which
	// would keep cmd.Run blocked.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	// Belt and suspenders: if anything in the group still survives the kill,
	// stop waiting on the pipes shortly after.
	cmd.WaitDelay = 10 * time.Second
	err := cmd.Run()
	res := runResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: -1}
	var exitErr *exec.ExitError
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		// The program only, never the arguments: some carry credentials.
		res.TimedOut = true
		err = fmt.Errorf("command timed out after %s running %s; process group killed", timeout, c.program)
	case err == nil:
		res.ExitCode = 0
	case errors.As(err, &exitErr):
		res.ExitCode = exitErr.ExitCode()
	}
	return res, err
}

// display renders a command for a log line: the program, then each argument,
// one blank apart. An argument that is empty or holds a blank, a quote, a
// control character or a byte outside ASCII is quoted, so the borders of the
// arguments can be seen and a value cannot start a second log line.
func (c command) display() string {
	parts := make([]string, 0, len(c.args)+1)
	parts = append(parts, string(c.program))
	for _, a := range c.args {
		parts = append(parts, displayArg(a))
	}
	return strings.Join(parts, " ")
}

func displayArg(a string) string {
	if a == "" {
		return strconv.Quote(a)
	}
	for i := 0; i < len(a); i++ {
		b := a[i]
		if b <= ' ' || b == '"' || b == '\'' || b >= 0x7f {
			return strconv.Quote(a)
		}
	}
	return a
}

// dashSubcommand is a sub-command that takes positional arguments from behind
// a bare "--".
type dashSubcommand struct {
	program program
	words   []word
}

// subcommandsTakingDash lists the only sub-commands at which values() may put
// positional values behind "--". Each line was read in the tool's own source
// at the version the image ships: kubectl 1.36.6, helm 4.3.2 and the ReARM
// CLI 26.11.10. kubectl create, run, exec and debug read the position of the
// dash themselves and refuse a name behind it, which is why a positional
// value elsewhere goes through plain(). When the Dockerfile moves a tool to a
// new version, read these lines again in its source before relying on them;
// a new line here needs the same reading.
var subcommandsTakingDash = []dashSubcommand{
	{HelmApp, []word{"registry", "login"}},        // helm pkg/cmd/registry_login.go
	{HelmApp, []word{"pull"}},                     // helm pkg/cmd/pull.go
	{HelmApp, []word{"repo", "add"}},              // helm pkg/cmd/repo_add.go
	{HelmApp, []word{"repo", "update"}},           // helm pkg/cmd/repo_update.go
	{HelmApp, []word{"upgrade"}},                  // helm pkg/cmd/upgrade.go
	{HelmApp, []word{"uninstall"}},                // helm pkg/cmd/uninstall.go
	{KubectlApp, []word{"get"}},                   // kubectl pkg/cmd/get/get.go
	{RearmCliApp, []word{"devops", "helmvalues"}}, // rearm-cli cmd/values.go
}

func takesValuesAfterDash(p program, leading []word) bool {
	for _, s := range subcommandsTakingDash {
		if s.program != p || len(leading) < len(s.words) {
			continue
		}
		match := true
		for i, w := range s.words {
			if leading[i] != w {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// commandBuilder builds the argument list of one command. Its argument list
// is every words, opt, optEmptyOk and plain piece in the order of the calls,
// then, if values was called, one "--" and the values in the order given.
// The first refusal is kept; a refused command never starts.
type commandBuilder struct {
	program   program
	leading   []word
	args      []string
	vals      []string
	hasValues bool
	stdin     []byte
	failure   failureLog
	timeout   time.Duration
	err       error
}

// newCommand starts a command of program p; words are its sub-command words.
func newCommand(p program, words ...word) *commandBuilder {
	b := &commandBuilder{program: p, leading: words}
	return b.words(words...)
}

// words adds texts that are written in the code.
func (b *commandBuilder) words(w ...word) *commandBuilder {
	for _, x := range w {
		b.args = append(b.args, string(x))
	}
	return b
}

// opt adds one argument, flag=value. Everything after the first "=" is the
// value, whatever it begins with. An empty value is refused: with "=" it would
// mean the flag's default, which today's lines never asked for.
func (b *commandBuilder) opt(flag word, value string) *commandBuilder {
	if value == "" {
		return b.refuse(fmt.Errorf("command refused: empty value for %s of %s", flag, b.program))
	}
	b.args = append(b.args, string(flag)+"="+value)
	return b
}

// optEmptyOk is opt that passes an empty value as flag=.
func (b *commandBuilder) optEmptyOk(flag word, value string) *commandBuilder {
	b.args = append(b.args, string(flag)+"="+value)
	return b
}

// values adds positional values; they are put last, after one "--". Only a
// sub-command of subcommandsTakingDash takes them; build refuses any other.
func (b *commandBuilder) values(v ...string) *commandBuilder {
	b.hasValues = true
	for _, x := range v {
		if x == "" {
			return b.refuse(fmt.Errorf("command refused: empty value for an argument of %s", b.program))
		}
		b.vals = append(b.vals, x)
	}
	return b
}

// plain adds arguments as they are, at the place of the call. A value that
// begins with "-" is refused, so it can never be read as an option.
func (b *commandBuilder) plain(v ...string) *commandBuilder {
	for _, x := range v {
		if x == "" {
			return b.refuse(fmt.Errorf("command refused: empty value for an argument of %s", b.program))
		}
		if strings.HasPrefix(x, "-") {
			return b.refuse(fmt.Errorf("command refused: an argument of %s begins with \"-\"", b.program))
		}
		b.args = append(b.args, x)
	}
	return b
}

// input gives the program data on its standard input.
func (b *commandBuilder) input(data []byte) *commandBuilder {
	if data == nil {
		data = []byte{}
	}
	b.stdin = data
	return b
}

// quiet keeps run from logging a failure of this command.
func (b *commandBuilder) quiet() *commandBuilder {
	b.failure = quietFailure
	return b
}

// limit sets the time limit of this command instead of the agent's.
func (b *commandBuilder) limit(d time.Duration) *commandBuilder {
	b.timeout = d
	return b
}

func (b *commandBuilder) refuse(err error) *commandBuilder {
	if b.err == nil {
		b.err = err
	}
	return b
}

func (b *commandBuilder) build() command {
	if b.hasValues && !takesValuesAfterDash(b.program, b.leading) {
		first := ""
		if len(b.leading) > 0 {
			first = string(b.leading[0])
		}
		b.refuse(fmt.Errorf("command refused: %s %s is not on the list of sub-commands that take values after \"--\"", b.program, first))
	}
	args := make([]string, 0, len(b.args)+len(b.vals)+1)
	args = append(args, b.args...)
	if b.hasValues {
		args = append(args, "--")
		args = append(args, b.vals...)
	}
	return command{
		program:  b.program,
		args:     args,
		stdin:    b.stdin,
		failure:  b.failure,
		timeout:  b.timeout,
		buildErr: b.err,
	}
}
