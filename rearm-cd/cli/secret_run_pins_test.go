package cli

// Pins for the runner of run.go: the failure line, display, the order of the
// environment, the rules of the environment table and the builder's refusals.

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"go.uber.org/zap"
)

func TestTheFailureLineSaysStdoutStderrAndTheErrorAfterTheOutputRule(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	NewSecret("MARKER-RUN-ERR")
	NewSecret("MARKER-RUN-OUT")
	logs := observeLog(t)
	record(t, func(c command, n int) (runResult, error) {
		return runResult{Stdout: "o1 MARKER-RUN-OUT", Stderr: "e1 MARKER-RUN-OUT"}, errors.New("boom MARKER-RUN-ERR")
	})
	res, err := run(newCommand(KubectlApp, "get").build())
	if err == nil || res.Stderr != "e1 [REDACTED]" || res.Stdout != "o1 MARKER-RUN-OUT" {
		t.Fatalf("result %+v, error %v", res, err)
	}
	if logs.Len() != 1 {
		t.Fatalf("%d entries", logs.Len())
	}
	e := logs.All()[0]
	if e.Level != zap.ErrorLevel || e.Message != "stdout: o1 [REDACTED]stderr: e1 [REDACTED]error: boom [REDACTED]" {
		t.Fatalf("the failure line %s %q", e.Level, e.Message)
	}
	// A stdout that is a secret is never in the line, and is in the result.
	res, err = run(newCommand(KubectlApp, "get").secretOutput().build())
	if err == nil || res.Stdout != "" || res.Secret.reveal() != "o1 MARKER-RUN-OUT" {
		t.Fatalf("a secret output: %+v", res)
	}
	if e := logs.All()[1]; e.Message != "stdout: <not shown>stderr: e1 [REDACTED]error: boom [REDACTED]" {
		t.Fatalf("the failure line of a secret output %q", e.Message)
	}
	// A quiet command logs nothing.
	run(newCommand(KubectlApp, "get").quiet().build())
	if logs.Len() != 2 {
		t.Fatalf("a quiet command logged: %d entries", logs.Len())
	}
}

func TestASuccessLogsNothingAndKeepsStdoutUnlessItIsASecret(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	logs := observeLog(t)
	record(t, func(c command, n int) (runResult, error) {
		return runResult{Stdout: "plain-out-1", Stderr: "plain-err-1"}, nil
	})
	res, err := run(newCommand(KubectlApp, "get").build())
	if err != nil || res.Stdout != "plain-out-1" || res.Stderr != "plain-err-1" || !res.Secret.IsEmpty() {
		t.Fatalf("%+v %v", res, err)
	}
	res, err = run(newCommand(KubectlApp, "get").secretOutput().build())
	if err != nil || res.Stdout != "" || res.Secret.reveal() != "plain-out-1" {
		t.Fatalf("%+v %v", res, err)
	}
	if logs.Len() != 0 {
		t.Fatalf("a success logged %v", logs.All())
	}
}

func TestDisplayHoldsTheInputThenEachVariableAndOnlyTheValueRule(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	c := newCommand(HelmApp, "registry", "login").hidden("--username", "name=with=equals").hidden("--other", "MARKER-D-1").
		words("--password-stdin").secretInput(NewSecret("MARKER-D-2"), "the input").
		secretEnv("FIRST_VAR", NewSecret("MARKER-D-3")).secretEnv("SECOND_VAR", NewSecret("MARKER-D-4")).build()
	want := "tools/helm registry login --username=[REDACTED] --other=[REDACTED] --password-stdin <input not shown: the input> <variable FIRST_VAR not shown> <variable SECOND_VAR not shown>"
	if got := c.display(); got != want {
		t.Fatalf("display\n got: %s\nwant: %s", got, want)
	}
	// Only the value rule is applied: a shape is shown as it stands, a text of
	// the sets is not.
	c = newCommand(KubectlApp, "get").plain("password=abc1", "k8s", "a b", "").build()
	if c.buildErr == nil {
		t.Fatal("an empty argument was not refused")
	}
	c = newCommand(KubectlApp, "get").plain("password=abc1", "a b", "\u00e9", "x\"y", "it's", "tab\t", "del\x7f", "tilde~", "bang!").build()
	want = "tools/kubectl get password=abc1 \"a b\" \"\u00e9\" \"x\\\"y\" \"it's\" \"tab\\t\" \"del\\x7f\" tilde~ bang!"
	if got := c.display(); got != want {
		t.Fatalf("display\n got: %s\nwant: %s", got, want)
	}
	if got := newCommand(KubectlApp, "get").optEmptyOk("--x", "").build().display(); got != "tools/kubectl get --x=" {
		t.Fatalf("display %q", got)
	}
}

