package cli

// The marker table: every statement of the module that builds a command has a
// row, and each row drives its function with markers in the places the
// secrets come from. The markers must then be nowhere they must not be, and
// each secret must have arrived where it must.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
)

// allMarkers stand for the secrets, one each. MARKER-03 stands for a registry
// login, which is an identifier and is never registered.
var allMarkers = []string{
	"MARKER-01", "MARKER-02", "MARKER-03", "MARKER-04", "MARKER-05",
	"MARKER-06", "MARKER-07", "MARKER-08", "MARKER-09", "MARKER-10",
}

// echoedMarkers are the markers the recorder prints as a tool's output, and
// exactly those the registration step registers: nine, the backup's three
// (MARKER-08 to MARKER-10) included.
var echoedMarkers = []string{"MARKER-01", "MARKER-02", "MARKER-04", "MARKER-05", "MARKER-06", "MARKER-07", "MARKER-08", "MARKER-09", "MARKER-10"}

// loginMarker stands for a registry login.
const loginMarker = "MARKER-03"

func listed(list []string, m string) bool {
	for _, x := range list {
		if x == m {
			return true
		}
	}
	return false
}

// markerForms are a marker as it is and in base64, with and without padding.
func markerForms(m string) []string {
	return []string{m, base64.StdEncoding.EncodeToString([]byte(m)), base64.RawStdEncoding.EncodeToString([]byte(m))}
}

// markerIn is the first of the markers that the text holds in any form, or
// the empty text.
func markerIn(text string, markers []string) string {
	for _, m := range markers {
		for _, form := range markerForms(m) {
			if strings.Contains(text, form) {
				return m
			}
		}
	}
	return ""
}

// markersAsPrinted is the text the recorder prints: each marker as it is and
// in base64, one line each.
func markersAsPrinted(markers []string) string {
	var b strings.Builder
	for _, m := range markers {
		b.WriteString(m + " " + base64.StdEncoding.EncodeToString([]byte(m)) + "\n")
	}
	return b.String()
}

// withHubKey restores the agent's hub key after the test.
func withHubKey(t *testing.T) {
	t.Helper()
	origID, origKey := hubKeyID, hubKey
	t.Cleanup(func() { hubKeyID, hubKey = origID, origKey })
}

// registerMarkers is the registration step: it empties both sets, puts the
// markers in the environment, registers every marker of echoedMarkers through
// the agent's own function for it, and checks that the list and the
// registered markers are the same set.
func registerMarkers(t *testing.T) {
	t.Helper()
	clearSecretSetsForTest()
	t.Setenv("REARM_APIKEYID", "MARKER-01")
	t.Setenv("REARM_APIKEY", "MARKER-02")
	t.Setenv("ENCRYPTION_PASSWORD", "MARKER-08")
	t.Setenv("AWS_ACCESS_KEY_ID", "MARKER-09")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "MARKER-10")
	t.Setenv("AWS_BUCKET", "bucket")
	t.Setenv("AWS_REGION", "eu-west-1")
	origBackup := backupConfig
	t.Cleanup(func() { backupConfig = origBackup })
	initBackupConfig()
	readHubKey()
	NewSecret("MARKER-04")
	NewSecret("MARKER-06")
	NewSecret("MARKER-07")
	maskInLogs("MARKER-05")
	for _, m := range allMarkers {
		got := shown("<" + m + ">")
		switch {
		case listed(echoedMarkers, m) && got != "<[REDACTED]>":
			t.Fatalf("%s is printed by the recorder and is not registered: %s", m, got)
		case !listed(echoedMarkers, m) && got != "<"+m+">":
			t.Fatalf("%s is registered and is not printed by the recorder: %s", m, got)
		}
	}
}

// runMode is one of the three runs of a row.
type runMode int

const (
	answersWell runMode = iota
	failsEverything
	dryRun
)

func (m runMode) String() string {
	return [...]string{"answers well", "fails every command", "dry run"}[m]
}

// ecrHost is the address of a chart registry in ECR.
const ecrHost = "123456789012.dkr.ecr.eu-west-1.amazonaws.com"

