package cli

// The watcher's list and its values file: every namespace is checked before
// it reaches the watcher's chart, and the settings reach Helm in a file
// written by an encoder, never in a --set.

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

const (
	goldenWatcherUri   = "https://rearm.example.com"
	goldenWatcherChart = "oci://registry.example.com/library/rearm-watcher"
	goldenWatcherImage = "registry.example.com/library/rearm-watcher-app:1.0.0"
)

// The values file for ns-b and ns-a with the golden address, as the watcher
// chart's own tests read it; then the same with an image.
const goldenWatcherValuesFile = `{
  "namespace": "ns-a,ns-b",
  "rearmUri": "https://rearm.example.com"
}
`

const goldenWatcherValuesFileWithImage = `{
  "namespace": "ns-a,ns-b",
  "rearmUri": "https://rearm.example.com",
  "image": {
    "repository": "registry.example.com/library/rearm-watcher-app:1.0.0"
  }
}
`

// inWatcherWorkspace runs a test of the watcher in an empty directory, with
// the switch on, the golden address and chart, and the counts of the list's
// log line and the flag of the look forgotten, as after a start.
func inWatcherWorkspace(t *testing.T) {
	t.Helper()
	withAgentState(t)
	t.Chdir(t.TempDir())
	t.Setenv("REARM_URI", goldenWatcherUri)
	withWatcherConfig(t, "", "0.1.25", goldenWatcherChart)
	withWatcherSwitch(t, true)
	resetWatcherStart(t)
}

func withWatcherSwitch(t *testing.T, on bool) {
	t.Helper()
	orig := enableWatcher
	enableWatcher = on
	t.Cleanup(func() { enableWatcher = orig })
}

// resetWatcherStart forgets the counts of the list's log line and the flag of
// the look, as after a start of the process.
func resetWatcherStart(t *testing.T) {
	t.Helper()
	reset := func() {
		watchCountsMu.Lock()
		lastWatchCounts = nil
		watchCountsMu.Unlock()
		watcherOffMu.Lock()
		watcherOffSettled = false
		watcherOffMu.Unlock()
	}
	reset()
	t.Cleanup(reset)
}

// watcherDeploymentAnswer is the watcher's Deployment as kubectl prints it,
// with the variable NAMESPACE.
func watcherDeploymentAnswer(namespaces string) runResult {
	dep := map[string]interface{}{
		"spec": map[string]interface{}{"template": map[string]interface{}{"spec": map[string]interface{}{
			"containers": []interface{}{map[string]interface{}{
				"env": []interface{}{map[string]interface{}{"name": "NAMESPACE", "value": namespaces}},
			}},
		}}},
	}
	data, _ := json.Marshal(dep)
	return runResult{Stdout: string(data)}
}

// isWatcherDeploymentRead is the read of the running watcher's Deployment.
func isWatcherDeploymentRead(c command) bool {
	return c.program == KubectlApp && len(c.args) > 2 && c.args[0] == "get" && c.args[1] == "deployment" &&
		c.args[len(c.args)-1] == "--output=json"
}

// watcherInstalls are the recorded installs of the watcher.
func watcherInstalls(r *recorder) []rec {
	var out []rec
	for _, c := range helmOnly(r) {
		if len(c.Args) > 0 && c.Args[0] == "upgrade" {
			out = append(out, c)
		}
	}
	return out
}

func namespaceSet(names ...string) *map[string]bool {
	m := make(map[string]bool)
	for _, n := range names {
		m[n] = true
	}
	return &m
}