func TestTheEnvironmentOfACommandIsTheAgentsThenTheSecretVariablesThenTheSwitch(t *testing.T) {
	t.Setenv("KUBECTL_KUBERC", "true")
	t.Setenv("PIN_PLAIN_ONE", "1")
	t.Setenv("PIN_PLAIN_TWO", "2")
	t.Setenv("AWS_PIN_KEY", "x")
	t.Setenv("REARM_PIN_KEY", "x")
	t.Setenv("ENCRYPTION_PASSWORD", "x")
	t.Setenv("PIN_SHARED", "agent")
	c := newCommand(HelmApp, "x").
		secretEnv("PIN_SHARED", NewSecret("secret-one")).
		secretEnv("PIN_THIRD", NewSecret("secret-three")).
		secretEnv("PIN_FOURTH", NewSecret("secret-four")).build()
	env := c.environment()
	n := len(env)
	if n < 5 {
		t.Fatalf("%d entries", n)
	}
	want := append([]string(nil), environmentFor(HelmApp)...)
	want = append(want, "PIN_SHARED=secret-one", "PIN_THIRD=secret-three", "PIN_FOURTH=secret-four", "KUBECTL_KUBERC=false")
	if !reflect.DeepEqual(env, want) {
		t.Fatalf("the environment\n got: %v\nwant: %v", env[n-6:], want[len(want)-6:])
	}
	if v, _ := lookupEnv(env, "PIN_SHARED"); v != "secret-one" {
		t.Fatalf("a secret variable does not win over the agent's: %q", v)
	}
	if v, _ := lookupEnv(env, "KUBECTL_KUBERC"); v != "false" {
		t.Fatalf("the switch does not win: %q", v)
	}
	// With no secret variable the environment ends with the switch.
	plain := newCommand(KubectlApp, "get").build().environment()
	if plain[len(plain)-1] != "KUBECTL_KUBERC=false" || !reflect.DeepEqual(plain[:len(plain)-1], environmentFor(KubectlApp)) {
		t.Fatalf("the environment of a plain command ends %v", plain[len(plain)-2:])
	}
}

func TestTheEnvironmentOfAProgramIsTheAgentsInItsOrderWithoutTheWithheldNames(t *testing.T) {
	for _, kv := range [][2]string{{"PIN_A", "1"}, {"AWS_PIN", "2"}, {"PIN_B", "3"}, {"REARM_PIN", "4"}, {"PIN_C", "5"}, {"ENCRYPTION_PASSWORD", "6"}, {"PIN_D", "7"}} {
		t.Setenv(kv[0], kv[1])
	}
	for _, p := range []program{RearmCliApp, HelmApp} {
		var want []string
		for _, e := range os.Environ() {
			name, _, _ := strings.Cut(e, "=")
			withheld := strings.HasPrefix(name, "AWS_") || name == "ENCRYPTION_PASSWORD" || (strings.HasPrefix(name, "REARM_") && p != RearmCliApp)
			if !withheld {
				want = append(want, e)
			}
		}
		if got := environmentFor(p); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s\n got: %v\nwant: %v", p, got, want)
		}
	}
}

