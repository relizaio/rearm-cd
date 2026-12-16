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

// Pins for DecodeExport that the first tests of TPF-357 leave open: every rule
// refused through the decoder, the order of a whole entry's rules, what a
// refusal claims, what a skipped entry is, the settings found by the derived
// group, the hash that is used, an export that cannot be read, and the ECR
// secret refused at its source. Every expected value is written out here.

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// pinRules is the rules of the only refused entry of an export.
func pinRules(t *testing.T, e testEntry) (DecodedExport, []Rule) {
	t.Helper()
	d, err := DecodeExport(exportJSON(e))
	if err != nil || d.Entries != 1 || d.Skipped != 0 || len(d.Deployments) != 0 || len(d.Refused) != 1 {
		t.Fatalf("entries %d skipped %d deployments %d refused %d: %v", d.Entries, d.Skipped, len(d.Deployments), len(d.Refused), err)
	}
	return d, d.Refused[0].Rules
}

func TestEveryRuleIsRefusedThroughTheDecoder(t *testing.T) {
	withAgentState(t)
	cases := []struct {
		what string
		edit func(e *testEntry)
		want Rule
	}{
		{"GROUP", func(e *testEntry) { e.Group = "ns-ashop" }, RuleGroup},
		{"NAMESPACE", func(e *testEntry) { e.Group = "a b---shop" }, RuleNamespace},
		{"PRODUCT", func(e *testEntry) { e.Group = "ns-a---my_shop" }, RuleProduct},
		{"NAME", func(e *testEntry) { e.Group = "ns-a---" + strings.Repeat("a", 57) }, RuleName},
		{"CHART_ADDRESS", func(e *testEntry) { e.Address = "registry.example.com/charts/" }, RuleChartAddress},
		{"CHART_PART", func(e *testEntry) { e.Address = "registry.example.com/charts/shop.tgz" }, RuleChartPart},
		{"CHART_PART in standalone mode", func(e *testEntry) { e.Address = "registry.example.com/charts/My_Chart" }, RuleChartPart},
		{"VERSION", func(e *testEntry) { e.Version = "1.2 3" }, RuleVersion},
		{"DIGEST algorithm", func(e *testEntry) { e.HashAlg = "SHA3-256" }, RuleDigest},
		{"DIGEST value", func(e *testEntry) { e.Hash = "xyz" }, RuleDigest},
		{"VALUES_FILE", func(e *testEntry) { e.Values = "../values.yaml" }, RuleValuesFile},
		{"APP_VERSION from the property", func(e *testEntry) { e.HelmAppVer = "a\nb" }, RuleAppVersion},
		{"APP_VERSION from the version", func(e *testEntry) { e.HelmAppVer, e.AppVersion = "", "a b " }, RuleAppVersion},
	}
	for _, c := range cases {
		e := goldenEntry()
		c.edit(&e)
		d, rules := pinRules(t, e)
		if !reflect.DeepEqual(rules, []Rule{c.want}) {
			t.Errorf("%s: rules %q", c.what, rules)
		}
		if len(d.Seen) > 1 {
			t.Errorf("%s: seen %q", c.what, namesOf(d.Seen))
		}
	}
	// With Argo the chart part is no release name.
	argoInfo = ArgoInfo{IsArgoEnabled: true}
	e := goldenEntry()
	e.Address = "registry.example.com/charts/My_Chart"
	if d, err := DecodeExport(exportJSON(e)); err != nil || len(d.Deployments) != 1 || len(d.Refused) != 0 || d.Deployments[0].ArtUri.Part().String() != "My_Chart" {
		t.Errorf("with Argo: %+v %v", d, err)
	}
	e.Address = "registry.example.com/charts/shop.tgz"
	if _, rules := pinRules(t, e); !reflect.DeepEqual(rules, []Rule{RuleChartPart}) {
		t.Errorf("with Argo, a .tgz part: %q", rules)
	}
}

