package cli

// TPF-371 (TPF-343 child 5, design 3.9): the watcher's chart is pulled at
// its version, compared with watcherHelmDigest and installed from the stored
// file; an archive that matches no digest, or a digest that cannot be
// compared, installs nothing. Expected digests are written out as sha256sum
// prints them.

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const (
	// shopChart is the watcher's chart address of these tests; its last part
	// names the stored archive shop.tgz.
	shopChart = "oci://registry.example.com/charts/shop"
	// otherFixtureSha256 is what sha256sum prints for
	// testdata/shop-1.2.3-other.tgz.
	otherFixtureSha256 = "3030fc60cb2c69a36df7a9fd0875218ba1362770eb173a4ae64894d4482238f0"
)

var shopPull = cmdOf(HelmApp, "pull", "--version=1.2.3", "--destination=workspace/watcher/.pull/pad/out", "--", shopChart)

var shopInstall = cmdOf(HelmApp, "upgrade", "--install", "--namespace=rearm-cd", "--values=workspace/watcher/values.json",
	"--", "rearm-watcher", "workspace/watcher/shop.tgz")

// watcherDueWorld is a watcher workspace in which an install is due: no
// record, and the running watcher has another list than the pass. The pull of
// the watcher's chart leaves the bytes (F); the test reads the log.
func watcherDueWorld(t *testing.T, leaves []byte) (*recorder, *observer.ObservedLogs) {
	t.Helper()
	inWatcherWorkspace(t)
	withWatcherConfig(t, "", "1.2.3", shopChart)
	watcherHelmDigest = "sha256:" + watcherFixtureSha256
	watcherPullLeaves = nil
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	r := record(t, func(c command, _ int) (runResult, error) {
		if isWatcherDeploymentRead(c) {
			return watcherDeploymentAnswer("ns-b"), nil
		}
		if isWatcherPull(c) {
			if err := os.WriteFile(watcherDestination+"/shop-1.2.3.tgz", leaves, 0600); err != nil {
				t.Fatal(err)
			}
		}
		return runResult{}, nil
	})
	return r, observeLog(t)
}

// withWatcherClock sets the clock of the ten-minute limit.
func withWatcherClock(t *testing.T, at *time.Time) {
	t.Helper()
	orig := chartClock
	chartClock = func() time.Time { return *at }
	t.Cleanup(func() { chartClock = orig })
}

func assertNoDownloadLeft(t *testing.T) {
	t.Helper()
	for _, p := range []string{"workspace/watcher/.pull", "workspace/watcher/.unpack", "workspace/watcher/shop"} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%s is there: %v", p, err)
		}
	}
}

func tgzNames(t *testing.T) []string {
	t.Helper()
	var out []string
	entries, _ := os.ReadDir("workspace/watcher")
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tgz") {
			out = append(out, e.Name())
		}
	}
	return out
}

// assertWatcherRefusedLine checks the one warning chart refused with the key
// watcher and its fields.
func assertWatcherRefusedLine(t *testing.T, logs *observer.ObservedLogs, fields map[string]interface{}) {
	t.Helper()
	got := entriesWith(logs, "chart refused")
	if len(got) != 1 {
		t.Fatalf("%d lines chart refused, want 1: %v", len(got), logs.All())
	}
	ctx := got[0].ContextMap()
	if named, ok := ctx["named"].([]interface{}); ok {
		var texts []string
		for _, n := range named {
			texts = append(texts, n.(string))
		}
		ctx["named"] = texts
	}
	if got[0].Level != zapcore.WarnLevel || !reflect.DeepEqual(ctx, fields) {
		t.Fatalf("line at %v with %v, want %v", got[0].Level, ctx, fields)
	}
}

var mismatchFields = map[string]interface{}{
	"key":       "watcher",
	"namespace": "rearm-cd",
	"rule":      "CHART_DIGEST",
	"computed":  "sha256:" + otherFixtureSha256,
	"named":     []string{"sha256:" + watcherFixtureSha256},
}

