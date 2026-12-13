package cli_test

// A whole pass over a deployment in ECR, with a local server that answers as
// the registry service does, and the pass set at the top of a pass.

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const (
	passEcrHost = "123456789012.dkr.ecr.eu-west-1.amazonaws.com"
	passEcrAuth = `{"deliverableDownloadSecrets":{"login":"sealed-login","password":"sealed-password","type":"ECR"}}`
)

// ecrService starts a server that answers every request with a token and
// gives the requests it saw.
func ecrService(t *testing.T, token string) *[]http.Header {
	t.Helper()
	var seen []http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		seen = append(seen, r.Header.Clone())
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		answer := `{"authorizationData":[{"authorizationToken":"` + base64.StdEncoding.EncodeToString([]byte("AWS:"+token)) +
			`","expiresAt":1893456000,"proxyEndpoint":"https://` + passEcrHost + `"}]}`
		io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"AWS_ENDPOINT_URL": server.URL, "AWS_CONFIG_FILE": empty, "AWS_SHARED_CREDENTIALS_FILE": empty,
		"AWS_EC2_METADATA_DISABLED": "true", "AWS_PROFILE": "", "AWS_REGION": "", "AWS_DEFAULT_REGION": "",
		"AWS_ACCESS_KEY_ID": "", "AWS_SECRET_ACCESS_KEY": "", "AWS_SESSION_TOKEN": "", "AWS_MAX_ATTEMPTS": "1",
	} {
		t.Setenv(name, value)
	}
	return &seen
}

// ecrWorld answers the reads of the two Secrets of the ECR path.
func ecrWorld(export string) func(program string, args []string) (string, bool) {
	w := world{export: export, delsecrets: passEcrAuth}
	return func(program string, args []string) (string, bool) {
		joined := strings.Join(args, " ")
		if program == string(cli.KubectlApp) && strings.HasPrefix(joined, "get secret --output=jsonpath={.data.") {
			field := strings.TrimSuffix(strings.TrimPrefix(args[2], "--output=jsonpath={.data."), "}")
			values := map[string]string{"username": "AWS", "password": "PW-READBACK-0003", "url": passEcrHost + "/charts"}
			if args[len(args)-1] == "ecr-ns-a---shop" {
				values = map[string]string{"username": "KEYID-RB-0001", "password": "KEYTEXT-RB-0002", "url": passEcrHost}
			}
			return base64.StdEncoding.EncodeToString([]byte(values[field])), false
		}
		return w.answer(program, args)
	}
}

