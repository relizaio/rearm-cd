package cli

// Pins for the sink and the logger of secret.go.

import (
	"bytes"
	"errors"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

type failingWriter struct{}

func (failingWriter) Write(p []byte) (int, error) { return 0, errors.New("disk is gone") }

func TestTheSinkMasksWhatItWritesAndReportsTheBytesItWasGiven(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	NewSecret("SINK-SECRET-1")
	var buf bytes.Buffer
	n, err := maskedSink{w: &buf}.Write([]byte("a SINK-SECRET-1 b\n"))
	if err != nil || n != len("a SINK-SECRET-1 b\n") || buf.String() != "a [REDACTED] b\n" {
		t.Fatalf("n %d, err %v, out %q", n, err, buf.String())
	}
	n, err = maskedSink{w: failingWriter{}}.Write([]byte("x"))
	if err == nil || err.Error() != "disk is gone" || n != 0 {
		t.Fatalf("a failing writer gave n %d, err %v", n, err)
	}
}

func TestTheSinkSyncsAFileAndClosesNothing(t *testing.T) {
	var buf bytes.Buffer
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("Sync on a buffer failed: %v", r)
			}
		}()
		if err := (maskedSink{w: &buf}).Sync(); err != nil {
			t.Errorf("Sync on a buffer: %v", err)
		}
	}()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if err := (maskedSink{w: w}).Sync(); err == nil {
		t.Fatal("Sync on a file did not reach the file")
	}
	f, err := os.CreateTemp(t.TempDir(), "sink")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := (maskedSink{w: f}).Sync(); err != nil {
		t.Fatalf("Sync on a plain file: %v", err)
	}
	if err := (maskedSink{w: f}).Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := f.WriteString("still open"); err != nil {
		t.Fatalf("Close closed the writer: %v", err)
	}
}

func TestTheMaskedSinkOpensOnlyTheNamedOutputsOfTheAgent(t *testing.T) {
	var buf bytes.Buffer
	maskedSinkMu.Lock()
	maskedSinkTargets["pinned"] = &buf
	maskedSinkMu.Unlock()
	t.Cleanup(func() {
		maskedSinkMu.Lock()
		delete(maskedSinkTargets, "pinned")
		maskedSinkMu.Unlock()
	})
	u, err := url.Parse(maskedSinkScheme + ":pinned")
	if err != nil {
		t.Fatal(err)
	}
	sink, err := openMaskedSink(u)
	if err != nil || sink == nil {
		t.Fatalf("the output pinned: %v", err)
	}
	sink.Write([]byte("hello"))
	if buf.String() != "hello" {
		t.Fatalf("the sink wrote %q to the output", buf.String())
	}
	for _, raw := range []string{maskedSinkScheme + ":nowhere", maskedSinkScheme + ":/var/log/x", maskedSinkScheme + "://host/pinned"} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		sink, err := openMaskedSink(u)
		if err == nil || sink != nil {
			t.Fatalf("%s opened: %v", raw, sink)
		}
		if !strings.HasPrefix(err.Error(), "no output ") || !strings.HasSuffix(err.Error(), " for the masked log") {
			t.Fatalf("%s: %q", raw, err)
		}
	}
	u, _ = url.Parse(maskedSinkScheme + ":nowhere")
	if _, err := openMaskedSink(u); err == nil || err.Error() != "no output nowhere for the masked log" {
		t.Fatalf("the error %v", err)
	}
	if maskedSinkScheme != "rearmcd-masked" {
		t.Fatalf("the scheme %q", maskedSinkScheme)
	}
}

func TestTheLogLevelIsDebugOnlyForTheWordDebug(t *testing.T) {
	for value, want := range map[string]zapcore.Level{
		"": zap.InfoLevel, "info": zap.InfoLevel, "warn": zap.InfoLevel, "error": zap.InfoLevel, "d": zap.InfoLevel,
		"debugx": zap.InfoLevel, " debug": zap.InfoLevel, "debug ": zap.InfoLevel, "deb": zap.InfoLevel, "0": zap.InfoLevel,
		"debug": zap.DebugLevel, "DEBUG": zap.DebugLevel, "Debug": zap.DebugLevel, "dEbUg": zap.DebugLevel,
	} {
		t.Setenv("LOG_LEVEL", value)
		if got := loggerConfig().Level.Level(); got != want {
			t.Fatalf("LOG_LEVEL=%q gives %s, want %s", value, got, want)
		}
	}
}

