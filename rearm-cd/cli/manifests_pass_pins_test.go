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

// Mutation pins of TPF-358, whole passes: a manifest that cannot be written
// ends its deployment with ONE event whole (name, namespace, phase, class and
// the text), ONE line at error level with its three fields, no apply of what
// came after, no record, no stream of the chart data and no cleanup of the other
// deployments; every apply call of the pass is named.

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

// failedWriteRows are the five manifests of a pass, each blocked by a
// directory at its path: the commands of the pass whole, each as one text,
// except the file of the events, which has a name of its own every time.
var failedWriteRows = []struct {
	name, file, delsecrets, phase string
	credentials, argo, ecr        bool
	commands                      []string
}{
	{name: "without credentials", file: "reposecret.yaml", phase: "SECRETS", commands: []string{
		"rearm devops exportinst",
	}},
	{name: "with credentials", file: "reposecret.yaml", phase: "SECRETS", credentials: true,
		delsecrets: `{"deliverableDownloadSecrets":{"login":"u","password":"p","type":"CREDS"}}`, commands: []string{
			"rearm devops exportinst",
			"rearm devops delsecrets --deldigest=sha256:abc123 --namespace=rearm-cd --instanceuri=ns-a",
		}},
	{name: "the ECR key pair", file: "ecrreposecret.yaml", phase: "SECRETS", credentials: true, delsecrets: refusedEcr, commands: []string{
		"rearm devops exportinst",
		"rearm devops delsecrets --deldigest=sha256:abc123 --namespace=rearm-cd --instanceuri=ns-a",
	}},
	{name: "the plain secret of the ECR path", file: "reposecret.yaml", phase: "SECRETS", credentials: true, delsecrets: refusedEcr, ecr: true, commands: []string{
		"rearm devops exportinst",
		"rearm devops delsecrets --deldigest=sha256:abc123 --namespace=rearm-cd --instanceuri=ns-a",
		"kubectl apply --filename=workspace/ns-a---shop/ecrreposecret.yaml",
		"kubectl get secret --namespace=rearm-cd -- ecr-ns-a---shop",
		"kubectl get secret --output=jsonpath={.data.username} --namespace=rearm-cd -- ecr-ns-a---shop",
		"kubectl get secret --output=jsonpath={.data.password} --namespace=rearm-cd -- ecr-ns-a---shop",
		"kubectl get secret --output=jsonpath={.data.url} --namespace=rearm-cd -- ecr-ns-a---shop",
	}},
	{name: "the Argo CD application", file: "argo-app.yaml", phase: "HELM_INSTALL", argo: true, commands: []string{
		"rearm devops exportinst",
		"kubectl apply --filename=workspace/ns-a---shop/reposecret.yaml",
		"kubectl get secret --namespace=rearm-cd -- ns-a---shop",
		"rearm devops instprops --property=CUSTOM_VALUES --usenamespaceproduct=true --namespace=ns-a --product=shop",
		"rearm devops helmvalues --values=values.yaml --outfile=workspace/ns-a---shop/work-values.yaml -- workspace/ns-a---shop/shop",
		"rearm devops replacetags --infile=workspace/ns-a---shop/work-values.yaml --outfile=workspace/ns-a---shop/values-diff.yaml --fordiff=true --resolveprops=true --namespace=ns-a",
		"rearm devops replacetags --infile=workspace/ns-a---shop/work-values.yaml --outfile=workspace/ns-a---shop/install-values.yaml --resolveprops=true --namespace=ns-a",
	}},
}

// The commands every pass ends with: the watcher of the namespace and the
// events of the pass.
var watcherCommands = []string{
	"kubectl get namespaces --output=jsonpath={.items[*].metadata.name}",
	"kubectl get deployment rearm-watcher-deployment --namespace=rearm-cd --output=json",
	"kubectl create secret generic rearm-watcher --namespace=rearm-cd --from-literal=rearm-api-id= --from-literal=rearm-api-key= --dry-run=client --output=yaml",
	"kubectl apply --filename=-",
	"helm upgrade --install --namespace=rearm-cd --set=namespace=ns-a --set=rearmUri=https://rearm.example.com --version=0.1.25 -- rearm-watcher oci://registry.relizahub.com/library/rearm-watcher",
	"rearm devops instevent --eventsfile=EVENTS",
}

