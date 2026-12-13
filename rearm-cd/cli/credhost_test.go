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
	"os"
	"strings"
	"testing"
)

func TestTheHostOfTheEntryAndTheNamedHostAreComparedAsWholeTexts(t *testing.T) {
	for _, c := range []struct {
		address, named string
		equal          bool
	}{
		{"registry.example.com/charts/shop", "registry.example.com", true},
		{"oci://Registry.Example.com/charts/shop", "registry.example.com", true},
		{"https://registry.example.com:8443/shop", "registry.example.com:8443", true},
		{"registry.example.com:443/charts/shop", "registry.example.com", false},
		{"registry.example.com/charts/shop", "registry.example.com:443", false},
		{"registry.example.com.evil.example/x/shop", "registry.example.com", false},
		{"registry.example.com/charts/shop", "registry.example", false},
		{"registry.example.com/charts/shop", "example.com", false},
		{"registry.example.com/charts/shop", "registry.example.com.evil.example", false},
		{"registry.example.com:65535/charts/shop", "registry.example.com:65535", true},
		// A sub domain of the address host is another host, as its parent is.
		{"registry.example.com/charts/shop", "evil.registry.example.com", false},
		// An http address: its default port is neither added nor removed.
		{"http://registry.example.com/charts/shop", "registry.example.com", true},
		{"http://registry.example.com/charts/shop", "registry.example.com:80", false},
		{"http://registry.example.com:80/charts/shop", "registry.example.com:80", true},
		{"http://registry.example.com:80/charts/shop", "registry.example.com", false},
		// Ports other than 443 are part of the text too.
		{"registry.example.com:80/charts/shop", "registry.example.com", false},
		{"registry.example.com:5000/charts/shop", "registry.example.com", false},
		{"registry.example.com/charts/shop", "registry.example.com:5000", false},
		{"registry.example.com:8080/charts/shop", "registry.example.com", false},
		// A host of one label, such as a registry service inside a cluster.
		{"localhost:5000/charts/shop", "localhost:5000", true},
		{"registry/charts/shop", "registry", true},
	} {
		addr, err := parseChartAddress(c.address, false)
		if err != nil {
			t.Fatalf("%s: %v", c.address, err)
		}
		err = CheckCredentialHost(addr, ComponentAuth{Type: "CREDS", RegistryHost: NamedHostText(c.named)})
		if c.equal && err != nil {
			t.Errorf("%s and %s: %v", c.address, c.named, err)
		}
		var re *RuleError
		if !c.equal && !(errors.As(err, &re) && re.Rule == RuleCredentialHost) {
			t.Errorf("%s and %s: %v", c.address, c.named, err)
		}
	}
}

func TestOnlyAnAnswerWithCredentialsIsComparedAndOnlyAMissingKeyIsCounted(t *testing.T) {
	addr, _ := parseChartAddress("registry.example.com/charts/shop", false)
	ResetNamedHostCount()
	for _, c := range []struct {
		auth    ComponentAuth
		refused bool
	}{
		{ComponentAuth{Type: "NOCREDS", RegistryHost: NamedHostText("other.example.net")}, false},
		{ComponentAuth{Type: "NOCREDS"}, false},
		// A type that is neither CREDS nor ECR carries no credentials: it is
		// not compared and not counted.
		{ComponentAuth{}, false},
		{ComponentAuth{Type: "OTHER", RegistryHost: NamedHostText("other.example.net")}, false},
		{ComponentAuth{Type: "CREDS"}, false},
		{ComponentAuth{Type: "ECR", RegistryHost: NamedHostText("")}, true},
		{ComponentAuth{Type: "ECR", RegistryHost: NamedHostNull()}, true},
		{ComponentAuth{Type: "NOCREDS", RegistryHost: NamedHostNull()}, false},
		{ComponentAuth{Type: "CREDS", RegistryHost: NamedHostText("other.example.net")}, true},
		{ComponentAuth{Type: "ECR", RegistryHost: NamedHostText("registry.example.com")}, false},
		{ComponentAuth{Type: "ECR", RegistryHost: NamedHostText(" ")}, true},
		{ComponentAuth{Type: "CREDS", RegistryHost: NamedHostText("registry.example.com\n")}, true},
	} {
		if err := CheckCredentialHost(addr, c.auth); (err != nil) != c.refused {
			t.Errorf("%+v: %v", c.auth, err)
		}
	}
	if got := countWithoutNamedHost(); got != 1 {
		t.Errorf("counted %d, want 1 (CREDS without the key; a null and an empty text are refused, not counted)", got)
	}
	ResetNamedHostCount()
	if got := countWithoutNamedHost(); got != 0 {
		t.Errorf("not reset: %d", got)
	}
}

