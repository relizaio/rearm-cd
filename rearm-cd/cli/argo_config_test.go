package cli

// TPF-372 (TPF-345 child 1): Argo CD found by configuration, and the
// first-install read. T-4200 to T-4210, T-4212, T-4213 and T-4267 to T-4270.
// Rig X: a recorder in place of exitProcess that notes the code and unwinds
// the function under test.

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap/zaptest/observer"
)

// The literals of the tests: every argument list and sentence is written out.
const (
	tUid        = "11111111-1111-4111-8111-111111111111"
	tA1         = "MODE is EXISTING_ARGO and Argo CD was not found in the namespace set by ARGO_NAMESPACE (chart value argoNamespace). That namespace holds no ConfigMap argocd-cm. Set argoNamespace to the namespace Argo CD runs in."
	tA2         = "The ConfigMap argocd-cm could not be read in the namespace set by ARGO_NAMESPACE (chart value argoNamespace). rearm-cd needs get on configmaps there. With rbac.namespaces that namespace must be in the list."
	tA3         = "MODE is NEW_ARGO and Argo CD was not found after its install. The helm output is in the lines above."
	tA4         = "ARGO_NAMESPACE is not set and more than one namespace holds a ConfigMap argocd-cm. Set the chart value argoNamespace to the namespace of the Argo CD that rearm-cd is to use."
	tA5         = "MODE is EXISTING_ARGO, ARGO_NAMESPACE is not set and no namespace holds a ConfigMap argocd-cm. Install Argo CD, or set the chart value mode to STANDALONE."
	tA6         = "ARGO_NAMESPACE is not set and rearm-cd may not list ConfigMaps in all namespaces. Set the chart value argoNamespace."
	tA7         = "ARGO_NAMESPACE is not a namespace name (rule NAMESPACE)."
	tA8         = "MODE is NEW_ARGO, ARGO_NAMESPACE is not set, the namespace argocd holds no ConfigMap argocd-cm and another namespace does. rearm-cd installed nothing and uses no namespace it was not given. Set the chart value argoNamespace: to argocd to have rearm-cd install Argo CD there, or to the namespace of the Argo CD that rearm-cd is to use."
	tA9         = "MODE is NEW_ARGO, ARGO_NAMESPACE is not set and the ConfigMap argocd-cm could not be read in the namespace argocd. rearm-cd needs get on configmaps there."
	tDiscovered = "Argo CD namespace found by discovery"
	tArgoVer    = "7.7.7"
)

func readByName(ns string) rec {
	return cmdOf(KubectlApp, "get", "configmap", "argocd-cm", "--namespace="+ns, "--ignore-not-found", "--output=jsonpath={.metadata.uid}")
}

var listingOfSettings = cmdOf(KubectlApp, "get", "configmaps", "--all-namespaces",
	"--field-selector=metadata.name=argocd-cm", "--output=jsonpath={.items[*].metadata.namespace}")

// installLists are the commands of the install of Argo CD into ns.
func installLists(ns string) []rec {
	return []rec{
		cmdOf(KubectlApp, "get", "ns", "--", ns),
		cmdOf(KubectlApp, "create", "ns", ns),
		cmdOf(HelmApp, "repo", "add", "argo", "https://argoproj.github.io/argo-helm"),
		cmdOf(HelmApp, "repo", "update"),
		cmdOf(HelmApp, "upgrade", "--install", "--set=dex.enabled=false", "--set=notifications.enabled=false",
			"--set=applicationSet.enabled=false", "--set=configs.params.server.insecure=true",
			"--namespace="+ns, "argocd", "argo/argo-cd", "--version="+tArgoVer),
	}
}

// stopUnwind is what the recorder of exitProcess panics with.
type stopUnwind struct{}

// stopRecorder is rig X.
type stopRecorder struct {
	codes []int
}

// recordStops puts the recorder in place of exitProcess for one test.
func recordStops(t *testing.T) *stopRecorder {
	t.Helper()
	x := &stopRecorder{}
	orig := exitProcess
	exitProcess = func(code int) {
		x.codes = append(x.codes, code)
		panic(stopUnwind{})
	}
	t.Cleanup(func() { exitProcess = orig })
	return x
}

