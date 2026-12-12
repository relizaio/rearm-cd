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

// T-3767 in a whole pass: a manifest that cannot be written (a directory
// stands at its path, which stops root too) fails the deployment with one
// event, nothing panics, and the manifest is not applied.

import (
	"os"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

// blockManifest puts a directory at the path of a manifest of the golden
// deployment.
func blockManifest(t *testing.T, group, file string) string {
	t.Helper()
	path := "workspace/" + group + "/" + file
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

// ecrAnswer answers the reads of the two Secrets of the ECR path, then as
// the world does.
func ecrAnswer(w world, group string) func(program string, args []string) (string, bool) {
	ecr := "ecr-" + group
	return func(program string, args []string) (string, bool) {
		joined := strings.Join(args, " ")
		if program == string(cli.KubectlApp) && strings.HasPrefix(joined, "get secret") && len(args) > 0 {
			field := map[string]string{"{.data.url}": r2EcrUrl}
			if args[len(args)-1] == ecr {
				field["{.data.username}"], field["{.data.password}"] = "AKIDTEST", "sekret"
			} else {
				field["{.data.username}"], field["{.data.password}"] = "AWS", "tok-en"
			}
			for k, v := range field {
				if strings.Contains(joined, k) {
					return r2Base64(v), false
				}
			}
		}
		return w.answer(program, args)
	}
}

func TestAManifestThatCannotBeWrittenFailsTheDeploymentWithOneEvent(t *testing.T) {
	const group = "ns-a---shop"
	creds := entry(group, chartAddress)
	creds.HashAlg, creds.Hash = "SHA-256", "abc123"
	rows := []struct {
		name, file, delsecrets, phase string
		e                             cli.TestEntry
		argo, ecr                     bool
	}{
		{name: "without credentials", file: "reposecret.yaml", e: entry(group, chartAddress), phase: "SECRETS"},
		{name: "with credentials", file: "reposecret.yaml", e: creds, phase: "SECRETS",
			delsecrets: `{"deliverableDownloadSecrets":{"login":"u","password":"p","type":"CREDS"}}`},
		{name: "the ECR key pair", file: "ecrreposecret.yaml", e: creds, phase: "SECRETS", delsecrets: refusedEcr},
		{name: "the plain secret of the ECR path", file: "reposecret.yaml", e: creds, phase: "SECRETS", delsecrets: refusedEcr, ecr: true},
		{name: "the Argo CD application", file: "argo-app.yaml", e: entry(group, chartAddress), phase: "HELM_INSTALL", argo: true},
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
			blocked := blockManifest(t, group, row.file)
			w := world{export: cli.ExportJSON(row.e), delsecrets: row.delsecrets, namespaces: "ns-a"}
			var p *cli.PassRecorder
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("the pass panicked: %v", r)
					}
				}()
				p = cli.RecordPass(t, ecrAnswer(w, group))
				controller.RunPass()
			}()
			events := p.Events()
			if len(events) != 1 || events[0].DeploymentName != group || events[0].Namespace != "ns-a" || events[0].Phase != row.phase ||
				!strings.Contains(events[0].Message, row.file) {
				t.Fatalf("events %+v, want one in the phase %s naming %s", events, row.phase, row.file)
			}
			if applied := holds(p.Commands(), cli.CmdOf(cli.KubectlApp, "apply", "--filename="+blocked)); applied {
				t.Errorf("the manifest that could not be written was applied: %v", p.Commands())
			}
			if info, err := os.Lstat(blocked); err != nil || !info.IsDir() {
				t.Errorf("the directory at the path was changed: %v", err)
			}
			if exists(t, "workspace/"+group+"/recorded-deployed-data.json") {
				t.Error("the record of a deployment that failed was written")
			}
			if row.ecr && !holds(p.Commands(), cli.CmdOf(cli.KubectlApp, "apply", "--filename=workspace/"+group+"/ecrreposecret.yaml")) {
				t.Errorf("the ECR key pair was not applied before: %v", p.Commands())
			}
		})
	}
}
