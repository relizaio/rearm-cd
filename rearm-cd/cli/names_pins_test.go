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

// Pins for the rules of cli/names.go that the first tests of TPF-357 leave
// open: the text of every rule, the fixed order, every limit at both sides, and
// every byte (and a few characters outside ASCII) at every position of every
// checked value. The expected sets are written out here, not read from the
// expressions of names.go.

import (
	"reflect"
	"strings"
	"testing"
)

const (
	pinLower = "abcdefghijklmnopqrstuvwxyz"
	pinUpper = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	pinDigit = "0123456789"
)

// pinBytes is every byte from lo to hi.
func pinBytes(lo, hi int) string {
	var b []byte
	for c := lo; c <= hi; c++ {
		b = append(b, byte(c))
	}
	return string(b)
}

// pinForm is one position of a byte in a value: make builds the value around
// the byte s, and set holds the bytes that may stand there.
type pinForm struct {
	name string
	make func(s string) string
	set  string
}

// pinEveryByte tries every byte 0 to 255 at every position and checks that
// the value is accepted exactly when the byte is in the position's set.
func pinEveryByte(t *testing.T, what string, accepts func(string) bool, forms []pinForm) {
	t.Helper()
	for _, f := range forms {
		for c := 0; c < 256; c++ {
			s := string([]byte{byte(c)})
			want := strings.IndexByte(f.set, byte(c)) >= 0
			if got := accepts(f.make(s)); got != want {
				t.Errorf("%s, %s: byte 0x%02x: accepted %v, want %v (value %q)", what, f.name, c, got, want, f.make(s))
			}
		}
	}
}

// pinOutsideAscii are characters that look like allowed ones or are dangerous.
var pinOutsideAscii = []string{"\u00e9", "\u212a", "\u0131", "\u017f", "\uff41", "\u00ad", "\u202e", "\u2028", "\u0085", "\U0001F600", "\xc3", "\xff"}

func pinNoUnicode(t *testing.T, what string, accepts func(string) bool, wrap func(string) string) {
	t.Helper()
	for _, u := range pinOutsideAscii {
		if accepts(wrap(u)) {
			t.Errorf("%s: %q is accepted", what, wrap(u))
		}
	}
}

func TestEveryRuleHasItsWrittenName(t *testing.T) {
	want := []string{"GROUP", "NAMESPACE", "PRODUCT", "NAME", "CHART_ADDRESS", "CHART_PART", "VERSION", "DIGEST",
		"VALUES_FILE", "APP_VERSION", "DIRECTORY_NAME", "RECORD", "LAST_VERSION", "CHART_ARCHIVE"}
	got := []string{string(RuleGroup), string(RuleNamespace), string(RuleProduct), string(RuleName), string(RuleChartAddress),
		string(RuleChartPart), string(RuleVersion), string(RuleDigest), string(RuleValuesFile), string(RuleAppVersion),
		string(RuleDirectoryName), string(RuleRecord), string(RuleLastVersion), string(RuleChartArchive)}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rule names %q, want %q", got, want)
	}
	for _, r := range want {
		if text := (&RuleError{Rule: Rule(r)}).Error(); text != "the value does not pass the rule "+r {
			t.Errorf("error text %q", text)
		}
	}
}