func TestVariableGivenToReadsNamesByTheirExactSpelling(t *testing.T) {
	all := []program{RearmCliApp, KubesealApp, HelmApp, KubectlApp, TarApp, OpensslApp}
	everyone := []program{RearmCliApp, KubesealApp, HelmApp, KubectlApp, TarApp, OpensslApp}
	cliOnly := []program{RearmCliApp}
	none := []program{}
	cases := []struct {
		name string
		to   []program
	}{
		{"REARM_APIKEY", cliOnly}, {"REARM_", cliOnly}, {"REARM_A", cliOnly},
		{"REARM", everyone}, {"REARMX", everyone}, {"rearm_apikey", everyone}, {"Rearm_Apikey", everyone},
		{"XREARM_APIKEY", everyone}, {"_REARM_APIKEY", everyone},
		{"AWS_ACCESS_KEY_ID", none}, {"AWS_", none}, {"AWS_X", none},
		{"AWS", everyone}, {"AWSX", everyone}, {"aws_access_key_id", everyone}, {"XAWS_ACCESS_KEY_ID", everyone}, {"MY_AWS_REGION", everyone},
		{"ENCRYPTION_PASSWORD", none}, {"ENCRYPTION_PASSWORD2", everyone}, {"ENCRYPTION_PASSWORD_FILE", everyone},
		{"ENCRYPTION_PASSWOR", everyone}, {"ENCRYPTION_", everyone}, {"XENCRYPTION_PASSWORD", everyone}, {"encryption_password", everyone},
		{"HOME", everyone}, {"", everyone},
	}
	for _, c := range cases {
		for _, p := range all {
			want := false
			for _, q := range c.to {
				want = want || q == p
			}
			if got := variableGivenTo(c.name, p); got != want {
				t.Fatalf("%q to %s: %v, want %v", c.name, p, got, want)
			}
		}
	}
	// No program is none: what is withheld from every program is given to nobody.
	for _, name := range []string{"AWS_X", "ENCRYPTION_PASSWORD"} {
		if variableGivenTo(name, noProgram) {
			t.Fatalf("%s is given to no program", name)
		}
	}
	if !variableGivenTo("HOME", noProgram) {
		t.Fatal("HOME is given to every program")
	}
}

func TestTheBuilderRefusesWithTheNamedReasonAndKeepsTheFirst(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	empty := NewSecret("")
	cases := []struct {
		name string
		c    command
		want string
	}{
		{"empty hidden", newCommand(HelmApp, "x").hidden("--user", "").build(), "command refused: empty value for --user of tools/helm"},
		{"empty secret input", newCommand(HelmApp, "x").secretInput(empty, "the label").build(), "command refused: empty secret for the input the label of tools/helm"},
		{"empty secret variable", newCommand(HelmApp, "x").secretEnv("THE_VAR", empty).build(), "command refused: empty secret for the variable THE_VAR of tools/helm"},
		{"the first of two", newCommand(HelmApp, "x").secretInput(empty, "first").secretEnv("SECOND", empty).build(), "command refused: empty secret for the input first of tools/helm"},
		{"an input and a secret input", newCommand(HelmApp, "x").input([]byte("a")).secretInput(NewSecret("MARKER-B-1"), "l").build(), "command refused: tools/helm has an input and a secret input"},
		{"the mask in an argument", newCommand(HelmApp, "x").plain("a[REDACTED]b").build(), `command refused: an argument of tools/helm holds the text [REDACTED]`},
		{"the mask in a hidden argument", newCommand(HelmApp, "x").hidden("--user", "a[REDACTED]b").build(), `command refused: an argument of tools/helm holds the text [REDACTED]`},
		{"the mask in a value", newCommand(KubectlApp, "get").values("[REDACTED]").build(), `command refused: an argument of tools/kubectl holds the text [REDACTED]`},
	}
	for _, c := range cases {
		if c.c.buildErr == nil || c.c.buildErr.Error() != c.want {
			t.Fatalf("%s: %v, want %q", c.name, c.c.buildErr, c.want)
		}
	}
	// A blank is a value; only an empty text is refused.
	c := newCommand(HelmApp, "x").hidden("--user", " ").build()
	if c.buildErr != nil || !reflect.DeepEqual(c.args, []string{"x", "--user= "}) || !c.hiddenArgs[1] || len(c.hiddenArgs) != 1 {
		t.Fatalf("a blank hidden value: %+v", c)
	}
	// The secret input of a command that has no plain input is accepted.
	c = newCommand(HelmApp, "x").secretInput(NewSecret("MARKER-B-2"), "l").build()
	if c.buildErr != nil || c.secretInLabel != "l" || c.secretIn.reveal() != "MARKER-B-2" {
		t.Fatalf("%+v", c)
	}
}

