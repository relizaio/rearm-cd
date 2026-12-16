package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// clearSecretSetsForTest empties both sets of masked texts. No code of the
// agent can empty the standing set; tests that assert what is or is not masked
// start from here.
func clearSecretSetsForTest() {
	secretSetsMu.Lock()
	defer secretSetsMu.Unlock()
	standingTexts = nil
	passTexts = nil
	formsValid = false
}

var (
	logTargetsMu sync.Mutex
	logTargetN   int
)

// logToBuffer replaces the agent's logger for one test with the logger the
// agent builds, at debug level, writing through the masked sink into a buffer:
// the lines are what the pod's log would hold. Sampling is off, so no line of
// a long test is dropped.
func logToBuffer(t *testing.T) *bytes.Buffer {
	t.Helper()
	logger, buf := bufferLogger(t)
	orig := sugar
	sugar = logger
	t.Cleanup(func() { sugar = orig })
	return buf
}

// testLoggerConfig is the agent's configuration at debug level without
// sampling.
func testLoggerConfig() zap.Config {
	config := loggerConfig()
	config.Level = zap.NewAtomicLevelAt(zap.DebugLevel)
	config.Sampling = nil
	return config
}

// bufferLogger is the agent's logger, built by newLoggerTo from
// testLoggerConfig, writing through the masked sink into a buffer.
func bufferLogger(t *testing.T) (*zap.SugaredLogger, *bytes.Buffer) {
	t.Helper()
	buf := &bytes.Buffer{}
	logTargetsMu.Lock()
	logTargetN++
	name := "test" + strconv.Itoa(logTargetN)
	logTargetsMu.Unlock()
	maskedSinkMu.Lock()
	maskedSinkTargets[name] = buf
	maskedSinkMu.Unlock()
	t.Cleanup(func() {
		maskedSinkMu.Lock()
		delete(maskedSinkTargets, name)
		maskedSinkMu.Unlock()
	})
	return builtLogger(t, name, testLoggerConfig()), buf
}

// builtLogger is newLoggerTo for a test: an error fails the test.
func builtLogger(t *testing.T, target string, cfg zap.Config) *zap.SugaredLogger {
	t.Helper()
	logger, err := newLoggerTo(target, cfg)
	if err != nil {
		t.Fatalf("the logger for %s was not built: %v", target, err)
	}
	return logger
}

// plainLogger is a logger that encodes as the agent's does, with no sink in
// front of its output.
func plainLogger(buf *bytes.Buffer) *zap.SugaredLogger {
	enc := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig())
	return zap.New(zapcore.NewCore(enc, zapcore.AddSync(buf), zap.DebugLevel)).Sugar()
}

// A secret prints as the mask through every verb and at every depth.
func TestASecretPrintsAsTheMaskThroughEveryFormatter(t *testing.T) {
	s := NewSecret("MARKER-02")
	type exported struct{ Pub Secret }
	type unexported struct{ priv Secret }
	values := map[string]any{
		"alone":      s,
		"pointer":    &s,
		"slice":      []Secret{s},
		"map":        map[string]Secret{"k": s},
		"exported":   exported{Pub: s},
		"unexported": unexported{priv: s},
		"error":      fmt.Errorf("read %v: %w", s, io.EOF),
	}
	verbs := []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"}
	for name, v := range values {
		for _, verb := range verbs {
			got := fmt.Sprintf(verb, v)
			if strings.Contains(got, "MARKER-02") {
				t.Fatalf("%s with %s printed the text: %s", name, verb, got)
			}
			if name == "alone" {
				want := "[REDACTED]"
				if verb == "%q" {
					want = `"[REDACTED]"`
				}
				if got != want {
					t.Fatalf("alone with %s: %q", verb, got)
				}
			}
		}
		if got := fmt.Sprint(v); strings.Contains(got, "MARKER-02") {
			t.Fatalf("%s through Sprint printed the text: %s", name, got)
		}
	}
	if fmt.Sprint(s) != "[REDACTED]" || s.String() != "[REDACTED]" || s.GoString() != "[REDACTED]" {
		t.Fatal("the alone forms differ")
	}
}