func TestBrokenRulesAreSortedIntoTheFixedOrder(t *testing.T) {
	want := []Rule{"GROUP", "NAMESPACE", "PRODUCT", "NAME", "CHART_ADDRESS", "CHART_PART", "VERSION", "DIGEST",
		"VALUES_FILE", "APP_VERSION", "DIRECTORY_NAME", "RECORD", "LAST_VERSION", "CHART_ARCHIVE"}
	var reversed []Rule
	for i := len(want) - 1; i >= 0; i-- {
		reversed = append(reversed, want[i], want[i])
	}
	if got := sortRules(reversed); !reflect.DeepEqual(got, want) {
		t.Fatalf("all rules, reversed and twice: %q", got)
	}
	shuffled := []Rule{"VALUES_FILE", "NAME", "CHART_ARCHIVE", "GROUP", "VERSION", "RECORD", "NAMESPACE", "NAME"}
	if got := sortRules(shuffled); !reflect.DeepEqual(got, []Rule{"GROUP", "NAMESPACE", "NAME", "VERSION", "VALUES_FILE", "RECORD", "CHART_ARCHIVE"}) {
		t.Fatalf("some rules, shuffled: %q", got)
	}
	for i := 0; i+1 < len(want); i++ {
		pair := []Rule{want[i+1], want[i]}
		if got := sortRules(pair); !reflect.DeepEqual(got, []Rule{want[i], want[i+1]}) {
			t.Errorf("%s and %s: %q", want[i], want[i+1], got)
		}
	}
	if got := sortRules(nil); len(got) != 0 {
		t.Fatalf("no rules: %q", got)
	}
}

func TestEveryByteAtEveryPositionOfANamespace(t *testing.T) {
	accepts := func(s string) bool { _, err := ParseNamespace(s); return err == nil }
	end, mid := pinLower+pinDigit, pinLower+pinDigit+"-"
	pinEveryByte(t, "NAMESPACE", accepts, []pinForm{
		{"alone", func(s string) string { return s }, end},
		{"first", func(s string) string { return s + "a" }, end},
		{"last", func(s string) string { return "a" + s }, end},
		{"inside", func(s string) string { return "a" + s + "a" }, mid},
	})
	pinNoUnicode(t, "NAMESPACE", accepts, func(u string) string { return "a" + u + "a" })
	for _, s := range []string{"a\n", "\na", "a\x00", "a b", "a.b", "ab", "a-b", "a--b", "a---b", "0", "9a", "a9"} {
		_, err := ParseNamespace(s)
		want := s == "ab" || s == "a-b" || s == "a--b" || s == "a---b" || s == "0" || s == "9a" || s == "a9"
		if (err == nil) != want {
			t.Errorf("NAMESPACE %q: accepted %v, want %v", s, err == nil, want)
		}
	}
	for _, n := range []int{1, 2, 3, 62, 63} {
		if _, err := ParseNamespace(strings.Repeat("a", n)); err != nil {
			t.Errorf("NAMESPACE of %d characters: %v", n, err)
		}
	}
	for _, n := range []int{64, 65, 253} {
		if _, err := ParseNamespace(strings.Repeat("a", n)); err == nil {
			t.Errorf("NAMESPACE of %d characters is accepted", n)
		}
	}
}

func TestEveryByteAtEveryPositionOfAProductName(t *testing.T) {
	accepts := func(s string) bool { _, err := parseProductName(s); return err == nil }
	set := pinLower + pinUpper + pinDigit + " .-"
	pinEveryByte(t, "PRODUCT", accepts, []pinForm{
		{"alone", func(s string) string { return s }, set},
		{"first", func(s string) string { return s + "a" }, set},
		{"last", func(s string) string { return "a" + s }, set},
		{"inside", func(s string) string { return "a" + s + "a" }, set},
	})
	pinNoUnicode(t, "PRODUCT", accepts, func(u string) string { return "a" + u + "a" })
	if _, err := parseProductName(""); err == nil || ruleOfPin(err) != RuleProduct {
		t.Errorf("an empty product name: %v", err)
	}
}

// ruleOfPin is the rule of a refusal, or the empty rule.
func ruleOfPin(err error) Rule {
	if e, ok := err.(*RuleError); ok {
		return e.Rule
	}
	return ""
}

