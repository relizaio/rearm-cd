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
package cli

// Secrets: a type for a credential that cannot be printed, the only doors
// through which its text is handed on, and the rules that keep a known secret
// out of every log line. The guard in secret_guard_test.go keeps the text of a
// Secret inside this file and the doors in the files they belong to.

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// secretMask is what a secret prints as, and what a masked text is replaced
// by. It is the word the ReARM CLI uses for the same purpose.
const secretMask = "[REDACTED]"

// Secret holds a credential. Its text is one pointer away in an unexported
// field, and behind that pointer it is held by a function: a formatter that
// reflects over a value holding a Secret where it cannot call the methods (an
// unexported field printed with a verb it does not know) prints the pointer
// as a struct, and a function prints as an address, never the text. Every
// other way of printing it gives secretMask. The zero value is the empty
// secret.
type Secret struct{ v *secretText }

type secretText struct{ text func() string }

func holding(text string) *secretText {
	return &secretText{text: func() string { return text }}
}

// NewSecret wraps a text and registers it for masking in this pass.
func NewSecret(text string) Secret {
	registerPassText(text)
	return Secret{v: holding(text)}
}

// IsEmpty says whether the secret has no text.
func (s Secret) IsEmpty() bool { return s.reveal() == "" }

// trimmedBytes are taken off both ends of a credential that is read back
// from the cluster: the blank, the tab, the carriage return and the line break.
const trimmedBytes = " \t\r\n"

// Trimmed takes the blank, the tab, the carriage return and the line break off
// both ends, as often as they stand there, and nothing from the inside.
func (s Secret) Trimmed() Secret {
	if s.v == nil {
		return Secret{}
	}
	text := s.reveal()
	t := strings.Trim(text, trimmedBytes)
	if t == text {
		return s
	}
	return NewSecret(t)
}

func (s Secret) String() string   { return secretMask }
func (s Secret) GoString() string { return secretMask }

// Format prints the mask for every verb; %q prints it in quotes.
func (s Secret) Format(f fmt.State, verb rune) {
	if verb == 'q' {
		io.WriteString(f, strconv.Quote(secretMask))
		return
	}
	io.WriteString(f, secretMask)
}

func (s Secret) MarshalJSON() ([]byte, error) { return json.Marshal(secretMask) }
func (s Secret) MarshalText() ([]byte, error) { return []byte(secretMask), nil }

// reveal is the text. It is called in this file only.
func (s Secret) reveal() string {
	if s.v == nil {
		return ""
	}
	return s.v.text()
}

// secretFromEnv is the only reader of a variable that holds a secret: the
// value of the first of the names that is set and not empty, registered for
// masking for the life of the process. The names are words written at the
// callers.
func secretFromEnv(names ...word) Secret {
	for _, name := range names {
		if v := os.Getenv(string(name)); v != "" {
			registerStandingText(v)
			return Secret{v: holding(v)}
		}
	}
	return Secret{}
}

// errNotBase64 is the error of a text that is not base64. It holds nothing of
// the text.
var errNotBase64 = errors.New("the value is not base64")

// secretFromBase64 decodes a secret's text, after the blanks and line breaks
// at its ends are taken off.
func secretFromBase64(encoded Secret) (Secret, error) {
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded.reveal()))
	if err != nil {
		return Secret{}, errNotBase64
	}
	return NewSecret(string(decoded)), nil
}

// loginFromBase64 decodes the login of a Secret the agent accepted and trims
// the blanks, tabs and line breaks at its ends. A login is an identifier: it
// is a plain text and is not registered for masking. Called in owned.go only.
func loginFromBase64(encoded Secret) (string, error) {
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded.reveal()))
	if err != nil {
		return "", errNotBase64
	}
	return strings.Trim(string(decoded), trimmedBytes), nil
}

// maskInLogs registers a key id that a machine made, for this pass: the ECR
// key id. Never a registry login, which somebody chose and can equal an
// ordinary name.
func maskInLogs(keyID string) { registerPassText(keyID) }