// T-4070: with the fixture's digest the chart is pulled into
// workspace/watcher/.pull/pad/out, compared, stored as shop.tgz and installed
// from that file without --version; nothing is unpacked and .pull is gone.
func TestTheWatchersChartIsPulledComparedAndInstalledFromTheFile(t *testing.T) {
	r, logs := watcherDueWorld(t, watcherFixtureBytes)
	InstallWatcher(namespaceSet("ns-a"))
	if got, want := helmOnly(r), []rec{shopPull, shopInstall}; !reflect.DeepEqual(got, want) {
		t.Fatalf("helm commands\n got %v\nwant %v", got, want)
	}
	assertNoDownloadLeft(t)
	if data, err := os.ReadFile("workspace/watcher/shop.tgz"); err != nil || string(data) != string(watcherFixtureBytes) {
		t.Fatalf("the stored archive is not the pulled one: %v", err)
	}
	assertMode(t, "workspace/watcher/shop.tgz", 0o600)
	if got := tgzNames(t); !reflect.DeepEqual(got, []string{"shop.tgz"}) {
		t.Fatalf("archives %q", got)
	}
	if got := readFile(t, watcherRecordPath); got != "1.2.3" {
		t.Fatalf("record %q", got)
	}
	if got := entriesWith(logs, "chart refused"); len(got) != 0 {
		t.Fatalf("a refusal was logged: %v", got)
	}
}

// T-4071: an install is due and the pull leaves the other fixture: no
// install, no record, no archive stored, no values file, one line chart
// refused with the key watcher. A pass one minute later pulls nothing and logs
// the line again; ten minutes after the refusal the chart is pulled again, and
// so it is at once for another digest.
func TestAWatcherChartThatMatchesNoDigestIsNotInstalledAndNotPulledForTenMinutes(t *testing.T) {
	r, logs := watcherDueWorld(t, watcherOtherBytes)
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	withWatcherClock(t, &now)
	InstallWatcher(namespaceSet("ns-a"))
	if got := helmOnly(r); !reflect.DeepEqual(got, []rec{shopPull}) {
		t.Fatalf("helm commands %v: want the pull and no install", got)
	}
	if last := r.lists()[len(r.lists())-1]; !reflect.DeepEqual(last, shopPull) {
		t.Fatalf("the last command is %v, want the pull", last)
	}
	if exists(watcherRecordPath) || exists(watcherValuesPath) {
		t.Fatal("the record or the values file was written for a refused chart")
	}
	if got := tgzNames(t); len(got) != 0 {
		t.Fatalf("archives stored: %q", got)
	}
	assertNoDownloadLeft(t)
	assertWatcherRefusedLine(t, logs, mismatchFields)

	for _, step := range []struct {
		after time.Duration
		pulls int
	}{{time.Minute, 0}, {9*time.Minute + 59*time.Second, 0}, {10 * time.Minute, 1}} {
		now = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC).Add(step.after)
		r.reset()
		logs.TakeAll()
		InstallWatcher(namespaceSet("ns-a"))
		pulls := 0
		for _, c := range helmOnly(r) {
			if !reflect.DeepEqual(c, shopPull) {
				t.Fatalf("after %v: %v", step.after, c)
			}
			pulls++
		}
		if pulls != step.pulls {
			t.Fatalf("after %v: %d pulls, want %d", step.after, pulls, step.pulls)
		}
		assertWatcherRefusedLine(t, logs, mismatchFields)
	}

	// The refusal was taken again at 10:10; one minute later another digest
	// is pulled at once.
	now = now.Add(time.Minute)
	watcherHelmDigest = "sha256:" + strings.Repeat("ab", 32)
	r.reset()
	InstallWatcher(namespaceSet("ns-a"))
	if got := helmOnly(r); !reflect.DeepEqual(got, []rec{shopPull}) {
		t.Fatalf("another digest: %v", got)
	}
}