func TestEveryByteAtEveryPositionOfADirectoryName(t *testing.T) {
	accepts := func(s string) bool { _, err := ParseDirectoryName(s); return err == nil }
	end, mid := pinLower+pinDigit, pinLower+pinDigit+"-"
	pinEveryByte(t, "DIRECTORY_NAME", accepts, []pinForm{
		{"first of the namespace", func(s string) string { return s + "s---b" }, end},
		{"inside the namespace", func(s string) string { return "n" + s + "s---b" }, mid},
		{"inside the product", func(s string) string { return "ns---a" + s + "b" }, mid + "."},
		{"last", func(s string) string { return "ns---a" + s }, end},
	})
	pinNoUnicode(t, "DIRECTORY_NAME", accepts, func(u string) string { return "ns---a" + u + "a" })
	cases := []struct {
		text string
		ns   string
	}{{"ns-a---shop", "ns-a"}, {"ns-a----shop", "ns-a"}, {"a---b---c", "a"}, {"ns---x.y", "ns"}, {"a-b---c", "a-b"}, {"ns--a---b", "ns--a"}}
	for _, c := range cases {
		name, err := ParseDirectoryName(c.text)
		if err != nil || name.String() != c.text || name.Namespace().String() != c.ns || name.Dir() != "workspace/"+c.text+"/" {
			t.Errorf("%q: %q %q %v", c.text, name.String(), name.Namespace().String(), err)
		}
	}
	for _, text := range []string{"", "x", "Ns---x", "ns-a---a_b", "a.b---x", "a_b---x", "---x", "ns---", "ns---x.", "ns---x..y", "ns---.x",
		"ns-a---shop\n", strings.Repeat("a", 64), "ns---" + strings.Repeat("a", 59)} {
		if _, err := ParseDirectoryName(text); ruleOfPin(err) != RuleDirectoryName {
			t.Errorf("%q: rule %q, want DIRECTORY_NAME", text, ruleOfPin(err))
		}
	}
	if _, err := ParseDirectoryName("ns---" + strings.Repeat("a", 58)); err != nil {
		t.Errorf("63 characters: %v", err)
	}
}

func TestADerivedNameIsMadeFromTheWholeProductName(t *testing.T) {
	ns, _ := ParseNamespace("ns-a")
	for _, c := range []struct{ product, want string }{
		{"a b c", "ns-a---a-b-c"}, {"A B", "ns-a---a-b"}, {"  x", "ns-a-----x"}, {"x.Y", "ns-a---x.y"}, {"x-Y", "ns-a---x-y"},
	} {
		p, err := parseProductName(c.product)
		if err != nil {
			t.Fatal(err)
		}
		name, err := deploymentNameOf(ns, p)
		if err != nil || name.String() != c.want || name.Namespace().String() != "ns-a" || name.Dir() != "workspace/"+c.want+"/" {
			t.Errorf("%q: %q %v", c.product, name.String(), err)
		}
	}
	for _, c := range []struct{ product string }{{"x."}, {"x-"}, {"x "}, {"x..y"}, {"x. y"}, {"x.-y"}, {"x-.y"}} {
		p, _ := parseProductName(c.product)
		if _, err := deploymentNameOf(ns, p); ruleOfPin(err) != RuleName {
			t.Errorf("%q: rule %q, want NAME", c.product, ruleOfPin(err))
		}
	}
}

func TestTheEcrNameIsAtMost63(t *testing.T) {
	ns, _ := ParseNamespace("ns-a")
	for _, c := range []struct {
		n    int
		want bool
	}{{51, true}, {52, true}, {53, false}, {54, false}} {
		p, _ := parseProductName(strings.Repeat("p", c.n))
		name, err := deploymentNameOf(ns, p)
		if err != nil {
			t.Fatalf("%d: %v", c.n, err)
		}
		ecr, ecrErr := name.EcrSecretName()
		if (ecrErr == nil) != c.want || (c.want && ecr != "ecr-ns-a---"+strings.Repeat("p", c.n)) || (!c.want && (ecr != "" || ruleOfPin(ecrErr) != RuleName)) {
			t.Errorf("%d: %q %v", c.n, ecr, ecrErr)
		}
	}
}