// maskInLogsAlways registers a key id that a machine made for the life of the
// process: the backup bucket's key id, read once at start.
func maskInLogsAlways(keyID string) { registerStandingText(keyID) }

// The doors: the only functions that hand a secret's text on. Each is called
// in the files the guard names for it.

// secretReader is a program's standard input. Called in run.go only.
func secretReader(s Secret) io.Reader { return strings.NewReader(s.reveal()) }

// secretEnvEntry is one variable of one program, NAME=text. Called in run.go only.
func secretEnvEntry(name word, s Secret) string { return string(name) + "=" + s.reveal() }

// AWSCredentials is the fixed key pair for the AWS library. Called in
// backup.go and controller/aws.go only.
func AWSCredentials(id string, key Secret) credentials.StaticCredentialsProvider {
	return credentials.NewStaticCredentialsProvider(id, key.reveal(), "")
}

// decodeClusterObject reads the JSON of one object that kubectl printed as a
// secret (get --output=json): its uid, generation, labels, annotations, owner
// references, the status fields of a SealedSecret and, for a Secret, its data
// as Secret values, still in base64 and not registered. An empty text is an
// object that is not there. A text that is not one object is an error that
// holds nothing of the text. Called in owned.go only.
func decodeClusterObject(text Secret) (clusterObject, bool, error) {
	raw := strings.TrimSpace(text.reveal())
	if raw == "" {
		return clusterObject{}, false, nil
	}
	var doc struct {
		Metadata struct {
			UID             string            `json:"uid"`
			Generation      int64             `json:"generation"`
			Labels          map[string]string `json:"labels"`
			Annotations     map[string]string `json:"annotations"`
			OwnerReferences []ownerReference  `json:"ownerReferences"`
		} `json:"metadata"`
		Status *struct {
			ObservedGeneration int64 `json:"observedGeneration"`
			Conditions         []struct {
				Type    string `json:"type"`
				Status  string `json:"status"`
				Message string `json:"message"`
			} `json:"conditions"`
		} `json:"status"`
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return clusterObject{}, false, errNotAnObject
	}
	obj := clusterObject{
		UID:             doc.Metadata.UID,
		Generation:      doc.Metadata.Generation,
		Labels:          doc.Metadata.Labels,
		Annotations:     doc.Metadata.Annotations,
		OwnerReferences: doc.Metadata.OwnerReferences,
	}
	if doc.Status != nil {
		obj.HasStatus = true
		obj.ObservedGeneration = doc.Status.ObservedGeneration
		for _, c := range doc.Status.Conditions {
			if c.Type == "Synced" {
				obj.Synced = conditionStatus(c.Status)
				obj.SyncedMessage = c.Message
			}
		}
	}
	if len(doc.Data) > 0 {
		obj.Data = make(map[string]Secret, len(doc.Data))
		for k, v := range doc.Data {
			obj.Data[k] = Secret{v: holding(v)}
		}
	}
	return obj, true, nil
}

// errNotAnObject is the error of a text that is not the JSON of one object.
var errNotAnObject = errors.New("the cluster's answer is not one object")

// secretMeta is the metadata of a plain Secret the agent applies. An empty
// Type leaves the field out, as kubectl create secret generic does. An empty
// UID leaves the field out; a UID is set on every write over an own object.
type secretMeta struct {
	Name        string
	Namespace   string
	UID         string
	Type        string
	Labels      map[string]string
	Annotations map[string]string
}