// markerAnswers answers the commands of the rows: the repository Secrets hold
// the markers, as base64, as kubectl prints them.
func markerAnswers(c command) runResult {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	switch c.program {
	case KubesealApp:
		return runResult{Stdout: "PEM"}
	case RearmCliApp:
		switch c.args[1] {
		case "exportinst":
			return runResult{Stdout: "{}"}
		case "delsecrets":
			return runResult{Stdout: `{"deliverableDownloadSecrets":{"login":"sealed-login","password":"sealed-password","type":"CREDS"}}`}
		case "instprops":
			return runResult{Stdout: `{"properties":[]}`}
		}
	case KubectlApp:
		if len(c.args) > 1 && c.args[0] == "get" && c.args[1] == "configmaps" {
			return runResult{Stdout: "argocd"}
		}
		if len(c.args) > 1 && c.args[0] == "get" && (c.args[1] == "configmap" || c.args[1] == "applications.argoproj.io") {
			return runResult{Stdout: "11111111-1111-4111-8111-111111111111"}
		}
		if len(c.args) > 2 && c.args[0] == "get" && c.args[1] == "secret" && strings.HasPrefix(c.args[2], "--output=") {
			name := c.args[len(c.args)-1]
			field := strings.TrimSuffix(strings.TrimPrefix(c.args[2], "--output=jsonpath={.data."), "}")
			values := map[string]string{"username": loginMarker, "password": "MARKER-04", "url": "registry.example.com/charts"}
			if strings.HasPrefix(name, "ecr-") {
				values = map[string]string{"username": "MARKER-05", "password": "MARKER-06", "url": ecrHost}
			}
			return runResult{Stdout: b64(values[field])}
		}
	}
	return runResult{}
}

// markerRun is what one run of a row left behind.
type markerRun struct {
	r        *recorder
	cluster  *fakeCluster
	log      string
	events   []string
	failures []DeployFailure
	tokens   []tokenCall
	dir      string
	uploads  []upload
}

// tokenCall is what the token function of the ECR path was given.
type tokenCall struct {
	region, keyID, key string
}

// markerToken is the token function of the rows: it records what it was
// given and answers the token.
func markerToken(calls *[]tokenCall) EcrTokenFunc {
	return func(region string, keyID string, key Secret) (Secret, error) {
		*calls = append(*calls, tokenCall{region: region, keyID: keyID, key: key.reveal()})
		return NewSecret("MARKER-07"), nil
	}
}

// markerRow drives the functions of one file and function that build
// commands; statements is how many statements in it build one.
type markerRow struct {
	file, function string
	statements     int
	drive          func(t *testing.T, run *markerRun)
}

// ecrDeployment is the golden deployment with its chart in ECR. Its
// directory is made, as the controller makes it before the credentials.
func ecrDeployment() *RearmDeployment {
	os.MkdirAll(goldenDir, 0o755)
	return uncheckedDeployment(goldenName, goldenNs, goldenProduct, ecrHost+"/charts/shop", goldenVersion, goldenValues, goldenAppVer)
}

func classicDeployment() *RearmDeployment {
	rd := goldenDeployment()
	rd.ArtUri = uncheckedAddress("https://registry.example.com/charts/shop")
	return rd
}

func pullWithReadCredentials(pull func(string, *RearmDeployment, *RegistryCredentials, HelmRepoInfo) error, rd *RearmDeployment) {
	pa, _ := readCredentialsForMarkers(rd)
	pull(goldenDir, rd, &pa, GetHelmRepoInfoFromDeployment(rd))
}

// readCredentialsForMarkers makes the repository SealedSecret of the
// deployment and reads the credentials of the controller's Secret.
func readCredentialsForMarkers(rd *RearmDeployment) (RegistryCredentials, error) {
	os.MkdirAll(goldenDir, 0o755)
	return ResolveSealedCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "CREDS"},
		GetHelmRepoInfoFromDeployment(rd), CredentialsCreds)
}

// recordMarkerCluster answers the commands from a cluster whose controller
// opens the SealedSecrets into the markers, and the rest by markerAnswers.
func recordMarkerCluster(t *testing.T) *recorder {
	fc := newFakeCluster(t)
	fc.unsealedByName = map[string]map[string]string{
		goldenName:          {"username": loginMarker, "password": "MARKER-04"},
		"ecr-" + goldenName: {"username": "MARKER-05", "password": "MARKER-06"},
	}
	return recordCluster(t, fc, func(c command, _ int) (runResult, error) { return markerAnswers(c), nil })
}

