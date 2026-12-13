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

// Round 2 pin of TPF-357: the whole ECR flow of a pass for a name at the limit
// (ecr-<name> is 63 characters). The token of AWS is asked of a local server
// the SDK is pointed at by its environment: nothing leaves the machine.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const r2EcrUrl = "https://123456789012.dkr.ecr.us-east-1.amazonaws.com"

// r2EcrServer answers every request with a token (AWS:tok-en) and keeps the
// requests it got.
func r2EcrServer(t *testing.T) (*sync.Mutex, *[]http.Header) {
	t.Helper()
	var mu sync.Mutex
	var got []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		h := r.Header.Clone()
		h.Set("X-Test-Method", r.Method)
		h.Set("X-Test-Path", r.URL.Path)
		got = append(got, h)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		w.Write([]byte(`{"authorizationData":[{"authorizationToken":"` + r2Base64("AWS:tok-en") + `","proxyEndpoint":"` + r2EcrUrl + `"}]}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("AWS_ENDPOINT_URL_ECR", srv.URL)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", "/nonexistent/config")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/nonexistent/credentials")
	return &mu, &got
}

func TestTheEcrFlowOfANameAtTheLimitAppliesBothSecretsAsksAwsOnceAndDownloadsWithTheToken(t *testing.T) {
	inWorkspace(t)
	mu, requests := r2EcrServer(t)
	group, e := r2EcrEntry(52)
	if len(group) != 59 {
		t.Fatal(len(group))
	}
	ecr := "ecr-" + group
	w := world{export: cli.ExportJSON(e), delsecrets: `{"deliverableDownloadSecrets":{"login":"AWS","password":"x","type":"ECR"}}`}
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		joined := strings.Join(args, " ")
		if program == string(cli.KubectlApp) && strings.HasPrefix(joined, "get secret") && len(args) > 0 {
			secret := args[len(args)-1]
			field := map[string]string{"{.data.url}": r2EcrUrl}
			if secret == ecr {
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
	})
	controller.RunPass()
	cmds := p.Commands()
	at := func(want cli.Rec) int {
		for i, c := range cmds {
			if reflect.DeepEqual(c, want) {
				return i
			}
		}
		return -1
	}
	read := func(secret, field string) cli.Rec {
		return cli.CmdOf(cli.KubectlApp, "get", "secret", "--output=jsonpath={.data."+field+"}", "--namespace="+agentNs, "--", secret)
	}
	steps := []cli.Rec{
		cli.CmdOf(cli.KubectlApp, "apply", "--filename=workspace/"+group+"/ecrreposecret.yaml"),
		cli.CmdOf(cli.KubectlApp, "get", "secret", "--namespace="+agentNs, "--", ecr),
		read(ecr, "username"), read(ecr, "password"),
		cli.CmdOf(cli.KubectlApp, "apply", "--filename=-"),
		cli.CmdOf(cli.HelmApp, "registry", "login", "--username=AWS", "--password-stdin", "--", "123456789012.dkr.ecr.us-east-1.amazonaws.com"),
	}
	// The plain Secret is neither waited for nor read back.
	for _, c := range cmds {
		if joined := strings.Join(c.Args, " "); strings.HasPrefix(joined, "get secret") && strings.HasSuffix(joined, "-- "+group) {
			t.Errorf("the repository Secret was read back: %v", c)
		}
	}
	last := -1
	for _, step := range steps {
		i := at(step)
		if i <= last {
			t.Errorf("the step %v ran at %d, after %d: %v", step, i, last, cmds)
		}
		last = i
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*requests) != 1 {
		t.Fatalf("%d requests to AWS", len(*requests))
	}
	h := (*requests)[0]
	if h.Get("X-Test-Method") != "POST" || h.Get("X-Test-Path") != "/" || !strings.HasSuffix(h.Get("X-Amz-Target"), ".GetAuthorizationToken") ||
		!strings.Contains(h.Get("Authorization"), "Credential=AKIDTEST/") || !strings.Contains(h.Get("Authorization"), "/us-east-1/ecr/aws4_request") {
		t.Errorf("the request to AWS: %v", h)
	}
	// The repository Secret goes to the cluster from memory, by the input of
	// the apply; the token reaches the login by its input.
	var repoInput, loginInput string
	for _, c := range p.Full() {
		if c.Program == cli.KubectlApp && len(c.Args) == 2 && c.Args[1] == "--filename=-" && c.InputLabel == "repository Secret" {
			repoInput = c.SecretInput
		}
		if c.Program == cli.HelmApp && len(c.Args) > 1 && c.Args[1] == "login" {
			loginInput = c.SecretInput
		}
	}
	if !strings.Contains(repoInput, r2Base64("AWS")) || !strings.Contains(repoInput, r2Base64("tok-en")) || loginInput != "tok-en" {
		t.Errorf("the repository secret: %q, the login input: %q", repoInput, loginInput)
	}
	if exists(t, "workspace/"+group+"/reposecret.yaml") {
		t.Error("the repository secret was written to a file")
	}
	ecrManifest, err := os.ReadFile("workspace/" + group + "/ecrreposecret.yaml")
	var sealed struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
	}
	if err != nil || json.Unmarshal(ecrManifest, &sealed) != nil || sealed.Metadata.Name != ecr {
		t.Errorf("the ECR secret: %q %v", ecrManifest, err)
	}
	// The rig pulls no archive, so the download is the one thing that fails.
	if events := p.Events(); len(events) != 1 || events[0].Phase != "HELM_INSTALL" || events[0].DeploymentName != group || events[0].Message != "no chart archive to unpack in the deployment directory" {
		t.Errorf("events %+v", events)
	}
}