// A secret given to the JSON encoder or the logger is the mask, whether or not
// its text is registered for masking.
func TestASecretIsTheMaskInJsonAndInTheLogger(t *testing.T) {
	s := NewSecret("MARKER-02")
	clearSecretSetsForTest()
	type holder struct {
		Pub  Secret
		priv Secret
	}
	values := []any{s, &s, []Secret{s}, map[string]Secret{"k": s}, holder{Pub: s, priv: s}}
	for _, v := range values {
		out, err := json.Marshal(v)
		if err != nil || strings.Contains(string(out), "MARKER-02") {
			t.Fatalf("json %s %v", out, err)
		}
	}
	text, _ := s.MarshalText()
	if string(text) != "[REDACTED]" {
		t.Fatalf("text %q", text)
	}
	var plain bytes.Buffer
	agent := logToBuffer(t)
	for _, logger := range []*zap.SugaredLogger{plainLogger(&plain), sugar} {
		for _, v := range values {
			logger.Info(v)
			logger.Infow("m", "k", v)
			logger.Infof("%v", v)
			logger.Desugar().Info("m", zap.Any("k", v))
			logger.Desugar().Info("m", zap.Reflect("k", v))
		}
	}
	for name, out := range map[string]string{"plain": plain.String(), "agent": agent.String()} {
		if out == "" || strings.Contains(out, "MARKER-02") || strings.Contains(out, "TUFSS0VSLTAy") {
			t.Fatalf("%s logger wrote %s", name, out)
		}
	}
}

func TestSecretConstructorsKeepEveryByte(t *testing.T) {
	clearSecretSetsForTest()
	var zero Secret
	if !zero.IsEmpty() || zero.reveal() != "" || zero.String() != "[REDACTED]" || !zero.Trimmed().IsEmpty() {
		t.Fatal("the zero value")
	}
	if s := NewSecret("MARKER-02"); s.IsEmpty() || s.reveal() != "MARKER-02" {
		t.Fatal("NewSecret")
	}
	if !NewSecret("").IsEmpty() {
		t.Fatal("an empty text is the empty secret")
	}

	t.Setenv("SECRET_TEST_A", "MARKER-08\n")
	if s := secretFromEnv("SECRET_TEST_A"); s.reveal() != "MARKER-08\n" {
		t.Fatalf("from the environment %q", s.reveal())
	}
	t.Setenv("SECRET_TEST_B", "")
	t.Setenv("SECRET_TEST_C", "MARKER-01")
	if s := secretFromEnv("SECRET_TEST_B", "SECRET_TEST_C"); s.reveal() != "MARKER-01" {
		t.Fatalf("the second name %q", s.reveal())
	}
	t.Setenv("SECRET_TEST_B", "MARKER-02")
	if s := secretFromEnv("SECRET_TEST_B", "SECRET_TEST_C"); s.reveal() != "MARKER-02" {
		t.Fatalf("the first name that is set %q", s.reveal())
	}
	if s := secretFromEnv("SECRET_TEST_UNSET"); !s.IsEmpty() {
		t.Fatal("a name that is not set")
	}

	for _, encoded := range []string{"TUFSS0VSLTA0", "TUFSS0VSLTA0\n", " TUFSS0VSLTA0\r\n"} {
		s, err := secretFromBase64(NewSecret(encoded))
		if err != nil || s.reveal() != "MARKER-04" {
			t.Fatalf("%q: %v %q", encoded, err, s.reveal())
		}
	}
	s, err := secretFromBase64(NewSecret("MARKER-04 is not base64"))
	if err == nil || !s.IsEmpty() || strings.Contains(err.Error(), "MARKER") {
		t.Fatalf("a bad text: %v", err)
	}
}

func TestTheValueRuleMasksEveryFormOfARegisteredText(t *testing.T) {
	clearSecretSetsForTest()
	NewSecret("MARKER-010")
	NewSecret(`MARK"ER\-11`)
	NewSecret("SEVEN-7")
	NewSecret("EIGHT-08")
	maskInLogs("KEYID-PASS-01")
	maskInLogsAlways("KEYID-ALWAYS-01")
	t.Setenv("SECRET_TEST_STANDING", "STANDING-01")
	secretFromEnv("SECRET_TEST_STANDING")
	cases := []struct{ in, want string }{
		{"a MARKER-010 b", "a [REDACTED] b"},
		{"padded TUFSS0VSLTAxMA== end", "padded [REDACTED] end"},
		{"unpadded TUFSS0VSLTAxMA end", "unpadded [REDACTED] end"},
		{"MARKER-010MARKER-010", "[REDACTED][REDACTED]"},
		{`{"msg":"x MARK\"ER\\-11"}`, `{"msg":"x [REDACTED]"}`},
		{"short SEVEN-7", "short SEVEN-7"},
		{"eight EIGHT-08", "eight [REDACTED]"},
		{"ids KEYID-PASS-01 KEYID-ALWAYS-01", "ids [REDACTED] [REDACTED]"},
		{"login MARKER-03 beside MARKER-010", "login MARKER-03 beside [REDACTED]"},
	}
	for _, c := range cases {
		if got := maskValues(c.in); got != c.want {
			t.Fatalf("%q gave %q, want %q", c.in, got, c.want)
		}
	}

	ResetPassSecrets()
	after := map[string]string{
		"MARKER-010":      "MARKER-010",
		"KEYID-PASS-01":   "KEYID-PASS-01",
		"KEYID-ALWAYS-01": "[REDACTED]",
		"STANDING-01":     "[REDACTED]",
	}
	for in, want := range after {
		if got := maskValues(in); got != want {
			t.Fatalf("after the reset %q gave %q, want %q", in, got, want)
		}
	}

	ResetPassSecrets()
	for i := 0; i < 513; i++ {
		NewSecret(fmt.Sprintf("PASS-TEXT-%03d", i))
	}
	secretSetsMu.Lock()
	n := len(passTexts)
	secretSetsMu.Unlock()
	if n != 512 {
		t.Fatalf("the set for the pass holds %d", n)
	}
	if maskValues("PASS-TEXT-512") != "[REDACTED]" {
		t.Fatal("the newest text of a full set is masked")
	}
	ResetPassSecrets()
}

