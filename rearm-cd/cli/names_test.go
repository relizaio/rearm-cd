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
	"errors"
	"strings"
	"testing"
)

// valueShapes are the forms of a value the rules are tested with: a blank, a
// slash, a parent directory, a quote, a colon with a blank and a line break.
var valueShapes = []string{"a b", "a/b", "..", "a'b", "a: b", "a\nb"}

// ruleOf is the rule a refusal names, or the empty rule for no refusal.
func ruleOf(err error) Rule {
	var ruleErr *RuleError
	if errors.As(err, &ruleErr) {
		return ruleErr.Rule
	}
	return ""
}

// assertRule checks that err is no refusal (want empty) or a refusal by the
// rule want whose text does not contain the value.
func assertRule(t *testing.T, value string, err error, want Rule) {
	t.Helper()
	if got := ruleOf(err); got != want {
		t.Fatalf("%q: rule %q, want %q (error %v)", value, got, want, err)
	}
	if err != nil && value != "" && strings.Contains(err.Error(), value) {
		t.Fatalf("%q: the error carries the value: %v", value, err)
	}
}

func TestNamespaceIsAnRfc1123Label(t *testing.T) {
	cases := []struct {
		text string
		want Rule
	}{
		{"ns-a", ""}, {"a", ""}, {strings.Repeat("a", 63), ""},
		{strings.Repeat("a", 64), RuleNamespace}, {"Ns-a", RuleNamespace}, {"-a", RuleNamespace},
		{"a-", RuleNamespace}, {"a.b", RuleNamespace}, {"a_b", RuleNamespace}, {"", RuleNamespace},
	}
	for _, s := range valueShapes {
		cases = append(cases, struct {
			text string
			want Rule
		}{s, RuleNamespace})
	}
	for _, c := range cases {
		ns, err := ParseNamespace(c.text)
		assertRule(t, c.text, err, c.want)
		if c.want == "" && ns.String() != c.text {
			t.Fatalf("%q: %q", c.text, ns.String())
		}
	}
}

func TestGroupIsCutOnceAtTheFirstSeparator(t *testing.T) {
	ns, product, err := splitGroup("ns-a---shop")
	if err != nil || ns != "ns-a" || product != "shop" {
		t.Fatalf("%q %q %v", ns, product, err)
	}
	ns, product, err = splitGroup("ns-a---a---b")
	if err != nil || ns != "ns-a" || product != "a---b" {
		t.Fatalf("%q %q %v", ns, product, err)
	}
	for _, g := range []string{"ns-ashop", "---shop", "ns-a---"} {
		_, _, err := splitGroup(g)
		assertRule(t, g, err, RuleGroup)
		// The same group in an export is one refused entry, not a stop.
		e := goldenEntry()
		e.Group = g
		d, decodeErr := DecodeExport(exportJSON(e))
		if decodeErr != nil || len(d.Deployments) != 0 || len(d.Refused) != 1 || d.Refused[0].Rules[0] != RuleGroup {
			t.Fatalf("%q: %+v %v", g, d, decodeErr)
		}
	}
}

func TestProductNameHoldsLettersDigitsBlanksDotsAndDashes(t *testing.T) {
	cases := []struct {
		text string
		want Rule
	}{
		{"shop", ""}, {"Shop2", ""}, {"my shop", ""}, {" shop", ""}, {"shop ", ""}, {"shop.v2", ""}, {"shop-2", ""},
		{"my_shop", RuleProduct}, {"sh\u00f6p", RuleProduct}, {"\u212aelvin", RuleProduct},
		{"a b", ""}, {"a/b", RuleProduct}, {"..", ""}, {"a'b", RuleProduct}, {"a: b", RuleProduct}, {"a\nb", RuleProduct},
	}
	for _, c := range cases {
		p, err := parseProductName(c.text)
		assertRule(t, c.text, err, c.want)
		if c.want == "" && p.String() != c.text {
			t.Fatalf("%q: %q", c.text, p.String())
		}
	}
}

