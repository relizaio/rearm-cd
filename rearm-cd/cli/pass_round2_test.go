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
package cli_test

// Round 2 pins of TPF-357 for whole passes: an entry to uninstall is
// uninstalled and never deployed, and its namespace stays watched; each phase
// of a deployment that fails is reported with the checked name and namespace
// and stops the deployment there; a refused ECR name deploys nothing and
// streams nothing while a name within the limit is let through; a deployment
// with credentials applies its secret, waits for it and downloads with it.

import (
	"encoding/base64"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

// r2Failing answers like w but fails the commands for which fail is true.
func r2Failing(w world, fail func(program string, args []string) bool) func(string, []string) (string, bool) {
	return func(program string, args []string) (string, bool) {
		if fail != nil && fail(program, args) {
			return "", true
		}
		return w.answer(program, args)
	}
}

// r2Rearm is true for a command of the ReARM CLI that starts with these words.
func r2Rearm(program string, args []string, words ...string) bool {
	if program != string(cli.RearmCliApp) || len(args) < len(words) {
		return false
	}
	for i, w := range words {
		if args[i] != w {
			return false
		}
	}
	return true
}

func r2Helm(program string, args []string, verb string) bool {
	return program == string(cli.HelmApp) && len(args) > 0 && args[0] == verb
}

// r2Release is the release a helm upgrade installs: the name before the chart.
func r2Release(c cli.Rec) string {
	if c.Program != cli.HelmApp || len(c.Args) < 2 || c.Args[0] != "upgrade" {
		return ""
	}
	return c.Args[len(c.Args)-2]
}

func r2Releases(cmds []cli.Rec) []string {
	var found []string
	for _, c := range cmds {
		if r := r2Release(c); r != "" && r != "rearm-watcher" {
			found = append(found, r)
		}
	}
	return found
}

func r2Uninstall(chart string) cli.Rec {
	return cli.CmdOf(cli.HelmApp, "uninstall", "--namespace=ns-a", "--ignore-not-found", "--", chart)
}

func r2UninstallEntry(group string) cli.TestEntry {
	e := entry(group, "registry.example.com/charts/"+group[strings.LastIndex(group, "-")+1:])
	e.Integration = "UNINSTALL"
	return e
}

func TestAnUninstallEntryIsUninstalledAndNeverDeployed(t *testing.T) {
	inWorkspace(t)
	cli.WriteRecord(t, "ns-a---shop", "ns-a", "shop", chartAddress)
	e := entry("ns-a---shop", chartAddress)
	e.Version, e.Values, e.HelmAppVer = "1.2.3", "values-prod.yaml", "2.0.1"
	e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
	e.Integration = "UNINSTALL"
	p := pass(t, world{export: cli.ExportJSON(e), namespaces: "ns-a", delsecrets: `{"deliverableDownloadSecrets":{"type":"NOCREDS"}}`})
	cmds := p.Commands()
	for _, want := range []cli.Rec{
		r2Uninstall("shop"),
		cli.CmdOf(cli.KubectlApp, "delete", "secret", "--selector=reliza.io/type=cdresource,reliza.io/name=ns-a---shop", "--namespace="+agentNs),
	} {
		if !holds(cmds, want) {
			t.Errorf("no command %v in %v", want, cmds)
		}
	}
	if exists(t, "workspace/ns-a---shop") {
		t.Error("the directory of the entry to uninstall is kept")
	}
	// Nothing of a deployment ran for it: no secrets asked for, no manifest
	// applied, no chart pulled, merged or installed.
	for _, c := range cmds {
		joined := strings.Join(c.Args, " ")
		if strings.Contains(joined, "delsecrets") || strings.Contains(joined, "helmvalues") || strings.Contains(joined, "replacetags") ||
			strings.Contains(joined, "--filename=workspace/") || r2Release(c) == "shop" || (c.Program == cli.HelmApp && len(c.Args) > 0 && c.Args[0] == "pull" && !cli.IsWatcherPull(c)) {
			t.Errorf("the entry to uninstall was deployed: %v", c)
		}
	}
	if len(p.Events()) != 0 {
		t.Errorf("events %+v", p.Events())
	}
	// Its namespace stays watched while the release goes away.
	if got := p.WatcherLists(); !reflect.DeepEqual(got, []string{"ns-a"}) {
		t.Errorf("the watcher namespaces %q, want ns-a", got)
	}
}

func TestAnUninstallEntryDoesNotStopTheEntriesAroundIt(t *testing.T) {
	for _, order := range []string{"uninstall first", "uninstall last"} {
		t.Run(order, func(t *testing.T) {
			inWorkspace(t)
			installed(t, "ns-a---shop", "shop", "1.2.3")
			installed(t, "ns-b---more", "more", "1.2.3")
			cli.WriteRecord(t, "ns-a---old", "ns-a", "old", "registry.example.com/charts/old")
			entries := []cli.TestEntry{r2UninstallEntry("ns-a---old"), entry("ns-a---shop", chartAddress), entry("ns-b---more", "registry.example.com/charts/more")}
			if order == "uninstall last" {
				entries = []cli.TestEntry{entries[1], entries[2], entries[0]}
			}
			p := pass(t, world{export: cli.ExportJSON(entries...), namespaces: "ns-a ns-b"})
			cmds := p.Commands()
			if got := r2Releases(cmds); !reflect.DeepEqual(got, []string{"shop", "more"}) && !reflect.DeepEqual(got, []string{"more", "shop"}) {
				t.Errorf("releases installed %q, want shop and more only", got)
			}
			if !holds(cmds, r2Uninstall("old")) || exists(t, "workspace/ns-a---old") {
				t.Errorf("ns-a---old was not uninstalled: %v", cmds)
			}
			if got := naming(cmds, "ns-a---shop"); len(got) == 0 {
				t.Error("the deployment next to the uninstall entry was not run")
			}
			if !exists(t, "workspace/ns-a---shop") || !exists(t, "workspace/ns-b---more") {
				t.Error("a deployment directory is gone")
			}
			if got := p.WatcherLists(); len(got) != 1 || got[0] != "ns-a,ns-b" {
				t.Errorf("the watcher namespaces %q", got)
			}
		})
	}
}

func TestAnUninstallEntryAloneKeepsItsNamespaceWatched(t *testing.T) {
	inWorkspace(t)
	cli.WriteRecord(t, "ns-b---old", "ns-b", "old", "registry.example.com/charts/old")
	e := r2UninstallEntry("ns-b---old")
	p := pass(t, world{export: cli.ExportJSON(e), namespaces: "ns-a ns-b"})
	if got := p.WatcherLists(); !reflect.DeepEqual(got, []string{"ns-b"}) {
		t.Errorf("the watcher namespaces %q, want ns-b", got)
	}
	if !holds(p.Commands(), cli.CmdOf(cli.HelmApp, "uninstall", "--namespace=ns-b", "--ignore-not-found", "--", "old")) {
		t.Errorf("no uninstall: %v", p.Commands())
	}
}

// r2Phases are the failures of a deployment that is installed: each one fails
// one command of one phase and checks the event and that nothing runs after.
var r2Phases = []struct {
	name    string
	phase   string
	message string
	prepare func(t *testing.T)
	// archive, when set, is the stored archive of the chart, which the entry
	// names; the chart directory is unpacked from it afresh (TPF-343).
	archive func(t *testing.T) []byte
	fail    func(program string, args []string) bool
	after   func(c cli.Rec) bool // a command that must not run after the failure
}{
	{
		name: "the request for the credentials fails", phase: "SECRETS", message: "fetch delsecrets for sha256:" + cli.GoodShopSha256 + ": exit status 1",
		fail:  func(program string, args []string) bool { return r2Rearm(program, args, "devops", "delsecrets") },
		after: func(c cli.Rec) bool { return strings.Contains(strings.Join(c.Args, " "), "--filename=workspace/") },
	},
	{
		name: "the download fails", phase: "HELM_INSTALL", message: "exit status 1",
		prepare: func(t *testing.T) { removeAll(t, "workspace/ns-a---shop") },
		fail:    func(program string, args []string) bool { return r2Helm(program, args, "pull") },
		after:   func(c cli.Rec) bool { return r2Rearm(string(c.Program), c.Args, "devops", "helmvalues") },
	},
	{
		name: "the custom values cannot be fetched", phase: "VALUES_MERGE", message: "fetch CUSTOM_VALUES for ns-a/shop: exit status 1",
		fail:  func(program string, args []string) bool { return r2Rearm(program, args, "devops", "instprops") },
		after: func(c cli.Rec) bool { return r2Rearm(string(c.Program), c.Args, "devops", "helmvalues") },
	},
	{
		name: "the values merge fails", phase: "VALUES_MERGE", message: "exit status 1",
		fail:  func(program string, args []string) bool { return r2Rearm(program, args, "devops", "helmvalues") },
		after: func(c cli.Rec) bool { return r2Rearm(string(c.Program), c.Args, "devops", "replacetags") },
	},
	{
		name: "the tags for the diff cannot be replaced", phase: "TAG_REPLACE", message: "exit status 1",
		fail: func(program string, args []string) bool {
			return r2Rearm(program, args, "devops", "replacetags") && strings.Contains(strings.Join(args, " "), "--fordiff=true")
		},
		after: func(c cli.Rec) bool { return r2Release(c) == "shop" },
	},
	{
		name: "the app version cannot be written", phase: "HELM_INSTALL", message: "workspace/ns-a---shop/shop/Chart.yaml: file is too large",
		archive: func(t *testing.T) []byte {
			// A chart file over the limit that is read.
			return cli.ChartArchiveWithChartYaml(t, "shop", string(make([]byte, 4*1024*1024+1)))
		},
		after: func(c cli.Rec) bool {
			return strings.Contains(strings.Join(c.Args, " "), "install-values.yaml") || r2Release(c) == "shop"
		},
	},
	{
		name: "the tags for the install cannot be replaced", phase: "TAG_REPLACE", message: "exit status 1",
		fail: func(program string, args []string) bool {
			return r2Rearm(program, args, "devops", "replacetags") && !strings.Contains(strings.Join(args, " "), "--fordiff=true")
		},
		after: func(c cli.Rec) bool { return r2Release(c) == "shop" },
	},
	{
		name: "the install fails", phase: "HELM_INSTALL", message: "exit status 1",
		fail: func(program string, args []string) bool {
			return r2Helm(program, args, "upgrade") && len(args) > 1 && args[len(args)-2] == "shop"
		},
	},
}

func removeAll(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
}

func TestEachPhaseThatFailsIsReportedWithTheNameAndTheNamespaceAndStopsTheDeployment(t *testing.T) {
	for _, row := range r2Phases {
		t.Run(row.name, func(t *testing.T) {
			inWorkspace(t)
			installed(t, "ns-a---shop", "shop", "1.2.3")
			e := entry("ns-a---shop", chartAddress)
			e.HelmAppVer = "2.0.1"
			if row.phase == "SECRETS" {
				e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
			}
			if row.prepare != nil {
				row.prepare(t)
			}
			if row.archive != nil {
				archive := row.archive(t)
				if err := os.WriteFile("workspace/ns-a---shop/shop.tgz", archive, 0600); err != nil {
					t.Fatal(err)
				}
				e.Hash = cli.Sha256Hex(archive)
			}
			w := world{export: cli.ExportJSON(e), namespaces: "ns-a"}
			p := cli.RecordPass(t, r2Failing(w, row.fail))
			controller.RunPass()
			events := p.Events()
			if len(events) != 1 {
				t.Fatalf("events %+v, want one of phase %s", events, row.phase)
			}
			want := cli.DeployFailure{DeploymentName: "ns-a---shop", Namespace: "ns-a", Phase: row.phase, FailureClass: "UNKNOWN", Message: row.message}
			got := events[0]
			got.Detail = ""
			if got != want {
				t.Errorf("event %+v, want %+v", got, want)
			}
			cmds := p.Commands()
			failedAt := -1
			for i, c := range cmds {
				if row.fail != nil && failedAt < 0 && row.fail(string(c.Program), c.Args) {
					failedAt = i
				}
			}
			if row.fail != nil && failedAt < 0 {
				t.Fatalf("the command that was to fail did not run: %v", cmds)
			}
			for i, c := range cmds {
				if (row.fail == nil || i > failedAt) && row.after != nil && row.after(c) {
					t.Errorf("a command ran after the failure: %v", c)
				}
			}
			if exists(t, "workspace/ns-a---shop/recorded-deployed-data.json") {
				t.Error("the record of a deployment that failed was written")
			}
		})
	}
}

func TestADeploymentThatPassesEveryPhaseReportsNothingAndRecordsItself(t *testing.T) {
	inWorkspace(t)
	installed(t, "ns-a---shop", "shop", "1.2.3")
	e := entry("ns-a---shop", chartAddress)
	e.HelmAppVer = "2.0.1"
	p := pass(t, world{export: cli.ExportJSON(e), namespaces: "ns-a"})
	if len(p.Events()) != 0 {
		t.Errorf("events %+v", p.Events())
	}
	if got := r2Releases(p.Commands()); !reflect.DeepEqual(got, []string{"shop"}) {
		t.Errorf("releases %q", got)
	}
	if !exists(t, "workspace/ns-a---shop/recorded-deployed-data.json") {
		t.Error("the record of the deployment was not written")
	}
}

func r2EcrEntry(productLength int) (string, cli.TestEntry) {
	group := "ns-a---" + strings.Repeat("p", productLength)
	e := entry(group, ecrChartAddress)
	e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
	return group, e
}

// r2PassThroughAws runs a pass whose ECR deployment is let through: the pass
// goes on to the token of AWS, which cannot be had here and stops it.
func r2PassThroughAws(t *testing.T, e cli.TestEntry) *cli.PassRecorder {
	t.Helper()
	p := cli.RecordPass(t, world{export: cli.ExportJSON(e), delsecrets: refusedEcr}.answer)
	func() {
		defer func() { recover() }()
		controller.RunPass()
	}()
	return p
}

func TestAnEcrNameWithinTheLimitIsLetThroughAndOneBeyondItIsNot(t *testing.T) {
	// ecr-<name> is a label value too: at most 63, so a name of at most 59.
	for _, row := range []struct {
		product int
		through bool
	}{{51, true}, {52, true}, {53, false}, {54, false}} {
		cleanupWorld(t)
		group, e := r2EcrEntry(row.product)
		p := r2PassThroughAws(t, e)
		apply := cli.CmdOf(cli.KubectlApp, "apply", "--filename=workspace/"+group+"/ecrreposecret.yaml")
		wait := cli.CmdOf(cli.KubectlApp, "get", "secret", "--namespace="+agentNs, "--", "ecr-"+group)
		refused := false
		for _, ev := range p.Events() {
			if strings.Contains(ev.Message, "refused by rearm-cd") {
				refused = true
			}
		}
		if row.through != (holds(p.Commands(), apply) && holds(p.Commands(), wait) && !refused) {
			t.Errorf("name of %d: applied %v waited %v refused %v, let through want %v: %v", len(group), holds(p.Commands(), apply), holds(p.Commands(), wait), refused, row.through, p.Commands())
		}
		if row.through != exists(t, "workspace/"+group+"/ecrreposecret.yaml") {
			t.Errorf("name of %d: the manifest exists %v", len(group), !row.through)
		}
		if !row.through && !refused {
			t.Errorf("name of %d: not refused", len(group))
		}
	}
}

func TestARefusedEcrNameDeploysNothingAndStreamsNothing(t *testing.T) {
	cleanupWorld(t)
	_, e := r2EcrEntry(53)
	p := cli.RecordPass(t, world{export: cli.ExportJSON(e), delsecrets: refusedEcr}.answer)
	controller.RunPass()
	for _, c := range p.Commands() {
		if strings.Contains(strings.Join(c.Args, " "), "instdata") {
			t.Errorf("the pass sent instance data after refusing its only deployment: %v", c)
		}
	}
}

func r2Base64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestADeploymentWithCredentialsAppliesItsSecretWaitsForItAndDownloadsWithIt(t *testing.T) {
	inWorkspace(t)
	e := entry("ns-a---shop", chartAddress)
	e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
	w := world{export: cli.ExportJSON(e), delsecrets: `{"deliverableDownloadSecrets":{"login":"u","password":"p","type":"CREDS"}}`}
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		joined := strings.Join(args, " ")
		if program == string(cli.KubectlApp) && strings.HasPrefix(joined, "get secret") {
			switch {
			case strings.Contains(joined, "{.data.username}"):
				return r2Base64("alice"), false
			case strings.Contains(joined, "{.data.password}"):
				return r2Base64("s3cret"), false
			}
		}
		return w.answer(program, args)
	})
	controller.RunPass()
	cmds := p.Full()
	apply := cli.CmdOf(cli.KubectlApp, "apply", "--filename=workspace/ns-a---shop/reposecret.yaml")
	wait := cli.CmdOf(cli.KubectlApp, "get", "secret", "--namespace="+agentNs, "--", "ns-a---shop")
	login := cli.CmdOf(cli.HelmApp, "registry", "login", "--username=alice", "--password-stdin", "--", "registry.example.com")
	waited, applied, loginAt, waitAt, applyAt := 0, 0, -1, -1, -1
	for i, c := range cmds {
		in := c.SecretInput
		c.SecretInput, c.InputLabel, c.Stdin, c.SecretEnvs, c.Env, c.SecretOut = "", "", nil, nil, nil, false
		if reflect.DeepEqual(c, wait) {
			waited++
			waitAt = i
		}
		if reflect.DeepEqual(c, apply) {
			applied++
			applyAt = i
		}
		if reflect.DeepEqual(c, login) && in == "s3cret" {
			loginAt = i
		}
	}
	if applied != 1 || waited != 1 || !(applyAt < waitAt && waitAt < loginAt) {
		t.Errorf("applied %d times (at %d), waited %d times (at %d), logged in at %d: %v", applied, applyAt, waited, waitAt, loginAt, cmds)
	}
	if !exists(t, "workspace/ns-a---shop/reposecret.yaml") || exists(t, "workspace/ns-a---shop/ecrreposecret.yaml") {
		t.Error("the manifests of the pass are not the one of a deployment with credentials")
	}
}

