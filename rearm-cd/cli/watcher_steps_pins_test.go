package cli

// Pins of the steps of the watcher's install and of its switch-off (second
// mutation round): the empty address that ends the agent, the pause between
// the tries, the one look of a start under dry run, the files the removal
// leaves, the namespace of the agent where the Secret's one differs, and the
// chart, the version and the key as a real deployment writes them.

import (
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fatalAsPanic turns a fatal line of the agent into a panic of the test, and
// returns what the log holds.
func fatalAsPanic(t *testing.T) *observer.ObservedLogs {
	t.Helper()
	core, logs := observer.New(zap.DebugLevel)
	orig := sugar
	sugar = zap.New(core, zap.OnFatal(zapcore.WriteThenPanic)).Sugar()
	t.Cleanup(func() { sugar = orig })
	return logs
}

// endsTheAgent says whether the install step ended the agent (a fatal line).
func endsTheAgent(t *testing.T, namespaces string) (ended bool) {
	t.Helper()
	defer func() {
		if recover() != nil {
			ended = true
		}
	}()
	installWatcherRoutine(namespaces)
	return false
}

// An empty address is an error of the watcher's step (TPF-373, P3): checked
// before the Secret, so no command and no file; one error line and one event
// per try, and the agent goes on. An address of one character is an address;
// the address of the values file is the one of REARM_URI.
func TestAnEmptyAddressIsAnErrorOfTheWatcherStepBeforeTheSecretAndAnyFile(t *testing.T) {
	inWatcherWorkspace(t)
	logs := fatalAsPanic(t)
	r := record(t, nil)
	DrainDeployFailures()
	for _, unset := range []bool{false, true} {
		r.reset()
		t.Setenv("REARM_URI", "")
		if unset {
			os.Unsetenv("REARM_URI")
		}
		if endsTheAgent(t, "ns-a") {
			t.Fatalf("an empty address (unset %v) ended the agent", unset)
		}
		assertCommands(t, r)
		if _, err := os.Lstat("workspace/watcher"); !os.IsNotExist(err) {
			t.Fatalf("something was made under workspace/watcher: %v", err)
		}
	}
	if fatal := logs.FilterLevelExact(zapcore.FatalLevel).All(); len(fatal) != 0 {
		t.Fatalf("fatal lines %v", fatal)
	}
	errs := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(errs) != 2 || errs[0].Message != "REARM_URI is not set, the watcher is not installed" || errs[1].Message != errs[0].Message {
		t.Fatalf("error lines %v", logs.All())
	}
	events := DrainDeployFailures()
	if len(events) != 2 || events[0].Phase != "WATCHER_INSTALL" || events[0].DeploymentName != "rearm-watcher" ||
		events[0].Message != "REARM_URI is not set, the watcher is not installed" {
		t.Fatalf("events %+v", events)
	}

	for _, uri := range []string{"x", "h", " ", "\n", "\t ", "https://Rearm.Example.com/A?b=C#d"} {
		os.RemoveAll("workspace")
		r.cluster = newFakeCluster(t)
		r.reset()
		t.Setenv("REARM_URI", uri)
		if endsTheAgent(t, "ns-a") {
			t.Fatalf("the address %q ended the agent", uri)
		}
		if got := readWatcherValues(t)["rearmUri"]; got != uri {
			t.Fatalf("address %q, want %q", got, uri)
		}
		if got := watcherInstalls(r); len(got) != 1 {
			t.Fatalf("helm commands %v", got)
		}
	}
}

// The pause between the tries is two seconds after each failed try, and the
// tries stop at the first success.
func TestThePauseBetweenTheTriesIsTwoSecondsAfterEachFailedTry(t *testing.T) {
	var events []string
	failures := 3
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.program == HelmApp {
			events = append(events, "helm")
			if failures > 0 {
				failures--
				return failWith("", "conflict")
			}
		}
		return runResult{}, nil
	})
	waitBeforeRetry = func(d time.Duration) { events = append(events, "pause "+d.String()) }
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	if got, want := strings.Join(events, ","), "helm,pause 2s,helm,pause 2s,helm,pause 2s"; got != want {
		t.Fatalf("events %s, want %s", got, want)
	}
	var lines []string
	for _, e := range logs.FilterMessageSnippet("Could not install watcher").All() {
		lines = append(lines, e.Level.String()+" "+e.Message)
	}
	want := []string{"warn Could not install watcher, retries left = 2", "warn Could not install watcher, retries left = 1", "warn Could not install watcher, retries left = 0"}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("lines %q, want %q", lines, want)
	}

	events, failures = nil, 1
	os.RemoveAll("workspace")
	r.cluster = newFakeCluster(t)
	InstallWatcher(namespaceSet("ns-a"))
	if got, want := strings.Join(events, ","), "helm,pause 2s,helm"; got != want {
		t.Fatalf("events %s, want %s", got, want)
	}
}