// run calls f and says whether it was stopped at start.
func (x *stopRecorder) run(f func()) (stopped bool) {
	defer func() {
		if v := recover(); v != nil {
			if _, ok := v.(stopUnwind); !ok {
				panic(v)
			}
			stopped = true
		}
	}()
	f()
	return false
}

// stopEntries are the log lines of stops at start.
func stopEntries(logs *observer.ObservedLogs) []observer.LoggedEntry {
	var out []observer.LoggedEntry
	for _, e := range logs.All() {
		if e.Message == "rearm-cd cannot start" {
			out = append(out, e)
		}
	}
	return out
}

func fieldOf(e observer.LoggedEntry, key string) (string, bool) {
	for _, f := range e.Context {
		if f.Key == key {
			return f.String, true
		}
	}
	return "", false
}

// stopReasonOf is the reason of the one stop line.
func stopReasonOf(t *testing.T, logs *observer.ObservedLogs) string {
	t.Helper()
	entries := stopEntries(logs)
	if len(entries) != 1 {
		t.Fatalf("%d lines rearm-cd cannot start, want 1", len(entries))
	}
	reason, _ := fieldOf(entries[0], "reason")
	return reason
}

// argoStart runs the start's part for Argo CD in a mode with the answers.
type argoStart struct {
	t       *testing.T
	r       *recorder
	x       *stopRecorder
	logs    *observer.ObservedLogs
	waits   []time.Duration
	info    ArgoInfo
	stopped bool
}

func startWith(t *testing.T, mode agentMode, value string, answer func(c command, n int) (runResult, error)) *argoStart {
	t.Helper()
	withAgentState(t)
	t.Setenv("ARGO_NAMESPACE", value)
	t.Setenv("ARGO_HELM_VERSION", tArgoVer)
	s := &argoStart{t: t}
	s.r = record(t, answer)
	waitBeforeRetry = func(d time.Duration) { s.waits = append(s.waits, d) }
	s.x = recordStops(t)
	s.logs = observeLog(t)
	s.stopped = s.x.run(func() { s.info = startArgo(mode) })
	return s
}

func (s *argoStart) wantStop(reason string) observer.LoggedEntry {
	s.t.Helper()
	if !s.stopped || !reflect.DeepEqual(s.x.codes, []int{1}) {
		s.t.Fatalf("stopped %v with %v, want one stop with 1", s.stopped, s.x.codes)
	}
	entries := stopEntries(s.logs)
	if len(entries) != 1 {
		s.t.Fatalf("%d stop lines", len(entries))
	}
	if got, _ := fieldOf(entries[0], "reason"); got != reason {
		s.t.Fatalf("reason\n got %q\nwant %q", got, reason)
	}
	return entries[0]
}

func (s *argoStart) wantRunning(ns string) {
	s.t.Helper()
	if s.stopped {
		s.t.Fatalf("stopped: %v", s.logs.All())
	}
	if !s.info.IsArgoEnabled || s.info.ArgoNamespace != ns {
		s.t.Fatalf("info %+v, want Argo CD in %s", s.info, ns)
	}
}

// none says that no recorded command matches.
func (s *argoStart) none(what string, match func(c rec) bool) {
	s.t.Helper()
	for _, c := range s.r.lists() {
		if match(c) {
			s.t.Errorf("%s: %v", what, c)
		}
	}
}

func holdsArg(c rec, text string) bool {
	for _, a := range c.Args {
		if strings.Contains(a, text) {
			return true
		}
	}
	return false
}

func isHelm(c rec) bool { return c.Program == HelmApp }

func isCreateOrApply(c rec) bool {
	return len(c.Args) > 0 && (c.Args[0] == "create" || c.Args[0] == "apply")
}

// answers scripts F per command: name is "read <ns>", "listing", or the
// program and first argument.
type script map[string][]func() (runResult, error)

func (sc script) answer(c command, _ int) (runResult, error) {
	key := string(c.program) + " " + c.args[0]
	if c.program == KubectlApp && len(c.args) > 2 && c.args[1] == "configmap" {
		key = "read " + strings.TrimPrefix(c.args[3], "--namespace=")
	}
	if c.program == KubectlApp && len(c.args) > 1 && c.args[1] == "configmaps" {
		key = "listing"
	}
	list := sc[key]
	if len(list) == 0 {
		return runResult{}, nil
	}
	next := list[0]
	if len(list) > 1 {
		sc[key] = list[1:]
	}
	return next()
}