func TestAProgramGetsTheSecretInputWhateverElseWasSet(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	p, _ := helperProgram(t, "env")
	res, err := startProgram(command{program: p, args: []string{"ARG-ZERO"}, stdin: []byte("PLAIN-INPUT"), secretIn: NewSecret("MARKER-STDIN-1"), secretInLabel: "l"})
	if err != nil {
		t.Fatalf("%v %s", err, res.Stderr)
	}
	if got := helperEnv(t, res).Stdin; got != "MARKER-STDIN-1" {
		t.Fatalf("the program read %q", got)
	}
	// The label decides, not the text: a command made by hand with a label
	// and no text gives the program an empty input, not the plain one.
	res, err = startProgram(command{program: p, stdin: []byte("PLAIN-INPUT"), secretInLabel: "l"})
	if err != nil || helperEnv(t, res).Stdin != "" {
		t.Fatalf("a label without a text: %v %q", err, res.Stdout)
	}
	res, err = startProgram(command{program: p, stdin: []byte("PLAIN-INPUT")})
	if err != nil || helperEnv(t, res).Stdin != "PLAIN-INPUT" {
		t.Fatalf("a plain input: %v %q", err, res.Stdout)
	}
}

func TestOnlyTheExactMaskInAnArgumentIsRefused(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	refused := []command{
		newCommand(HelmApp, "[REDACTED]").build(),
		newCommand(HelmApp, "x").opt("--a", "[REDACTED]").build(),
		newCommand(HelmApp, "x").opt("--a", "b=[REDACTED]").build(),
		newCommand(HelmApp, "x").optEmptyOk("--a", "x[REDACTED]x").build(),
		newCommand(HelmApp, "x").plain("[REDACTED]").build(),
		newCommand(HelmApp, "x").hidden("--a", "[REDACTED]").build(),
		newCommand(KubectlApp, "get").values("ok", "x[REDACTED]").build(),
		newCommand(KubectlApp, "get").words("--x=[REDACTED]").build(),
	}
	for i, c := range refused {
		if c.buildErr == nil || c.buildErr.Error() != "command refused: an argument of "+string(c.program)+" holds the text [REDACTED]" {
			t.Fatalf("refused[%d]: %v", i, c.buildErr)
		}
	}
	accepted := []command{
		newCommand(HelmApp, "x").plain("REDACTED").build(),
		newCommand(HelmApp, "x").plain("[REDACTED").build(),
		newCommand(HelmApp, "x").plain("REDACTED]").build(),
		newCommand(HelmApp, "x").plain("[redacted]").build(),
		newCommand(HelmApp, "x").plain("[Redacted]").build(),
		newCommand(HelmApp, "x").plain("[ REDACTED ]").build(),
		newCommand(HelmApp, "x").opt("--a", "REDACTED").build(),
	}
	for i, c := range accepted {
		if c.buildErr != nil {
			t.Fatalf("accepted[%d]: %v", i, c.buildErr)
		}
	}
	// The first refusal stays when a later argument holds the mask too.
	c := newCommand(HelmApp, "x").hidden("--a", "").plain("[REDACTED]").build()
	if c.buildErr == nil || c.buildErr.Error() != "command refused: empty value for --a of tools/helm" {
		t.Fatalf("the first refusal was replaced: %v", c.buildErr)
	}
}