func TestDerivedNamesAreTheSameAsBefore(t *testing.T) {
	withAgentState(t)
	cases := []struct{ group, name, dir, ecr string }{
		{"ns-a---shop", "ns-a---shop", "workspace/ns-a---shop/", "ecr-ns-a---shop"},
		{"ns-a---Shop", "ns-a---shop", "workspace/ns-a---shop/", "ecr-ns-a---shop"},
		{"ns-a---My Shop", "ns-a---my-shop", "workspace/ns-a---my-shop/", "ecr-ns-a---my-shop"},
		{"rearm-cd---ReARM CD", "rearm-cd---rearm-cd", "workspace/rearm-cd---rearm-cd/", "ecr-rearm-cd---rearm-cd"},
		{"ns-a---shop.v2", "ns-a---shop.v2", "workspace/ns-a---shop.v2/", "ecr-ns-a---shop.v2"},
		{"ns-a---shop-2", "ns-a---shop-2", "workspace/ns-a---shop-2/", "ecr-ns-a---shop-2"},
		{"ns-a--- shop", "ns-a----shop", "workspace/ns-a----shop/", "ecr-ns-a----shop"},
		{"ns-a---a---b", "ns-a---a---b", "workspace/ns-a---a---b/", "ecr-ns-a---a---b"},
	}
	for _, c := range cases {
		e := goldenEntry()
		e.Group = c.group
		d, err := DecodeExport(exportJSON(e))
		if err != nil || len(d.Deployments) != 1 {
			t.Fatalf("%q: %+v %v", c.group, d, err)
		}
		name := d.Deployments[0].Name
		ecr, ecrErr := name.EcrSecretName()
		if name.String() != c.name || name.Dir() != c.dir || ecrErr != nil || ecr != c.ecr || name.Namespace().String() != strings.SplitN(c.group, "---", 2)[0] {
			t.Fatalf("%q: %q %q %q %v", c.group, name.String(), name.Dir(), ecr, ecrErr)
		}
	}
}

func TestDerivedNameIsASubdomainOfAtMost63(t *testing.T) {
	ns, _ := ParseNamespace("ns-a")
	cases := []struct {
		product string
		want    Rule
	}{
		{strings.Repeat("a", 56), ""},
		{strings.Repeat("a", 57), RuleName},
		{"shop ", RuleName}, {"shop.", RuleName}, {"shop..v2", RuleName}, {" shop", ""},
	}
	for _, c := range cases {
		p, err := parseProductName(c.product)
		if err != nil {
			t.Fatalf("%q: %v", c.product, err)
		}
		name, err := deploymentNameOf(ns, p)
		assertRule(t, c.product, err, c.want)
		if c.want == "" && len(name.String()) > 63 {
			t.Fatalf("%q: %q", c.product, name.String())
		}
	}
}

func TestChartAddressPartsAreWhatTheyWereBefore(t *testing.T) {
	withAgentState(t)
	cases := []struct {
		address, repo, hostPath, registry, chart, oci string
		useOci                                        bool
	}{
		{"registry.example.com/charts/shop", "oci://registry.example.com/charts", "registry.example.com/charts", "registry.example.com", "shop", "oci://registry.example.com/charts/shop", true},
		{"oci://registry.example.com/charts/shop", "oci://registry.example.com/charts", "registry.example.com/charts", "registry.example.com", "shop", "oci://registry.example.com/charts/shop", true},
		{"https://charts.example.com/stable/shop", "https://charts.example.com/stable", "charts.example.com/stable", "charts.example.com", "shop", "", false},
		{"http://charts.example.com/stable/shop", "http://charts.example.com/stable", "charts.example.com/stable", "charts.example.com", "shop", "", false},
		{"registry.example.com:5000/charts/shop", "oci://registry.example.com:5000/charts", "registry.example.com:5000/charts", "registry.example.com:5000", "shop", "oci://registry.example.com:5000/charts/shop", true},
		{"harbor.example.com/chartrepo/library/shop", "https://harbor.example.com/chartrepo/library", "harbor.example.com/chartrepo/library", "harbor.example.com", "shop", "", false},
		{"registry.example.com/shop", "oci://registry.example.com", "registry.example.com", "registry.example.com", "shop", "oci://registry.example.com/shop", true},
		{"registry.relizahub.com/library/rearm-cd", "oci://registry.relizahub.com/library", "registry.relizahub.com/library", "registry.relizahub.com", "rearm-cd", "oci://registry.relizahub.com/library/rearm-cd", true},
	}
	for _, c := range cases {
		address, err := parseChartAddress(c.address, true)
		if err != nil {
			t.Fatalf("%q: %v", c.address, err)
		}
		hri := GetHelmRepoInfoFromDeployment(&RearmDeployment{ArtUri: address})
		if hri.RepoUri != c.repo || hri.RepoHost != c.hostPath || hri.RegistryHost != c.registry || hri.ChartName != c.chart || hri.OciUri != c.oci || hri.UseOci != c.useOci || address.Part().String() != c.chart {
			t.Fatalf("%q: %+v", c.address, hri)
		}
	}
}