func out(text string) func() (runResult, error) {
	return func() (runResult, error) { return runResult{Stdout: text}, nil }
}

func listingRefused() (runResult, error) {
	return failWith("", "Error from server (Forbidden): configmaps is forbidden")
}

func times(n int, f func() (runResult, error)) []func() (runResult, error) {
	var l []func() (runResult, error)
	for i := 0; i < n; i++ {
		l = append(l, f)
	}
	return l
}

// T-4200
func TestTheModeIsParsedOnceAndAnUnknownTextRunsAsExistingArgo(t *testing.T) {
	for _, c := range []struct {
		text  string
		mode  agentMode
		known bool
	}{
		{"STANDALONE", "STANDALONE", true},
		{"EXISTING_ARGO", "EXISTING_ARGO", true},
		{"NEW_ARGO", "NEW_ARGO", true},
		{"", "STANDALONE", true},
		{"standalone", "EXISTING_ARGO", false},
		{"ARGO", "EXISTING_ARGO", false},
	} {
		mode, known := parseMode(c.text)
		if mode != c.mode || known != c.known {
			t.Errorf("%q: %q %v, want %q %v", c.text, mode, known, c.mode, c.known)
		}
	}
}

// T-4201
func TestTheArgoNamespaceValueIsCheckedByTheNamespaceRule(t *testing.T) {
	withAgentState(t)
	for _, v := range []string{"<unset>", ""} {
		if v == "<unset>" {
			t.Setenv("ARGO_NAMESPACE", "x")
			os.Unsetenv("ARGO_NAMESPACE")
		} else {
			t.Setenv("ARGO_NAMESPACE", v)
		}
		x := recordStops(t)
		var isSet bool
		if x.run(func() { _, isSet = configuredArgoNamespace() }) || isSet {
			t.Errorf("%q: configured or stopped", v)
		}
	}
	t.Setenv("ARGO_NAMESPACE", "gitops")
	ns, isSet := configuredArgoNamespace()
	if !isSet || ns.String() != "gitops" {
		t.Errorf("gitops: %q %v", ns.String(), isSet)
	}
	for _, bad := range []string{"a b", "-x", strings.Repeat("a", 64)} {
		t.Setenv("ARGO_NAMESPACE", bad)
		x := recordStops(t)
		logs := observeLog(t)
		if !x.run(func() { configuredArgoNamespace() }) || !reflect.DeepEqual(x.codes, []int{1}) {
			t.Fatalf("%q: no stop with 1: %v", bad, x.codes)
		}
		if got := stopReasonOf(t, logs); got != tA7 {
			t.Errorf("%q: reason %q", bad, got)
		}
		for _, e := range logs.All() {
			if strings.Contains(fmt.Sprint(e.Message, e.Context), bad) {
				t.Errorf("%q: the value is logged: %v", bad, e)
			}
		}
	}
}

// T-4202: the configured namespace, read by one object.
func TestAConfiguredNamespaceIsReadByOneObject(t *testing.T) {
	s := startWith(t, ExistingArgoMode, "gitops", script{"read gitops": {out(tUid)}}.answer)
	s.wantRunning("gitops")
	assertCommands(t, s.r, readByName("gitops"))
}

// T-4203
func TestNoSettingsInTheConfiguredNamespaceIsAStopWithA1(t *testing.T) {
	s := startWith(t, ExistingArgoMode, "gitops", script{"read gitops": times(3, out(""))}.answer)
	e := s.wantStop(tA1)
	if ns, _ := fieldOf(e, "argoNamespace"); ns != "gitops" {
		t.Errorf("argoNamespace %q", ns)
	}
	assertCommands(t, s.r, readByName("gitops"), readByName("gitops"), readByName("gitops"))
	if !reflect.DeepEqual(s.waits, []time.Duration{2 * time.Second, 2 * time.Second}) {
		t.Errorf("waits %v", s.waits)
	}
	s.none("a helm command", isHelm)
}

// T-4204: could not ask is not "not there".
func TestAReadThatCannotAnswerIsAStopWithA2(t *testing.T) {
	for _, f := range []func() (runResult, error){
		func() (runResult, error) { return failWith("", "Error from server (Forbidden)") },
		out("not a uid!"),
	} {
		s := startWith(t, ExistingArgoMode, "gitops", script{"read gitops": times(3, f)}.answer)
		s.wantStop(tA2)
	}
}

