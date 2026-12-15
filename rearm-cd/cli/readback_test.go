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
	"strings"
	"testing"
)

// goldenRecord is the record of the golden deployment as earlier versions of
// the agent wrote it.
const goldenRecord = `{"Name":"ns-a---shop","Namespace":"ns-a","Product":"shop","ArtUri":"registry.example.com/charts/shop","ArtVersion":"1.2.3","ArtHash":{"alg":"SHA-256","content":"abc123"},"ConfigFile":"values-prod.yaml","AppVersion":"2.0.1","IntegrationType":""}`

// writtenRecord is the record the agent writes for the golden entry: the shape
// of goldenRecord with the digest the golden entry names.
const writtenRecord = `{"Name":"ns-a---shop","Namespace":"ns-a","Product":"shop","ArtUri":"registry.example.com/charts/shop","ArtVersion":"1.2.3","ArtHash":{"alg":"SHA-256","content":"93fe2885bcdc703ec8f350225d9589f236595b833a06e32b81d42f6a390e45c9"},"ConfigFile":"values-prod.yaml","AppVersion":"2.0.1","IntegrationType":""}`

func obsoleteName(t *testing.T) DeploymentName {
	t.Helper()
	name, err := ParseDirectoryName("ns-a---shop")
	if err != nil {
		t.Fatal(err)
	}
	return name
}

func TestAGoodRecordIsUninstalledAsBefore(t *testing.T) {
	for _, record := range []string{
		goldenRecord,
		// Of the address only the chart part is checked.
		strings.Replace(goldenRecord, "registry.example.com/charts/shop", "registry.example.com/a b/shop", 1),
	} {
		withAgentState(t)
		t.Chdir(t.TempDir())
		r := recordCommands(t)
		writeFile(t, "workspace/ns-a---shop/"+RecordedDeloyedData, record)
		DeleteObsoleteDeployment(obsoleteName(t), ReleaseOwners{})
		assertCommands(t, r,
			cmdOf(HelmApp, "uninstall", "--namespace=ns-a", "--ignore-not-found", "--", "shop"),
			cmdOf(KubectlApp, "delete", "sealedsecret", "--selector=reliza.io/type=cdresource,reliza.io/name=ns-a---shop", "--namespace=rearm-cd"),
			cmdOf(KubectlApp, "delete", "sealedsecret", "--selector=reliza.io/type=cdresource,reliza.io/name=ecr-ns-a---shop", "--namespace=rearm-cd"),
			cmdOf(KubectlApp, "delete", "secret", "--selector=reliza.io/type=cdresource,reliza.io/name=ns-a---shop", "--namespace=rearm-cd"),
		)
		if exists("workspace/ns-a---shop") {
			t.Fatal("the directory is still there")
		}
	}
}

func recordCommands(t *testing.T) *recorder {
	return record(t, nil)
}

const refusedRecordSentence = "refused by rearm-cd before any command, rule RECORD. The value does not pass the rule of that name in the rearm-cd README. The deployment is left as it runs and rearm-cd does nothing for this entry, neither an upgrade nor an uninstall, until the value is corrected on ReARM."

// assertRecordRefused runs the cleanup of ns-a---shop with the given record
// and checks that nothing ran, the directory and the record are kept, one
// event and one log line were made.
func assertRecordRefused(t *testing.T, record string) {
	t.Helper()
	withAgentState(t)
	t.Chdir(t.TempDir())
	logs := observeLog(t)
	DrainDeployFailures()
	r := recordCommands(t)
	writeFile(t, "workspace/ns-a---shop/"+RecordedDeloyedData, record)
	DeleteObsoleteDeployment(obsoleteName(t), ReleaseOwners{})
	assertCommands(t, r)
	if got := readFile(t, "workspace/ns-a---shop/"+RecordedDeloyedData); got != record {
		t.Fatal("the record was changed")
	}
	events := DrainDeployFailures()
	want := DeployFailure{DeploymentName: "ns-a---shop", Namespace: "ns-a", Phase: "HELM_UNINSTALL", FailureClass: "UNKNOWN", Message: refusedRecordSentence}
	if len(events) != 1 || events[0] != want {
		t.Fatalf("events %+v", events)
	}
	if lines := logHolding(logs, "record refused"); len(lines) != 1 {
		t.Fatalf("log %v", logs.All())
	}
}

func TestARecordIsUsedOnlyWhenItsFieldsPass(t *testing.T) {
	cases := map[string]string{
		"another name":           strings.Replace(goldenRecord, `"Name":"ns-a---shop"`, `"Name":"ns-a---other"`, 1),
		"a namespace with blank": strings.Replace(goldenRecord, `"Namespace":"ns-a"`, `"Namespace":"a b"`, 1),
		"another namespace":      strings.Replace(goldenRecord, `"Namespace":"ns-a"`, `"Namespace":"ns-b"`, 1),
		"an address ending in /": strings.Replace(goldenRecord, "registry.example.com/charts/shop", "registry.example.com/charts/", 1),
		"a parent as chart part": strings.Replace(goldenRecord, "registry.example.com/charts/shop", "registry.example.com/charts/..", 1),
	}
	for what, record := range cases {
		if record == goldenRecord {
			t.Fatalf("%s: the record did not change", what)
		}
		t.Run(what, func(t *testing.T) { assertRecordRefused(t, record) })
	}
}

func TestAnUnreadableRecordRunsNothing(t *testing.T) {
	large := strings.Replace(goldenRecord, `"Product":"shop"`, `"Product":"`+strings.Repeat("a", 64*1024)+`"`, 1)
	for what, record := range map[string]string{"empty": "", "not JSON": "not json", "larger than 64 KiB": large} {
		t.Run(what, func(t *testing.T) { assertRecordRefused(t, record) })
	}
}

func TestTheRecordKeepsItsShape(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	writeFile(t, "workspace/ns-a---shop/"+RecordedDeloyedData, goldenRecord)
	chart, ok := checkedRecordAt("workspace/ns-a---shop/"+RecordedDeloyedData, obsoleteName(t))
	if !ok || chart.String() != "shop" {
		t.Fatalf("%q %v", chart.String(), ok)
	}
	d, err := DecodeExport(exportJSON(goldenEntry()))
	if err != nil || len(d.Deployments) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	dir := t.TempDir() + "/"
	RecordDeployedData(dir, &d.Deployments[0])
	if got := readFile(t, dir+RecordedDeloyedData); got != writtenRecord {
		t.Fatalf("written %s", got)
	}
}

func TestLastVersionIsReadAsAVersionOrNone(t *testing.T) {
	dir := t.TempDir() + "/"
	for _, c := range []struct{ content, want string }{
		{"1.2.3\n", "1.2.3"}, {"a b\n", "none"}, {"a/b\n", "none"}, {strings.Repeat("1", 300), "none"},
	} {
		writeFile(t, dir+LastVersionFile, c.content)
		if got := GetLastHelmVersion(dir); got != c.want {
			t.Fatalf("%q: %q", c.content, got)
		}
	}
	if got := GetLastHelmVersion(t.TempDir() + "/"); got != "none" {
		t.Fatalf("missing: %q", got)
	}
}