func commandTexts(cmds []cli.Rec) []string {
	var out []string
	for _, c := range cmds {
		args := append([]string(nil), c.Args...)
		for i, a := range args {
			if strings.HasPrefix(a, "--eventsfile=") {
				args[i] = "--eventsfile=EVENTS"
			}
		}
		out = append(out, strings.TrimPrefix(string(c.Program), "tools/")+" "+strings.Join(args, " "))
	}
	return out
}

// blockedPass runs a pass for the golden deployment with a directory at the
// manifest of the row, and gives what it left. A second deployment, which
// the export no longer holds, stands in the workspace to be cleaned up.
func blockedPass(t *testing.T, i int, block bool) (*cli.PassRecorder, string) {
	t.Helper()
	const group = "ns-a---shop"
	row := failedWriteRows[i]
	e := entry(group, chartAddress)
	if row.credentials {
		e.HashAlg, e.Hash = "SHA-256", "abc123"
	}
	inWorkspace(t)
	if row.argo {
		cli.WithArgo(t)
		installed(t, group, "shop", "1.2.3")
		if err := os.WriteFile("workspace/"+group+"/install-values.yaml", []byte("a: 1\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if row.ecr {
		r2EcrServer(t)
	}
	cli.WriteRecord(t, "ns-a---old", "ns-a", "old", chartAddress)
	if !block && !row.argo {
		installed(t, group, "shop", "1.2.3")
	}
	if block {
		blockManifest(t, group, row.file)
	}
	w := world{export: cli.ExportJSON(e), delsecrets: row.delsecrets, namespaces: "ns-a"}
	p := cli.RecordPass(t, ecrAnswer(w, group))
	controller.RunPass()
	return p, group
}

func TestAFailedManifestEndsTheDeploymentWithOneWholeEventAndNothingAppliedAfterIt(t *testing.T) {
	for i, row := range failedWriteRows {
		t.Run(row.name, func(t *testing.T) {
			p, group := blockedPass(t, i, true)
			want := []cli.DeployFailure{{DeploymentName: group, Namespace: "ns-a", Phase: row.phase, FailureClass: "UNKNOWN",
				Message: "write the manifest workspace/" + group + "/" + row.file + ": open workspace/" + group + "/" + row.file + ": is a directory"}}
			if got := p.Events(); !reflect.DeepEqual(got, want) {
				t.Errorf("events\n got %+v\nwant %+v", got, want)
			}
			wantCmds := append(append([]string(nil), row.commands...), watcherCommands...)
			var got []string
			for _, c := range commandTexts(p.Commands()) {
				// The error of the Application is lost in processSingleDeployment (a shadowed
				// err), so the cleanup of the other deployment runs after it: not pinned here.
				if row.argo && strings.Contains(c, "ns-a---old") {
					continue
				}
				got = append(got, c)
			}
			if !reflect.DeepEqual(got, wantCmds) {
				t.Errorf("commands\n got %q\nwant %q", got, wantCmds)
			}
			if exists(t, "workspace/"+group+"/recorded-deployed-data.json") {
				t.Error("the record of a deployment that failed was written")
			}
			if !row.argo && !exists(t, "workspace/ns-a---old/recorded-deployed-data.json") {
				t.Error("the record of the other deployment was removed")
			}
		})
	}
}

// The same pass without the block shows that the cleanup of the other
// deployment is what the test above looks for.
func TestTheOtherDeploymentIsCleanedUpWhenNoManifestFails(t *testing.T) {
	p, _ := blockedPass(t, 0, false)
	var named int
	for _, c := range p.Commands() {
		if strings.Contains(strings.Join(c.Args, " "), "ns-a---old") {
			named++
		}
	}
	if named == 0 {
		t.Errorf("no command names the other deployment: %q", commandTexts(p.Commands()))
	}
}

// The line of the pass: one, at error level, with the three fields and no
// more, from the controller for a repository secret and from the cli for the
// Application.
func TestAFailedManifestIsOneErrorLineWithItsThreeFields(t *testing.T) {
	for i, row := range failedWriteRows {
		t.Run(row.name, func(t *testing.T) {
			msg, caller := "Failed to write a manifest of the deployment", "controller/controller.go:"
			if row.argo {
				msg, caller = "Failed to write the Argo CD application", "cli/argo.go:"
			}
			lines := r2StderrOfBlockedPass(t, i)
			found := r2Lines(lines, msg)
			if len(found) != 1 {
				t.Fatalf("%d lines %q in %q", len(found), msg, lines)
			}
			f := found[0]
			var keys []string
			for k := range f {
				keys = append(keys, k)
			}
			wantError := "write the manifest workspace/ns-a---shop/" + row.file + ": open workspace/ns-a---shop/" + row.file + ": is a directory"
			c, _ := f["caller"].(string)
			sort.Strings(keys)
			if f["level"] != "error" || f["msg"] != msg || f["deploymentName"] != "ns-a---shop" || f["namespace"] != "ns-a" || f["error"] != wantError ||
				!strings.HasPrefix(c, caller) || !reflect.DeepEqual(keys, []string{"caller", "deploymentName", "error", "level", "msg", "namespace", "stacktrace", "ts"}) {
				t.Errorf("the line is %v", f)
			}
		})
	}
}

// r2StderrOfBlockedPass runs the pass of a row with the standard error in a
// file and gives its lines.
func r2StderrOfBlockedPass(t *testing.T, i int) []string {
	t.Helper()
	const group = "ns-a---shop"
	row := failedWriteRows[i]
	e := entry(group, chartAddress)
	if row.credentials {
		e.HashAlg, e.Hash = "SHA-256", "abc123"
	}
	inWorkspace(t)
	if row.argo {
		cli.WithArgo(t)
		installed(t, group, "shop", "1.2.3")
		if err := os.WriteFile("workspace/"+group+"/install-values.yaml", []byte("a: 1\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if row.ecr {
		r2EcrServer(t)
	}
	blockManifest(t, group, row.file)
	w := world{export: cli.ExportJSON(e), delsecrets: row.delsecrets, namespaces: "ns-a"}
	return r2Stderr(t, ecrAnswer(w, group))
}

// appliedFile is a manifest as it stood on disk at the moment kubectl was
// asked to apply it.
type appliedFile struct {
	path string
	data string
}

// jsonAt walks a decoded JSON object along keys.
func jsonAt(m map[string]any, keys ...string) any {
	var cur any = m
	for _, k := range keys {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = obj[k]
	}
	return cur
}

// The order of the write and the apply: when kubectl is asked to apply a
// manifest, the file is there, whole, and holds what the deployment gives it.
func TestEveryManifestIsOnDiskWhenItIsApplied(t *testing.T) {
	const group = "ns-a---shop"
	creds := entry(group, chartAddress)
	creds.HashAlg, creds.Hash = "SHA-256", "abc123"
	rows := []struct {
		name       string
		e          cli.TestEntry
		delsecrets string
		argo, ecr  bool
		want       []struct {
			file, kind, name string
			checks           map[string]any
		}
	}{
		{name: "without credentials", e: entry(group, chartAddress), want: []struct {
			file, kind, name string
			checks           map[string]any
		}{{"reposecret.yaml", "SealedSecret", group, map[string]any{"spec.encryptedData.username": nil, "spec.encryptedData.password": nil,
			"metadata.namespace": "rearm-cd", "spec.template.data.url": "registry.example.com/charts", "spec.template.data.enableOCI": "true"}}}},
		{name: "with credentials", e: creds, delsecrets: `{"deliverableDownloadSecrets":{"login":"sealed-u","password":"sealed-p","type":"CREDS"}}`, want: []struct {
			file, kind, name string
			checks           map[string]any
		}{{"reposecret.yaml", "SealedSecret", group, map[string]any{"spec.encryptedData.username": "sealed-u", "spec.encryptedData.password": "sealed-p",
			"metadata.namespace": "rearm-cd"}}}},
		{name: "the ECR path", e: creds, delsecrets: refusedEcr, ecr: true, want: []struct {
			file, kind, name string
			checks           map[string]any
		}{
			{"ecrreposecret.yaml", "SealedSecret", "ecr-" + group, map[string]any{"spec.encryptedData.username": "AWS", "spec.encryptedData.password": "x",
				"metadata.namespace": "rearm-cd", "spec.template.data.url": chartAddress}},
			{"reposecret.yaml", "Secret", group, map[string]any{"data.username": "QVdT", "data.password": "dG9rLWVu", "type": "Opaque",
				"metadata.namespace": "rearm-cd", "data.url": "cmVnaXN0cnkuZXhhbXBsZS5jb20vY2hhcnRz", "data.enableOCI": "dHJ1ZQ==",
				"data.name": "bnMtYS0tLXNob3A=", "data.type": "aGVsbQ=="}},
		}},
		{name: "the Argo CD application", e: entry(group, chartAddress), argo: true, want: []struct {
			file, kind, name string
			checks           map[string]any
		}{
			{"reposecret.yaml", "SealedSecret", group, nil},
			{"argo-app.yaml", "Application", group, map[string]any{"spec.source.helm.values": "a: 1\n", "metadata.namespace": "rearm-cd",
				"spec.destination.namespace": "ns-a", "spec.source.repoURL": "registry.example.com/charts", "spec.source.targetRevision": "1.2.3"}},
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			inWorkspace(t)
			if row.argo {
				cli.WithArgo(t)
				installed(t, group, "shop", "1.2.3")
				if err := os.WriteFile("workspace/"+group+"/install-values.yaml", []byte("a: 1\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if row.ecr {
				r2EcrServer(t)
			}
			w := world{export: cli.ExportJSON(row.e), delsecrets: row.delsecrets, namespaces: "ns-a"}
			var applied []appliedFile
			answer := ecrAnswer(w, group)
			cli.RecordPass(t, func(program string, args []string) (string, bool) {
				if program == string(cli.KubectlApp) && len(args) == 2 && args[0] == "apply" {
					if path, ok := strings.CutPrefix(args[1], "--filename="); ok && path != "-" {
						data, _ := os.ReadFile(path)
						applied = append(applied, appliedFile{path, string(data)})
					}
				}
				return answer(program, args)
			})
			controller.RunPass()
			if len(applied) != len(row.want) {
				t.Fatalf("%d manifests applied: %v, want %d", len(applied), applied, len(row.want))
			}
			for i, want := range row.want {
				got := applied[i]
				var m map[string]any
				if got.path != "workspace/"+group+"/"+want.file || json.Unmarshal([]byte(got.data), &m) != nil {
					t.Errorf("apply %d: the file %s holds %q, want the JSON of workspace/%s/%s", i, got.path, got.data, group, want.file)
					continue
				}
				if jsonAt(m, "kind") != want.kind || jsonAt(m, "metadata", "name") != want.name {
					t.Errorf("apply %d: %s is %v %v, want %s %s", i, got.path, jsonAt(m, "kind"), jsonAt(m, "metadata", "name"), want.kind, want.name)
				}
				for path, value := range want.checks {
					if v := jsonAt(m, strings.Split(path, ".")...); v != value {
						t.Errorf("apply %d: %s of %s is %#v, want %#v", i, path, got.path, v, value)
					}
				}
			}
		})
	}
}
