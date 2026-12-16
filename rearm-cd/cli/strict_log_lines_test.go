package cli

// TPF-383 (child 1), mutation round 2: the log lines of strict image mode
// (design 3.6, 3.7) compared as whole field maps, and the order of the hub
// address check before the DRY_RUN branch (3.4, step 1).

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"go.uber.org/zap/zaptest/observer"
)

// strictFieldsOf is the fields of an entry with every value as text, so that an
// int and an int64 compare alike.
func strictFieldsOf(e observer.LoggedEntry) map[string]string {
	out := map[string]string{}
	for k, v := range e.ContextMap() {
		out[k] = fmt.Sprint(v)
	}
	return out
}

// onlyStrictLine is the one entry that holds the text, with its level.
func onlyStrictLine(t *testing.T, logs *observer.ObservedLogs, text string) observer.LoggedEntry {
	t.Helper()
	held := logHolding(logs, text)
	if len(held) != 1 {
		t.Fatalf("%d lines holding %q", len(held), text)
	}
	return held[0]
}

func TestThePassLineHasEveryFieldWithItsOwnValue(t *testing.T) {
	withAgentState(t)
	withStrictImages(t, exampleHub)
	logs := observeLog(t)
	result := resultText(func(m map[string]any) {
		m["images"] = 11
		m["documents"] = 5
		m["containersWithoutImage"] = 2
		m["patternsNotChecked"] = 3
	})
	record(t, (&strictRig{result: textOf(result)}).answer)
	if err := InstallHelmChart(goldenDir, goldenDeployment()); err != nil {
		t.Fatal(err)
	}
	e := onlyStrictLine(t, logs, "image check passed")
	want := map[string]string{
		"deployment": goldenName, "namespace": goldenNs,
		"images": "11", "documents": "5",
		"containersWithoutImage": "2", "patternsNotChecked": "3",
	}
	if e.Level.String() != "info" || e.Message != "image check passed" || !reflect.DeepEqual(strictFieldsOf(e), want) {
		t.Errorf("%s %q %v", e.Level, e.Message, strictFieldsOf(e))
	}
}

func TestTheRefusalLineHasEveryFieldWithItsOwnValue(t *testing.T) {
	crds := "---\nkind: CustomResourceDefinition\n"
	one := failure("NOT_IN_OBOM", "Deployment", "web", "app", "ghcr.io/external-secrets/external-secrets:v0.9")
	manifests := strings.Replace(checkFailText(3, one,
		failure("NO_DIGEST_IN_REFERENCE", "Job", "migrate", "run", "docker.io/library/nginx:1.27"),
		failure("NOT_IN_OBOM", "Pod", "p", "c", "docker.io/library/redis:7")), `"images":2`, `"images":7`, 1)
	lines := "NOT_IN_OBOM Deployment web container app image ghcr.io/external-secrets/external-secrets tag v0.9\n" +
		"NO_DIGEST_IN_REFERENCE Job migrate container run image docker.io/library/nginx tag 1.27\n" +
		"NOT_IN_OBOM Pod p container c image docker.io/library/redis tag 7"
	for _, c := range []struct {
		name    string
		rig     strictRig
		checked string
		images  string
	}{
		{"the manifests", strictRig{status: 1, result: textOf(manifests)}, "the manifests of this install", "7"},
		{"the crds directory", strictRig{crds: crds, plainStatus: 3, plainOut: manifests}, "the crds directory of the chart", "7"},
	} {
		t.Run(c.name, func(t *testing.T) {
			withAgentState(t)
			withStrictImages(t, exampleHub)
			logs := observeLog(t)
			record(t, c.rig.answer)
			if err := InstallHelmChart(goldenDir, goldenDeployment()); checkErrorKind(err) != CheckRefused {
				t.Fatalf("%v", err)
			}
			e := onlyStrictLine(t, logs, "image check refused")
			want := map[string]string{
				"deployment": goldenName, "namespace": goldenNs,
				"failed": "3", "images": c.images,
				"checked": c.checked, "failures": lines,
			}
			if e.Level.String() != "warn" || e.Message != "image check refused" || !reflect.DeepEqual(strictFieldsOf(e), want) {
				t.Errorf("%s %q %v", e.Level, e.Message, strictFieldsOf(e))
			}
		})
	}
}

func TestTheOwnChartWarningNamesTheDeploymentAndTheNamespace(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	rd := ownDeployment(goldenAgentNs, "rearm-cd")
	chartDir := rd.Name.Dir() + "rearm-cd"
	if err := os.MkdirAll(chartDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, rd.Name.Dir()+InstallValues, "strictImages: true\n")
	writeFile(t, chartDir+"/values.yaml", "other: 1\n")
	withStrictImages(t, exampleHub)
	logs := observeLog(t)
	record(t, (&strictRig{result: textOf(checkPassText)}).answer)
	if err := InstallHelmChart(rd.Name.Dir(), rd); checkErrorKind(err) != OwnChartWithoutMode {
		t.Fatalf("%v", err)
	}
	e := onlyStrictLine(t, logs, "own chart has no strictImages value, install refused")
	want := map[string]string{"deployment": rd.Name.String(), "namespace": goldenAgentNs}
	if e.Level.String() != "warn" || !reflect.DeepEqual(strictFieldsOf(e), want) {
		t.Errorf("%s %v, want %v", e.Level, strictFieldsOf(e), want)
	}
}

func TestAnInstalledButUncheckedReleaseLogsOneErrorLineWithItsDeployment(t *testing.T) {
	for _, row := range verdictRows() {
		if row.want != InstalledUnchecked {
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			withAgentState(t)
			withStrictImages(t, exampleHub)
			logs := observeLog(t)
			record(t, (&strictRig{status: row.status, result: row.result}).answer)
			if err := InstallHelmChart(goldenDir, goldenDeployment()); checkErrorKind(err) != InstalledUnchecked {
				t.Fatalf("%v", err)
			}
			var errs []observer.LoggedEntry
			for _, e := range logs.All() {
				if e.Level.String() == "error" {
					errs = append(errs, e)
				}
			}
			want := map[string]string{"deployment": goldenName, "namespace": goldenNs}
			if len(errs) != 1 ||
				errs[0].Message != "Helm ended with success without a passed image check; the release is installed and NOT checked" ||
				!reflect.DeepEqual(strictFieldsOf(errs[0]), want) {
				t.Errorf("%d error lines: %v", len(errs), errs)
			}
		})
	}
}

func TestAnEmptyHubAddressIsRefusedBeforeTheDryRunBranch(t *testing.T) {
	withAgentState(t)
	withStrictImages(t, exampleHub)
	hubURI = ""
	DryRun = true
	logs := observeLog(t)
	r := record(t, (&strictRig{result: textOf(checkPassText)}).answer)
	err := InstallHelmChart(goldenDir, goldenDeployment())
	if checkErrorKind(err) != CheckNotRun {
		t.Errorf("%v", err)
	}
	if len(r.cmds) != 0 || len(logHolding(logs, "DRY_RUN")) != 0 || len(logHolding(logs, "post-renderer")) != 0 {
		t.Errorf("commands %v, dry-run lines %d", r.cmds, len(logHolding(logs, "DRY_RUN")))
	}
}