// T-4072: a version of one's own needs its digest; a digest text that cannot
// be compared is refused before the pull and never read as "none"; the
// variable absent or empty gives the default of cli.go.
func TestAWatcherVersionOfOnesOwnNeedsItsDigestAndADigestTextIsNeverNone(t *testing.T) {
	t.Run("a version of one's own with the digest left", func(t *testing.T) {
		r, logs := watcherDueWorld(t, watcherOtherBytes)
		watcherHelmVersion = "1.2.4"
		InstallWatcher(namespaceSet("ns-a"))
		want := cmdOf(HelmApp, "pull", "--version=1.2.4", "--destination=workspace/watcher/.pull/pad/out", "--", shopChart)
		if got := helmOnly(r); !reflect.DeepEqual(got, []rec{want}) {
			t.Fatalf("helm commands %v", got)
		}
		if exists(watcherRecordPath) {
			t.Fatal("the record was written")
		}
		assertWatcherRefusedLine(t, logs, mismatchFields)
	})
	for name, c := range map[string]struct{ digest, reason string }{
		"sha256 of 63 characters":   {"sha256:" + watcherFixtureSha256[:63], "wrong length"},
		"md5 and 32 characters":     {"md5:0123456789abcdef0123456789abcdef", "only md5 or sha1"},
		"sha1 and 40 characters":    {"sha1:0123456789abcdef0123456789abcdef01234567", "only md5 or sha1"},
		"sha512 of 64 characters":   {"sha512:" + watcherFixtureSha256, "wrong length"},
		"a bare value":              {watcherFixtureSha256, "not a digest"},
		"an algorithm and no value": {"sha256:", "not a digest"},
		"an unknown algorithm":      {"blake3:" + watcherFixtureSha256, "not a digest"},
		"a value that is no hex":    {"sha256:" + strings.Repeat("g", 64), "not a digest"},
	} {
		t.Run(name, func(t *testing.T) {
			r, logs := watcherDueWorld(t, watcherFixtureBytes)
			watcherHelmDigest = c.digest
			InstallWatcher(namespaceSet("ns-a"))
			if got := helmOnly(r); len(got) != 0 {
				t.Fatalf("helm was started: %v", got)
			}
			if exists(watcherRecordPath) || exists(watcherValuesPath) {
				t.Fatal("the record or the values file was written")
			}
			assertWatcherRefusedLine(t, logs, map[string]interface{}{
				"key": "watcher", "namespace": "rearm-cd", "rule": "CHART_DIGEST", "reason": c.reason,
			})
		})
	}
	for _, unset := range []bool{true, false} {
		origVersion, origDigest, origChart, origImage := watcherHelmVersion, watcherHelmDigest, watcherHelmChart, watcherImage
		t.Cleanup(func() {
			watcherHelmVersion, watcherHelmDigest, watcherHelmChart, watcherImage = origVersion, origDigest, origChart, origImage
		})
		t.Setenv("WATCHER_HELM_DIGEST", "")
		if unset {
			os.Unsetenv("WATCHER_HELM_DIGEST")
		}
		t.Setenv("WATCHER_HELM_VERSION", "")
		readWatcherSettings()
		if watcherHelmDigest != defaultOfCliGo(t, "watcherHelmDigest") || watcherHelmVersion != defaultOfCliGo(t, "watcherHelmVersion") {
			t.Fatalf("unset %v: digest %q version %q, want the defaults", unset, watcherHelmDigest, watcherHelmVersion)
		}
		t.Setenv("WATCHER_HELM_DIGEST", "sha256:"+watcherFixtureSha256)
		readWatcherSettings()
		if watcherHelmDigest != "sha256:"+watcherFixtureSha256 {
			t.Fatalf("the variable is not read: %q", watcherHelmDigest)
		}
	}
	// The default digest is one the agent compares: sha256 with 64
	// characters.
	if _, reason := watcherDigests(defaultOfCliGo(t, "watcherHelmDigest")); reason != "" {
		t.Fatalf("the default digest cannot be compared: %s", reason)
	}
}

// T-4073: the workflow moves both defaults of cli.go with one sed each; each
// expression matches exactly one line, and the default digest is a usable
// sha256.
func TestTheWorkflowsExpressionsMatchOneDefaultLineEach(t *testing.T) {
	src, err := os.ReadFile("cli.go")
	if err != nil {
		t.Fatal(err)
	}
	version := regexp.MustCompile(`(?m)^\t\twatcherHelmVersion = ".*"$`).FindAll(src, -1)
	digest := regexp.MustCompile(`(?m)^\t\twatcherHelmDigest = ".*"$`).FindAll(src, -1)
	if len(version) != 1 || len(digest) != 1 {
		t.Fatalf("%d version lines and %d digest lines match the workflow's expressions, want 1 each", len(version), len(digest))
	}
	if !regexp.MustCompile(`^\t\twatcherHelmDigest = "sha256:[0-9a-f]{64}"$`).Match(digest[0]) {
		t.Fatalf("the default digest is no sha256 of 64 lower-case characters: %q", digest[0])
	}
	if _, reason := watcherDigests(defaultOfCliGo(t, "watcherHelmDigest")); reason != "" {
		t.Fatalf("the default digest cannot be compared: %s", reason)
	}
}