func TestEveryByteAtEveryPositionOfAChartAddress(t *testing.T) {
	accepts := func(s string) bool { _, err := parseChartAddress(s, false); return err == nil }
	alnum := pinLower + pinUpper + pinDigit
	pinEveryByte(t, "CHART_ADDRESS", accepts, []pinForm{
		{"first of the host", func(s string) string { return s + "eg.example.com/charts/shop" }, alnum},
		{"inside a host label", func(s string) string { return "re" + s + "g.example.com/charts/shop" }, alnum + "-./"},
		{"last of a host label", func(s string) string { return "reg" + s + ".example.com/charts/shop" }, alnum + "/"},
		{"last of the host", func(s string) string { return "reg.example" + s + "/charts/shop" }, alnum},
		{"in the port", func(s string) string { return "reg.example.com:5" + s + "0/charts/shop" }, pinDigit + "/"},
		{"inside a path part", func(s string) string { return "reg.example.com/ch" + s + "arts/shop" }, alnum + "._-/"},
		{"first of the chart part", func(s string) string { return "reg.example.com/charts/" + s + "hop" }, alnum},
		{"last of the chart part", func(s string) string { return "reg.example.com/charts/sho" + s }, alnum},
	})
	pinNoUnicode(t, "CHART_ADDRESS", accepts, func(u string) string { return "reg.example.com/ch" + u + "arts/shop" })
	pinNoUnicode(t, "CHART_ADDRESS host", accepts, func(u string) string { return "reg" + u + ".example.com/charts/shop" })
}

func TestTheShapesOfAChartAddress(t *testing.T) {
	good := []string{"oci://r.example.com/a", "http://r.example.com/a/b", "https://r.example.com/a/b", "r.example.com:65535/a/b",
		"r.example.com:50000/a/b", "r.example.com:1/a", "localhost/shop", "10.0.0.1:5000/charts/shop", "r.example.com/a.b/c_d/e-f/g", "A.B.COM/Charts/Shop",
		"r.example.com/a/b..c", "r.example.com/..a/shop", "r.example.com/.a/shop", "a-b.c-d.example.com/shop", "a--b.example.com/x"}
	for _, a := range good {
		if _, err := parseChartAddress(a, false); err != nil {
			t.Errorf("%q: %v", a, err)
		}
	}
	bad := []string{"ftp://r.example.com/a", "file://r.example.com/a", "s3://r.example.com/a", "OCI://r.example.com/a", "oci:/r.example.com/a",
		"oci//r.example.com/a", "user:secret@r.example.com/a/b", "r.example.com:123456/a/b", "r.example.com:/a/b", "r.example.com:a/b",
		"r.example.com:5000:5000/a/b", "r..example.com/a/b", ".r.example.com/a/b", "r.example.com./a/b", "-r.example.com/a/b", "r-.example.com/a/b",
		"r_x.example.com/a/b", "r.example.com/a/./b", "r.example.com/a/../b", "r.example.com/./a/b", "r.example.com/a/b/.", "r.example.com/a/b/..",
		"r.example.com/a/b/", "r.example.com/a//b", "r.example.com", "r.example.com/", "/a/b", "https://", "oci://r.example.com", "r.example.com/a/b\n",
		"\nr.example.com/a/b", "r.example.com/a/b c", "r.example.com/a/b%20", "r.example.com/a?x=1", "r.example.com/a#x", "r.example.com/a+b", "r.example.com/~a",
		"r.example.com/a/b.tgz", "r.example.com/a/last_version", "", "a"}
	for _, a := range bad {
		if _, err := parseChartAddress(a, false); err == nil {
			t.Errorf("%q is accepted", a)
		}
	}
	for _, c := range []struct {
		a    string
		want Rule
	}{{"r.example.com/a/b.tgz", RuleChartPart}, {"r.example.com/a/reposecret.yaml", RuleChartPart}, {"r.example.com/a/b/..", RuleChartAddress},
		{"r.example.com/a/b/.", RuleChartAddress}, {"r.example.com/a/b/", RuleChartAddress}, {"x y", RuleChartAddress}} {
		if _, err := parseChartAddress(c.a, true); ruleOfPin(err) != c.want {
			t.Errorf("%q: rule %q, want %q", c.a, ruleOfPin(err), c.want)
		}
	}
	if _, err := parseChartAddress("r.example.com/a/Shop", true); ruleOfPin(err) != RuleChartPart {
		t.Errorf("a capital in a release name: %v", err)
	}
	if _, err := parseChartAddress("r.example.com/a/Shop", false); err != nil {
		t.Errorf("a capital with Argo: %v", err)
	}
	// 512 and 513, and the same length through a long host.
	if _, err := parseChartAddress("r.example.com/"+strings.Repeat("a", 493)+"/shop", false); err != nil {
		t.Errorf("512: %v", err)
	}
	if _, err := parseChartAddress("r.example.com/"+strings.Repeat("a", 494)+"/shop", false); ruleOfPin(err) != RuleChartAddress {
		t.Errorf("513: %v", err)
	}
}