// T-4205
func TestWithoutAValueExistingArgoTakesTheOneNamespaceFoundWithAWarning(t *testing.T) {
	s := startWith(t, ExistingArgoMode, "", script{"listing": {out("gitops")}}.answer)
	s.wantRunning("gitops")
	assertCommands(t, s.r, listingOfSettings)
	warned := 0
	for _, e := range s.logs.All() {
		if e.Message == tDiscovered {
			if ns, _ := fieldOf(e, "argoNamespace"); ns == "gitops" && e.Level.String() == "warn" {
				warned++
			}
		}
	}
	if warned != 1 {
		t.Errorf("%d warning lines with gitops", warned)
	}
}

// T-4206
func TestWithoutAValueExistingArgoStopsWithTwoNoneOrARefusedListing(t *testing.T) {
	s := startWith(t, ExistingArgoMode, "", script{"listing": {out("argocd gitops")}}.answer)
	e := s.wantStop(tA4)
	if found, _ := fieldOf(e, "found"); found != "argocd gitops" {
		t.Errorf("found %q", found)
	}
	assertCommands(t, s.r, listingOfSettings)
	s.none("--namespace=argocd", func(c rec) bool { return holdsArg(c, "--namespace=argocd") })

	s = startWith(t, ExistingArgoMode, "", script{"listing": times(3, out(""))}.answer)
	s.wantStop(tA5)
	assertCommands(t, s.r, listingOfSettings, listingOfSettings, listingOfSettings)
	s.none("--namespace=argocd", func(c rec) bool { return holdsArg(c, "--namespace=argocd") })

	s = startWith(t, ExistingArgoMode, "", script{"listing": times(3, listingRefused)}.answer)
	s.wantStop(tA6)
	assertCommands(t, s.r, listingOfSettings, listingOfSettings, listingOfSettings)
	s.none("--namespace=argocd", func(c rec) bool { return holdsArg(c, "--namespace=argocd") })
}

// T-4207: no text of a listing decides.
func TestNoListingOfPodsOrSecretsIsAsked(t *testing.T) {
	s := startWith(t, ExistingArgoMode, "gitops", func(c command, _ int) (runResult, error) {
		switch {
		case len(c.args) > 1 && c.args[1] == "pods":
			return runResult{Stdout: "x  argocd-fake\n"}, nil
		case len(c.args) > 1 && c.args[1] == "secrets":
			return runResult{Stdout: "other  my-argocd-initial-admin-secret\n"}, nil
		}
		return runResult{Stdout: tUid}, nil
	})
	s.wantRunning("gitops")
	s.none("a listing", func(c rec) bool {
		return holdsArg(c, "pods") || holdsArg(c, "secrets") || holdsArg(c, "-A") || holdsArg(c, "grep")
	})
}

// T-4208
func TestNewArgoInstallsIntoItsNamespaceAndReadsAgain(t *testing.T) {
	s := startWith(t, NewArgoMode, "", script{
		"read argocd": append(times(3, out("")), out(tUid)),
		"listing":     {out("")},
	}.answer)
	s.wantRunning("argocd")
	want := []rec{readByName("argocd"), readByName("argocd"), readByName("argocd"), listingOfSettings}
	want = append(want, installLists("argocd")...)
	want = append(want, readByName("argocd"))
	assertCommands(t, s.r, want...)
	if len(logHolding(s.logs, tDiscovered)) != 0 {
		t.Error("a warning line of a discovery")
	}
	s.none("the admin Secret", func(c rec) bool { return holdsArg(c, "argocd-initial-admin-secret") })

	s = startWith(t, NewArgoMode, "gitops", script{"read gitops": append(times(3, out("")), out(tUid))}.answer)
	s.wantRunning("gitops")
	want = []rec{readByName("gitops"), readByName("gitops"), readByName("gitops")}
	want = append(want, installLists("gitops")...)
	want = append(want, readByName("gitops"))
	assertCommands(t, s.r, want...)
	s.none("--all-namespaces", func(c rec) bool { return holdsArg(c, "--all-namespaces") })

	withAgentState(t)
	DryRun = true
	s = startDry(t)
	s.wantStop(tA3)
	s.none("a create", func(c rec) bool { return len(c.Args) > 0 && c.Args[0] == "create" })
	s.none("a helm command", isHelm)
}

