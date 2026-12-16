package controller

// getEcrToken against a local server that answers as the registry service
// does: the endpoint comes from the environment, so nothing leaves the host.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/relizaio/rearm-cd/cli"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

const (
	testRegion   = "eu-west-1"
	testEcrHost  = "123456789012.dkr.ecr.eu-west-1.amazonaws.com"
	testKeyID    = "KEYID-0001"
	testKeyText  = "KEYTEXT-SECRET-0002"
	testTokenTxt = "TOKEN-SECRET-0003"
)

// ecrRequest is what the server saw.
type ecrRequest struct {
	header http.Header
	host   string
	path   string
	body   []byte
}

// fakeEcr starts a server that answers every request with the given status
// and body, points the library at it, and keeps the library away from the
// host's own configuration. It gives the requests it saw.
func fakeEcr(t *testing.T, status int, body string) *[]ecrRequest {
	t.Helper()
	var seen []ecrRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		seen = append(seen, ecrRequest{header: r.Header.Clone(), host: r.Host, path: r.URL.RequestURI(), body: data})
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"AWS_ENDPOINT_URL":            server.URL,
		"AWS_CONFIG_FILE":             empty,
		"AWS_SHARED_CREDENTIALS_FILE": empty,
		"AWS_EC2_METADATA_DISABLED":   "true",
		"AWS_PROFILE":                 "",
		"AWS_REGION":                  "",
		"AWS_DEFAULT_REGION":          "",
		"AWS_ACCESS_KEY_ID":           "",
		"AWS_SECRET_ACCESS_KEY":       "",
		"AWS_SESSION_TOKEN":           "",
		"AWS_MAX_ATTEMPTS":            "1",
	} {
		t.Setenv(name, value)
	}
	return &seen
}

func tokenAnswer(token string) string {
	return `{"authorizationData":[{"authorizationToken":"` + base64.StdEncoding.EncodeToString([]byte("AWS:"+token)) +
		`","expiresAt":1893456000,"proxyEndpoint":"https://` + testEcrHost + `"}]}`
}

// observeController replaces the controller's logger with an observer.
func observeController(t *testing.T) *observer.ObservedLogs {
	t.Helper()
	core, logs := observer.New(zap.DebugLevel)
	orig := sugar
	sugar = zap.New(core).Sugar()
	t.Cleanup(func() { sugar = orig })
	return logs
}

// tokenText is the text of a Secret, read through the door the agent has for it.
func tokenText(t *testing.T, s cli.Secret) string {
	t.Helper()
	creds, err := cli.AWSCredentials("id", s).Retrieve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return creds.SecretAccessKey
}

var authHeader = regexp.MustCompile(`^AWS4-HMAC-SHA256 Credential=([^/]+)/(\d{8})/([^/]+)/([^/]+)/aws4_request, SignedHeaders=([^,]+), Signature=([0-9a-f]{64})$`)