func TestEveryByteAtEveryPositionOfAChartPart(t *testing.T) {
	alnum := pinLower + pinUpper + pinDigit
	for _, standalone := range []bool{false, true} {
		set, mid := alnum, alnum+"._-"
		if standalone {
			set, mid = pinLower+pinDigit, pinLower+pinDigit+"-."
		}
		accepts := func(s string) bool { _, err := parseChartPart(s, standalone); return err == nil }
		pinEveryByte(t, "CHART_PART", accepts, []pinForm{
			{"alone", func(s string) string { return s }, set},
			{"first", func(s string) string { return s + "hop" }, set},
			{"inside", func(s string) string { return "sh" + s + "op" }, mid},
			{"last", func(s string) string { return "sho" + s }, set},
		})
		pinNoUnicode(t, "CHART_PART", accepts, func(u string) string { return "sh" + u + "op" })
	}
	for _, p := range []string{"shop.tgz", ".tgz", "a.tgz", "a.b.tgz"} {
		if _, err := parseChartPart(p, false); ruleOfPin(err) != RuleChartPart {
			t.Errorf("%q: %v", p, err)
		}
	}
	for _, p := range []string{"shoptgz", "tgz", "a.tgz.b", "shop.tar", "a.tg"} {
		if _, err := parseChartPart(p, false); err != nil {
			t.Errorf("%q: %v", p, err)
		}
	}
	for _, reserved := range []string{"last_version", "recorded-deployed-data.json", "work-values.yaml", "values-diff.yaml", "values-diff-prev.yaml",
		"install-values.yaml", "reposecret.yaml", "ecrreposecret.yaml", "argo-app.yaml"} {
		for _, standalone := range []bool{false, true} {
			if _, err := parseChartPart(reserved, standalone); ruleOfPin(err) != RuleChartPart {
				t.Errorf("%q standalone %v: %v", reserved, standalone, err)
			}
		}
		if _, err := parseChartPart(reserved+"x", false); err != nil {
			t.Errorf("%q: %v", reserved+"x", err)
		}
	}
	for _, p := range []string{"a", "a.b.c", "a..b", "a-b", "a_b", "A", "0"} {
		if _, err := parseChartPart(p, false); err != nil {
			t.Errorf("Argo %q: %v", p, err)
		}
	}
	for _, c := range []struct {
		p    string
		want bool
	}{{"a", true}, {"a.b.c", true}, {"a..b", false}, {"a-b", true}, {"a_b", false}, {"A", false}, {"0", true}, {"a.-b", false}, {"a-.b", false}} {
		if _, err := parseChartPart(c.p, true); (err == nil) != c.want {
			t.Errorf("standalone %q: accepted %v", c.p, err == nil)
		}
	}
}