func TestChartAddressHasNoEmptyOrParentPart(t *testing.T) {
	refusedAddresses := []string{
		"registry.example.com/charts/", "registry.example.com//shop", "registry.example.com/./shop",
		"registry.example.com/../shop", "shop", "registry.example.com/a b", "registry.example.com/a'b",
		"registry.example.com/a\nb", "registry.example.com/sh@p", "registry.example.com/sh?p",
		"registry.example.com/sh#p", "registry.example.com/sh%p", "registry.example.com:abc/shop",
		"registry.example.com/" + strings.Repeat("a", 487) + "/shop",
	}
	for _, a := range refusedAddresses {
		_, err := parseChartAddress(a, true)
		assertRule(t, a, err, RuleChartAddress)
	}
	longest := "registry.example.com/" + strings.Repeat("a", 486) + "/shop"
	if len(longest) != 512 {
		t.Fatalf("the test address has %d characters", len(longest))
	}
	if _, err := parseChartAddress(longest, true); err != nil {
		t.Fatalf("512 characters: %v", err)
	}
}

func TestChartPartIsAReleaseNameInStandaloneModeOnly(t *testing.T) {
	type c struct {
		part       string
		standalone Rule
		argo       Rule
	}
	cases := []c{
		{strings.Repeat("a", 53), "", ""},
		{strings.Repeat("a", 54), RuleChartPart, RuleChartPart},
		{"shop.tgz", RuleChartPart, RuleChartPart},
		{"Shop", RuleChartPart, ""},
		{"my_shop", RuleChartPart, ""},
		{"shop", "", ""},
	}
	for _, reserved := range []string{"last_version", "recorded-deployed-data.json", "work-values.yaml", "values-diff.yaml",
		"values-diff-prev.yaml", "install-values.yaml", "reposecret.yaml", "ecrreposecret.yaml", "argo-app.yaml"} {
		cases = append(cases, c{reserved, RuleChartPart, RuleChartPart})
	}
	for _, x := range cases {
		_, err := parseChartPart(x.part, true)
		assertRule(t, x.part, err, x.standalone)
		_, err = parseChartPart(x.part, false)
		assertRule(t, x.part, err, x.argo)
		// The same through the address.
		_, err = parseChartAddress("registry.example.com/charts/"+x.part, true)
		assertRule(t, x.part, err, x.standalone)
	}
}

func TestVersionRule(t *testing.T) {
	cases := []struct {
		text string
		want Rule
	}{
		{"1.2.3", ""}, {"1.2.3+b5", ""}, {"v1", ""}, {strings.Repeat("1", 128), ""},
		{strings.Repeat("1", 129), RuleVersion}, {"-1", RuleVersion}, {"+1", RuleVersion}, {"", RuleVersion},
	}
	for _, c := range cases {
		v, err := parseVersion(c.text)
		assertRule(t, c.text, err, c.want)
		if c.want == "" && v.String() != c.text {
			t.Fatalf("%q: %q", c.text, v.String())
		}
	}
	for _, s := range valueShapes {
		_, err := parseVersion(s)
		assertRule(t, s, err, RuleVersion)
	}
}

