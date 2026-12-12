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

// Pins for the values read back from the volume: the record at the edge of
// 64 KiB, the record in both modes, the record written for every field, the
// log line of a refused record, and last_version at the edge of 256 bytes.

import (
	"os"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

const pinRecordPath = "workspace/ns-a---shop/" + RecordedDeloyedData

// pinAcceptedCommands are the commands of a good record of ns-a---shop with
// the release uninstalled by helm.
func pinHelmCommands(chart string) []rec {
	return []rec{
		cmdOf(HelmApp, "uninstall", "--namespace=ns-a", "--", chart),
		cmdOf(KubectlApp, "delete", "sealedsecret", "--selector=reliza.io/type=cdresource", "--selector=reliza.io/name=ns-a---shop", "--namespace=rearm-cd"),
		cmdOf(KubectlApp, "delete", "sealedsecret", "--selector=reliza.io/type=cdresource", "--selector=reliza.io/name=ecr-ns-a---shop", "--namespace=rearm-cd"),
		cmdOf(KubectlApp, "delete", "secret", "--selector=reliza.io/type=cdresource", "--selector=reliza.io/name=ns-a---shop", "--namespace=rearm-cd"),
	}
}

func pinArgoCommands() []rec {
	return []rec{
		cmdOf(KubectlApp, "delete", "application", "--selector=reliza.io/type=cdresource", "--selector=reliza.io/name=ns-a---shop", "--namespace=rearm-cd"),
		cmdOf(KubectlApp, "delete", "sealedsecret", "--selector=reliza.io/type=cdresource", "--selector=reliza.io/name=ns-a---shop", "--namespace=rearm-cd"),
		cmdOf(KubectlApp, "delete", "sealedsecret", "--selector=reliza.io/type=cdresource", "--selector=reliza.io/name=ecr-ns-a---shop", "--namespace=rearm-cd"),
		cmdOf(KubectlApp, "delete", "secret", "--selector=reliza.io/type=cdresource", "--selector=reliza.io/name=ns-a---shop", "--namespace=rearm-cd"),
	}
}

// pinCleanup runs the cleanup of ns-a---shop with this record text and gives
// the commands, the events and the log.
func pinCleanup(t *testing.T, argo bool, record string) ([]rec, []DeployFailure, []zapcore.Field, int) {
	t.Helper()
	withAgentState(t)
	if argo {
		argoInfo = ArgoInfo{IsArgoEnabled: true}
	}
	t.Chdir(t.TempDir())
	logs := observeLog(t)
	DrainDeployFailures()
	r := record0(t)
	if err := os.MkdirAll("workspace/ns-a---shop", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pinRecordPath, []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	name, err := ParseDirectoryName("ns-a---shop")
	if err != nil {
		t.Fatal(err)
	}
	DeleteObsoleteDeployment(name)
	var fields []zapcore.Field
	lines := 0
	for _, e := range logs.All() {
		if e.Message == "record refused" {
			lines++
			fields = e.Context
			if e.Level != zapcore.WarnLevel {
				t.Errorf("the line record refused is at level %s", e.Level)
			}
		}
	}
	return r.lists(), DrainDeployFailures(), fields, lines
}

func record0(t *testing.T) *recorder { return record(t, nil) }

func pinPadded(n int) string {
	return goldenRecord + strings.Repeat(" ", n-len(goldenRecord))
}

func TestARecordOfExactly64KiBIsUsedAndOneByteMoreIsRefused(t *testing.T) {
	cmds, events, _, lines := pinCleanup(t, false, pinPadded(64*1024))
	if len(events) != 0 || lines != 0 || !sameCommands(cmds, pinHelmCommands("shop")) {
		t.Errorf("65536 bytes: commands %v events %+v lines %d", cmds, events, lines)
	}
	for _, n := range []int{64*1024 + 1, 64*1024 + 2, 70000} {
		cmds, events, fields, lines := pinCleanup(t, false, pinPadded(n))
		if len(cmds) != 0 || len(events) != 1 || lines != 1 || len(fields) != 1 || fields[0].Key != "key" || fields[0].String != "ns-a---shop" ||
			events[0] != (DeployFailure{DeploymentName: "ns-a---shop", Namespace: "ns-a", Phase: "HELM_UNINSTALL", FailureClass: "UNKNOWN", Message: pinSentence("rule", "RECORD")}) {
			t.Errorf("%d bytes: commands %v events %+v fields %v", n, cmds, events, fields)
		}
		if _, err := os.Stat("workspace/ns-a---shop"); err != nil {
			t.Errorf("%d bytes: the directory is gone", n)
		}
	}
}

func sameCommands(a, b []rec) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Program != b[i].Program || strings.Join(a[i].Args, "\x00") != strings.Join(b[i].Args, "\x00") {
			return false
		}
	}
	return true
}