// driveOwnedWrites drives every statement of owned.go that builds a command:
// the read and the create of a SealedSecret, the replace of the same, the
// create and the apply of an Application.
func driveOwnedWrites(t *testing.T, run *markerRun) {
	driveSecretManifests(t, run)
	rd := goldenDeployment()
	readCredentialsForMarkers(rd)
	writeFile(t, goldenDir+LastVersionFile, goldenVersion)
	readCredentialsForMarkers(rd)
	writeFile(t, goldenDir+InstallValues, "a: b\n")
	installArgoApplication(goldenDir, rd)
	installArgoApplication(goldenDir, rd)
}

func driveObsoleteDeployment(t *testing.T, _ *markerRun) {
	data, _ := json.Marshal(recordOf(goldenDeployment()))
	writeFile(t, goldenDir+RecordedDeloyedData, string(data))
	DeleteObsoleteDeployment(uncheckedName(goldenName), ReleaseOwners{})
}

func driveSecretManifests(t *testing.T, run *markerRun) {
	applyWatcherSecret()
	rd := ecrDeployment()
	ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), markerToken(&run.tokens))
}

var markerRows = []markerRow{
	{"cli/watcher.go", "GetWatcherCurrentNamespaces", 1, func(t *testing.T, _ *markerRun) { GetWatcherCurrentNamespaces() }},
	{"cli/watcher.go", "installWatcherRoutine", 1, func(t *testing.T, _ *markerRun) {
		t.Setenv("REARM_URI", "https://hub.example.com")
		withWatcherConfig(t, "", "0.1.25", "oci://registry.example.com/library/rearm-watcher")
		installWatcherRoutine("a")
	}},
	{"cli/watcher.go", "downloadWatcherChart", 1, func(t *testing.T, _ *markerRun) {
		withWatcherConfig(t, "", "0.1.25", "oci://registry.example.com/library/rearm-watcher")
		ensureWatcherChart()
	}},
	{"cli/watcher.go", "listClusterNamespaces", 1, func(t *testing.T, _ *markerRun) { listClusterNamespaces() }},
	{"cli/watcher.go", "uninstallRecordedWatcher", 1, func(t *testing.T, _ *markerRun) { uninstallRecordedWatcher() }},
	{"cli/watcher.go", "watcherDeploymentPresent", 1, func(t *testing.T, _ *markerRun) { watcherDeploymentPresent() }},
	{"cli/owned.go", "readObject", 1, driveOwnedWrites},
	{"cli/owned.go", "createObject", 1, driveOwnedWrites},
	{"cli/owned.go", "writeOwnObject", 2, driveOwnedWrites},
	{"cli/helm.go", "pullHelmChartOci", 2, func(t *testing.T, _ *markerRun) {
		pullWithReadCredentials(pullHelmChartOci, goldenDeployment())
	}},
	{"cli/helm.go", "pullHelmChartClassic", 3, func(t *testing.T, _ *markerRun) {
		pullWithReadCredentials(pullHelmChartClassic, classicDeployment())
	}},
	{"cli/helm.go", "resolveCustomValuesFromHub", 1, func(t *testing.T, _ *markerRun) {
		os.MkdirAll(goldenDir+goldenChart, 0o755)
		resolveCustomValuesFromHub(goldenDir, goldenDeployment())
	}},
	{"cli/helm.go", "MergeHelmValues", 1, func(t *testing.T, _ *markerRun) {
		os.MkdirAll(goldenDir+goldenChart, 0o755)
		MergeHelmValues(goldenDir, goldenDeployment())
	}},
	{"cli/helm.go", "ReplaceTagsForDiff", 1, func(t *testing.T, _ *markerRun) { ReplaceTagsForDiff(goldenDir, goldenNs) }},
	{"cli/helm.go", "ReplaceTagsForInstall", 1, func(t *testing.T, _ *markerRun) { ReplaceTagsForInstall(goldenDir, goldenNs) }},
	{"cli/helm.go", "IsFirstHelmInstallDone", 1, func(t *testing.T, _ *markerRun) { IsFirstHelmInstallDone(goldenDeployment()) }},
	{"cli/helm.go", "InstallHelmChart", 1, func(t *testing.T, _ *markerRun) { InstallHelmChart(goldenDir, goldenDeployment()) }},
	{"cli/helm.go", "installHelmChartStrict", 1, func(t *testing.T, _ *markerRun) {
		withStrictImages(t, "https://hub.example.com")
		InstallHelmChart(goldenDir, goldenDeployment())
	}},
	{"cli/helm.go", "checkChartCrds", 2, func(t *testing.T, run *markerRun) {
		withStrictImages(t, "https://hub.example.com")
		answer := run.r.answer
		run.r.answer = func(c command, n int) (runResult, error) {
			res, err := answer(c, n)
			if err == nil && c.program == HelmApp && c.args[0] == "show" {
				res.Stdout = "kind: CustomResourceDefinition\n"
			}
			return res, err
		}
		checkChartCrds(goldenDir, goldenChart, goldenNs)
	}},
	{"cli/helm.go", "StreamHelmChartMetadataToHub", 1, func(t *testing.T, _ *markerRun) {
		StreamHelmChartMetadataToHub(&PathsPerNamespace{Namespace: goldenNs})
	}},
	{"cli/helm.go", "CreateNamespaceIfMissing", 2, func(t *testing.T, _ *markerRun) { CreateNamespaceIfMissing(goldenNs) }},
	{"cli/helm.go", "DeleteObsoleteDeployment", 1, driveObsoleteDeployment},
	{"cli/helm.go", "deleteCdResources", 1, driveObsoleteDeployment},
	{"cli/sealcert.go", "CheckSealingCertificate", 2, func(t *testing.T, _ *markerRun) {
		os.MkdirAll("workspace", 0o755)
		sealedCertState = certCheckState{}
		CheckSealingCertificate(time.Now())
	}},
	{"cli/cli.go", "GetInstanceCycloneDX", 1, func(t *testing.T, _ *markerRun) { GetInstanceCycloneDX() }},
	{"cli/sealcert.go", "fetchSealingCertificate", 1, func(t *testing.T, _ *markerRun) { fetchSealingCertificate() }},
	{"cli/cli.go", "GetComponentAuthByDeliverableDigest", 1, func(t *testing.T, _ *markerRun) {
		GetComponentAuthByDeliverableDigest(goldenDigest, goldenNs)
	}},
	{"cli/backup.go", "runBackup", 2, func(t *testing.T, _ *markerRun) { runBackup() }},
	{"cli/argo.go", "argoSettingsIn", 1, func(t *testing.T, _ *markerRun) { argoSettingsIn(uncheckedNamespace("argocd")) }},
	{"cli/argo.go", "argoSettingsAnywhere", 1, func(t *testing.T, _ *markerRun) { argoSettingsAnywhere() }},
	{"cli/argo.go", "argoApplicationState", 1, func(t *testing.T, _ *markerRun) { argoApplicationState(goldenDeployment().Name) }},
	{"cli/argo.go", "installArgoCD", 3, func(t *testing.T, _ *markerRun) {
		t.Setenv("ARGO_HELM_VERSION", "7.0.0")
		installArgoCD(uncheckedNamespace("argocd"))
	}},
	{"cli/deployfailure.go", "ReportDeployFailures", 1, func(t *testing.T, _ *markerRun) {
		printed := markersAsPrinted(echoedMarkers)
		RecordDeployFailure(goldenName, goldenNs, PhaseHelmInstall, NewPhaseError(PhaseHelmInstall, errFor("exit status 1"), printed, printed))
		ReportDeployFailures()
	}},
}

