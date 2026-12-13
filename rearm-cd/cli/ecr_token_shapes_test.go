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

// Mutation pin of TPF-358, round 2 (found by the mutant coder while looking
// for fixtures of one shape): the token of the ECR path. AWS answers a token
// that is base64 text of mixed case with plus signs, slashes and equals signs;
// the plain Secret of the deployment carries it as it is (on the input of the
// apply, as no file holds it), and the registry login takes it by its input as
// read back, with the blanks trimmed at both ends as every credential is.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

func TestTheTokenOfTheEcrFlowReachesThePlainSecretAndTheLoginAsItIs(t *testing.T) {
	for _, token := range []string{
		"eyJwYXlsb2FkIjoiK/8rIn0=AbC+/Zz09Qk+x==",
		"=A+/Zz=",
		" x ",
		"\xc3\xa9\xe4\xb8\xad",
		"<&>a",
	} {
		t.Run(fmt.Sprintf("%q", token), func(t *testing.T) { checkEcrToken(t, token) })
	}
}

func checkEcrToken(t *testing.T, token string) {
	inWorkspace(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		w.Write([]byte(`{"authorizationData":[{"authorizationToken":"` + r2Base64("AWS:"+token) + `","proxyEndpoint":"` + r2EcrUrl + `"}]}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("AWS_ENDPOINT_URL_ECR", srv.URL)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", "/nonexistent/config")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/nonexistent/credentials")
	group, e := r2EcrEntry(20)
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
				field["{.data.username}"], field["{.data.password}"] = "AWS", token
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
	var repoInput, loginInput string
	loggedIn := false
	for _, c := range p.Full() {
		if c.Program == cli.KubectlApp && len(c.Args) == 2 && c.Args[1] == "--filename=-" && c.InputLabel == "repository Secret" {
			repoInput = c.SecretInput
		}
		if c.Program == cli.HelmApp && len(c.Args) > 1 && c.Args[0] == "registry" && c.Args[1] == "login" {
			loggedIn, loginInput = true, c.SecretInput
		}
	}
	if !strings.Contains(repoInput, `"password":"`+r2Base64(token)+`"`) || !strings.Contains(repoInput, `"username":"`+r2Base64("AWS")+`"`) {
		t.Errorf("the plain Secret does not hold the token as it is: %q", repoInput)
	}
	if exists(t, "workspace/"+group+"/reposecret.yaml") {
		t.Error("the repository secret was written to a file")
	}
	if !loggedIn || loginInput != strings.Trim(token, " \t\r\n") {
		t.Errorf("no registry login with the token on its input, read back trimmed of blanks as every registry credential is (logged in %v)", loggedIn)
	}
}