type secretManifestMetadata struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace"`
	UID         string            `json:"uid,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
}

type secretManifest struct {
	APIVersion string                 `json:"apiVersion"`
	Kind       string                 `json:"kind"`
	Metadata   secretManifestMetadata `json:"metadata"`
	Type       string                 `json:"type,omitempty"`
	Data       map[string][]byte      `json:"data"`
}

// plainSecretManifest is a Kubernetes Secret as JSON, each data value the
// base64 of its text. The manifest is itself a secret: it is given to kubectl
// by its standard input. Called in watcher.go and cli.go only.
func plainSecretManifest(m secretMeta, plain map[string]string, secret map[string]Secret) (Secret, error) {
	data := make(map[string][]byte, len(plain)+len(secret))
	for k, v := range plain {
		data[k] = []byte(v)
	}
	for k, v := range secret {
		if _, twice := data[k]; twice {
			return Secret{}, fmt.Errorf("the key %s of the Secret %s is given twice", k, m.Name)
		}
		data[k] = []byte(v.reveal())
	}
	out, err := json.Marshal(secretManifest{
		APIVersion: "v1",
		Kind:       "Secret",
		Metadata:   secretManifestMetadata{Name: m.Name, Namespace: m.Namespace, UID: m.UID, Annotations: m.Annotations, Labels: m.Labels},
		Type:       m.Type,
		Data:       data,
	})
	if err != nil {
		return Secret{}, fmt.Errorf("the Secret %s cannot be written: %w", m.Name, err)
	}
	return Secret{v: holding(string(out))}, nil
}

// The value rule. Two sets of texts are masked: the standing set (what
// secretFromEnv read and what maskInLogsAlways was given) and the set for the
// pass (what NewSecret, secretFromBase64, Trimmed and maskInLogs registered),
// which ResetPassSecrets empties at the top of every pass.

// minMaskedBytes is the shortest text that is registered: a shorter one would
// be masked inside ordinary words and tell a reader what it is.
const minMaskedBytes = 8

// maxPassTexts bounds the set for the pass; the oldest text leaves first.
const maxPassTexts = 512

var (
	secretSetsMu  sync.Mutex
	standingTexts []string
	passTexts     []string
	maskedForms   []string // every form of every registered text, longest first
	formsValid    bool
)

func registerStandingText(text string) {
	if len(text) < minMaskedBytes {
		return
	}
	secretSetsMu.Lock()
	defer secretSetsMu.Unlock()
	if containsText(standingTexts, text) {
		return
	}
	standingTexts = append(standingTexts, text)
	formsValid = false
}

func registerPassText(text string) {
	if len(text) < minMaskedBytes {
		return
	}
	secretSetsMu.Lock()
	defer secretSetsMu.Unlock()
	if containsText(passTexts, text) {
		return
	}
	if len(passTexts) == maxPassTexts {
		passTexts = append(passTexts[:0], passTexts[1:]...)
	}
	passTexts = append(passTexts, text)
	formsValid = false
}

func containsText(set []string, text string) bool {
	for _, t := range set {
		if t == text {
			return true
		}
	}
	return false
}

// ResetPassSecrets empties the set for the pass. The controller calls it at
// the top of a pass.
func ResetPassSecrets() {
	secretSetsMu.Lock()
	defer secretSetsMu.Unlock()
	passTexts = nil
	formsValid = false
}

// currentForms gives the forms to mask, longest first.
func currentForms() []string {
	secretSetsMu.Lock()
	defer secretSetsMu.Unlock()
	if !formsValid {
		seen := map[string]bool{}
		var forms []string
		for _, set := range [][]string{standingTexts, passTexts} {
			for _, t := range set {
				for _, f := range maskForms(t) {
					if !seen[f] {
						seen[f] = true
						forms = append(forms, f)
					}
				}
			}
		}
		sort.Slice(forms, func(i, j int) bool {
			if len(forms[i]) != len(forms[j]) {
				return len(forms[i]) > len(forms[j])
			}
			return forms[i] < forms[j]
		})
		maskedForms = forms
		formsValid = true
	}
	return maskedForms
}

// maskForms are the forms of a registered text that the value rule masks: the
// text, the form the logger's encoder gives it, its base64 with and without
// padding, and the run of its base64 inside a longer encoded text at each of
// the three alignments.
func maskForms(text string) []string {
	forms := []string{text}
	if escaped := logEscaped(text); escaped != text {
		forms = append(forms, escaped)
	}
	padded := base64.StdEncoding.EncodeToString([]byte(text))
	forms = append(forms, padded)
	if unpadded := strings.TrimRight(padded, "="); unpadded != padded {
		forms = append(forms, unpadded)
	}
	for filler := 0; filler < 3; filler++ {
		if run := alignedRun(text, filler); run != "" {
			forms = append(forms, run)
		}
	}
	return forms
}

// alignedLead is how many characters of the encoding still hold a filler
// byte when the text begins 0, 1 or 2 bytes after a multiple of three.
var alignedLead = [3]int{0, 2, 3}

// alignedRun is the part of the base64 of a text, encoded behind filler bytes,
// that depends on the text alone: without the first characters that hold a
// filler byte, and without the last character when the filler and the text are
// not a multiple of three long, since that one holds a following byte too.
func alignedRun(text string, filler int) string {
	enc := base64.RawStdEncoding.EncodeToString(append(make([]byte, filler), text...))
	end := len(enc)
	if (filler+len(text))%3 != 0 {
		end--
	}
	if end <= alignedLead[filler] {
		return ""
	}
	return enc[alignedLead[filler]:end]
}

// logEscaped is a text as the logger's JSON encoder writes it inside a string.
func logEscaped(text string) string {
	const hex = "0123456789abcdef"
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '\\' || c == '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c < 0x20:
			b.WriteString(`\u00`)
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xF])
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// maskValues is the value rule: every form of every registered text is
// replaced by the mask, longer forms first.
func maskValues(text string) string {
	for _, f := range currentForms() {
		if strings.Contains(text, f) {
			text = strings.ReplaceAll(text, f, secretMask)
		}
	}
	return text
}

// The shape rules, for secrets the agent cannot name.

// patchBlockStart begins the block kubectl prints when a patch fails; the
// block is the patch, which for a Secret is its data, and ends at a line to:.
const patchBlockStart = "applying patch:"

var patchBlockEnd = regexp.MustCompile(`\n[ \t]*to:[ \t]*(\n|$)`)

// credentialPatterns are the patterns the ReARM CLI masks on a report before
// it leaves the cluster: a key with a credential word and its value, pwd and
// auth, an authorization header, a private key block, a JWT, a URL with a user
// and a password.
var credentialPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)[\w.-]*(password|passwd|secret|token|api[_-]?key|apikey|access[_-]?key|private[_-]?key|credential)[\w.-]*\s*[:=]\s*"?[^\s",}]+"?`),
	regexp.MustCompile(`(?i)\b(pwd|auth)\b\s*[:=]\s*"?[^\s",}]+"?`),
	regexp.MustCompile(`(?i)\bauthorization\b\s*[:=]\s*"?(bearer|basic)?\s*[A-Za-z0-9._~+/=-]+"?`),
	regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\b`),
	regexp.MustCompile(`\b([a-zA-Z][a-zA-Z0-9+.-]*://)[^\s/:@]+:[^\s/@]+@`),
}