func TestTheRefusalOfAHostHasOneFixedSentenceWithNoColonAndNoEquals(t *testing.T) {
	m := refusalMessage([]Rule{RuleCredentialHost})
	if len(m) > 400 {
		t.Errorf("%d characters", len(m))
	}
	for _, bad := range []rune{':', '='} {
		for _, r := range m {
			if r == bad {
				t.Errorf("the sentence holds %q", bad)
			}
		}
	}
}

func TestANamedHostOfAtMostTwoHundredAndSixtyCharactersIsAccepted(t *testing.T) {
	const suffix = ".example.com"
	for length, refused := range map[int]bool{260: false, 261: true} {
		host := strings.Repeat("a", length-len(suffix)) + suffix
		addr, err := parseChartAddress(host+"/charts/shop", false)
		if err != nil {
			t.Fatalf("%d: %v", length, err)
		}
		err = CheckCredentialHost(addr, ComponentAuth{Type: "CREDS", RegistryHost: NamedHostText(host)})
		if (err != nil) != refused {
			t.Errorf("a host of %d characters: %v", length, err)
		}
	}
}

// The form of a named host is a check of its own: it refuses a malformed name
// even when the address, here one that never passed rule CHART_ADDRESS, has the
// same text as its host.
func TestAMalformedNamedHostIsRefusedByItsFormAlone(t *testing.T) {
	for _, host := range []string{"registry example.com", "registry.example.com extra"} {
		addr := ChartAddress{text: host + "/charts/shop"}
		err := CheckCredentialHost(addr, ComponentAuth{Type: "CREDS", RegistryHost: NamedHostText(host)})
		var re *RuleError
		if !(errors.As(err, &re) && re.Rule == RuleCredentialHost) {
			t.Errorf("%q: %v", host, err)
		}
	}
}

// The rules of the host stand last in the order of the reported rules, the
// rule of the null name after the rule of the other host.
func TestTheRuleOfTheHostIsKeptByTheOrderOfRules(t *testing.T) {
	got := sortRules([]Rule{RuleCredentialNoHost, RuleCredentialHost, RuleChartArchive})
	if len(got) != 3 || got[0] != RuleChartArchive || got[1] != RuleCredentialHost || got[2] != RuleCredentialNoHost {
		t.Errorf("%v", got)
	}
}

// The second sentence is held as the first: its literal text, at most 400
// characters, no colon and no equals sign (the CLI masks both).
func TestTheRefusalOfANullHostHasOneFixedSentenceWithNoColonAndNoEquals(t *testing.T) {
	const want = "refused by rearm-cd before any download, rule CREDENTIAL_NO_HOST." +
		" ReARM answers registry credentials for the digest of this chart and names no registry host for them." +
		" No credentials were sent anywhere. The deployment is left as it runs." +
		" The deliverable that ReARM finds for this digest needs an identifier that starts with its registry host, as in registry.example.com/charts/name."
	m := refusalMessage([]Rule{RuleCredentialNoHost})
	if m != want {
		t.Errorf("the sentence: %q", m)
	}
	if len(m) > 400 || strings.ContainsAny(m, ":=") {
		t.Errorf("%d characters, or a colon or an equals sign: %q", len(m), m)
	}
	if m == refusalMessage([]Rule{RuleCredentialHost}) {
		t.Error("the two rules share a sentence")
	}
}