// With the switch off, no record and DRY_RUN the look is made once per start,
// as without DRY_RUN, and a real pass after a dry one does not look again.
func TestUnderDryRunTheLookIsMadeOncePerStartToo(t *testing.T) {
	for _, dry := range []bool{false, true} {
		switchedOff(t)
		DryRun = dry
		r := record(t, nil)
		logs := observeLog(t)
		for i := 0; i < 3; i++ {
			InstallWatcher(namespaceSet("ns-a"))
		}
		assertCommands(t, r, theLook)
		assertOneLine(t, logs, "watcher is switched off: no watcher is recorded and none is present", zapcore.InfoLevel,
			map[string]interface{}{"namespace": "rearm-cd"})
		DryRun = !dry
		InstallWatcher(namespaceSet("ns-a"))
		assertCommands(t, r, theLook)
	}
}

// treeOf lists every file and directory under the workspace with its content.
func treeOf(t *testing.T) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir("workspace", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			tree[path+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		tree[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// The removal takes the values file and the record and nothing else: not the
// files of the other steps, not a file that looks like one of the two, not
// the directory, whatever is in it.
func TestTheRemovalKeepsEveryFileButTheValuesFileAndTheRecord(t *testing.T) {
	switchedOff(t)
	withWatcherRecord(t)
	for _, f := range []string{
		"workspace/sealedCert.pem", "workspace/ns-a---shop/recordedDeployedData", "workspace/ns-a---shop/values.json",
		"workspace/watcher/other", "workspace/watcher/values.json.bak", "workspace/watcher/lastKnownWatcherHelmVersion.old",
		"workspace/watcher/.values-1.json", "workspace/watcher/sub/values.json", "workspace/values.json",
		"workspace/lastKnownWatcherHelmVersion",
	} {
		writeFile(t, f, "keep "+f)
	}
	before := treeOf(t)
	record(t, nil)
	InstallWatcher(namespaceSet("ns-a"))
	after := treeOf(t)
	want := map[string]string{}
	for k, v := range before {
		if k != watcherRecordPath && k != watcherValuesPath {
			want[k] = v
		}
	}
	if !reflect.DeepEqual(after, want) {
		var left []string
		for k := range after {
			left = append(left, k)
		}
		sort.Strings(left)
		t.Fatalf("what is left: %q", left)
	}
}

// Where the namespace of the agent and the one of the Secrets differ (the
// agent next to an Argo CD of its own), every step of the watcher is in the
// agent's namespace: the read of the watcher, the Secret, Helm, the removal,
// the look and the fields of the lines.
func TestEveryWatcherStepIsInTheNamespaceOfTheAgentNotOfTheSecrets(t *testing.T) {
	inWatcherWorkspace(t)
	RearmCdNamespace, SecretsNamespace = "agents-1", "argocd"
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	withHubKeyOf(t, "id-1", "key-1")
	r := record(t, func(c command, _ int) (runResult, error) {
		if isWatcherDeploymentRead(c) {
			return watcherDeploymentAnswer("ns-b"), nil
		}
		return runResult{}, nil
	})
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r,
		cmdOf(KubectlApp, "get", "deployment", "rearm-watcher-deployment", "--namespace=agents-1", "--output=json"),
		watcherSecretRead("agents-1"),
		createFromInput,
		watcherPullOf("0.1.25", goldenWatcherChart),
		cmdOf(HelmApp, "upgrade", "--install", "--namespace=agents-1", "--values=workspace/watcher/values.json",
			"--", "rearm-watcher", "workspace/watcher/rearm-watcher.tgz"))
	assertWatcherSecretInput(t, r.cmds[2].SecretInput, "agents-1", "id-1", "key-1")

	withWatcherSwitch(t, false)
	r = record(t, nil)
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, cmdOf(HelmApp, "uninstall", "--namespace=agents-1", "--ignore-not-found", "--", "rearm-watcher"))
	fields := map[string]interface{}{"namespace": "agents-1", "release": "rearm-watcher"}
	assertOneLine(t, logs, watcherOffRemoving, zapcore.InfoLevel, fields)
	assertOneLine(t, logs, watcherOffRemoved, zapcore.InfoLevel, fields)

	resetWatcherStart(t)
	r = record(t, nil)
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, cmdOf(KubectlApp, "get", "deployment", "rearm-watcher-deployment", "--namespace=agents-1",
		"--ignore-not-found", "--output=jsonpath={.metadata.uid}"))
	assertOneLine(t, logs, watcherOffAbsent, zapcore.InfoLevel, map[string]interface{}{"namespace": "agents-1"})

	record(t, func(command, int) (runResult, error) { return failWith("", "x") })
	logs = observeLog(t)
	writeFile(t, watcherRecordPath, "0.1.25")
	InstallWatcher(namespaceSet("ns-a"))
	assertOneLine(t, logs, watcherOffNotRemoved, zapcore.ErrorLevel,
		map[string]interface{}{"namespace": "agents-1", "release": "rearm-watcher", "error": "exit status 1"})
	assertOneLine(t, logs, watcherOffRemoving, zapcore.InfoLevel, fields)
	os.Remove(watcherRecordPath)
	resetWatcherStart(t)
	InstallWatcher(namespaceSet("ns-a"))
	if got := entriesWith(logs, watcherOffUnknown); len(got) != 1 || !reflect.DeepEqual(got[0].ContextMap(), map[string]interface{}{"namespace": "agents-1"}) {
		t.Fatalf("lines %v", logs.All())
	}

	resetWatcherStart(t)
	record(t, func(command, int) (runResult, error) { return runResult{Stdout: "uid-1"}, nil })
	InstallWatcher(namespaceSet("ns-a"))
	if got := entriesWith(logs, watcherOffPresent); len(got) != 1 ||
		!reflect.DeepEqual(got[0].ContextMap(), map[string]interface{}{"namespace": "agents-1", "deployment": "rearm-watcher-deployment"}) {
		t.Fatalf("lines %v", logs.All())
	}
}