func TestDigestIsCheckedForItsShapeOnly(t *testing.T) {
	for _, c := range []struct{ alg, want string }{
		{"MD5", "md5:abc123"}, {"SHA-1", "sha1:abc123"}, {"SHA-256", "sha256:abc123"},
		{"SHA-384", "sha384:abc123"}, {"SHA-512", "sha512:abc123"},
	} {
		d, err := parseDigest(c.alg, "abc123")
		if err != nil || d.String() != c.want || d.IsZero() {
			t.Fatalf("%q: %q %v", c.alg, d.String(), err)
		}
	}
	for _, c := range []struct{ alg, value string }{
		{"SHA3-256", "abc123"}, {"SHA-256", "abg123"}, {"SHA-256", strings.Repeat("a", 129)},
	} {
		_, err := parseDigest(c.alg, c.value)
		assertRule(t, c.value, err, RuleDigest)
	}
	if d, err := parseDigest("SHA-256", strings.Repeat("a", 128)); err != nil || d.Hex() != strings.Repeat("a", 128) {
		t.Fatalf("128: %v", err)
	}
	if d, err := parseDigest("SHA-256", ""); err != nil || !d.IsZero() || d.String() != "" {
		t.Fatalf("empty: %q %v", d.String(), err)
	}
	if d, err := parseDigest("SHA-256", "ABC123"); err != nil || d.String() != "sha256:ABC123" {
		t.Fatalf("capitals: %q %v", d.String(), err)
	}
	// No hash at all is no digest, not an error.
	e := goldenEntry()
	e.HashAlg, e.Hash = "", ""
	d, err := DecodeExport(exportJSON(e))
	if err != nil || len(d.Deployments) != 1 || !d.Deployments[0].ArtHash.IsZero() {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestValuesFileSettingIsAListOfRelativePaths(t *testing.T) {
	accepted := []struct{ text, want string }{
		{"default", "values.yaml"}, {"", "values.yaml"}, {"values-prod.yaml", "values-prod.yaml"},
		{"ci/values.yaml", "ci/values.yaml"}, {"./values.yaml", "./values.yaml"}, {"a.yaml,b.yaml", "a.yaml,b.yaml"},
		{"1.yaml,2.yaml,3.yaml,4.yaml,5.yaml,6.yaml,7.yaml,8.yaml", "1.yaml,2.yaml,3.yaml,4.yaml,5.yaml,6.yaml,7.yaml,8.yaml"},
		{strings.Repeat("a", 250) + ".yaml", strings.Repeat("a", 250) + ".yaml"},
		// A sub-directory is a relative path inside the chart (the slash shape).
		{"a/b", "a/b"},
	}
	for _, c := range accepted {
		v, err := parseValuesFiles(c.text)
		if err != nil || v.String() != c.want {
			t.Fatalf("%q: %q %v", c.text, v.String(), err)
		}
	}
	refusedSettings := []string{
		"1.yaml,2.yaml,3.yaml,4.yaml,5.yaml,6.yaml,7.yaml,8.yaml,9.yaml", "../values.yaml", "ci/../values.yaml",
		"/values.yaml", "a.yaml,,b.yaml", strings.Repeat("a", 251) + ".yaml",
		"a b", "..", "a'b", "a: b", "a\nb",
	}
	for _, s := range refusedSettings {
		_, err := parseValuesFiles(s)
		assertRule(t, s, err, RuleValuesFile)
	}
}

func TestAppVersionIsPrintableAscii(t *testing.T) {
	for _, s := range []string{"2.0.1", "7", "a/b", "a'b", "a: b", "a b", strings.Repeat("a", 128)} {
		v, err := parseAppVersion(s)
		if err != nil || v.String() != s {
			t.Fatalf("%q: %q %v", s, v.String(), err)
		}
	}
	for _, s := range []string{" a", "a ", "a\nb", "a\tb", "\u00e9", strings.Repeat("a", 129)} {
		_, err := parseAppVersion(s)
		assertRule(t, s, err, RuleAppVersion)
	}
	// Without the property, the application component's version is used.
	e := goldenEntry()
	e.HelmAppVer, e.AppVersion = "", "1.2.3"
	d, err := DecodeExport(exportJSON(e))
	if err != nil || len(d.Deployments) != 1 || d.Deployments[0].AppVersion.String() != "1.2.3" {
		t.Fatalf("%+v %v", d, err)
	}
}