// commandStatements counts the calls of newCommand in each top-level function
// of the module's non-test sources.
func commandStatements(sources map[string][]byte) (map[[2]string]int, map[[2]string]int, error) {
	counts := map[[2]string]int{}
	lines := map[[2]string]int{}
	for name, src := range sources {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, nil, err
		}
		eachTopLevel(f, func(function string, top ast.Node) {
			if fd, ok := top.(*ast.FuncDecl); ok && fd.Name.Name == "newCommand" && fd.Recv == nil {
				return
			}
			ast.Inspect(top, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok && id.Name == "newCommand" {
					key := [2]string{name, function}
					counts[key]++
					if lines[key] == 0 {
						lines[key] = fset.Position(call.Pos()).Line
					}
				}
				return true
			})
		})
	}
	return counts, lines, nil
}

// markerTableViolations reports each statement that builds a command and has
// no row, each row whose count differs from the source, and each row with no
// statement, after the staged exemptions.
func markerTableViolations(t *testing.T, sources map[string][]byte, list []stagedExemption) []violation {
	t.Helper()
	counts, lines, err := commandStatements(sources)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[[2]string]int{}
	for _, row := range markerRows {
		rows[[2]string{row.file, row.function}] = row.statements
	}
	var found []guardFinding
	var keys [][2]string
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i][0]+keys[i][1] < keys[j][0]+keys[j][1] })
	for _, key := range keys {
		n := counts[key]
		want, hasRow := rows[key]
		switch {
		case !hasRow:
			for i := 0; i < n; i++ {
				found = append(found, guardFinding{
					violation: violation{rule: markerTableRule, file: key[0], line: lines[key], what: "a statement that builds a command and has no row"},
					function:  key[1],
				})
			}
		case n != want:
			found = append(found, guardFinding{
				violation: violation{rule: markerTableRule, file: key[0], line: lines[key], what: fmt.Sprintf("%s has %d statements that build a command, its row says %d", key[1], n, want)},
				function:  key[1],
			})
		}
	}
	for key := range rows {
		if counts[key] == 0 {
			found = append(found, guardFinding{
				violation: violation{rule: markerTableRule, file: key[0], what: "the row " + key[1] + " has no statement"},
				function:  key[1],
			})
		}
	}
	return applyExemptions(found, list, func(rule string) bool { return rule == markerTableRule })
}

