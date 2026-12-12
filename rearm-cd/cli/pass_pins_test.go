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

// Pins for whole passes that the first tests of TPF-357 leave open: an export
// that cannot be read, an export with no components, the refusal of an ECR
// name in the middle of a pass, the mode of a deployment directory, the digest
// the credentials are asked with and the directories the stream names.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const pinNoComponents = `{"bomFormat":"CycloneDX","specVersion":"1.5","version":1}`

func pinSha(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func pinHelm(cmds []cli.Rec) []cli.Rec {
	var found []cli.Rec
	for _, c := range cmds {
		if c.Program == cli.HelmApp {
			found = append(found, c)
		}
	}
	return found
}

func TestAnExportThatCannotBeReadEndsThePassWithNothingDone(t *testing.T) {
	for _, export := range []string{"not json", "", "{", "[1,2]", `{"components":5}`, "null1"} {
		cleanupWorld(t)
		installed(t, "ns-a---ok", "ok", "1.2.3")
		p := pass(t, world{export: export, namespaces: "ns-a"})
		cmds := p.Commands()
		if got := pinHelm(cmds); len(got) != 0 {
			t.Errorf("%q: helm commands %v", export, got)
		}
		if got := naming(cmds, "ns-a"); len(got) != 0 {
			t.Errorf("%q: commands for the deployments %v", export, got)
		}
		for _, d := range []string{"ns-a---shop", "ns-a---gone", "ns-a---ok"} {
			if !exists(t, "workspace/"+d) {
				t.Errorf("%q: the directory %s is gone", export, d)
			}
		}
		if len(p.Events()) != 0 {
			t.Errorf("%q: events %+v", export, p.Events())
		}
	}
}

func TestADocumentThatIsNoExportCannotBeDecoded(t *testing.T) {
	for _, text := range []string{"not json", "", "{", "[1,2]", `{"components":5}`} {
		d, err := cli.DecodeExport(text)
		if err == nil || !strings.HasPrefix(err.Error(), "decode the export: ") {
			t.Errorf("%q: %v", text, err)
		}
		if len(d.Deployments) != 0 || d.Entries != 0 {
			t.Errorf("%q: %+v", text, d)
		}
	}
}

func TestAnExportWithoutComponentsIsAnExportOfNothing(t *testing.T) {
	cli.WithAgentState(t)
	d, err := cli.DecodeExport(pinNoComponents)
	if err != nil || len(d.Deployments) != 0 || len(d.Refused) != 0 || len(d.Seen) != 0 || len(d.Watch) != 0 || d.Entries != 0 || d.Skipped != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	// A pass with it removes nothing: no entry of the export was accepted.
	cleanupWorld(t)
	p := pass(t, world{export: pinNoComponents})
	if got := naming(p.Commands(), "uninstall"); len(got) != 0 {
		t.Errorf("uninstall: %v", got)
	}
	if !exists(t, "workspace/ns-a---gone") || !exists(t, "workspace/ns-a---shop") {
		t.Error("a directory is gone")
	}
}

func TestARefusedEcrNameIsReportedAndHoldsTheCleanupBack(t *testing.T) {
	cleanupWorld(t)
	group := "ns-a---" + strings.Repeat("p", 53)
	e := entry(group, chartAddress)
	e.HashAlg, e.Hash = "SHA-256", "abc123"
	p := cli.RecordPass(t, world{export: cli.ExportJSON(e), delsecrets: refusedEcr}.answer)
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("the pass went on to use the ECR secret of a refused name and stopped: %v", r)
			}
		}()
		controller.RunPass()
	}()
	events := p.Events()
	want := cli.DeployFailure{
		DeploymentName: group, Namespace: "ns-a", Phase: "SECRETS", FailureClass: "UNKNOWN",
		Message: "refused by rearm-cd before any command, rule NAME. The value does not pass the rule of that name in the rearm-cd README. " +
			"The deployment is left as it runs and rearm-cd does nothing for this entry, neither an upgrade nor an uninstall, until the value is corrected on ReARM.",
	}
	if len(events) != 1 || events[0] != want {
		t.Errorf("events %+v", events)
	}
	if got := naming(p.Commands(), "uninstall"); len(got) != 0 {
		t.Errorf("the cleanup ran: %v", got)
	}
	if !exists(t, "workspace/ns-a---gone") {
		t.Error("ns-a---gone was removed")
	}
	if got := naming(p.Commands(), "--filename=workspace/"); len(got) != 0 {
		t.Errorf("applied: %v", got)
	}
}