// startDry is the second start of T-4208 under dry run.
func startDry(t *testing.T) *argoStart {
	t.Helper()
	t.Setenv("ARGO_NAMESPACE", "gitops")
	s := &argoStart{t: t}
	s.r = record(t, script{}.answer)
	s.x = recordStops(t)
	s.logs = observeLog(t)
	s.stopped = s.x.run(func() { s.info = startArgo(NewArgoMode) })
	return s
}

// T-4209: the install only when absent.
func TestNewArgoWithItsArgoCDInPlaceInstallsNothing(t *testing.T) {
	s := startWith(t, NewArgoMode, "gitops", script{"read gitops": {out(tUid)}}.answer)
	s.wantRunning("gitops")
	assertCommands(t, s.r, readByName("gitops"))
	s.none("a helm command", isHelm)
	s.none("a create", func(c rec) bool { return len(c.Args) > 0 && c.Args[0] == "create" })
}

// T-4210: the variable is read only in an Argo mode.
func TestStandaloneReadsNoArgoNamespace(t *testing.T) {
	s := startWith(t, StandaloneMode, "a b", nil)
	if s.stopped || s.info.IsArgoEnabled {
		t.Fatalf("stopped %v, info %+v", s.stopped, s.info)
	}
	assertCommands(t, s.r)
	if SecretsNamespace != "rearm-cd" {
		t.Errorf("the secrets namespace is %q", SecretsNamespace)
	}
}

// T-4212: an installed application is found.
func TestTheFirstInstallReadIsOneGetByNameOfTheFullResource(t *testing.T) {
	withAgentState(t)
	SecretsNamespace = "argocd"
	r := record(t, func(command, int) (runResult, error) { return runResult{Stdout: tUid}, nil })
	for _, name := range []string{"ns-a---shop", "ns-a---a.b"} {
		r.reset()
		state, err := argoApplicationState(uncheckedName(name))
		if err != nil || state != installStateInstalled || state.String() != "INSTALLED" {
			t.Errorf("%s: %v %v", name, state, err)
		}
		assertCommands(t, r, cmdOf(KubectlApp, "get", "applications.argoproj.io", "--namespace=argocd", "--ignore-not-found",
			"--output=jsonpath={.metadata.uid}", "--", name))
	}
}

// T-4213: "not there" and "could not ask" differ.
func TestTheFirstInstallReadTellsAbsentFromAnError(t *testing.T) {
	withAgentState(t)
	SecretsNamespace = "argocd"
	answer := func() (runResult, error) { return runResult{}, nil }
	record(t, func(command, int) (runResult, error) { return answer() })
	state, err := argoApplicationState(uncheckedName("ns-a---shop"))
	if err != nil || state != installStateAbsent || state.String() != "ABSENT" {
		t.Errorf("empty: %v %v", state, err)
	}
	for _, f := range []func() (runResult, error){
		func() (runResult, error) { return failWith("", "Error from server (Forbidden)") },
		out("not a uid!"),
	} {
		answer = f
		if _, err := argoApplicationState(uncheckedName("ns-a---shop")); err == nil {
			t.Error("no error")
		}
	}
}

// T-4267: an object in place before Argo CD is: never used as the namespace.
func TestNewArgoNeverTakesANamespaceFromTheListing(t *testing.T) {
	for _, c := range []struct{ listing, found string }{{"ns-x", "ns-x"}, {"ns-x ns-y", "ns-x ns-y"}} {
		s := startWith(t, NewArgoMode, "", script{
			"read argocd": times(3, out("")),
			"listing":     {out(c.listing)},
		}.answer)
		e := s.wantStop(tA8)
		if found, _ := fieldOf(e, "found"); found != c.found {
			t.Errorf("found %q", found)
		}
		assertCommands(t, s.r, readByName("argocd"), readByName("argocd"), readByName("argocd"), listingOfSettings)
		s.none("a helm command", isHelm)
		s.none("a create or an apply", isCreateOrApply)
		s.none("ns-x", func(c rec) bool { return holdsArg(c, "ns-x") })
		if len(logHolding(s.logs, tDiscovered)) != 0 {
			t.Error("a warning line of a discovery")
		}
	}
}

