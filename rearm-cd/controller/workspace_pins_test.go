/*
The MIT License (MIT)

Copyright (c) 2022-2023 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package controller

// TPF-359 mutation round: the listing of the workspace by the controller.

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func observed(t *testing.T) *observer.ObservedLogs {
	t.Helper()
	core, logs := observer.New(zap.DebugLevel)
	orig := sugar
	sugar = zap.New(core).Sugar()
	t.Cleanup(func() { sugar = orig })
	return logs
}

func TestAWorkspaceThatIsNotThereListsNothingAndIsOneErrorLine(t *testing.T) {
	t.Chdir(t.TempDir())
	logs := observed(t)
	existing, unknown := collectExistingDeployments()
	if len(existing) != 0 || len(unknown) != 0 {
		t.Errorf("%v %v", existing, unknown)
	}
	lines := logs.All()
	if len(lines) != 1 || lines[0].Level != zap.ErrorLevel || !strings.HasSuffix(lines[0].Message, "no such file or directory") {
		t.Errorf("the log is %v", lines)
	}
}

func TestEveryKindOfEntryOfTheWorkspaceIsListedOrLeftAloneByItsName(t *testing.T) {
	t.Chdir(t.TempDir())
	logs := observed(t)
	for _, dir := range []string{"ns-a---web-shop", "ns-b---shop", ".hidden", "Bad Name", "watcher", "lost+found", "watcher2", "ns-a---"} {
		if err := os.MkdirAll("workspace/"+dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile("workspace/ns-c---file", []byte("x"), 0600)
	os.Symlink("ns-a---web-shop", "workspace/ns-d---link")
	os.Symlink("missing", "workspace/ns-e---dangling")
	existing, unknown := collectExistingDeployments()
	var names []string
	for name := range existing {
		names = append(names, name.String())
	}
	if len(names) != 2 || !(names[0] == "ns-a---web-shop" && names[1] == "ns-b---shop" || names[1] == "ns-a---web-shop" && names[0] == "ns-b---shop") {
		t.Errorf("deployment directories %q", names)
	}
	if want := []string{".hidden", "Bad Name", "ns-a---", "watcher2"}; !reflect.DeepEqual(unknown, want) {
		t.Errorf("unknown directories %q, want %q", unknown, want)
	}
	if len(logs.All()) != 0 {
		t.Errorf("lines were logged: %v", logs.All())
	}
}

// A deployment directory that is a link is not written through: the
// deployment fails in the phase SECRETS with one event, one error line with
// its three fields and no step after it.
func TestADeploymentDirectoryThatIsALinkIsOneEventAndOneErrorLine(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("workspace", 0700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, "workspace/ns-a---shop"); err != nil {
		t.Fatal(err)
	}
	name, err := cli.ParseDirectoryName("ns-a---shop")
	if err != nil {
		t.Fatal(err)
	}
	ns, _ := cli.ParseNamespace("ns-a")
	old := cli.SecretsNamespace
	cli.SecretsNamespace = "rearm-secrets"
	t.Cleanup(func() { cli.SecretsNamespace = old })
	cli.DrainDeployFailures()
	logs := observed(t)
	ok, gotErr := processSingleDeployment(&cli.RearmDeployment{Name: name, Namespace: ns})
	if ok || gotErr == nil || !strings.Contains(gotErr.Error(), "is not a real directory") {
		t.Fatalf("%v %v", ok, gotErr)
	}
	events := cli.DrainDeployFailures()
	if len(events) != 1 || events[0].DeploymentName != "ns-a---shop" || events[0].Namespace != "ns-a" || events[0].Phase != cli.PhaseSecrets {
		t.Errorf("the events are %+v", events)
	}
	lines := logs.All()
	if len(lines) != 1 || lines[0].Level != zap.ErrorLevel || lines[0].Message != "The deployment directory is not usable" {
		t.Fatalf("the log is %v", lines)
	}
	ctx := lines[0].ContextMap()
	if len(ctx) != 3 || ctx["deploymentName"] != "ns-a---shop" || ctx["namespace"] != "ns-a" || ctx["error"] != gotErr.Error() {
		t.Errorf("the fields are %v", ctx)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("files were written through the link: %v", entries)
	}
}