// The chart, the version and the key as a real deployment writes them reach
// the pull, the install command, the record and the Secret's manifest as they
// are; a pass with the same version and list that follows starts nothing.
// Since TPF-371 the install takes the stored archive named by the address's
// last part; an address that breaks CHART_ADDRESS is T-4079's.
func TestTheChartTheVersionAndTheKeyOfRealShapesReachTheCommandsAsTheyAre(t *testing.T) {
	passWith := func(version, chart, stored string, force bool) {
		inWatcherWorkspace(t)
		withWatcherConfig(t, "", version, chart)
		ForceConflicts = force
		withClusterNamespaces(t, []string{"ns-a"}, nil)
		live := ""
		r := record(t, func(c command, _ int) (runResult, error) {
			if isWatcherDeploymentRead(c) {
				return watcherDeploymentAnswer(live), nil
			}
			return runResult{}, nil
		})
		InstallWatcher(namespaceSet("ns-a"))
		upgrade := []string{"upgrade", "--install"}
		if force {
			upgrade = append(upgrade, "--server-side=true", "--force-conflicts")
		}
		upgrade = append(upgrade, "--namespace=rearm-cd", "--values=workspace/watcher/values.json", "--", "rearm-watcher", stored)
		if got, want := helmOnly(r), []rec{watcherPullOf(version, chart), cmdOf(HelmApp, upgrade...)}; !reflect.DeepEqual(got, want) {
			t.Errorf("chart %q version %q force %v:\n got %v\nwant %v", chart, version, force, got, want)
		}
		if got := readFile(t, watcherRecordPath); got != version {
			t.Errorf("chart %q version %q: record %q", chart, version, got)
		}
		live = "ns-a"
		r.reset()
		InstallWatcher(namespaceSet("ns-a"))
		if got := helmOnly(r); len(got) != 0 {
			t.Errorf("chart %q version %q: the next pass started %v", chart, version, got)
		}
	}
	for _, version := range []string{"0.1.25", "V1.2.3", "1.0.0-RC.1+Build.5", "v0.1.25-beta.2", "10.20.30", "1.0.0", "1.2.0", "2.0.0", "0.0.0", " 1.0.0 ", "1.0.0\n", "1", "1.0.0-0"} {
		passWith(version, goldenWatcherChart, "workspace/watcher/rearm-watcher.tgz", false)
		passWith(version, goldenWatcherChart, "workspace/watcher/rearm-watcher.tgz", true)
	}
	for chart, stored := range map[string]string{
		"oci://registry.example.com:5000/Team/rearm-watcher": "workspace/watcher/rearm-watcher.tgz",
		"registry.example.com/library/rearm-watcher":         "workspace/watcher/rearm-watcher.tgz",
		"https://charts.example.com/Rearm-Watcher":           "workspace/watcher/Rearm-Watcher.tgz",
		"oci://mirror.example.com/charts/watcher-mirror":     "workspace/watcher/watcher-mirror.tgz",
	} {
		passWith("0.1.25", chart, stored, false)
	}

	for _, key := range []string{"AbC+/Zz=", "eyJwYXlsb2FkIjoiK/8rIn0=AbC+/Zz", "Id-ABC_def.123", "k=v", "a b\tc", " k ", "k\n", strings.Repeat("Ab+/", 40) + "==", "\xffk"} {
		inWatcherWorkspace(t)
		withHubKeyOf(t, key, key)
		r := record(t, nil)
		applyWatcherSecret()
		assertCommands(t, r, watcherSecretRead("rearm-cd"), createFromInput)
		assertWatcherSecretInput(t, r.cmds[1].SecretInput, "rearm-cd", key, key)
	}
}