func TestTheChartPartOfARecordIsAReleaseNameInStandaloneModeOnly(t *testing.T) {
	shop := strings.Replace(goldenRecord, "registry.example.com/charts/shop", "registry.example.com/charts/Shop_X", 1)
	cmds, events, _, lines := pinCleanup(t, false, shop)
	if len(cmds) != 0 || len(events) != 1 || lines != 1 {
		t.Errorf("standalone: commands %v events %+v lines %d", cmds, events, lines)
	}
	cmds, events, _, lines = pinCleanup(t, true, shop)
	if len(events) != 0 || lines != 0 || !sameCommands(cmds, pinArgoCommands()) {
		t.Errorf("with Argo: commands %v events %+v lines %d", cmds, events, lines)
	}
	if _, err := os.Stat("workspace/ns-a---shop"); err == nil {
		t.Error("with Argo: the directory is still there")
	}
	// A chart part that is no part at all is refused in both modes.
	for _, argo := range []bool{false, true} {
		bad := strings.Replace(goldenRecord, "registry.example.com/charts/shop", "registry.example.com/charts/shop.tgz", 1)
		if cmds, events, _, _ := pinCleanup(t, argo, bad); len(cmds) != 0 || len(events) != 1 {
			t.Errorf("a .tgz part, Argo %v: commands %v events %+v", argo, cmds, events)
		}
	}
}

func TestARecordWithoutItsFieldsOrWithAnotherCaseIsRefused(t *testing.T) {
	for what, record := range map[string]string{
		"an empty object":   `{}`,
		"no name":           strings.Replace(goldenRecord, `"Name":"ns-a---shop",`, "", 1),
		"no namespace":      strings.Replace(goldenRecord, `"Namespace":"ns-a",`, "", 1),
		"no address":        strings.Replace(goldenRecord, `"ArtUri":"registry.example.com/charts/shop",`, "", 1),
		"the name in caps":  strings.Replace(goldenRecord, `"Name":"ns-a---shop"`, `"Name":"NS-A---SHOP"`, 1),
		"a longer name":     strings.Replace(goldenRecord, `"Name":"ns-a---shop"`, `"Name":"ns-a---shop2"`, 1),
		"a shorter name":    strings.Replace(goldenRecord, `"Name":"ns-a---shop"`, `"Name":"ns-a---sho"`, 1),
		"an array":          `[` + goldenRecord + `]`,
		"trailing text":     goldenRecord + "x",
		"a namespace in up": strings.Replace(goldenRecord, `"Namespace":"ns-a"`, `"Namespace":"NS-A"`, 1),
	} {
		if cmds, events, _, lines := pinCleanup(t, false, record); len(cmds) != 0 || len(events) != 1 || lines != 1 {
			t.Errorf("%s: commands %v events %+v lines %d", what, cmds, events, lines)
		}
	}
	// Fields the record does not need are not looked at.
	for what, record := range map[string]string{
		"another product":    strings.Replace(goldenRecord, `"Product":"shop"`, `"Product":"a b'c"`, 1),
		"another version":    strings.Replace(goldenRecord, `"ArtVersion":"1.2.3"`, `"ArtVersion":"x y"`, 1),
		"a field of its own": strings.Replace(goldenRecord, `"IntegrationType":""`, `"IntegrationType":"TARGET","Extra":1`, 1),
	} {
		if cmds, events, _, lines := pinCleanup(t, false, record); len(events) != 0 || lines != 0 || !sameCommands(cmds, pinHelmCommands("shop")) {
			t.Errorf("%s: commands %v events %+v lines %d", what, cmds, events, lines)
		}
	}
}