func TestEveryStatementThatBuildsACommandHasARow(t *testing.T) {
	if found := markerTableViolations(t, moduleSources(t), stagedExemptions); len(found) > 0 {
		t.Fatalf("the marker table and the sources differ:\n%v", found)
	}
}

// workspaceFiles is the text of every file under the directory.
func workspaceFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, _ := os.ReadFile(p)
		files[p] = string(data)
		return nil
	})
	return files
}

// startMarkerRun prepares one run of a row: a fresh workspace, the
// registration step, the recorder for the mode and the agent's logger into a
// buffer.
func startMarkerRun(t *testing.T, mode runMode) (*markerRun, func() string) {
	t.Helper()
	withAgentState(t)
	withHubKey(t)
	dir := t.TempDir()
	t.Chdir(dir)
	DrainDeployFailures()
	registerMarkers(t)
	run := &markerRun{dir: dir, cluster: newFakeCluster(t)}
	// The controller opens the SealedSecrets into the markers.
	run.cluster.unsealedByName = map[string]map[string]string{
		goldenName:          {"username": loginMarker, "password": "MARKER-04"},
		"ecr-" + goldenName: {"username": "MARKER-05", "password": "MARKER-06"},
	}
	printed := markersAsPrinted(echoedMarkers)
	run.r = record(t, func(c command, _ int) (runResult, error) {
		if c.program == RearmCliApp && len(c.args) > 2 && c.args[1] == "instevent" {
			data, _ := os.ReadFile(strings.TrimPrefix(c.args[2], "--eventsfile="))
			run.events = append(run.events, string(data))
		}
		if mode == failsEverything {
			return failWith(printed, printed)
		}
		return markerAnswers(c), nil
	})
	run.r.cluster = run.cluster
	waitBeforeRetry = func(time.Duration) { time.Sleep(time.Millisecond) }
	origTimeout := commandTimeout
	commandTimeout = func() time.Duration { return 20 * time.Millisecond }
	t.Cleanup(func() { commandTimeout = origTimeout })
	DryRun = mode == dryRun
	origUpload := putBackupObject
	putBackupObject = func(_ context.Context, p aws.CredentialsProvider, region, bucket, key, filePath string) error {
		run.uploads = append(run.uploads, upload{provider: p, region: region, bucket: bucket, key: key, filePath: filePath})
		return nil
	}
	t.Cleanup(func() { putBackupObject = origUpload })
	buf := logToBuffer(t)
	return run, func() string {
		sugar.Sync()
		run.failures = DrainDeployFailures()
		return buf.String()
	}
}