func maskShapes(text string) string {
	text = maskPatchBlocks(text)
	for _, re := range credentialPatterns {
		text = re.ReplaceAllString(text, secretMask)
	}
	return text
}

// maskPatchBlocks replaces the body of each patch block by the mask. A block
// without its closing line is masked to the end of the text.
func maskPatchBlocks(text string) string {
	var b strings.Builder
	rest := text
	for {
		i := strings.Index(rest, patchBlockStart)
		if i < 0 {
			b.WriteString(rest)
			return b.String()
		}
		b.WriteString(rest[:i+len(patchBlockStart)])
		b.WriteString("\n" + secretMask)
		rest = rest[i+len(patchBlockStart):]
		end := patchBlockEnd.FindStringIndex(rest)
		if end == nil {
			return b.String()
		}
		rest = rest[end[0]:]
	}
}

// The bound: at most 16 KiB of a stream is shown, the first and the last 8 KiB
// with one line between that says how many bytes are not shown.
const boundHalf = 8 * 1024

// The count has at most 19 digits, which a text that fits in memory never
// exceeds; a longer number is not the bound's own line.
var boundLine = regexp.MustCompile(`^\n\[([0-9]{1,19}) bytes not shown\]\n`)

func boundOutput(text string) string {
	if len(text) <= 2*boundHalf || isBounded(text) {
		return text
	}
	dropped := len(text) - 2*boundHalf
	return text[:boundHalf] + fmt.Sprintf("\n[%d bytes not shown]\n", dropped) + text[len(text)-boundHalf:]
}