func TestGetEcrTokenSignsWithTheKeyPairAndGivesTheTokenAsASecret(t *testing.T) {
	t.Cleanup(func() { cli.ResetPassSecrets() })
	seen := fakeEcr(t, http.StatusOK, tokenAnswer(testTokenTxt))
	logs := observeController(t)
	token, err := getEcrToken(testRegion, testKeyID, cli.NewSecret(testKeyText))
	if err != nil {
		t.Fatal(err)
	}
	if got := tokenText(t, token); got != testTokenTxt {
		t.Fatalf("the token %q", got)
	}
	if token.String() != "[REDACTED]" || cli.Shown("a "+testTokenTxt+" b") != "a [REDACTED] b" {
		t.Fatalf("the token is a registered Secret: %q", cli.Shown("a "+testTokenTxt+" b"))
	}
	if logs.Len() != 0 {
		t.Fatalf("a good answer logged %v", logs.All())
	}
	if len(*seen) != 1 {
		t.Fatalf("%d requests", len(*seen))
	}
	req := (*seen)[0]
	if req.header.Get("X-Amz-Target") != "AmazonEC2ContainerRegistry_V20150921.GetAuthorizationToken" {
		t.Fatalf("target %q", req.header.Get("X-Amz-Target"))
	}
	m := authHeader.FindStringSubmatch(req.header.Get("Authorization"))
	if m == nil {
		t.Fatalf("authorization %q", req.header.Get("Authorization"))
	}
	if m[1] != testKeyID || m[3] != "eu-west-1" || m[4] != "ecr" {
		t.Fatalf("credential scope: key id %q, region %q, service %q", m[1], m[3], m[4])
	}
	// The signature is the one the key text makes, and no other.
	signedAt, err := time.Parse("20060102T150405Z", req.header.Get("X-Amz-Date"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(req.body)
	again, err := http.NewRequest(http.MethodPost, "http://"+req.host+req.path, bytes.NewReader(req.body))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range strings.Split(m[5], ";") {
		if name != "host" {
			again.Header.Set(name, req.header.Get(name))
		}
	}
	creds, err := cli.AWSCredentials(testKeyID, cli.NewSecret(testKeyText)).Retrieve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := v4.NewSigner().SignHTTP(context.Background(), creds, again, hex.EncodeToString(sum[:]), "ecr", "eu-west-1", signedAt); err != nil {
		t.Fatal(err)
	}
	if got := authHeader.FindStringSubmatch(again.Header.Get("Authorization")); got == nil || got[6] != m[6] {
		t.Fatalf("the signature differs from the one made with the key pair\n got: %q\nwant: %q", req.header.Get("Authorization"), again.Header.Get("Authorization"))
	}
}

// The region is the caller's: the function takes no address and reads none.
func TestGetEcrTokenSignsInTheRegionItIsGiven(t *testing.T) {
	t.Cleanup(func() { cli.ResetPassSecrets() })
	for _, region := range []string{"us-east-2", "ap-southeast-1"} {
		seen := fakeEcr(t, http.StatusOK, tokenAnswer(testTokenTxt))
		if _, err := getEcrToken(region, testKeyID, cli.NewSecret(testKeyText)); err != nil {
			t.Fatal(err)
		}
		if len(*seen) != 1 {
			t.Fatalf("%s: %d requests", region, len(*seen))
		}
		if m := authHeader.FindStringSubmatch((*seen)[0].header.Get("Authorization")); m == nil || m[3] != region {
			t.Fatalf("the region of the request is not %s: %q", region, (*seen)[0].header.Get("Authorization"))
		}
	}
}

func TestGetEcrTokenKeepsEveryByteOfTheTokenAfterTheUser(t *testing.T) {
	t.Cleanup(func() { cli.ResetPassSecrets() })
	for _, token := range []string{"a b\n", " lead", "tail "} {
		fakeEcr(t, http.StatusOK, tokenAnswer(token))
		got, err := getEcrToken(testRegion, testKeyID, cli.NewSecret(testKeyText))
		if err != nil || tokenText(t, got) != token {
			t.Fatalf("%q gave %v", token, err)
		}
	}
}

// failed runs getEcrToken, which returns the error of the library and never
// stops the process (T-4107, the function that asks).
func failed(t *testing.T) error {
	t.Helper()
	_, err := getEcrToken(testRegion, testKeyID, cli.NewSecret(testKeyText))
	if err == nil {
		t.Fatal("no error")
	}
	return err
}

// An error of the registry service is returned, nothing is logged by the
// function, and the text that reaches a report passes the output rule.
func TestAnErrorOfTheRegistryServiceIsReturnedAndPassesTheOutputRuleOnItsWay(t *testing.T) {
	t.Cleanup(func() { cli.ResetPassSecrets() })
	cli.NewSecret("MARKER-ERR-ANSWER")
	cli.NewSecret(testKeyText)
	fakeEcr(t, http.StatusBadRequest, `{"__type":"InvalidParameterException","message":"refused MARKER-ERR-ANSWER and `+testKeyText+`"}`)
	logs := observeController(t)
	err := failed(t)
	if logs.Len() != 0 {
		t.Fatalf("the function logged %v", logs.All())
	}
	if shown := cli.Shown(err.Error()); !strings.Contains(shown, "InvalidParameterException") || !strings.Contains(shown, "refused [REDACTED] and [REDACTED]") {
		t.Fatalf("the error after the rule: %q", shown)
	}
}

func TestAnErrorOfTheConfigurationIsReturnedAndPassesTheOutputRuleOnItsWay(t *testing.T) {
	t.Cleanup(func() { cli.ResetPassSecrets() })
	cli.NewSecret("MARKER-ERR-PROFILE")
	fakeEcr(t, http.StatusOK, tokenAnswer(testTokenTxt))
	t.Setenv("AWS_PROFILE", "MARKER-ERR-PROFILE")
	logs := observeController(t)
	err := failed(t)
	if logs.Len() != 0 {
		t.Fatalf("the function logged %v", logs.All())
	}
	if shown := cli.Shown(err.Error()); !strings.Contains(shown, "failed to get shared config profile, [REDACTED]") || strings.Contains(shown, "MARKER-ERR-PROFILE") {
		t.Fatalf("the error after the rule: %q", shown)
	}
}

func TestEveryAwsPrefixIsTakenOffTheTokenAndABadEncodingIsAnErrorWithNoText(t *testing.T) {
	t.Cleanup(func() { cli.ResetPassSecrets() })
	fakeEcr(t, http.StatusOK, tokenAnswer("PART-ONE-0001AWS:PART-TWO-0002"))
	got, err := getEcrToken(testRegion, testKeyID, cli.NewSecret(testKeyText))
	if err != nil || tokenText(t, got) != "PART-ONE-0001PART-TWO-0002" {
		t.Fatalf("the token: %v", err)
	}
	body := `{"authorizationData":[{"authorizationToken":"!MARKER-BAD-ENCODING","expiresAt":1893456000,"proxyEndpoint":"https://` + testEcrHost + `"}]}`
	fakeEcr(t, http.StatusOK, body)
	logs := observeController(t)
	_, err = getEcrToken(testRegion, testKeyID, cli.NewSecret(testKeyText))
	if err == nil || strings.Contains(err.Error(), "MARKER-BAD-ENCODING") || logs.Len() != 0 {
		t.Fatalf("the error %v, the log %v", err, logs.All())
	}
}