func TestTheChartFilesAreKeptUntilTheDownloadHasPassedAndEachTransportPullsIntoAnEmptyDestination(t *testing.T) {
	inWorkspace(t)
	dir := "workspace/ns-a---shop/"
	for path, text := range map[string]string{dir + "shop-0.9.0.tgz": "old archive", dir + "other-1.0.tgz": "another chart", dir + "shop/Chart.yaml": "old chart"} {
		if err := os.MkdirAll(path[:strings.LastIndex(path, "/")], 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress))}
	pulls := 0
	var seen [][3]bool // at each pull: the old archive, the unpacked chart and the archive of the first transport are there
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if !r2Helm(program, args, "pull") {
			return w.answer(program, args)
		}
		pulls++
		_, oldErr := os.Stat(dir + "shop-0.9.0.tgz")
		_, unpackedErr := os.Stat(dir + "shop/Chart.yaml")
		left, _ := os.ReadDir(dir + ".pull/pad/out")
		seen = append(seen, [3]bool{oldErr == nil, unpackedErr == nil, len(left) == 0})
		if pulls == 1 {
			// The first transport leaves a file in its destination and fails.
			if err := os.WriteFile(dir+".pull/pad/out/left.tgz", []byte("half"), 0600); err != nil {
				t.Fatal(err)
			}
			return "", true
		}
		return w.answer(program, args)
	})
	controller.RunPass()
	if want := [][3]bool{{true, true, true}, {true, true, true}}; !reflect.DeepEqual(seen, want) {
		t.Errorf("at each pull: the old archive, the unpacked chart and an empty destination: %v, want %v: %v", seen, want, p.Commands())
	}
	if exists(t, dir+"other-1.0.tgz") || exists(t, dir+"shop-0.9.0.tgz") || !exists(t, dir+"shop.tgz") {
		t.Error("the archives of the deployment directory are not the one stored archive")
	}
}