// withHubKeyOf puts the hub key in the environment and reads it as the start
// of the agent does.
func withHubKeyOf(t *testing.T, id, key string) {
	t.Helper()
	withHubKey(t)
	t.Cleanup(clearSecretSetsForTest)
	t.Setenv("REARM_APIKEYID", id)
	t.Setenv("REARM_APIKEY", key)
	readHubKey()
}

// assertWatcherSecretInput compares the whole manifest given to kubectl for
// the watcher's Secret.
func assertWatcherSecretInput(t *testing.T, input, namespace, id, key string) {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal([]byte(input), &got); err != nil {
		t.Fatalf("the Secret %q: %v", input, err)
	}
	want := map[string]any{"apiVersion": "v1", "kind": "Secret",
		"metadata": map[string]any{"name": "rearm-watcher", "namespace": namespace, "annotations": map[string]any{"reliza.io/agent-namespace": namespace}},
		"data": map[string]any{
			"rearm-api-id":  base64.StdEncoding.EncodeToString([]byte(id)),
			"rearm-api-key": base64.StdEncoding.EncodeToString([]byte(key))}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the Secret\n got: %v\nwant: %v", got, want)
	}
}

// Only the word false switches the watcher off: no other word of refusal in
// any language of the operators, in any case, switches it off with it.
func TestNoOtherWordOfRefusalSwitchesTheWatcherOff(t *testing.T) {
	for _, word := range []string{
		"disabled", "disable", "n", "N", "no", "No", "NO", "nein", "non", "off", "OFF", "Off", "0", "00", "f", "F", "nay", "never", "none", "None",
		"null", "nil", "inactive", "stop", "stopped", "skip", "false1", "ofF", "an", "ni", "nope", "negative", "disabled=true", "enable=false",
		"-", "--", "x", "X", "2", "-1", "1", "true", "yes", "y", "on", "enabled", "enable",
	} {
		if !parseEnableWatcher(word) {
			t.Errorf("%q switches the watcher off", word)
		}
	}
}