func listTexts(list []Namespace) []string {
	out := []string{}
	for _, ns := range list {
		out = append(out, ns.String())
	}
	return out
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s has mode %o, want %o", path, got, want)
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// T-3950: each element is checked as a namespace name; the reserved word is
// left out, also when a namespace of that name exists.
func TestEveryWatcherNamespaceIsCheckedAndTheReservedWordIsLeftOut(t *testing.T) {
	withClusterNamespaces(t, []string{"ns-a", "ns-b", "allnamespaces"}, nil)
	list, counts := watcherNamespaces([]string{"ns-b", "ns-a", "a b", "a;b", "a,b", "-x", "A", "", "allnamespaces"})
	if got := listTexts(list); !reflect.DeepEqual(got, []string{"ns-a", "ns-b"}) {
		t.Fatalf("list %q", got)
	}
	if counts.Refused != 6 || counts.Watched != 2 || counts.NotExisting != 0 || counts.Given != 8 {
		t.Fatalf("counts %+v", counts)
	}
}

// T-3951: where the cluster's namespaces cannot be listed, the names are
// still checked.
func TestWhereNamespacesCannotBeListedTheNamesAreStillChecked(t *testing.T) {
	withClusterNamespaces(t, nil, errors.New("forbidden"))
	list, counts := watcherNamespaces([]string{"ns-a", "not-yet", "A"})
	if got := listTexts(list); !reflect.DeepEqual(got, []string{"not-yet", "ns-a"}) {
		t.Fatalf("list %q", got)
	}
	if counts.Refused != 1 || counts.Watched != 2 || counts.NotExisting != 0 {
		t.Fatalf("counts %+v", counts)
	}
}

// T-3952: the values file, byte for byte, with its rights and no temporary
// file left.
func TestTheWatcherValuesFileIsWrittenByTheEncoder(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a", "ns-b"}, nil)
	record(t, nil)
	InstallWatcher(namespaceSet("ns-b", "ns-a"))
	data, err := os.ReadFile("workspace/watcher/values.json")
	if err != nil || string(data) != goldenWatcherValuesFile {
		t.Fatalf("values file %q %v, want %q", data, err, goldenWatcherValuesFile)
	}
	assertMode(t, "workspace/watcher/values.json", 0o600)
	assertMode(t, "workspace/watcher", 0o700)
	if got := dirNames(t, "workspace/watcher"); !reflect.DeepEqual(got, []string{"lastKnownWatcherHelmVersion", "objects.json", "rearm-watcher.tgz", "values.json"}) {
		t.Fatalf("files %q", got)
	}

	watcherImage = goldenWatcherImage
	InstallWatcher(namespaceSet("ns-b", "ns-a"))
	data, err = os.ReadFile("workspace/watcher/values.json")
	if err != nil || string(data) != goldenWatcherValuesFileWithImage {
		t.Fatalf("values file %q %v, want %q", data, err, goldenWatcherValuesFileWithImage)
	}
	assertMode(t, "workspace/watcher/values.json", 0o600)
	if got := dirNames(t, "workspace/watcher"); !reflect.DeepEqual(got, []string{"lastKnownWatcherHelmVersion", "objects.json", "rearm-watcher.tgz", "values.json"}) {
		t.Fatalf("files %q", got)
	}
}

// T-3953: the watcher's install command, argument for argument, with no
// --set, the release and the chart last after the dash, and three attempts.
func TestTheWatcherInstallHandsHelmTheValuesFile(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a", "ns-b"}, nil)
	failures := 0
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.program == HelmApp && failures > 0 {
			failures--
			return failWith("", "conflict")
		}
		return runResult{}, nil
	})
	want := func(force bool) rec {
		args := []string{"upgrade", "--install"}
		if force {
			args = append(args, "--server-side=true", "--force-conflicts")
		}
		args = append(args, "--namespace=rearm-cd", "--values=workspace/watcher/values.json",
			"--", "rearm-watcher", "workspace/watcher/rearm-watcher.tgz")
		return cmdOf(HelmApp, args...)
	}
	for _, force := range []bool{false, true} {
		r.reset()
		os.RemoveAll("workspace")
		r.cluster = newFakeCluster(t)
		ForceConflicts = force
		failures = 2
		InstallWatcher(namespaceSet("ns-b", "ns-a"))
		w := want(force)
		if got := watcherInstalls(r); !reflect.DeepEqual(got, []rec{w, w, w}) {
			t.Fatalf("force %v\n got: %v\nwant: %v", force, got, []rec{w, w, w})
		}
		for _, c := range r.lists() {
			for _, a := range c.Args {
				if strings.HasPrefix(a, "--set") {
					t.Fatalf("an argument begins with --set: %v", c)
				}
			}
		}
	}
}

// T-3954: an element with a comma makes no value of the chart.
func TestACommaInsideAnElementMakesNoChartValue(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a", "ns-b", "a", "b"}, nil)
	record(t, nil)
	InstallWatcher(namespaceSet("ns-a", "ns-b", "a,b"))
	v := readWatcherValues(t)
	var keys []string
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if !reflect.DeepEqual(keys, []string{"namespace", "rearmUri"}) || v["namespace"] != "ns-a,ns-b" {
		t.Fatalf("values %v", v)
	}
}

// T-3955: the empty list is installed, as today.
func TestTheEmptyWatcherListIsInstalled(t *testing.T) {
	for _, wanted := range [][]string{nil, {"A", "a b"}} {
		t.Run(strings.Join(wanted, "|"), func(t *testing.T) {
			inWatcherWorkspace(t)
			withClusterNamespaces(t, []string{"ns-a"}, nil)
			r := record(t, nil)
			InstallWatcher(namespaceSet(wanted...))
			if got := readWatcherValues(t)["namespace"]; got != "" {
				t.Fatalf("namespace %v", got)
			}
			data, _ := os.ReadFile("workspace/watcher/values.json")
			if !strings.Contains(string(data), `"namespace": ""`) {
				t.Fatalf("values file %q", data)
			}
			if len(watcherInstalls(r)) != 1 {
				t.Fatalf("installs %v", r.lists())
			}
		})
	}
}