func TestAPassOverAnEcrDeploymentMakesTheTokenAndHandsItOnByTheInput(t *testing.T) {
	inWorkspace(t)
	seen := ecrService(t, "TOKEN-FROM-SERVER-1")
	e := cli.GoldenEntry()
	e.Address = passEcrHost + "/charts/shop"
	p := cli.RecordPass(t, ecrWorld(cli.ExportJSON(e)))
	controller.RunPass()

	if len(*seen) != 1 {
		t.Fatalf("%d requests to the registry service", len(*seen))
	}
	if auth := (*seen)[0].Get("Authorization"); !strings.Contains(auth, "Credential=KEYID-RB-0001/") || !strings.Contains(auth, "/eu-west-1/ecr/aws4_request") {
		t.Fatalf("the request was signed as %q", auth)
	}
	// The sealed credentials of the hub, the namespace and the address, in the file.
	sealed, err := os.ReadFile("workspace/ns-a---shop/ecrreposecret.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"username": "sealed-login"`, `"password": "sealed-password"`, `"url": "` + passEcrHost + `/charts/shop"`, `"name": "ecr-ns-a---shop"`, `"namespace": "` + agentNs + `"`} {
		if !strings.Contains(string(sealed), want) {
			t.Fatalf("the sealed Secret lacks %q:\n%s", want, sealed)
		}
	}
	var repo, login *cli.Rec
	for _, c := range p.Full() {
		c := c
		if c.Program == cli.KubectlApp && len(c.Args) == 2 && c.Args[1] == "--filename=-" && c.InputLabel == "repository Secret" {
			repo = &c
		}
		if c.Program == cli.HelmApp && len(c.Args) > 1 && c.Args[0] == "registry" && c.Args[1] == "login" {
			login = &c
		}
	}
	if repo == nil || login == nil {
		t.Fatalf("the repository Secret was applied: %v, the login ran: %v", repo != nil, login != nil)
	}
	var manifest struct {
		Metadata struct{ Name, Namespace string }
		Data     map[string][]byte
	}
	if err := json.Unmarshal([]byte(repo.SecretInput), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Metadata.Name != "ns-a---shop" || manifest.Metadata.Namespace != agentNs ||
		string(manifest.Data["password"]) != "TOKEN-FROM-SERVER-1" || string(manifest.Data["username"]) != "AWS" ||
		string(manifest.Data["url"]) != passEcrHost+"/charts" || string(manifest.Data["enableOCI"]) != "true" {
		t.Fatalf("the repository Secret %+v", manifest)
	}
	// The login of the pass is made with what the cluster gave back.
	if login.SecretInput != "PW-READBACK-0003" || !strings.Contains(strings.Join(login.Args, " "), "--username=AWS --password-stdin") {
		t.Fatalf("the login %v", login.Args)
	}
}

func TestThePassSetIsEmptiedAtTheTopOfEveryPassAndNotBefore(t *testing.T) {
	inWorkspace(t)
	t.Cleanup(cli.ResetPassSecrets)
	var firstSeen []string
	first := true
	w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress))}
	cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if first {
			first = false
			firstSeen = append(firstSeen, cli.Shown("a MARKER-RESET-1 b"))
		}
		return w.answer(program, args)
	})
	installed(t, "ns-a---shop", "shop", "1.2.3")
	for pass := 1; pass <= 3; pass++ {
		first = true
		firstSeen = nil
		cli.NewSecret("MARKER-RESET-1")
		if got := cli.Shown("a MARKER-RESET-1 b"); got != "a [REDACTED] b" {
			t.Fatalf("pass %d: the text is not masked before the pass: %q", pass, got)
		}
		controller.RunPass()
		if len(firstSeen) != 1 || firstSeen[0] != "a MARKER-RESET-1 b" {
			t.Fatalf("pass %d: at its first command the pass set still held the text of the last one: %v", pass, firstSeen)
		}
	}
	// A text registered in the standing set is not touched by the pass.
	cli.ResetPassSecrets()
}

// A pass over an ECR deployment in which the apply of the repository Secret
// fails goes on as it did before the typed secrets: it waits for the Secret,
// reads it back and logs in with what it read; the failure of the apply is not
// the end of the path.
func TestAPassOverAnEcrDeploymentGoesOnAfterTheApplyOfTheRepositorySecretFailed(t *testing.T) {
	inWorkspace(t)
	seen := ecrService(t, "TOKEN-FROM-SERVER-2")
	e := cli.GoldenEntry()
	e.Address = passEcrHost + "/charts/shop"
	world := ecrWorld(cli.ExportJSON(e))
	failedApplies := 0
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if program == string(cli.KubectlApp) && strings.Join(args, " ") == "apply --filename=-" && failedApplies == 0 {
			failedApplies++
			return "", true
		}
		return world(program, args)
	})
	controller.RunPass()
	if failedApplies != 1 || len(*seen) != 1 {
		t.Fatalf("%d failed applies, %d requests to the registry service", failedApplies, len(*seen))
	}
	cmds := p.Commands()
	failedAt, loginAt, readsAfter := -1, -1, 0
	for i, c := range cmds {
		joined := strings.Join(c.Args, " ")
		if c.Program == cli.KubectlApp && joined == "apply --filename=-" && failedAt < 0 {
			failedAt = i
		}
		if failedAt >= 0 && i > failedAt && loginAt < 0 && c.Program == cli.KubectlApp && strings.HasPrefix(joined, "get secret") && strings.HasSuffix(joined, "-- ns-a---shop") {
			readsAfter++
		}
		if c.Program == cli.HelmApp && strings.HasPrefix(joined, "registry login") {
			loginAt = i
		}
	}
	if failedAt < 0 || loginAt < failedAt || readsAfter != 4 {
		t.Fatalf("the failed apply ran at %d, the login at %d, the reads of the Secret between them %d: %v", failedAt, loginAt, readsAfter, cmds)
	}
}