func TestADeploymentDirectoryIsPrivateAndTheCredentialsAreAskedWithTheDigest(t *testing.T) {
	inWorkspace(t)
	e := entry("ns-a---shop", chartAddress)
	e.HashAlg, e.Hash = "SHA-256", "abc123"
	p := pass(t, world{export: cli.ExportJSON(e), delsecrets: `{"deliverableDownloadSecrets":{"type":"NOCREDS"}}`})
	info, err := os.Stat("workspace/ns-a---shop")
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0700 || !info.IsDir() {
		t.Errorf("the mode of the directory is %v", info.Mode())
	}
	if want := cli.CmdOf(cli.RearmCliApp, "devops", "delsecrets", "--deldigest=sha256:abc123", "--namespace="+agentNs, "--instanceuri=ns-a"); !holds(p.Commands(), want) {
		t.Errorf("no command %v in %v", want, p.Commands())
	}
}

func TestTheStreamNamesTheDeploymentDirectoriesWithTheirChartArchives(t *testing.T) {
	inWorkspace(t)
	installed(t, "ns-a---shop", "shop", "1.2.3")
	installed(t, "ns-a---more", "more", "1.2.3")
	archives := map[string]string{"ns-a---shop/shop-1.2.3.tgz": "shop archive", "ns-a---more/more-1.2.3.tgz": "more archive"}
	for path, text := range archives {
		if err := os.WriteFile(filepath.Join("workspace", path), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p := pass(t, world{namespaces: "ns-a", export: cli.ExportJSON(
		entry("ns-a---shop", chartAddress), entry("ns-a---more", "registry.example.com/charts/more"))})
	var images []string
	for _, c := range p.Commands() {
		if c.Program == cli.RearmCliApp && len(c.Args) > 1 && c.Args[1] == "instdata" {
			for _, a := range c.Args {
				if v, ok := strings.CutPrefix(a, "--images="); ok {
					images = append(images, v)
				}
			}
		}
	}
	// The directories are taken in the order of their names.
	want := " sha256:" + pinSha("more archive") + " sha256:" + pinSha("shop archive")
	if !reflect.DeepEqual(images, []string{want}) {
		t.Errorf("images %q, want %q", images, want)
	}
	if _, err := os.Stat("workspace/ns-a" + cli.WatcherHelmDataSuffix); err != nil {
		t.Errorf("the streamed data of the namespace: %v", err)
	}
}

func TestTheSummaryNamesTheDirectoriesTheAgentDoesNotKnow(t *testing.T) {
	inWorkspace(t)
	logs := cli.ObserveLog(t)
	for _, d := range []string{"Bad_ns---x", "x", "ns-a---ok"} {
		if err := os.MkdirAll("workspace/"+d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	pass(t, world{export: cli.ExportJSON(refusedVersion("ns-a---shop"))})
	var found int
	for _, l := range logs.All() {
		if l.Message != "export checked" {
			continue
		}
		found++
		m := l.ContextMap()
		if m["unknownDirectories"] != int64(2) || fmt.Sprint(m["unknownDirectoryNames"]) != "[Bad_ns---x x]" {
			t.Errorf("the summary: %v", m)
		}
	}
	if found != 1 {
		t.Errorf("%d summaries", found)
	}
}