func TestEveryRuleOfOneEntryIsNamedInTheFixedOrder(t *testing.T) {
	withAgentState(t)
	broken := func(group string) testEntry {
		e := goldenEntry()
		e.Group, e.Address, e.Version, e.HashAlg, e.Values, e.HelmAppVer = group, "x y", "1 2", "SHA3", "../v", "a\nb"
		return e
	}
	_, rules := pinRules(t, broken("a b---c_d"))
	if want := []Rule{RuleNamespace, RuleProduct, RuleChartAddress, RuleVersion, RuleDigest, RuleValuesFile, RuleAppVersion}; !reflect.DeepEqual(rules, want) {
		t.Errorf("namespace and product broken: %q", rules)
	}
	_, rules = pinRules(t, broken("nogroup"))
	if want := []Rule{RuleGroup, RuleChartAddress, RuleVersion, RuleDigest, RuleValuesFile, RuleAppVersion}; !reflect.DeepEqual(rules, want) {
		t.Errorf("group broken: %q", rules)
	}
	_, rules = pinRules(t, broken("ns-a---"+strings.Repeat("p", 60)))
	if want := []Rule{RuleName, RuleChartAddress, RuleVersion, RuleDigest, RuleValuesFile, RuleAppVersion}; !reflect.DeepEqual(rules, want) {
		t.Errorf("name broken: %q", rules)
	}
	e := goldenEntry()
	e.Group, e.Address = "ns-a---"+strings.Repeat("p", 60), "registry.example.com/charts/shop.tgz"
	if _, rules = pinRules(t, e); !reflect.DeepEqual(rules, []Rule{RuleName, RuleChartPart}) {
		t.Errorf("name and chart part: %q", rules)
	}
	// The name is derived from good pieces only.
	e = goldenEntry()
	e.Group = "A B---shop"
	if _, rules = pinRules(t, e); !reflect.DeepEqual(rules, []Rule{RuleNamespace}) {
		t.Errorf("a good product under a bad namespace: %q", rules)
	}
	e.Group = "ns-a---a_b"
	if _, rules = pinRules(t, e); !reflect.DeepEqual(rules, []Rule{RuleProduct}) {
		t.Errorf("a bad product under a good namespace: %q", rules)
	}
}

func TestARefusalClaimsTheDirectoryEarlierPassesMade(t *testing.T) {
	withAgentState(t)
	for _, c := range []struct {
		group string
		seen  []string
		watch []string
	}{
		{"ns-a---a/b", []string{"ns-a---a"}, []string{"ns-a"}},
		{"ns-a---a/b/c", []string{"ns-a---a"}, []string{"ns-a"}},
		{"ns-a---Big Shop/x", []string{"ns-a---big-shop"}, []string{"ns-a"}},
		{"ns-a---my_shop", nil, []string{"ns-a"}},
		{"Ns-A---shop", []string{"ns-a---shop"}, nil},
		{"ns-a---" + strings.Repeat("a", 57), nil, []string{"ns-a"}},
		{"nogroup", nil, nil},
		{"/x---y", nil, nil},
	} {
		d, err := DecodeExport(exportJSON(func() testEntry { e := goldenEntry(); e.Group = c.group; return e }()))
		var watch []string
		for _, ns := range d.Watch {
			watch = append(watch, ns.String())
		}
		if err != nil || len(d.Refused) != 1 || !reflect.DeepEqual(namesOf(d.Seen), append([]string{}, c.seen...)) || !reflect.DeepEqual(watch, c.watch) {
			t.Errorf("%q: seen %q watch %q: %v", c.group, namesOf(d.Seen), watch, err)
		}
	}
}

func TestARefusalCarriesItsKeyAndNamespaceAsTheReportNeedsThem(t *testing.T) {
	withAgentState(t)
	cases := []struct {
		group, key, namespace string
	}{
		{"nogroup", "nogroup", ""},
		{"a\nb---shop", `a\x0ab---shop`, ""},
		{"a b---shop", "a-b---shop", "a b"},
		{"Ns\u00e9---shop", `ns\xc3\xa9---shop`, "Ns\u00e9"},
		{"Ns\x7f---shop", `ns\x7f---shop`, ""},
		{"Ns\u0085---shop", `ns\xc2\x85---shop`, ""},
		{strings.Repeat("N", 300) + "---shop", strings.Repeat("n", 253), strings.Repeat("N", 253)},
		{"ns-a---a\\b", `ns-a---a\\b`, "ns-a"},
		{"ns-a---a\nb", `ns-a---a\x0ab`, "ns-a"},
	}
	for _, c := range cases {
		e := goldenEntry()
		e.Group = c.group
		d, rules := pinRules(t, e)
		if len(rules) == 0 || d.Refused[0].Key != c.key || d.Refused[0].Namespace != c.namespace || len(d.Refused[0].Key) > 253 {
			t.Errorf("%q: key %q namespace %q", c.group, d.Refused[0].Key, d.Refused[0].Namespace)
		}
	}
}