func TestTheShapeRulesMaskWhatTheAgentCannotName(t *testing.T) {
	clearSecretSetsForTest()
	cases := []struct{ in, want string }{
		{"Error from server: error when applying patch:\n{\"data\":{\"k\":\"MARKER-02\"}}\nto:\nResource: secrets",
			"Error from server: error when applying patch:\n[REDACTED]\nto:\nResource: secrets"},
		{"error when applying patch:\n{\"data\":{\"k\":\"MARKER-02\"}}", "error when applying patch:\n[REDACTED]"},
		{"values: adminPassword: MARKER-02 next", "values: [REDACTED] next"},
		{"pwd=MARKER-02 next", "[REDACTED] next"},
		{"header Authorization: Bearer MARKER-02", "header [REDACTED]"},
		{"key -----BEGIN RSA PRIVATE KEY-----\nMARKER-02\n-----END RSA PRIVATE KEY----- end", "key [REDACTED] end"},
		{"jwt eyJhbGciOi.eyJzdWIiOi.MARKER-02x end", "jwt [REDACTED] end"},
		{"pull https://user:MARKER-02@charts.example.com/x", "pull [REDACTED]charts.example.com/x"},
	}
	for _, c := range cases {
		if got := shown(c.in); got != c.want {
			t.Fatalf("%q gave %q, want %q", c.in, got, c.want)
		}
		if shown(shown(c.in)) != shown(c.in) {
			t.Fatalf("%q is not stable", c.in)
		}
	}
	none := "Error: UPGRADE FAILED: release ns-a/shop failed: timed out waiting for the condition\n"
	if shown(none) != none {
		t.Fatalf("a text without a secret changed: %q", shown(none))
	}
}

func TestTheBoundKeepsTheEndsAndCutsNoSecretInHalf(t *testing.T) {
	clearSecretSetsForTest()
	NewSecret("MARKER-01")
	text := []byte(strings.Repeat("a", 40*1024))
	copy(text[8*1024-4:], "MARKER-01")
	copy(text[20000:], "MARKER-01")
	got := shown(string(text))
	head, tail := got[:8*1024], got[len(got)-8*1024:]
	line := got[8*1024 : len(got)-8*1024]
	if !strings.HasPrefix(line, "\n[") || !strings.HasSuffix(line, " bytes not shown]\n") {
		t.Fatalf("the count line %q", line)
	}
	if len(got) > 16*1024+len(line) {
		t.Fatalf("%d bytes", len(got))
	}
	if head != strings.Repeat("a", 8*1024-4)+"[RED" || tail != strings.Repeat("a", 8*1024) {
		t.Fatalf("the ends were not kept: %q ... %q", head[len(head)-8:], tail[:8])
	}
	for _, piece := range []string{"MARK", "KER-", "R-01"} {
		if strings.Contains(got, piece) {
			t.Fatalf("a piece of the secret is shown: %s", piece)
		}
	}
	if shown(got) != got {
		t.Fatal("the bound applied twice differs")
	}
}

