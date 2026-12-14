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

// Round 2 pin of TPF-357: the line the controller writes when it refuses an
// ECR name. The controller's logger writes to the process's standard error and
// cannot be replaced, so the test points descriptor 2 at a file for one pass.
// Linux only (the descriptors are the process's own).

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"syscall"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

// r2Stderr runs one pass with the standard error of the process in a file and
// gives what was written to it, line by line.
func r2Stderr(t *testing.T, answer func(program string, args []string) (string, bool)) []string {
	t.Helper()
	cli.RecordPass(t, answer)
	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	saved, err := syscall.Dup(2)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Dup3(int(f.Fd()), 2, 0); err != nil {
		syscall.Close(saved)
		t.Fatal(err)
	}
	func() {
		defer func() {
			syscall.Dup3(saved, 2, 0)
			syscall.Close(saved)
			recover() // a name that is let through goes on to the token of AWS
		}()
		controller.RunPass()
	}()
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(string(data), "\n")
}

func r2Refusals(lines []string) []string {
	var found []string
	for _, l := range lines {
		if strings.Contains(l, `"msg":"deployment refused"`) {
			found = append(found, l)
		}
	}
	return found
}

func TestTheLineOfARefusedEcrNameIsAWarningWithTheKeyTheNamespaceAndTheRule(t *testing.T) {
	cleanupWorld(t)
	group, e := r2EcrEntry(53)
	lines := r2Refusals(r2Stderr(t, world{export: cli.ExportJSON(e), delsecrets: refusedEcr}.answer))
	if len(lines) != 1 {
		t.Fatalf("%d lines deployment refused: %q", len(lines), lines)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &fields); err != nil {
		t.Fatalf("%q: %v", lines[0], err)
	}
	var keys []string
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if !reflect.DeepEqual(keys, []string{"caller", "key", "level", "msg", "namespace", "rules", "ts"}) {
		t.Errorf("the fields of the line: %v", keys)
	}
	caller, _ := fields["caller"].(string)
	if fields["level"] != "warn" || fields["msg"] != "deployment refused" || fields["key"] != group || fields["namespace"] != "ns-a" ||
		fields["rules"] != "NAME" || !strings.HasPrefix(caller, "controller/controller.go:") {
		t.Errorf("the line is %s", lines[0])
	}
}

func TestNoLineOfARefusalIsWrittenForAnEcrNameWithinTheLimit(t *testing.T) {
	cleanupWorld(t)
	_, e := r2EcrEntry(52)
	if lines := r2Refusals(r2Stderr(t, world{export: cli.ExportJSON(e), delsecrets: refusedEcr}.answer)); len(lines) != 0 {
		t.Errorf("lines deployment refused for a name within the limit: %q", lines)
	}
}

// r2Lines are the lines of the output that hold this text.
func r2Lines(lines []string, text string) []map[string]any {
	var found []map[string]any
	for _, l := range lines {
		if !strings.Contains(l, text) {
			continue
		}
		var fields map[string]any
		if err := json.Unmarshal([]byte(l), &fields); err == nil {
			found = append(found, fields)
		}
	}
	return found
}

func TestAnExportThatCannotBeReadIsOneErrorLineAndEndsThePass(t *testing.T) {
	inWorkspace(t)
	lines := r2Stderr(t, world{export: "not json"}.answer)
	found := r2Lines(lines, "decode the export")
	if len(found) != 1 {
		t.Fatalf("%d lines: %q", len(found), lines)
	}
	msg, _ := found[0]["msg"].(string)
	if found[0]["level"] != "error" || !strings.HasPrefix(msg, "decode the export: ") {
		t.Errorf("the line is %v", found[0])
	}
	if len(r2Lines(lines, "export checked")) != 0 {
		t.Error("the pass went on to the summary of an export it could not read")
	}
}

const r2Skipped = "Skipping cleanup of obsolete deployments because a deployment failed this cycle"

func TestTheCleanupSkippedBecauseADeploymentFailedIsOneWarningAndOnlyThen(t *testing.T) {
	failed := func(program string, args []string) bool { return r2Helm(program, args, "pull") }
	for _, row := range []struct {
		name    string
		entries []cli.TestEntry
		fail    bool
		want    int
	}{
		{"one deployment fails", []cli.TestEntry{entry("ns-a---shop", chartAddress)}, true, 1},
		{"two deployments, both fail", []cli.TestEntry{entry("ns-a---one", chartAddress), entry("ns-a---two", "registry.example.com/charts/two")}, true, 1},
		{"nothing fails", []cli.TestEntry{entry("ns-a---shop", chartAddress)}, false, 0},
		{"only a refused entry", []cli.TestEntry{refusedVersion("ns-a---shop")}, true, 0},
	} {
		t.Run(row.name, func(t *testing.T) {
			inWorkspace(t)
			if !row.fail {
				installed(t, "ns-a---shop", "shop", "1.2.3")
			}
			var fail func(program string, args []string) bool
			if row.fail {
				fail = failed
			}
			lines := r2Stderr(t, r2Failing(world{export: cli.ExportJSON(row.entries...), namespaces: "ns-a"}, fail))
			found := r2Lines(lines, r2Skipped)
			if len(found) != row.want {
				t.Fatalf("%d lines, want %d: %q", len(found), row.want, lines)
			}
			if row.want == 1 && (found[0]["level"] != "warn" || found[0]["msg"] != r2Skipped) {
				t.Errorf("the line is %v", found[0])
			}
		})
	}
}