func TestASkippedEntryIsCountedAndSeenOnlyWhenItsNameIsADirectory(t *testing.T) {
	withAgentState(t)
	odd := goldenEntry()
	odd.Group, odd.Integration = "bad group", "NONE"
	named := goldenEntry()
	named.Group, named.Integration, named.Address = "ns-a---Named One", "NONE", "x y"
	withVersion := goldenEntry()
	withVersion.Group, withVersion.Integration, withVersion.Address = "ns-a---target", "TARGET", "registry.example.com/charts/target"
	other := goldenEntry()
	other.Group, other.Integration, other.Address = "ns-a---other", "WEIRD", "registry.example.com/charts/other"
	d, err := DecodeExport(exportJSON(odd, named, withVersion, other))
	if err != nil || d.Entries != 4 || d.Skipped != 2 || len(d.Refused) != 0 || len(d.Deployments) != 2 {
		t.Fatalf("%+v %v", d, err)
	}
	if !reflect.DeepEqual(namesOf(d.Seen), []string{"ns-a---named-one"}) {
		t.Errorf("seen %q", namesOf(d.Seen))
	}
	// A word that is no vote gives a managed deployment.
	if d.Deployments[0].Name.String() != "ns-a---target" || d.Deployments[0].IntegrationType != TypeManaged ||
		d.Deployments[1].Name.String() != "ns-a---other" || d.Deployments[1].IntegrationType != TypeManaged {
		t.Errorf("deployments %+v", d.Deployments)
	}
	noVersion := goldenEntry()
	noVersion.Group, noVersion.Integration, noVersion.Version = "ns-a---none-version", "TARGET", ""
	d, err = DecodeExport(exportJSON(noVersion))
	if err != nil || d.Skipped != 0 || len(d.Deployments) != 0 || len(d.Refused) != 1 || !reflect.DeepEqual(d.Refused[0].Rules, []Rule{RuleVersion}) ||
		!reflect.DeepEqual(namesOf(d.Seen), []string{"ns-a---none-version"}) {
		t.Errorf("a TARGET without a version: %+v %v", d, err)
	}
}

// pinComponent is a component of a test export written by hand.
func pinComponent(kind, group, name, version, mime string, extra string) string {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	out := `{"type":` + q(kind) + `,"name":` + q(name) + `,"group":` + q(group) + `,"version":` + q(version)
	if mime != "" {
		out += `,"mime-type":` + q(mime)
	}
	return out + extra + `}`
}

func pinExport(components ...string) string {
	return `{"bomFormat":"CycloneDX","specVersion":"1.6","version":1,"components":[` + strings.Join(components, ",") + `]}`
}

func TestSettingsAreFoundByTheDerivedGroupAndTheFirstHashIsUsed(t *testing.T) {
	withAgentState(t)
	props := `,"properties":[{"name":"reliza:devops:integrationType","value":"TARGET"},{"name":"CONFIGURATION","value":"values-x.yaml"}]`
	two := `,"hashes":[{"alg":"SHA-512","content":"AB12"},{"alg":"MD5","content":"ff"}]`
	text := pinExport(
		pinComponent("file", "ns-a---Shop", "registry.example.com/charts/shop", "1.2.3", HelmMimeType, two),
		pinComponent("application", "ns-a---SHOP", "app", "9.9.9", "", props))
	d, err := DecodeExport(text)
	if err != nil || len(d.Deployments) != 1 || len(d.Refused) != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	rd := d.Deployments[0]
	if rd.Name.String() != "ns-a---shop" || rd.IntegrationType != TypeManaged || rd.ConfigFile.String() != "values-x.yaml" ||
		rd.AppVersion.String() != "9.9.9" || rd.ArtHash.String() != "sha512:AB12" || rd.ArtHash.exportSpelling() != "SHA-512" {
		t.Errorf("%+v", rd)
	}
	// Hashes that are there but empty, or not there, are no digest; the spelling of the export is kept.
	for _, c := range []struct{ extra, spelling string }{
		{`,"hashes":[{"alg":"MD5","content":""}]`, "MD5"}, {`,"hashes":[]`, "SHA-256"}, {``, "SHA-256"}, {`,"hashes":[{"alg":"","content":""}]`, "SHA-256"},
	} {
		d, err = DecodeExport(pinExport(pinComponent("file", "ns-a---shop", "registry.example.com/charts/shop", "1.2.3", HelmMimeType, c.extra)))
		if err != nil || len(d.Deployments) != 1 || !d.Deployments[0].ArtHash.IsZero() || d.Deployments[0].ArtHash.exportSpelling() != c.spelling {
			t.Errorf("%q: %+v %v", c.extra, d, err)
		}
	}
	// A component that is not a Helm chart is not an entry.
	d, err = DecodeExport(pinExport(pinComponent("file", "ns-a---shop", "x y", "1", "application/zip", ``)))
	if err != nil || d.Entries != 0 || len(d.Refused) != 0 || len(d.Deployments) != 0 {
		t.Errorf("not a chart: %+v %v", d, err)
	}
}

