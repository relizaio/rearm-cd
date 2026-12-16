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

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// reportedEvents runs the report of the buffered failures and returns the
// bytes of the events file the CLI was handed, and the events in it.
func reportedEvents(t *testing.T) ([]byte, []DeployFailure) {
	t.Helper()
	var payload []byte
	record(t, func(c command, _ int) (runResult, error) {
		for _, a := range c.args {
			if path, ok := strings.CutPrefix(a, "--eventsfile="); ok {
				payload, _ = os.ReadFile(path)
			}
		}
		return runResult{}, nil
	})
	ReportDeployFailures()
	var events []DeployFailure
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &events); err != nil {
			t.Fatal(err)
		}
	}
	return payload, events
}

const refusedVersionSentence = "refused by rearm-cd before any command, rule VERSION. The value does not pass the rule of that name in the rearm-cd README. The deployment is left as it runs and rearm-cd does nothing for this entry, neither an upgrade nor an uninstall, until the value is corrected on ReARM."

const refusedNamespaceVersionSentence = "refused by rearm-cd before any command, rules NAMESPACE, VERSION. The value does not pass the rule of that name in the rearm-cd README. The deployment is left as it runs and rearm-cd does nothing for this entry, neither an upgrade nor an uninstall, until the value is corrected on ReARM."

func refusedExport() string {
	version, both := goldenEntry(), goldenEntry()
	version.Version = "1.2.3 beta"
	both.Group, both.Version = "Ns A---shop", "1.2.3 beta"
	return exportJSON(version, both)
}

func TestARefusalIsReportedWithAFixedSentenceAndNoValue(t *testing.T) {
	withAgentState(t)
	observeLog(t)
	DrainDeployFailures()
	d, err := DecodeExport(refusedExport())
	if err != nil || len(d.Refused) != 2 {
		t.Fatalf("%+v %v", d, err)
	}
	ReportRefusedEntries(d.Refused)
	_, events := reportedEvents(t)
	want := []DeployFailure{
		{DeploymentName: "ns-a---shop", Namespace: "ns-a", Phase: "UNKNOWN", FailureClass: "UNKNOWN", Message: refusedVersionSentence},
		{DeploymentName: "ns-a---shop", Namespace: "Ns A", Phase: "UNKNOWN", FailureClass: "UNKNOWN", Message: refusedNamespaceVersionSentence},
	}
	if len(events) != 2 || events[0] != want[0] || events[1] != want[1] {
		t.Fatalf("events %+v", events)
	}
	for _, e := range events {
		if strings.ContainsAny(e.Message, ":=") || len(e.Message) > 400 || e.Detail != "" {
			t.Fatalf("message %q", e.Message)
		}
		for _, value := range []string{"registry.example.com", "1.2.3 beta", "values-prod.yaml"} {
			if strings.Contains(e.Message, value) {
				t.Fatalf("the message carries %q", value)
			}
		}
	}
}

func TestTheSameRefusalSendsTheSameBytes(t *testing.T) {
	withAgentState(t)
	observeLog(t)
	DrainDeployFailures()
	var payloads [][]byte
	for pass := 0; pass < 2; pass++ {
		d, _ := DecodeExport(refusedExport())
		ReportRefusedEntries(d.Refused)
		payload, _ := reportedEvents(t)
		payloads = append(payloads, payload)
	}
	if len(payloads[0]) == 0 || string(payloads[0]) != string(payloads[1]) {
		t.Fatalf("%q\n%q", payloads[0], payloads[1])
	}
}

func TestARefusalIsEscapedAndCut(t *testing.T) {
	DrainDeployFailures()
	key := strings.Repeat("a", 150) + "\n" + strings.Repeat("b", 149)
	RecordRefusal(key, "ns\x01a", PhaseUnknown, []Rule{RuleVersion})
	events := DrainDeployFailures()
	if len(events) != 1 {
		t.Fatalf("%+v", events)
	}
	name := events[0].DeploymentName
	if len(name) > 253 || !strings.HasPrefix(name, strings.Repeat("a", 150)+`\x0a`) {
		t.Fatalf("key %q", name)
	}
	for i := 0; i < len(name); i++ {
		if name[i] < 0x20 || name[i] > 0x7e {
			t.Fatalf("key %q holds a raw byte", name)
		}
	}
	if events[0].Namespace != "" {
		t.Fatalf("namespace %q", events[0].Namespace)
	}
}

func TestTheAgentNamespaceIsCheckedAtStart(t *testing.T) {
	err := checkAgentNamespace("MY_NAMESPACE", "a b")
	if err == nil || !strings.Contains(err.Error(), "MY_NAMESPACE") || strings.Contains(err.Error(), "a b") {
		t.Fatalf("%v", err)
	}
	if err := checkAgentNamespace("MY_NAMESPACE", "rearm-cd"); err != nil {
		t.Fatal(err)
	}
	if err := checkAgentNamespace("MY_NAMESPACE", ""); err != nil {
		t.Fatal(err)
	}
}