// T-4074: nothing is due for the watcher (the running list is the pass's and
// the record names the version): no pull, no Helm.
func TestNothingDueForTheWatcherPullsNothing(t *testing.T) {
	inWatcherWorkspace(t)
	watcherPullLeaves = nil
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	writeFile(t, watcherRecordPath, "0.1.25")
	r := record(t, func(c command, _ int) (runResult, error) {
		if isWatcherDeploymentRead(c) {
			return watcherDeploymentAnswer("ns-a"), nil
		}
		return runResult{}, nil
	})
	InstallWatcher(namespaceSet("ns-a"))
	if got := helmOnly(r); len(got) != 0 {
		t.Fatalf("helm was started: %v", got)
	}
	if _, err := os.Lstat("workspace/watcher/.pull"); !os.IsNotExist(err) {
		t.Fatalf("a download directory was made: %v", err)
	}
}

// T-4079: the last part of the watcher's chart address names the stored
// archive, so the address is checked (rule CHART_ADDRESS): one that breaks it
// is not pulled and not installed, and logs one error line without the
// address.
func TestAWatcherChartAddressThatBreaksTheRuleIsNotPulled(t *testing.T) {
	for _, chart := range []string{
		"oci://registry.example.com/charts/../shop",
		"registry.example.com/charts/shop.tgz",
		"https://rearm.example.com/a b",
		"oci://registry.example.com/",
		"shop",
	} {
		r, logs := watcherDueWorld(t, watcherFixtureBytes)
		watcherHelmChart = chart
		InstallWatcher(namespaceSet("ns-a"))
		if got := helmOnly(r); len(got) != 0 {
			t.Fatalf("%q: helm was started: %v", chart, got)
		}
		if exists(watcherRecordPath) {
			t.Fatalf("%q: the record was written", chart)
		}
		got := logs.FilterLevelExact(zapcore.ErrorLevel).All()
		if len(got) != 1 || got[0].Message != "the watcher's chart address is refused; the watcher is not installed in this pass" {
			t.Fatalf("%q: error lines %v", chart, got)
		}
		text, _ := got[0].ContextMap()["error"].(string)
		if !strings.HasPrefix(text, "the value does not pass the rule CHART_") || strings.Contains(text, "example") {
			t.Fatalf("%q: error field %q", chart, text)
		}
	}
	// TPF-371 F-2: the README names the rule of each refusal. A chart
	// archive's URL, which Helm installs, is refused for its last part
	// (CHART_PART); a path part `..` breaks CHART_ADDRESS.
	for chart, rule := range map[string]string{
		"http://charts.example.com:8080/web/rearm-watcher-0.1.25.tgz": "CHART_PART",
		"https://charts.example.com/rearm-watcher.tgz":                "CHART_PART",
		"oci://registry.example.com/charts/../rearm-watcher":          "CHART_ADDRESS",
	} {
		_, logs := watcherDueWorld(t, watcherFixtureBytes)
		watcherHelmChart = chart
		InstallWatcher(namespaceSet("ns-a"))
		got := logs.FilterLevelExact(zapcore.ErrorLevel).All()
		if len(got) != 1 {
			t.Fatalf("%q: error lines %v", chart, got)
		}
		if text, _ := got[0].ContextMap()["error"].(string); !strings.HasPrefix(text, "the value does not pass the rule "+rule) {
			t.Fatalf("%q: error field %q, want the rule %s", chart, text, rule)
		}
	}
}

// TPF-371 F-8: an HTTP(S) chart repository's URL with the chart's name as its
// last part passes both rules, but the agent pulls it as one address with no
// --repo, so Helm fetches that URL as a file (a 404 from a classic
// repository). The pull fails on every pass and the watcher is not installed:
// only an OCI registry can serve the watcher's chart, as the README says.
func TestAnHTTPChartRepositoryAddressPassesTheRulesButFailsAtThePull(t *testing.T) {
	const chart = "https://charts.example.com/rearm-watcher"
	inWatcherWorkspace(t)
	withWatcherConfig(t, "", "1.2.3", chart)
	watcherHelmDigest = "sha256:" + watcherFixtureSha256
	watcherPullLeaves = nil
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	r := record(t, func(c command, _ int) (runResult, error) {
		if isWatcherDeploymentRead(c) {
			return watcherDeploymentAnswer("ns-b"), nil
		}
		if isWatcherPull(c) {
			return failWith("", "Error: failed to fetch "+chart+" : 404 Not Found")
		}
		return runResult{}, nil
	})
	logs := observeLog(t)
	for pass := 1; pass <= 2; pass++ {
		InstallWatcher(namespaceSet("ns-a"))
		got := helmOnly(r)
		if len(got) != pass || !reflect.DeepEqual(got[pass-1], watcherPullOf("1.2.3", chart)) {
			t.Fatalf("pass %d: helm %v, want only the pull of the address, with no --repo", pass, got)
		}
		// One line of the failed helm command and one of the watcher per pass.
		if got := entriesWith(logs, "the watcher's chart could not be pulled; the watcher is not installed in this pass"); len(got) != pass {
			t.Fatalf("pass %d: %d lines that the chart could not be pulled: %v", pass, len(got), logs.All())
		}
		if got := logs.FilterMessageSnippet("chart address is refused").All(); len(got) != 0 {
			t.Fatalf("pass %d: the address was refused by a rule: %v", pass, got)
		}
		if exists(watcherRecordPath) || len(tgzNames(t)) != 0 {
			t.Fatalf("pass %d: something was installed or stored", pass)
		}
	}
}