// A failed uninstall settles nothing: when the record is gone by the next
// pass (taken away by hand), the look is made then.
func TestAFailedUninstallDoesNotSettleTheLook(t *testing.T) {
	switchedOff(t)
	withWatcherRecord(t)
	r := record(t, func(c command, _ int) (runResult, error) { return failWith("", "unreachable") })
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theUninstall)
	if err := os.Remove(watcherRecordPath); err != nil {
		t.Fatal(err)
	}
	r = record(t, nil)
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theLook)
}

// The answer of the cluster to the listing of its namespaces is read at any
// blank between the names, and an empty answer is no namespace.
func TestTheListingOfNamespacesIsReadAtAnyBlank(t *testing.T) {
	inWatcherWorkspace(t)
	for _, c := range []struct {
		answer string
		want   []string
	}{
		{"ns-a ns-b", []string{"ns-a", "ns-b"}},
		{"ns-a\tns-b\nns-c", []string{"ns-a", "ns-b", "ns-c"}},
		{" ns-a  ns-b \n", []string{"ns-a", "ns-b"}},
		{"ns-a\nns-b\n", []string{"ns-a", "ns-b"}},
		{"ns-a", []string{"ns-a"}},
		{"", nil},
		{" \n ", nil},
	} {
		record(t, func(command, int) (runResult, error) { return runResult{Stdout: c.answer}, nil })
		got, err := listClusterNamespaces()
		if err != nil || len(got) != len(c.want) {
			t.Errorf("answer %q: %v %v, want %q", c.answer, got, err, c.want)
			continue
		}
		for _, n := range c.want {
			if !got[n] {
				t.Errorf("answer %q: %v lacks %q", c.answer, got, n)
			}
		}
	}
}

// A list with no name to look up asks the cluster nothing: no command starts
// for nothing wanted, for a set with no names, or for elements that were all
// refused; and the answer of the cluster is read exactly: a name that the
// cluster lists in other letters is not the name that was asked for.
func TestAListWithNoNameToLookUpAsksTheClusterNothingAndTheAnswerIsReadExactly(t *testing.T) {
	inWatcherWorkspace(t)
	r := record(t, nil)
	for _, wanted := range [][]string{nil, {}, {"A", ",", "a b"}, {"allnamespaces"}, {"", ""}} {
		list, counts := watcherNamespaces(wanted)
		if len(list) != 0 || counts.Watched != 0 || counts.NotExisting != 0 {
			t.Errorf("wanted %q: %v %+v", wanted, listTexts(list), counts)
		}
	}
	InstallWatcher(namespaceSet())
	InstallWatcher(nil)
	for _, c := range r.lists() {
		if len(c.Args) > 1 && c.Args[0] == "get" && c.Args[1] == "namespaces" {
			t.Fatalf("the cluster was asked for its namespaces: %v", r.lists())
		}
	}

	r = record(t, func(command, int) (runResult, error) { return runResult{Stdout: "NS-A ns-b"}, nil })
	list, counts := watcherNamespaces([]string{"ns-a", "ns-b"})
	if got := listTexts(list); !reflect.DeepEqual(got, []string{"ns-b"}) || counts != (watchCounts{Given: 2, Watched: 1, NotExisting: 1}) {
		t.Fatalf("list %q counts %+v", got, counts)
	}
	if len(r.cmds) != 1 {
		t.Fatalf("commands %v", r.lists())
	}
}