func TestAnInputOfNoBytesStillCountsAgainstASecretInput(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	for name, c := range map[string]command{
		"empty input first":  newCommand(HelmApp, "x").input([]byte{}).secretInput(NewSecret("MARKER-I-1"), "l").build(),
		"nil input first":    newCommand(HelmApp, "x").input(nil).secretInput(NewSecret("MARKER-I-2"), "l").build(),
		"secret input first": newCommand(HelmApp, "x").secretInput(NewSecret("MARKER-I-3"), "l").input([]byte("a")).build(),
		"empty input last":   newCommand(HelmApp, "x").secretInput(NewSecret("MARKER-I-4"), "l").input([]byte{}).build(),
	} {
		if c.buildErr == nil || c.buildErr.Error() != "command refused: tools/helm has an input and a secret input" {
			t.Fatalf("%s: %v", name, c.buildErr)
		}
	}
	for name, c := range map[string]command{
		"input only":        newCommand(HelmApp, "x").input([]byte("a")).build(),
		"secret input only": newCommand(HelmApp, "x").secretInput(NewSecret("MARKER-I-5"), "l").build(),
		"neither":           newCommand(HelmApp, "x").build(),
	} {
		if c.buildErr != nil {
			t.Fatalf("%s: %v", name, c.buildErr)
		}
	}
}

// What a program that succeeded wrote to its stderr (a warning of helm, say)
// goes through the output rule as well: the registered texts, the shapes and
// the bound, whole text for whole text. Its stdout stays the program's data.
func TestTheStderrOfACommandThatSucceededIsShownThroughTheOutputRule(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	NewSecret("MARKER-S-ERR1")
	logs := observeLog(t)
	long := letters(20000)
	for name, c := range map[string]struct{ stderr, want string }{
		"a registered text":   {"warning: MARKER-S-ERR1 was seen\n", "warning: [REDACTED] was seen\n"},
		"a shape":             {"warning: password=hunter22 seen", "warning: [REDACTED] seen"},
		"both, in one line":   {"w MARKER-S-ERR1 and token: abcd1234 end\n", "w [REDACTED] and [REDACTED] end\n"},
		"a text of no secret": {"Release \"shop\" does not exist. Installing it now.\n", "Release \"shop\" does not exist. Installing it now.\n"},
		"a long text":         {long, long[:8192] + lineOf(20000-16384) + long[20000-8192:]},
	} {
		record(t, func(cmd command, n int) (runResult, error) {
			return runResult{Stdout: "out MARKER-S-ERR1", Stderr: c.stderr}, nil
		})
		res, err := run(newCommand(HelmApp, "list").build())
		if err != nil || res.Stderr != c.want || res.Stdout != "out MARKER-S-ERR1" {
			t.Fatalf("%s: the stderr of a good command came back as %q (error %v, stdout %q), want %q", name, res.Stderr, err, res.Stdout, c.want)
		}
		secretRes, err := run(newCommand(HelmApp, "list").secretOutput().build())
		if err != nil || secretRes.Stderr != c.want || secretRes.Stdout != "" {
			t.Fatalf("%s: with a secret stdout the stderr came back as %q (error %v), want %q", name, secretRes.Stderr, err, c.want)
		}
		quietRes, err := run(newCommand(HelmApp, "list").quiet().build())
		if err != nil || quietRes.Stderr != c.want {
			t.Fatalf("%s: a quiet command's stderr came back as %q (error %v), want %q", name, quietRes.Stderr, err, c.want)
		}
	}
	if logs.Len() != 0 {
		t.Fatalf("a command that succeeded logged %d entries", logs.Len())
	}
}