// T-4080: the agent's chart carries the digest beside the version and passes
// it as it passes the version; its values hold the defaults of cli.go, read
// from cli.go (TPF-371 F-1). The
// chart is outside the image's build context: the test runs in a full
// checkout.
func TestTheAgentsChartCarriesTheWatchersDigestBesideItsVersion(t *testing.T) {
	values, err := os.ReadFile("../../deploy/rearm-cd-helm/values.yaml")
	if os.IsNotExist(err) {
		t.Skip("deploy/ is outside the build context of the agent image; the test runs in a full checkout")
	}
	if err != nil {
		t.Fatal(err)
	}
	// The chart's defaults are cli.go's, whatever version the workflow last
	// moved both files to.
	for _, want := range []string{`watcherHelmVersion: "` + defaultOfCliGo(t, "watcherHelmVersion") + `"`,
		`watcherHelmDigest: "` + defaultOfCliGo(t, "watcherHelmDigest") + `"`} {
		if n := len(regexp.MustCompile(`(?m)^`+regexp.QuoteMeta(want)+`$`).FindAll(values, -1)); n != 1 {
			t.Errorf("values.yaml holds %d lines %q, want 1", n, want)
		}
	}
	for _, key := range []string{"watcherHelmVersion", "watcherHelmDigest"} {
		if n := len(regexp.MustCompile(`(?m)^`+key+`:.*$`).FindAll(values, -1)); n != 1 {
			t.Errorf("%d lines of values.yaml match the workflow's expression for %s, want 1", n, key)
		}
	}
	tmpl, err := os.ReadFile("../../deploy/rearm-cd-helm/templates/rearm-cd.yaml")
	if err != nil {
		t.Fatal(err)
	}
	want := "          - name: WATCHER_HELM_DIGEST\n            value: {{ .Values.watcherHelmDigest | quote }}\n"
	if !strings.Contains(string(tmpl), want) {
		t.Error("the pod template does not pass watcherHelmDigest as WATCHER_HELM_DIGEST")
	}
}

// T-4080 (the workflow): the workflow that moves the version moves the
// digest with it, one sed per line. A workflow file needs a commit by a person
// (a token without the workflow scope cannot push it): until that commit is
// on the branch the workflow holds no COMPONENT_DIGEST and the test says so
// and skips.
func TestTheWorkflowMovesTheWatchersDigestWithItsVersion(t *testing.T) {
	wf, err := os.ReadFile("../../.github/workflows/watcher-helm-approved.yml")
	if os.IsNotExist(err) {
		t.Skip(".github/ is outside the build context of the agent image; the test runs in a full checkout")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wf), "COMPONENT_DIGEST") {
		t.Skip("the workflow's change of TPF-371 waits for a commit by a person (workflow scope)")
	}
	for _, line := range []string{
		`sed -i "s/^watcherHelmDigest:.*$/watcherHelmDigest: \"${COMPONENT_DIGEST}\"/" deploy/rearm-cd-helm/values.yaml`,
		`sed -i 's/^\t\twatcherHelmDigest = ".*"$/\t\twatcherHelmDigest = "'"${COMPONENT_DIGEST}"'"/' rearm-cd/cli/cli.go`,
		`sed -i "s/^watcherHelmVersion:.*$/watcherHelmVersion: \"${COMPONENT_VERSION}\"/" deploy/rearm-cd-helm/values.yaml`,
		`sed -i 's/^\t\twatcherHelmVersion = ".*"$/\t\twatcherHelmVersion = "'"${COMPONENT_VERSION}"'"/' rearm-cd/cli/cli.go`,
	} {
		if !strings.Contains(string(wf), line) {
			t.Errorf("the workflow does not hold %s", line)
		}
	}
}