// The order of the check: the type first, then the key absent, then null, then
// the text. A null is refused with the rule of its own, and neither a null nor
// an empty text is counted as "not named".
func TestACheckRefusesANullHostWithItsOwnRuleAndNeverCountsIt(t *testing.T) {
	addr, _ := parseChartAddress("registry.example.com/charts/shop", false)
	for _, c := range []struct {
		name  string
		auth  ComponentAuth
		rule  Rule
		count int
	}{
		{"creds null", ComponentAuth{Type: "CREDS", RegistryHost: NamedHostNull()}, RuleCredentialNoHost, 0},
		{"ecr null", ComponentAuth{Type: "ECR", RegistryHost: NamedHostNull()}, RuleCredentialNoHost, 0},
		{"creds empty text", ComponentAuth{Type: "CREDS", RegistryHost: NamedHostText("")}, RuleCredentialHost, 0},
		{"creds other value", ComponentAuth{Type: "CREDS", RegistryHost: NamedHost{key: hostOther}}, RuleCredentialHost, 0},
		{"creds absent", ComponentAuth{Type: "CREDS"}, "", 1},
		{"nocreds null", ComponentAuth{Type: "NOCREDS", RegistryHost: NamedHostNull()}, "", 0},
		{"no type null", ComponentAuth{RegistryHost: NamedHostNull()}, "", 0},
		{"no type empty text", ComponentAuth{RegistryHost: NamedHostText("")}, "", 0},
	} {
		ResetNamedHostCount()
		err := CheckCredentialHost(addr, c.auth)
		var re *RuleError
		switch {
		case c.rule == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.rule != "" && !(errors.As(err, &re) && re.Rule == c.rule):
			t.Errorf("%s: %v, want rule %s", c.name, err, c.rule)
		}
		if c.rule != "" && RuleOfRefusal(err) != c.rule {
			t.Errorf("%s: RuleOfRefusal %s", c.name, RuleOfRefusal(err))
		}
		if got := countWithoutNamedHost(); got != c.count {
			t.Errorf("%s: counted %d, want %d", c.name, got, c.count)
		}
	}
}

// The link of the answer: the CLI's literal output is read so that a key that
// is absent, null, a text and the empty text give four different results, and
// none is an error. A value that is no text and not null no longer fails the
// decode either.
func TestTheDecodeOfTheAnswerTellsAnAbsentHostFromANullOne(t *testing.T) {
	const head = `{"deliverableDownloadSecrets":{"login":"l","password":"p","type":"CREDS"`
	for _, c := range []struct {
		name, answer string
		absent, null bool
		text         string
		isText       bool
	}{
		{"absent", head + `}}`, true, false, "", false},
		{"null", head + `,"registryHost":null}}`, false, true, "", false},
		{"text", head + `,"registryHost":"registry.example.com"}}`, false, false, "registry.example.com", true},
		{"empty text", head + `,"registryHost":""}}`, false, false, "", true},
		{"number", head + `,"registryHost":5000}}`, false, false, "", false},
		{"object", head + `,"registryHost":{"a":1}}}`, false, false, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			withAgentState(t)
			record(t, func(command, int) (runResult, error) { return runResult{Stdout: c.answer}, nil })
			auth, err := GetComponentAuthByDeliverableDigest(goldenDigest, goldenNs)
			if err != nil || auth.Login != "l" || auth.Password != "p" || auth.Type != "CREDS" {
				t.Fatalf("%v %+v", err, auth)
			}
			text, isText := auth.RegistryHost.Text()
			if auth.RegistryHost.IsAbsent() != c.absent || auth.RegistryHost.IsNull() != c.null || text != c.text || isText != c.isText {
				t.Errorf("absent %v null %v text %q isText %v", auth.RegistryHost.IsAbsent(), auth.RegistryHost.IsNull(), text, isText)
			}
		})
	}
}

// The README says what the two rules do and what the count means. It is not in
// the build context of the image, where the test is skipped.
func TestTheReadmeNamesTheTwoRulesOfTheHostAndTheOnlyCountedCase(t *testing.T) {
	data, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Skip("no README in this build context")
	}
	text := string(data)
	for _, want := range []string{
		"`CREDENTIAL_HOST`", "`CREDENTIAL_NO_HOST`", "credentialsWithoutNamedHost",
		"Only an answer without the key `registryHost`",
		"The empty text is not of the form.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the README lacks %q", want)
		}
	}
	if strings.Contains(text, "names no host, the agent behaves as before") {
		t.Error("the README still says a null name goes on as before")
	}
}