func TestTheRecordIsWrittenWithEveryFieldAsEarlierVersionsWroteIt(t *testing.T) {
	withAgentState(t)
	two := func(group, hash, integration string) string {
		e := goldenEntry()
		e.Group, e.Integration = group, integration
		if hash == "" {
			e.HashAlg, e.Hash = "", ""
		}
		d, err := DecodeExport(exportJSON(e))
		if err != nil || len(d.Deployments) != 1 {
			t.Fatalf("%+v %v", d, err)
		}
		dir := t.TempDir() + "/"
		RecordDeployedData(dir, &d.Deployments[0])
		data, err := os.ReadFile(dir + RecordedDeloyedData)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if got, want := two("ns-a---shop", "x", "TARGET"), strings.Replace(goldenRecord, `"IntegrationType":""`, `"IntegrationType":"TARGET"`, 1); got != want {
		t.Errorf("TARGET: %s", got)
	}
	if got, want := two("ns-a---shop", "x", "WEIRD value"), strings.Replace(goldenRecord, `"IntegrationType":""`, `"IntegrationType":"WEIRD value"`, 1); got != want {
		t.Errorf("another text: %s", got)
	}
	want := strings.Replace(goldenRecord, `"ArtHash":{"alg":"SHA-256","content":"abc123"}`, `"ArtHash":{"alg":"SHA-256","content":""}`, 1)
	if got := two("ns-a---shop", "", ""); got != want {
		t.Errorf("no hash: %s", got)
	}
	// The algorithm is written as the export spells it, the value as it is.
	e := goldenEntry()
	e.HashAlg, e.Hash, e.Group = "SHA-512", "AbC123", "ns-a---My Shop"
	d, err := DecodeExport(exportJSON(e))
	if err != nil || len(d.Deployments) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	dir := t.TempDir() + "/"
	RecordDeployedData(dir, &d.Deployments[0])
	data, _ := os.ReadFile(dir + RecordedDeloyedData)
	want = strings.NewReplacer(`"alg":"SHA-256","content":"abc123"`, `"alg":"SHA-512","content":"AbC123"`, `"Name":"ns-a---shop"`, `"Name":"ns-a---my-shop"`,
		`"Product":"shop"`, `"Product":"My Shop"`).Replace(goldenRecord)
	if string(data) != want {
		t.Errorf("SHA-512: %s", data)
	}
	// An empty value keeps the export's spelling in the record.
	e.Hash = ""
	d, _ = DecodeExport(exportJSON(e))
	RecordDeployedData(dir, &d.Deployments[0])
	data, _ = os.ReadFile(dir + RecordedDeloyedData)
	if !strings.Contains(string(data), `"ArtHash":{"alg":"SHA-512","content":""}`) {
		t.Errorf("empty value: %s", data)
	}
}

func TestLastVersionIsReadWholeUpTo256BytesAndAsNoneBeyond(t *testing.T) {
	dir := t.TempDir() + "/"
	for _, n := range []int{0, 1, 255, 256} {
		writeFile(t, dir+LastVersionFile, strings.Repeat("a", n))
		if got := readLastVersionAt(dir + LastVersionFile); got != strings.Repeat("a", n) {
			t.Errorf("%d bytes: %d bytes read", n, len(got))
		}
	}
	for _, n := range []int{257, 258, 1000} {
		writeFile(t, dir+LastVersionFile, strings.Repeat("a", n))
		if got := readLastVersionAt(dir + LastVersionFile); got != "none" {
			t.Errorf("%d bytes: %d bytes read", n, len(got))
		}
	}
	writeFile(t, dir+LastVersionFile, "1.2.3\n")
	if got := readLastVersionAt(dir + LastVersionFile); got != "1.2.3\n" {
		t.Errorf("a version with its line end: %q", got)
	}
	if got := readLastVersionAt(dir + "missing"); got != "none" {
		t.Errorf("missing: %q", got)
	}
	if err := os.MkdirAll(dir+"sub/"+LastVersionFile, 0700); err != nil {
		t.Fatal(err)
	}
	if got := readLastVersionAt(dir + "sub/" + LastVersionFile); got != "none" {
		t.Errorf("a directory: %q", got)
	}
	if got := GetLastHelmVersion(dir + "sub/"); got != "none" {
		t.Errorf("a directory through the version: %q", got)
	}
}

func TestLastVersionThatPassesTheVersionRuleIsKept(t *testing.T) {
	dir := t.TempDir() + "/"
	for _, c := range []struct{ content, want string }{
		{"1.0.0-rc.1\n", "1.0.0-rc.1"}, {"v1.2.3+b5", "v1.2.3+b5"}, {strings.Repeat("a", 128) + "\n", strings.Repeat("a", 128)},
		{strings.Repeat("a", 129) + "\n", "none"}, {"", "none"}, {"\n", "none"}, {"-1\n", "none"}, {"1 2\n", "none"}, {"1\x00\n", "none"}, {"none", "none"},
	} {
		writeFile(t, dir+LastVersionFile, c.content)
		if got := GetLastHelmVersion(dir); got != c.want {
			t.Errorf("%q: %q", c.content, got)
		}
	}
}
