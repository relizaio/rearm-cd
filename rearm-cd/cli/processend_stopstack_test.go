package cli

// TPF-373 (TPF-345 child 2), F-2 of tester run 3: a stop at start is a
// configuration answer, not a crash (design 3.4), so its line and the four
// lines of advice of the stop without a sealing controller carry no stack.
// The agent's real logger is used (newLoggerTo with loggerConfig, the
// production configuration that adds zap's stacktrace field to an error line),
// so the test sees the lines as the pod log shows them.

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// stopLines runs f with the agent's real logger writing into a buffer and the
// recorder in place of exitProcess, and returns the JSON lines written.
func stopLines(t *testing.T, f func()) []map[string]any {
	t.Helper()
	x := recordStops(t)
	logger, buf := bufferLoggerWith(t, loggerConfig())
	orig := sugar
	sugar = logger
	t.Cleanup(func() { sugar = orig })
	if !x.run(f) {
		t.Fatal("no stop")
	}
	if len(x.codes) != 1 || x.codes[0] != 1 {
		t.Fatalf("exitProcess codes %v", x.codes)
	}
	var lines []map[string]any
	for _, text := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		line := map[string]any{}
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			t.Fatalf("line %q: %v", text, err)
		}
		lines = append(lines, line)
	}
	return lines
}

// The logger of these tests is the production one: an ordinary error line
// carries the stacktrace field, so its absence below is the stop's doing.
func TestAnOrdinaryErrorLineOfTheAgentsLoggerCarriesAStack(t *testing.T) {
	logger, buf := bufferLoggerWith(t, loggerConfig())
	logger.Errorw("an ordinary error")
	line := map[string]any{}
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &line); err != nil {
		t.Fatalf("line %q: %v", buf.String(), err)
	}
	if _, ok := line["stacktrace"]; !ok {
		t.Fatalf("no stacktrace field on an ordinary error line: %v", line)
	}
}

// T-4238 with the real logger: exactly one error line, its reason and fields,
// and no stacktrace field.
func TestTheStopAtStartLineCarriesNoStack(t *testing.T) {
	lines := stopLines(t, func() { StopAtStart("r", "argoNamespace", "gitops") })
	if len(lines) != 1 {
		t.Fatalf("lines %v", lines)
	}
	line := lines[0]
	if line["level"] != "error" || line["msg"] != cannotStartMessage || line["reason"] != "r" || line["argoNamespace"] != "gitops" {
		t.Errorf("line %v", line)
	}
	if st, ok := line["stacktrace"]; ok {
		t.Errorf("the stop line carries a stack: %v", st)
	}
}

// The stop without a sealing controller: the four lines of advice and the
// stop's line, none with a stacktrace field.
func TestTheStopWithoutTheSealingControllerCarriesNoStack(t *testing.T) {
	lines := stopLines(t, StopWithoutSealingController)
	if len(lines) != 5 {
		t.Fatalf("lines %v", lines)
	}
	if lines[4]["msg"] != cannotStartMessage || lines[4]["reason"] != sealingControllerNotFound {
		t.Errorf("last line %v", lines[4])
	}
	for i, line := range lines {
		if line["level"] != "error" {
			t.Errorf("line %d level %v", i+1, line["level"])
		}
		if st, ok := line["stacktrace"]; ok {
			t.Errorf("line %d (%v) carries a stack: %v", i+1, line["msg"], st)
		}
	}
}

// The lines of a stop at start are the agent's ordinary error lines without
// the stack and nothing else changed: the same fields of the logger (level,
// ts, caller, msg), no logger name and no added field, and the caller is the
// statement that stopped, so that the pod log says where the stop came from.
func TestTheStopLinesHoldOnlyTheLoggersOwnFields(t *testing.T) {
	check := func(t *testing.T, line map[string]any, file string, fields ...string) {
		t.Helper()
		want := append([]string{"caller", "level", "msg", "ts"}, fields...)
		sort.Strings(want)
		got := make([]string, 0, len(line))
		for key := range line {
			got = append(got, key)
		}
		sort.Strings(got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("fields of %v: %v, want %v", line["msg"], got, want)
		}
		if caller, _ := line["caller"].(string); !strings.HasPrefix(caller, file+":") {
			t.Errorf("caller of %v: %q, want %s", line["msg"], caller, file)
		}
	}

	t.Run("a stop at start", func(t *testing.T) {
		lines := stopLines(t, func() { StopAtStart("r", "argoNamespace", "gitops") })
		if len(lines) != 1 {
			t.Fatalf("lines %v", lines)
		}
		check(t, lines[0], "cli/startup.go", "argoNamespace", "reason")
	})
	t.Run("without the sealing controller", func(t *testing.T) {
		lines := stopLines(t, StopWithoutSealingController)
		if len(lines) != 5 {
			t.Fatalf("lines %v", lines)
		}
		for _, line := range lines[:4] {
			check(t, line, "cli/helm.go")
		}
		check(t, lines[4], "cli/startup.go", "reason")
	})
}