func TestPlainSecretManifestsAreTheExpectedObjects(t *testing.T) {
	decode := func(s Secret) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal([]byte(s.reveal()), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	watcher, err := plainSecretManifest(secretMeta{Name: "rearm-watcher", Namespace: "rearm-cd"}, nil,
		map[string]Secret{"rearm-api-id": NewSecret("a\"b\n"), "rearm-api-key": NewSecret("MARKER-02")})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata":   map[string]any{"name": "rearm-watcher", "namespace": "rearm-cd"},
		"data":       map[string]any{"rearm-api-id": "YSJiCg==", "rearm-api-key": "TUFSS0VSLTAy"},
	}
	if got := decode(watcher); !reflect.DeepEqual(got, want) {
		t.Fatalf("watcher Secret\n got: %v\nwant: %v", got, want)
	}
	emptyID, _ := plainSecretManifest(secretMeta{Name: "rearm-watcher", Namespace: "rearm-cd"}, nil,
		map[string]Secret{"rearm-api-id": {}, "rearm-api-key": NewSecret("MARKER-02")})
	if got := decode(emptyID)["data"].(map[string]any)["rearm-api-id"]; got != "" {
		t.Fatalf("an empty id gave %q", got)
	}

	repo, err := plainSecretManifest(
		secretMeta{Name: "ns-a---shop", Namespace: "rearm-cd", Type: "Opaque", Labels: map[string]string{
			"argocd.argoproj.io/secret-type": "repository", "reliza.io/type": "cdresource", "reliza.io/name": "ns-a---shop"}},
		map[string]string{"type": "helm", "url": "registry.example.com/charts", "name": "ns-a---shop", "username": "AWS", "enableOCI": "true"},
		map[string]Secret{"password": NewSecret("MARKER-07")})
	if err != nil {
		t.Fatal(err)
	}
	want = map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"type":       "Opaque",
		"metadata": map[string]any{"name": "ns-a---shop", "namespace": "rearm-cd", "labels": map[string]any{
			"argocd.argoproj.io/secret-type": "repository", "reliza.io/type": "cdresource", "reliza.io/name": "ns-a---shop"}},
		"data": map[string]any{
			"type": "aGVsbQ==", "url": "cmVnaXN0cnkuZXhhbXBsZS5jb20vY2hhcnRz", "name": "bnMtYS0tLXNob3A=",
			"username": "QVdT", "enableOCI": "dHJ1ZQ==", "password": "TUFSS0VSLTA3"},
	}
	if got := decode(repo); !reflect.DeepEqual(got, want) {
		t.Fatalf("repository Secret\n got: %v\nwant: %v", got, want)
	}
	if _, err := plainSecretManifest(secretMeta{Name: "x"}, map[string]string{"k": "v"}, map[string]Secret{"k": NewSecret("MARKER-02")}); err == nil || strings.Contains(err.Error(), "MARKER") {
		t.Fatalf("a key given twice: %v", err)
	}
}

func TestTheValueRuleMasksABase64RunAtEachAlignment(t *testing.T) {
	texts := []string{"TUFSS0VSLTA3", "YWJjTUFSS0VSLTA3eHl6", "QVdTOk1BUktFUi0wNw==", "dTpNQVJLRVItMDQ="}
	line := "a " + strings.Join(texts, " b ") + " c"
	clearSecretSetsForTest()
	NewSecret("MARKER-07")
	NewSecret("MARKER-04")
	want := []string{"[REDACTED]", "YWJj[REDACTED]eHl6", "QVdTOk[REDACTED]w==", "dTp[REDACTED]Q="}
	for i, text := range texts {
		if got := maskValues(text); got != want[i] {
			t.Fatalf("%q gave %q, want %q", text, got, want[i])
		}
	}
	if got := maskValues(line); got != "a "+strings.Join(want, " b ")+" c" {
		t.Fatalf("the line gave %q", got)
	}
	clearSecretSetsForTest()
	for _, text := range append(texts, line) {
		if got := maskValues(text); got != text {
			t.Fatalf("with nothing registered %q gave %q", text, got)
		}
	}
}

func TestTrimmedTakesBlanksAndLineBreaksOffBothEndsOnly(t *testing.T) {
	cases := []struct{ in, want string }{
		{"MARKER-04\n", "MARKER-04"},
		{"MARKER-04\r\n", "MARKER-04"},
		{"MARKER-04\r", "MARKER-04"},
		{"MARKER-04 \t", "MARKER-04"},
		{"MARKER-04\n\n", "MARKER-04"},
		{" \t\r\nMARKER-04", "MARKER-04"},
		{"MARKER 04\n", "MARKER 04"},
		{"", ""},
	}
	for _, c := range cases {
		if got := NewSecret(c.in).Trimmed(); got.reveal() != c.want || got.IsEmpty() != (c.want == "") {
			t.Fatalf("%q gave %q", c.in, got.reveal())
		}
	}
}

// errors.Is through a message that holds a secret still finds the cause.
func TestAnErrorWrappingASecretKeepsItsCause(t *testing.T) {
	err := fmt.Errorf("read %v: %w", NewSecret("MARKER-02"), io.EOF)
	if !errors.Is(err, io.EOF) || strings.Contains(err.Error(), "MARKER-02") {
		t.Fatal(err)
	}
}