var nowhereMarkers = func() []string {
	var out []string
	for _, m := range allMarkers {
		if m != loginMarker {
			out = append(out, m)
		}
	}
	return out
}()

// checkMarkerRun asserts where the markers are, and are not, after one run.
func checkMarkerRun(t *testing.T, run *markerRun, mode runMode) {
	t.Helper()
	for _, c := range run.r.cmds {
		for _, a := range c.Args {
			if m := markerIn(a, nowhereMarkers); m != "" {
				t.Fatalf("%s is in an argument of %v", m, c)
			}
			if strings.Contains(a, loginMarker) && !(c.Program == HelmApp && a == "--username="+loginMarker) {
				t.Fatalf("the login is in the argument %q of %v", a, c)
			}
		}
		for _, e := range c.Env {
			hubVariable := e == "REARM_APIKEYID=MARKER-01" || e == "REARM_APIKEY=MARKER-02"
			archiveVariable := e == "BACKUP_ARCHIVE_PASSWORD=MARKER-08"
			// A strict install hands the hub key to Helm's process for the
			// image check it runs as post-renderer (TPF-383).
			hubProgram := c.Program == RearmCliApp || isStrictUpgrade(c)
			if m := markerIn(e, nowhereMarkers); m != "" && !(hubVariable && hubProgram) && !(archiveVariable && c.Program == OpensslApp) {
				t.Fatalf("%s is in the environment of %v", m, c)
			}
		}
		if c.Program == RearmCliApp {
			key, _ := lookupEnv(c.Env, "REARM_APIKEY")
			id, _ := lookupEnv(c.Env, "REARM_APIKEYID")
			if id != "MARKER-01" || key != "MARKER-02" {
				t.Fatalf("the CLI command %v has no hub key", c)
			}
		}
	}
	for _, line := range strings.Split(run.log, "\n") {
		if m := markerIn(line, allMarkers); m != "" {
			t.Fatalf("%s is in the log line %s", m, line)
		}
	}
	for path, text := range workspaceFiles(t, run.dir) {
		if m := markerIn(text, allMarkers); m != "" {
			t.Fatalf("%s is in the file %s", m, path)
		}
	}
	for _, text := range run.events {
		if m := markerIn(text, allMarkers); m != "" {
			t.Fatalf("%s is in the reported failures", m)
		}
	}
	failures, _ := json.Marshal(run.failures)
	if m := markerIn(string(failures), allMarkers); m != "" {
		t.Fatalf("%s is in a recorded failure", m)
	}

	if mode != answersWell {
		return
	}
	// Each secret arrived.
	for _, c := range run.r.cmds {
		switch c.InputLabel {
		case "registry password", "repository password":
			if c.SecretInput != "MARKER-04" {
				t.Fatalf("the login %v has the input %q", c, c.SecretInput)
			}
		case "Secret rearm-watcher":
			var m struct {
				Data map[string][]byte `json:"data"`
			}
			if err := json.Unmarshal([]byte(c.SecretInput), &m); err != nil || string(m.Data["rearm-api-id"]) != "MARKER-01" || string(m.Data["rearm-api-key"]) != "MARKER-02" {
				t.Fatalf("the watcher's Secret: %v %q", err, m.Data)
			}
		case "repository Secret":
			var m struct {
				Data map[string][]byte `json:"data"`
			}
			if err := json.Unmarshal([]byte(c.SecretInput), &m); err != nil || string(m.Data["password"]) != "MARKER-07" {
				t.Fatalf("the repository Secret: %v %q", err, m.Data["password"])
			}
		}
	}
	// MARKER-08 arrived as the variable of the openssl command only, and
	// MARKER-09 and MARKER-10 reached the provider of the upload.
	for _, c := range run.r.cmds {
		got, has := lookupEnv(c.Env, "BACKUP_ARCHIVE_PASSWORD")
		if has != (c.Program == OpensslApp) || (has && got != "MARKER-08") {
			t.Fatalf("the archive password variable of %v: %q %v", c, got, has)
		}
	}
	for _, u := range run.uploads {
		creds, err := u.provider.Retrieve(t.Context())
		if err != nil || creds.AccessKeyID != "MARKER-09" || creds.SecretAccessKey != "MARKER-10" {
			t.Fatalf("the upload's provider gave %v %v", err, creds.AccessKeyID)
		}
	}
	for _, call := range run.tokens {
		if call.keyID != "MARKER-05" || call.key != "MARKER-06" || call.region != "eu-west-1" {
			t.Fatalf("the token function was given %v", call)
		}
	}
}