func TestTheLoggerWritesTimeAsRfc3339AndSamplesRepeatedLines(t *testing.T) {
	cfg := loggerConfig()
	enc := zapcore.NewJSONEncoder(cfg.EncoderConfig)
	at := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	buf, err := enc.EncodeEntry(zapcore.Entry{Time: at, Message: "m"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"ts":"2026-01-02T03:04:05Z"`) {
		t.Fatalf("the time is written as %q", buf.String())
	}
	logger, out := bufferLoggerWith(t, cfg)
	for i := 0; i < 300; i++ {
		logger.Error("the same line")
	}
	if n := strings.Count(out.String(), "\n"); n < 100 || n > 250 {
		t.Fatalf("%d of 300 equal lines were written; sampling keeps about 102", n)
	}
	if !regexp.MustCompile(`"ts":"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(Z|[+-]\d\d:\d\d)"`).MatchString(out.String()) {
		t.Fatalf("a line of the logger: %q", out.String()[:80])
	}
}

// bufferLoggerWith is the agent's logger, built by newLoggerTo from the given
// configuration, writing through the masked sink into a buffer.
func bufferLoggerWith(t *testing.T, cfg zap.Config) (*zap.SugaredLogger, *bytes.Buffer) {
	t.Helper()
	buf := &bytes.Buffer{}
	maskedSinkMu.Lock()
	maskedSinkTargets["pinned-logger"] = buf
	maskedSinkMu.Unlock()
	t.Cleanup(func() {
		maskedSinkMu.Lock()
		delete(maskedSinkTargets, "pinned-logger")
		maskedSinkMu.Unlock()
	})
	return builtLogger(t, "pinned-logger", cfg), buf
}

// swapStderr gives what is written to the process's standard error while the
// returned function has not been called.
func swapStderr(t *testing.T) (read func() string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stderr
	os.Stderr = w
	var restored bool
	restore := func() {
		if !restored {
			os.Stderr = orig
			restored = true
		}
	}
	t.Cleanup(restore)
	return func() string {
		restore()
		w.Close()
		data, _ := io.ReadAll(r)
		r.Close()
		return string(data)
	}
}

func TestTheLoggerWritesToItsSinkAndToNothingElse(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	NewSecret("LOGGER-SECRET-1")
	read := swapStderr(t)
	logger, buf := bufferLoggerWith(t, testLoggerConfig())
	logger.Info("one LOGGER-SECRET-1 two")
	if got := read(); got != "" {
		t.Fatalf("the logger wrote to standard error: %q", got)
	}
	if !strings.Contains(buf.String(), "one [REDACTED] two") || strings.Contains(buf.String(), "LOGGER-SECRET") {
		t.Fatalf("the sink got %q", buf.String())
	}
}

func TestTheLoggerOfTheAgentWritesThroughTheMaskedSinkOfStderr(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	NewSecret("AGENT-SECRET-1")
	var buf bytes.Buffer
	maskedSinkMu.Lock()
	orig := maskedSinkTargets["stderr"]
	maskedSinkTargets["stderr"] = &buf
	maskedSinkMu.Unlock()
	t.Cleanup(func() {
		maskedSinkMu.Lock()
		maskedSinkTargets["stderr"] = orig
		maskedSinkMu.Unlock()
	})
	read := swapStderr(t)
	NewLogger().Error("one AGENT-SECRET-1 two")
	if got := read(); got != "" {
		t.Fatalf("the logger of the agent wrote to standard error: %q", got)
	}
	if !strings.Contains(buf.String(), "one [REDACTED] two") || strings.Contains(buf.String(), "AGENT-SECRET") {
		t.Fatalf("the masked sink of stderr got %q", buf.String())
	}
}

func TestWhatTheLoggerSaysAboutItsOwnFailuresIsPlainOnStandardError(t *testing.T) {
	read := swapStderr(t)
	maskedSinkMu.Lock()
	maskedSinkTargets["failing-logger"] = failingWriter{}
	maskedSinkMu.Unlock()
	t.Cleanup(func() {
		maskedSinkMu.Lock()
		delete(maskedSinkTargets, "failing-logger")
		maskedSinkMu.Unlock()
	})
	builtLogger(t, "failing-logger", testLoggerConfig()).Info("a line")
	if got := read(); !strings.Contains(got, "write error: disk is gone") {
		t.Fatalf("the error output of the logger got %q", got)
	}
}

func TestTheLoggerRefusesAnOutputTheAgentDoesNotHave(t *testing.T) {
	logger, err := newLoggerTo("no-such-output", testLoggerConfig())
	if err == nil || logger != nil {
		t.Fatal("a logger for an unknown output was built")
	}
}