func TestAnExportThatCannotBeDecodedIsAnErrorAndAnEmptyOneIsNot(t *testing.T) {
	withAgentState(t)
	for _, text := range []string{"", "not json", "{", "[1,2]", `{"components":"x"}`} {
		d, err := DecodeExport(text)
		if err == nil || d.Entries != 0 || len(d.Deployments) != 0 || len(d.Refused) != 0 {
			t.Errorf("%q: %+v %v", text, d, err)
		}
	}
	for _, text := range []string{`{}`, `{"bomFormat":"CycloneDX","specVersion":"1.6"}`, `{"components":[]}`} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%q: panic %v", text, r)
				}
			}()
			d, err := DecodeExport(text)
			if err != nil || d.Entries != 0 || d.Skipped != 0 || len(d.Deployments) != 0 || len(d.Refused) != 0 || len(d.Seen) != 0 {
				t.Errorf("%q: %+v %v", text, d, err)
			}
		}()
	}
}

func TestAnApplicationWithoutAVersionIsLoggedWithEscapedText(t *testing.T) {
	withAgentState(t)
	logs := observeLog(t)
	text := pinExport(pinComponent("application", "ns-a---shop\nx", "app\nforged", "", "", ``))
	if _, err := DecodeExport(text); err != nil {
		t.Fatal(err)
	}
	var found int
	for _, e := range logs.All() {
		if e.Message != "No version found for an application component; its settings are not used in this pass" {
			continue
		}
		found++
		ctx := e.ContextMap()
		if e.Level.String() != "error" || len(e.Context) != 2 || e.Context[0].Key != "component" || e.Context[1].Key != "group" ||
			ctx["component"] != `app\x0aforged` || ctx["group"] != `ns-a---shop\x0ax` {
			t.Errorf("level %s fields %+v", e.Level, e.Context)
		}
	}
	if found != 1 {
		t.Errorf("%d lines", found)
	}
	for _, e := range logs.All() {
		if strings.ContainsAny(e.Message, "\n\r") {
			t.Errorf("a line with a line end: %q", e.Message)
		}
	}
}

func TestTheEcrSecretIsNotMadeForAnameOver63(t *testing.T) {
	withAgentState(t)
	auth := ComponentAuth{Login: "AWS", Password: "pw", Type: "ECR"}
	for _, c := range []struct {
		n    int
		want bool
	}{{52, true}, {53, false}} {
		e := goldenEntry()
		e.Group = "ns-a---" + strings.Repeat("p", c.n)
		d, err := DecodeExport(exportJSON(e))
		if err != nil || len(d.Deployments) != 1 {
			t.Fatalf("%d: %+v %v", c.n, d, err)
		}
		path := t.TempDir() + "/" + EcrSecretManifest
		err = WriteEcrSecret(path, &d.Deployments[0], auth, "rearm-cd", "", "")
		ecr := "ecr-ns-a---" + strings.Repeat("p", c.n)
		if c.want {
			if err != nil {
				t.Fatalf("%d: %v", c.n, err)
			}
			m := manifestFile(t, path)
			if field(m, "metadata", "name") != ecr || field(m, "metadata", "labels", "reliza.io/name") != ecr ||
				field(m, "spec", "template", "metadata", "labels", "reliza.io/name") != ecr ||
				field(m, "spec", "template", "data", "url") != "registry.example.com/charts/shop" || field(m, "metadata", "namespace") != "rearm-cd" {
				t.Errorf("%d: %v", c.n, m)
			}
		} else if _, statErr := os.Lstat(path); ruleOfPin(err) != RuleName || !os.IsNotExist(statErr) {
			t.Errorf("%d: %v, the file: %v", c.n, err, statErr)
		}
	}
}