func TestEverySecretArrivesAndIsNowhereElse(t *testing.T) {
	for _, row := range markerRows {
		for _, mode := range []runMode{answersWell, failsEverything, dryRun} {
			t.Run(row.function+" "+mode.String(), func(t *testing.T) {
				run, finish := startMarkerRun(t, mode)
				row.drive(t, run)
				run.log = finish()
				checkMarkerRun(t, run, mode)
				if mode == answersWell {
					checkArrivalsOfRow(t, row, run)
				}
			})
		}
	}
}

// checkArrivalsOfRow asserts the commands that must carry a secret were made
// by the rows that drive them.
func checkArrivalsOfRow(t *testing.T, row markerRow, run *markerRun) {
	t.Helper()
	labels := map[word]bool{}
	for _, c := range run.r.cmds {
		labels[c.InputLabel] = true
	}
	switch row.function {
	case "pullHelmChartOci":
		if !labels["registry password"] {
			t.Fatal("no login with the password as its input")
		}
	case "pullHelmChartClassic":
		if !labels["repository password"] {
			t.Fatal("no repo add with the password as its input")
		}
	case "runBackup":
		if !labelsHaveEnv(run, "BACKUP_ARCHIVE_PASSWORD") || len(run.uploads) != 1 {
			t.Fatalf("no openssl with the archive password variable, or %d uploads", len(run.uploads))
		}
	case "applySecretManifest":
		if !labels["Secret rearm-watcher"] || !labels["repository Secret"] || len(run.tokens) != 1 {
			t.Fatalf("labels %v, %d token calls", labels, len(run.tokens))
		}
	}
}

// labelsHaveEnv tells whether a recorded command was given the secret
// variable of that name.
func labelsHaveEnv(run *markerRun, name string) bool {
	for _, c := range run.r.cmds {
		for _, n := range c.SecretEnvs {
			if n == name {
				return true
			}
		}
	}
	return false
}

// Each site registers what it must, in the set it must, without the
// registration step.
func TestEachSiteRegistersItsSecretsInItsSet(t *testing.T) {
	withAgentState(t)
	withHubKey(t)
	t.Chdir(t.TempDir())
	expect := func(t *testing.T, masked bool, markers ...string) {
		t.Helper()
		for _, m := range markers {
			want := "<" + m + ">"
			if masked {
				want = "<[REDACTED]>"
			}
			if got := shown("<" + m + ">"); got != want {
				t.Fatalf("%s gave %s, want %s", m, got, want)
			}
		}
	}
	hubKeyFromEnv := func(t *testing.T) {
		t.Setenv("REARM_APIKEYID", "MARKER-01")
		t.Setenv("REARM_APIKEY", "MARKER-02")
		readHubKey()
	}
	ecr := func(t *testing.T) {
		recordMarkerCluster(t)
		rd := ecrDeployment()
		var calls []tokenCall
		if _, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
			GetHelmRepoInfoFromDeployment(rd), markerToken(&calls)); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("hub key", func(t *testing.T) {
		clearSecretSetsForTest()
		hubKeyFromEnv(t)
		expect(t, true, "MARKER-01", "MARKER-02")
	})
	t.Run("registry credentials", func(t *testing.T) {
		clearSecretSetsForTest()
		recordMarkerCluster(t)
		readCredentialsForMarkers(goldenDeployment())
		expect(t, true, "MARKER-04")
		expect(t, false, loginMarker)
	})
	t.Run("ECR", func(t *testing.T) {
		clearSecretSetsForTest()
		ecr(t)
		expect(t, true, "MARKER-05", "MARKER-06")
	})
	t.Run("a new pass", func(t *testing.T) {
		clearSecretSetsForTest()
		hubKeyFromEnv(t)
		ecr(t)
		ResetPassSecrets()
		expect(t, true, "MARKER-01", "MARKER-02")
		expect(t, false, "MARKER-05", "MARKER-06")
	})
}