// isBounded says whether the text is already the result of the bound, so the
// bound applied twice gives what it gives once: a count line at the 8 KiB
// border and at most 8 KiB after it, as the bound itself leaves it.
func isBounded(text string) bool {
	line := boundLine.FindString(text[boundHalf:])
	return line != "" && len(text)-boundHalf-len(line) <= boundHalf
}

// shown is the output rule for what a program printed: the value rule, then
// the shape rules, then the bound. Applied twice it gives the same text except
// where the 8 KiB border cuts a patch block or separates a word from a shape
// token, and where a registered text is part of the mask; the second
// application only masks more.
func shown(text string) string {
	return boundOutput(maskShapes(maskValues(text)))
}

// Shown is the output rule for the other packages of the agent.
func Shown(text string) string { return shown(text) }

// The logger. The loggers of cli and controller write through a sink of the
// agent's own, which applies the value rule to every line.

const maskedSinkScheme = "rearmcd-masked"

var (
	maskedSinkOnce    sync.Once
	maskedSinkErr     error
	maskedSinkMu      sync.Mutex
	maskedSinkTargets = map[string]io.Writer{"stderr": os.Stderr}
)

type maskedSink struct{ w io.Writer }

func (s maskedSink) Write(p []byte) (int, error) {
	if _, err := io.WriteString(s.w, maskValues(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (s maskedSink) Sync() error {
	if f, ok := s.w.(*os.File); ok {
		return f.Sync()
	}
	return nil
}

func (s maskedSink) Close() error { return nil }

// maskedStderr is the standard error stream through the output rule, for the
// one line a stop at start writes when the logger could not be built.
func maskedStderr() io.Writer { return maskedSink{w: os.Stderr} }

func openMaskedSink(u *url.URL) (zap.Sink, error) {
	maskedSinkMu.Lock()
	defer maskedSinkMu.Unlock()
	w, ok := maskedSinkTargets[u.Opaque]
	if !ok {
		return nil, fmt.Errorf("no output %s for the masked log", u.Opaque)
	}
	return maskedSink{w: w}, nil
}

// loggerConfig is the configuration of the agent's loggers, as it was before
// the sink: production defaults, RFC 3339 time, debug level on LOG_LEVEL=debug.
func loggerConfig() zap.Config {
	config := zap.NewProductionConfig()
	config.EncoderConfig.EncodeTime = zapcore.TimeEncoderOfLayout(time.RFC3339)
	if strings.ToLower(os.Getenv("LOG_LEVEL")) == "debug" {
		config.Level.SetLevel(zap.DebugLevel)
	}
	return config
}

// NewLogger is the logger of the packages cli and controller: today's
// configuration, writing to stderr through the masked sink.
// A logger that cannot be built is a stop at start: nothing could be logged,
// and an unmasked logger in its place could show a secret.
func NewLogger() *zap.SugaredLogger {
	logger, err := newLoggerTo("stderr", loggerConfig())
	if err != nil {
		StopAtStart(loggerNotBuiltReason + " (" + err.Error() + ")")
		return zap.NewNop().Sugar()
	}
	return logger
}

// loggerNotBuiltReason is the reason of the stop when the logger cannot be
// built.
const loggerNotBuiltReason = "the logger of rearm-cd could not be built"

// newLoggerTo builds a logger with the given configuration that writes to the
// named output of the masked sink. The sink is registered once; an error of
// the registration is returned by every build.
func newLoggerTo(target string, config zap.Config) (*zap.SugaredLogger, error) {
	maskedSinkOnce.Do(func() {
		maskedSinkErr = zap.RegisterSink(maskedSinkScheme, openMaskedSink)
	})
	if maskedSinkErr != nil {
		return nil, maskedSinkErr
	}
	config.OutputPaths = []string{maskedSinkScheme + ":" + target}
	logger, err := config.Build()
	if err != nil {
		return nil, err
	}
	return logger.Sugar(), nil
}