// T-4268: the agent's own Argo CD in argocd, the upgrade of E2.
func TestNewArgoWithItsArgoCDInArgocdAsksNoListing(t *testing.T) {
	s := startWith(t, NewArgoMode, "", script{"read argocd": {out(tUid)}, "listing": {out("ns-x gitops")}}.answer)
	s.wantRunning("argocd")
	assertCommands(t, s.r, readByName("argocd"))
	if len(stopEntries(s.logs)) != 0 || len(logHolding(s.logs, tDiscovered)) != 0 {
		t.Error("a stop or a warning line")
	}
}

// T-4269: a set value is never overridden.
func TestASetValueIsNeverOverriddenByTheListing(t *testing.T) {
	check := func(s *argoStart) {
		t.Helper()
		s.none("--all-namespaces", func(c rec) bool { return holdsArg(c, "--all-namespaces") })
		s.none("ns-x", func(c rec) bool { return holdsArg(c, "ns-x") })
	}
	s := startWith(t, ExistingArgoMode, "gitops", script{"read gitops": {out(tUid)}, "listing": {out("ns-x")}}.answer)
	s.wantRunning("gitops")
	assertCommands(t, s.r, readByName("gitops"))
	check(s)
	for _, ns := range []string{"gitops", "argocd"} {
		s = startWith(t, NewArgoMode, ns, script{"read " + ns: append(times(3, out("")), out(tUid)), "listing": {out("ns-x")}}.answer)
		s.wantRunning(ns)
		want := []rec{readByName(ns), readByName(ns), readByName(ns)}
		want = append(want, installLists(ns)...)
		want = append(want, readByName(ns))
		assertCommands(t, s.r, want...)
		check(s)
	}
}

// T-4270: the listing decides only between the install and a stop.
func TestTheListingInNewArgoDecidesOnlyBetweenTheInstallAndAStop(t *testing.T) {
	s := startWith(t, NewArgoMode, "", script{"read argocd": append(times(3, out("")), out(tUid)), "listing": {out("argocd")}}.answer)
	s.wantRunning("argocd")
	want := []rec{readByName("argocd"), readByName("argocd"), readByName("argocd"), listingOfSettings}
	want = append(want, installLists("argocd")...)
	want = append(want, readByName("argocd"))
	assertCommands(t, s.r, want...)

	s = startWith(t, NewArgoMode, "", script{"read argocd": times(3, out("")), "listing": times(3, listingRefused)}.answer)
	s.wantStop(tA6)
	assertCommands(t, s.r, readByName("argocd"), readByName("argocd"), readByName("argocd"), listingOfSettings, listingOfSettings, listingOfSettings)
	s.none("a helm command", isHelm)
	s.none("a create", func(c rec) bool { return len(c.Args) > 0 && c.Args[0] == "create" })

	s = startWith(t, NewArgoMode, "", script{"read argocd": times(3, listingRefused)}.answer)
	s.wantStop(tA9)
	s.none("--all-namespaces", func(c rec) bool { return holdsArg(c, "--all-namespaces") })
	s.none("a helm command", isHelm)
	s.none("a create", func(c rec) bool { return len(c.Args) > 0 && c.Args[0] == "create" })
}

// The stop at start: one error line and the code 1 (the door of S1).
func TestStopAtStartLogsOneLineAndEndsWithOne(t *testing.T) {
	withAgentState(t)
	x := recordStops(t)
	logs := observeLog(t)
	if !x.run(func() { StopAtStart("r", "argoNamespace", "gitops") }) || !reflect.DeepEqual(x.codes, []int{1}) {
		t.Fatalf("codes %v", x.codes)
	}
	entries := stopEntries(logs)
	if len(entries) != 1 || len(logs.All()) != 1 || entries[0].Level.String() != "error" {
		t.Fatalf("lines %v", logs.All())
	}
	if r, _ := fieldOf(entries[0], "reason"); r != "r" {
		t.Errorf("reason %q", r)
	}
	if ns, _ := fieldOf(entries[0], "argoNamespace"); ns != "gitops" {
		t.Errorf("argoNamespace %q", ns)
	}
}