// T-3956: no value is retyped or cut.
func TestNoWatcherValueIsRetypedOrCut(t *testing.T) {
	for _, ns := range []string{"123", "true", "null"} {
		t.Run(ns, func(t *testing.T) {
			inWatcherWorkspace(t)
			withClusterNamespaces(t, []string{ns}, nil)
			record(t, nil)
			InstallWatcher(namespaceSet(ns))
			if got, ok := readWatcherValues(t)["namespace"].(string); !ok || got != ns {
				t.Fatalf("namespace %#v", readWatcherValues(t)["namespace"])
			}
		})
	}
	for _, s := range []string{"a,b", "a b", "{x}", `a"b`, `a\b`} {
		t.Run(s, func(t *testing.T) {
			inWatcherWorkspace(t)
			withClusterNamespaces(t, []string{"ns-a"}, nil)
			t.Setenv("REARM_URI", s)
			watcherImage = s
			record(t, nil)
			InstallWatcher(namespaceSet("ns-a"))
			v := readWatcherValues(t)
			image, _ := v["image"].(map[string]interface{})
			if uri, ok := v["rearmUri"].(string); !ok || uri != s {
				t.Fatalf("rearmUri %#v", v["rearmUri"])
			}
			if repo, ok := image["repository"].(string); !ok || repo != s {
				t.Fatalf("image %#v", v["image"])
			}
		})
	}
}

// T-3957: when the agent installs is unchanged.
func TestTheWatcherIsInstalledOnlyWhenItsListOrVersionDiffers(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a", "ns-b"}, nil)
	r := record(t, func(c command, _ int) (runResult, error) {
		if isWatcherDeploymentRead(c) {
			return watcherDeploymentAnswer("ns-b,ns-a"), nil
		}
		return runResult{}, nil
	})
	writeFile(t, "workspace/watcher/lastKnownWatcherHelmVersion", "0.1.25")
	InstallWatcher(namespaceSet("ns-a", "ns-b"))
	if got := watcherInstalls(r); len(got) != 0 {
		t.Fatalf("installs %v", got)
	}
	if _, err := os.Stat("workspace/watcher/values.json"); !os.IsNotExist(err) {
		t.Fatalf("a values file was written: %v", err)
	}
	InstallWatcher(namespaceSet("ns-a"))
	if got := watcherInstalls(r); len(got) != 1 {
		t.Fatalf("installs %v", got)
	}
}

// T-3964: the line the workflow rewrites when a watcher chart is approved.
func TestThePinnedWatcherChartVersionKeepsTheWorkflowsAnchor(t *testing.T) {
	src, err := os.ReadFile("cli.go")
	if err != nil {
		t.Fatal(err)
	}
	anchor := regexp.MustCompile(`(?m)^\t\twatcherHelmVersion = "[^"]+"$`)
	if got := len(anchor.FindAll(src, -1)); got != 1 {
		t.Fatalf("%d lines match the workflow's anchor, want 1", got)
	}
}

// T-3965: a values file that cannot be written starts no install, and no
// record is written, so the next pass tries again. Since TPF-371 the chart
// step comes first and meets the file in the way: its line, no Helm at all.
func TestAValuesFileThatCannotBeWrittenStartsNoInstall(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	writeFile(t, "workspace/watcher", "not a directory")
	r := record(t, func(c command, _ int) (runResult, error) {
		if isWatcherDeploymentRead(c) {
			return watcherDeploymentAnswer("ns-b"), nil
		}
		return runResult{}, nil
	})
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	if got := helmOnly(r); len(got) != 0 {
		t.Fatalf("helm was started: %v", got)
	}
	// The first file of the step is the record of the watcher's Secret
	// (TPF-366): its write fails, and the step ends there.
	errorsLogged := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(errorsLogged) != 1 || !strings.HasPrefix(errorsLogged[0].Message, "the watcher's Secret could not be applied") {
		t.Fatalf("error lines %v", errorsLogged)
	}
	if data, err := os.ReadFile("workspace/watcher"); err != nil || string(data) != "not a directory" {
		t.Fatalf("the file in the way was changed: %q %v", data, err)
	}
}

// T-3966: the line of the list, on the first pass and when a count changes,
// at warning level while an element is refused; it never holds an element.
func TestTheWatcherListLineIsWrittenWhenItsCountsChange(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	record(t, func(c command, _ int) (runResult, error) {
		if isWatcherDeploymentRead(c) {
			return watcherDeploymentAnswer("ns-a"), nil
		}
		return runResult{}, nil
	})
	logs := observeLog(t)
	type seen struct {
		pass  int
		level zapcore.Level
		ctx   map[string]interface{}
	}
	var lines []seen
	for pass := 1; pass <= 4; pass++ {
		wanted := namespaceSet("ns-a", "Refused-Marker")
		if pass == 4 {
			wanted = namespaceSet("ns-a")
		}
		before := logs.Len()
		InstallWatcher(wanted)
		for _, e := range logs.All()[before:] {
			if e.Message == "watcher namespaces checked" {
				lines = append(lines, seen{pass, e.Level, e.ContextMap()})
			}
		}
	}
	want := []seen{
		{1, zapcore.WarnLevel, map[string]interface{}{"given": int64(2), "watched": int64(1), "refused": int64(1), "notExisting": int64(0)}},
		{4, zapcore.InfoLevel, map[string]interface{}{"given": int64(1), "watched": int64(1), "refused": int64(0), "notExisting": int64(0)}},
	}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("lines %+v, want %+v", lines, want)
	}
	if held := logHolding(logs, "Refused-Marker"); len(held) != 0 {
		t.Fatalf("an entry holds the element: %v", held)
	}
}