// T-4081: under DRY_RUN the watcher's chart is neither pulled nor compared,
// also with a digest that a real pass refuses; the install is logged with the
// stored file and nothing is written (TPF-399, TPF-367 D38).
func TestUnderDryRunTheWatchersChartIsNeitherPulledNorCompared(t *testing.T) {
	for _, digest := range []string{"sha256:" + watcherFixtureSha256, "md5:0123456789abcdef0123456789abcdef", "sha256:" + otherFixtureSha256} {
		r, logs := watcherDueWorld(t, watcherOtherBytes)
		watcherHelmDigest = digest
		DryRun = true
		InstallWatcher(namespaceSet("ns-a"))
		if got := helmOnly(r); len(got) != 0 {
			t.Fatalf("%s: helm was started: %v", digest, got)
		}
		line := "DRY_RUN: would execute: tools/helm upgrade --install --namespace=rearm-cd --values=workspace/watcher/values.json -- rearm-watcher workspace/watcher/shop.tgz"
		if got := entriesWith(logs, line); len(got) != 1 {
			t.Fatalf("%s: lines %v", digest, logs.All())
		}
		if got := entriesWith(logs, "chart refused"); len(got) != 0 {
			t.Fatalf("%s: a refusal was logged under dry run", digest)
		}
		if _, err := os.Lstat("workspace/watcher"); !os.IsNotExist(err) {
			t.Fatalf("%s: something was written under workspace/watcher: %v", digest, err)
		}
	}
}

// T-4082: the README's passage on the watcher's digest says what the code
// does: the variable, the line, the rule, the ten minutes and the dry run.
func TestTheReadmePassageOnTheWatchersDigestSaysWhatTheAgentDoes(t *testing.T) {
	readme := readmeOrSkip(t)
	start := strings.Index(readme, "### The watcher's chart is verified: `watcherHelmDigest`")
	if start < 0 {
		t.Fatal("the README has no passage on the watcher's digest")
	}
	passage := readme[start:]
	passage = passage[:strings.Index(passage[4:], "\n### ")+4]
	for _, phrase := range []string{
		"pulls the chart `watcherHelmChart` at `watcherHelmVersion` with `helm pull` and no registry login into `workspace/watcher/.pull/`",
		"stored, as `workspace/watcher/<chart>.tgz`",
		"installed from that file, with no `--version`",
		"**If you set `watcherHelmVersion` yourself, set `watcherHelmDigest` as well.**",
		"the record `lastKnownWatcherHelmVersion` is not written",
		"one warning `chart refused` with the key `watcher` and the rule `CHART_DIGEST`",
		"the reason `not a digest`, `only md5 or sha1` or `wrong length`",
		"It reports nothing of this to ReARM.",
		"not pulled again for ten minutes while the chart, the version and the digest stay the same",
		"`watcherHelmChart` must be the address of the chart in an OCI registry, `oci://<registry>/<path>/<chart>`, whose last part is the chart's name",
		"An address that breaks the rule `CHART_ADDRESS`, or whose last part breaks the rule `CHART_PART`, is not pulled and logs one error line on every pass on which an install of the watcher is due",
		"This includes the URL of a chart archive, whose last part ends in `.tgz` (rule `CHART_PART`)",
		// TPF-371 F-8: an HTTP(S) chart repository cannot serve the
		// watcher's chart (TestAnHTTPChartRepositoryAddressPassesTheRulesButFailsAtThePull).
		"An HTTP(S) chart repository (an `index.yaml` beside the archives) cannot serve the watcher's chart",
		"passes both rules but is pulled as the URL of a file, with no `--repo`, so the pull fails and logs `the watcher's chart could not be pulled` on every such pass",
		"Push the chart to an OCI registry and point `watcherHelmChart` at it instead.",
		"Under `DRY_RUN` the chart is neither pulled nor compared",
	} {
		if !strings.Contains(strings.Join(strings.Fields(passage), " "), phrase) {
			t.Errorf("the passage does not say %q", phrase)
		}
	}
	// The pieces the passage names are the code's.
	for _, piece := range []string{reasonNotADigest, reasonWeakOnly, reasonWrongLength, watcherChartKey} {
		if !strings.Contains(passage, "`"+piece+"`") {
			t.Errorf("the passage does not name %q", piece)
		}
	}
	if refusedPullWait != 10*time.Minute {
		t.Errorf("the limit is %v, the passage says ten minutes", refusedPullWait)
	}
}