func TestEveryByteAtEveryPositionOfAVersion(t *testing.T) {
	accepts := func(s string) bool { _, err := parseVersion(s); return err == nil }
	alnum := pinLower + pinUpper + pinDigit
	pinEveryByte(t, "VERSION", accepts, []pinForm{
		{"alone", func(s string) string { return s }, alnum},
		{"first", func(s string) string { return s + "1" }, alnum},
		{"later", func(s string) string { return "1" + s }, alnum + "._+-"},
		{"inside", func(s string) string { return "1" + s + "1" }, alnum + "._+-"},
	})
	pinNoUnicode(t, "VERSION", accepts, func(u string) string { return "1" + u + "1" })
	for _, v := range []string{"1", "a", "1.0.0-rc.1", "1.2.3_x", "v1.2.3+build.5", "1--", strings.Repeat("a", 127), strings.Repeat("a", 128)} {
		if got, err := parseVersion(v); err != nil || got.String() != v {
			t.Errorf("%q: %v", v, err)
		}
	}
	for _, v := range []string{"", "1.0.0\n", "1 0", strings.Repeat("a", 129), strings.Repeat("a", 500)} {
		if _, err := parseVersion(v); ruleOfPin(err) != RuleVersion {
			t.Errorf("%q: %v", v, err)
		}
	}
}

func TestEveryByteOfADigestValue(t *testing.T) {
	hex := pinDigit + "abcdefABCDEF"
	pinEveryByte(t, "DIGEST", func(s string) bool { _, err := parseDigest("SHA-256", s); return err == nil }, []pinForm{
		{"first", func(s string) string { return s + "a" }, hex},
		{"last", func(s string) string { return "a" + s }, hex},
		{"inside", func(s string) string { return "a" + s + "a" }, hex},
	})
	pinNoUnicode(t, "DIGEST", func(s string) bool { _, err := parseDigest("SHA-256", s); return err == nil }, func(u string) string { return "a" + u + "a" })
	for _, alg := range []string{"SHA3-256", "sha-3", "SHA 256", "SHA--256x", "", "md", "sha256 ", "BLAKE2b"} {
		if _, err := parseDigest(alg, "abc"); ruleOfPin(err) != RuleDigest {
			t.Errorf("algorithm %q: %v", alg, err)
		}
	}
	for _, alg := range []string{"md5", "MD5", "Md5", "sha1", "SHA-1", "sha-1", "SHA1", "sha256", "SHA-256", "Sha-256", "sha384", "SHA-384", "sha512", "SHA-512"} {
		d, err := parseDigest(alg, "aB09")
		if err != nil || d.IsZero() || d.Hex() != "aB09" || d.exportSpelling() != alg {
			t.Errorf("algorithm %q: %v", alg, err)
		}
	}
	for _, c := range []struct{ alg, want string }{{"MD5", "md5"}, {"SHA-1", "sha1"}, {"SHA-256", "sha256"}, {"SHA-384", "sha384"}, {"SHA-512", "sha512"}, {"sha-512", "sha512"}} {
		if d, _ := parseDigest(c.alg, "ab"); d.Algorithm() != c.want || d.String() != c.want+":ab" {
			t.Errorf("%q: %q %q", c.alg, d.Algorithm(), d.String())
		}
	}
	for _, n := range []int{1, 127, 128} {
		if _, err := parseDigest("MD5", strings.Repeat("f", n)); err != nil {
			t.Errorf("%d characters: %v", n, err)
		}
	}
	for _, n := range []int{129, 130, 1000} {
		if _, err := parseDigest("MD5", strings.Repeat("f", n)); ruleOfPin(err) != RuleDigest {
			t.Errorf("%d characters: %v", n, err)
		}
	}
	// No value is no digest, in whatever spelling the export wrote; the record keeps the spelling.
	for _, c := range []struct{ alg, spelling string }{{"MD5", "MD5"}, {"SHA-1", "SHA-1"}, {"weird", "weird"}, {"", "SHA-256"}} {
		d, err := parseDigest(c.alg, "")
		if err != nil || !d.IsZero() || d.String() != "" || d.Hex() != "" || d.Algorithm() != "" || d.exportSpelling() != c.spelling {
			t.Errorf("no value, %q: %v %q", c.alg, err, d.exportSpelling())
		}
	}
}
