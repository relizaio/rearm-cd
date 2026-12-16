/*
The MIT License (MIT)

Copyright (c) 2022-2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
*/
package cli

// TPF-399 (TPF-346 child 3): the parts of a dry run, one test per write the
// design ends (T-5637 to T-5642). The passes of T-5635 and T-5636 are in
// dryrun_pass_test.go.

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// T-5637: the preview alone. Each row gives the line of the design, written
// out here, not read from the production constant, and starts nothing but the
// read of the release list; nothing is written.
func TestThePreviewNamesOneLineForEachFindingAndWritesNothing(t *testing.T) {
	rows := []struct {
		name     string
		last     string // content of last_version; empty: no file
		chart    bool   // the unpacked chart is there
		release  bool   // helm list finds a release
		want     DryRunPreview
		line     string
		lists    int // helm list commands started
		recorded string
		planned  string
	}{
		{name: "version differs", last: "1.0.0", chart: true, release: true, want: PreviewDownloadAndInstall, line: "DRY_RUN: would download and install", recorded: "1.0.0", planned: goldenVersion},
		{name: "last_version absent", chart: true, release: true, want: PreviewDownloadAndInstall, line: "DRY_RUN: would download and install", recorded: noLastVersion, planned: goldenVersion},
		{name: "chart absent", last: goldenVersion, release: true, want: PreviewDownloadAndInstall, line: "DRY_RUN: would download and install", recorded: goldenVersion, planned: goldenVersion},
		{name: "no release yet", last: goldenVersion, chart: true, want: PreviewInstall, line: "DRY_RUN: would install, no release yet", lists: 1},
		{name: "unchanged", last: goldenVersion, chart: true, release: true, want: PreviewUnchanged, line: "DRY_RUN: chart version unchanged; a change of values is not looked at under dry run", lists: 1},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			if row.last != "" {
				writeFile(t, goldenDir+LastVersionFile, row.last)
			} else {
				writeFile(t, goldenDir+"other", "x")
			}
			if row.chart {
				writeFile(t, goldenDir+goldenChart+"/Chart.yaml", "name: shop\n")
			}
			DryRun = true
			r := record(t, func(c command, _ int) (runResult, error) {
				if row.release {
					return runResult{Stdout: "NAME\tNAMESPACE\nshop\tns-a\n"}, nil
				}
				return runResult{Stdout: "NAME\tNAMESPACE\n"}, nil
			})
			logs := observeLog(t)
			before := dirFiles(t, "workspace")
			got := PreviewDeployment(goldenDeployment())
			if got != row.want {
				t.Fatalf("preview %v, want %v", got, row.want)
			}
			for _, c := range r.lists() {
				if c.Program != HelmApp || c.Args[0] != "list" {
					t.Errorf("a command besides the read of the release list: %v", c)
				}
			}
			if len(r.cmds) != row.lists {
				t.Errorf("%d commands, want %d", len(r.cmds), row.lists)
			}
			lines := logs.FilterMessage(row.line).All()
			if len(lines) != 1 || len(logs.All()) != 1 {
				t.Fatalf("log %v", logs.All())
			}
			if row.want == PreviewDownloadAndInstall {
				f := lines[0].ContextMap()
				if f["recordedVersion"] != row.recorded || f["plannedVersion"] != row.planned || f["deploymentName"] != goldenName || f["namespace"] != goldenNs {
					t.Errorf("fields %v", f)
				}
			}
			if after := dirFiles(t, "workspace"); !reflect.DeepEqual(before, after) {
				t.Errorf("the tree changed:\nbefore %v\n after %v", before, after)
			}
		})
	}
}

// dirFiles lists every path under dir with its content.
func dirFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	var walk func(string)
	walk = func(d string) {
		entries, err := os.ReadDir(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			p := d + "/" + e.Name()
			if e.IsDir() {
				found[p+"/"] = ""
				walk(p)
				continue
			}
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			found[p] = string(data)
		}
	}
	walk(dir)
	return found
}

// T-5638: the certificate, under dry run and not. The check reads the
// controller's certificate (a read, so it runs), and under dry run it sends
// nothing to the hub and writes no copy.
func TestTheCertificateIsRegisteredAndKeptOnlyWhenNotADryRun(t *testing.T) {
	fetch := cmdOf(KubesealApp, "--fetch-cert")
	registration := cmdOf(RearmCliApp, "devops", "setsecretcert", "--cert="+b64PemA)
	t.Run("dry run", func(t *testing.T) {
		g := newCertRig(t)
		DryRun = true
		g.sealOut, g.cli = "PEM-A", ok("true")
		if got := CheckSealingCertificate(t0); got != CertDryRun {
			t.Fatalf("outcome %v", got)
		}
		assertCommands(t, g.r, fetch)
		if exists("workspace/sealedCert.pem") {
			t.Fatal("the certificate file was written")
		}
		if got := len(g.logs.FilterMessageSnippet("DRY_RUN: would execute").All()); got != 1 {
			t.Fatalf("%d DRY_RUN lines: %v", got, g.logs.All())
		}
		if got := len(g.logs.FilterMessageSnippet(msgRefused).All()); got != 0 {
			t.Fatalf("a dry run warned of a refusal: %v", g.logs.All())
		}
	})
	t.Run("a normal pass", func(t *testing.T) {
		g := newCertRig(t)
		g.sealOut, g.cli = "PEM-A", ok("true")
		CheckSealingCertificate(t0)
		assertCommands(t, g.r, fetch, registration)
		if got := readFile(t, "workspace/sealedCert.pem"); got != b64PemA {
			t.Fatalf("certificate file %q", got)
		}
	})
}

// T-5639: three buffered events, under dry run.
func TestUnderDryRunBufferedEventsAreDroppedAndCountedNotSent(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	// The temporary files of the report go to a directory of the test.
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	DrainDeployFailures()
	DryRun = true
	for _, n := range []string{"a", "b", "c"} {
		RecordDeployFailure("ns-a---"+n, "ns-a", PhaseHelmInstall, os.ErrInvalid)
	}
	r := record(t, nil)
	logs := observeLog(t)
	ReportDeployFailures()
	assertCommands(t, r)
	if left := DrainDeployFailures(); len(left) != 0 {
		t.Fatalf("the buffer still holds %d events", len(left))
	}
	lines := logs.FilterMessage("DRY_RUN: would report").All()
	if len(lines) != 1 || lines[0].ContextMap()["count"] != int64(3) {
		t.Fatalf("lines %v", logs.All())
	}
	if made, _ := os.ReadDir(tmp); len(made) != 0 {
		t.Fatalf("a temporary file was made")
	}
}

// T-5640: the watcher's install, under dry run and then in a normal pass.
func TestTheWatcherInstallUnderDryRunWritesNothingAndTheNextPassWritesBoth(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	DryRun = true
	r := record(t, nil)
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	if got := helmOnly(r); len(got) != 0 {
		t.Fatalf("helm was started: %v", got)
	}
	if got := len(logs.FilterMessageSnippet("DRY_RUN: would execute: tools/helm upgrade").All()); got != 1 {
		t.Fatalf("the install is named %d times", got)
	}
	if exists(watcherValuesPath) || exists(watcherRecordPath) || exists("workspace/watcher") {
		t.Fatal("something was written under workspace/watcher")
	}
	DryRun = false
	r.reset()
	InstallWatcher(namespaceSet("ns-a"))
	// The pull of the chart (TPF-371) and the install.
	if got := helmOnly(r); len(got) != 2 || got[0].Args[0] != "pull" || got[1].Args[0] != "upgrade" {
		t.Fatalf("the install did not run: %v", got)
	}
	if got := readFile(t, watcherRecordPath); got != "0.1.25" {
		t.Fatalf("record %q", got)
	}
	if !strings.Contains(readFile(t, watcherValuesPath), `"namespace": "ns-a"`) {
		t.Fatal("no values file")
	}
}

// T-5641: a retired file stays under dry run, and the count is in one line.
func TestUnderDryRunARetiredFileStaysAndTheCountIsLogged(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	writeFile(t, "workspace/ns-a-watcher-helm.json", "{}")
	DryRun = true
	logs := observeLog(t)
	RemoveRetiredFiles()
	if !exists("workspace/ns-a-watcher-helm.json") {
		t.Fatal("the retired file was removed")
	}
	lines := logs.FilterMessageSnippet("DRY_RUN").All()
	if len(lines) != 1 || lines[0].ContextMap()["count"] != int64(1) {
		t.Fatalf("lines %v", logs.All())
	}
	DryRun = false
	RemoveRetiredFiles()
	if exists("workspace/ns-a-watcher-helm.json") {
		t.Fatal("the retired file stays in a normal pass")
	}
}

// T-5642: the cleanup of one directory under dry run, with and without a
// record: its commands are named, the directory is named, nothing starts and
// every file stays.
func TestUnderDryRunTheCleanupNamesItsStepsAndRemovesNothing(t *testing.T) {
	for _, withRecord := range []bool{true, false} {
		name := "without a record"
		if withRecord {
			name = "with a record"
		}
		t.Run(name, func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			dir := "workspace/ns-a---gone/"
			writeFile(t, dir+"last_version", "1.2.3")
			if withRecord {
				rd := uncheckedDeployment("ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone", goldenVersion, goldenValues, goldenAppVer)
				RecordDeployedData(dir, rd)
			}
			before := dirFiles(t, "workspace")
			DryRun = true
			r := record(t, nil)
			logs := observeLog(t)
			if err := DeleteObsoleteDeployment(uncheckedName("ns-a---gone"), ReleaseOwners{}); err != nil {
				t.Fatal(err)
			}
			assertCommands(t, r)
			if !reflect.DeepEqual(before, dirFiles(t, "workspace")) {
				t.Fatal("a file changed or went")
			}
			wanted := 3 + 1 // three deletes of objects and the directory
			if withRecord {
				wanted++ // the uninstall
			}
			dry := logs.FilterMessageSnippet("DRY_RUN").All()
			if len(dry) != wanted {
				t.Fatalf("%d DRY_RUN lines, want %d: %v", len(dry), wanted, logs.All())
			}
			if last := dry[len(dry)-1]; last.Message != "DRY_RUN: would remove the directory" {
				t.Fatalf("the last line is %q", last.Message)
			}
		})
	}
}
