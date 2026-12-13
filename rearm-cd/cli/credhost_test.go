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

func hostPtr(s string) *string { return &s }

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
		err = CheckCredentialHost(addr, ComponentAuth{Type: "CREDS", RegistryHost: hostPtr(c.named)})
		if c.equal && err != nil {
			t.Errorf("%s and %s: %v", c.address, c.named, err)
		}
		var re *RuleError
		if !c.equal && !(errors.As(err, &re) && re.Rule == RuleCredentialHost) {
			t.Errorf("%s and %s: %v", c.address, c.named, err)
		}
	}
}

func TestOnlyAnAnswerWithCredentialsIsComparedAndOnlyAMissingNameIsCounted(t *testing.T) {
	addr, _ := parseChartAddress("registry.example.com/charts/shop", false)
	ResetNamedHostCount()
	for _, c := range []struct {
		auth    ComponentAuth
		refused bool
	}{
		{ComponentAuth{Type: "NOCREDS", RegistryHost: hostPtr("other.example.net")}, false},
		{ComponentAuth{Type: "NOCREDS"}, false},
		// A type that is neither CREDS nor ECR carries no credentials: it is
		// not compared and not counted.
		{ComponentAuth{}, false},
		{ComponentAuth{Type: "OTHER", RegistryHost: hostPtr("other.example.net")}, false},
		{ComponentAuth{Type: "CREDS"}, false},
		{ComponentAuth{Type: "ECR", RegistryHost: hostPtr("")}, false},
		{ComponentAuth{Type: "CREDS", RegistryHost: hostPtr("other.example.net")}, true},
		{ComponentAuth{Type: "ECR", RegistryHost: hostPtr("registry.example.com")}, false},
		{ComponentAuth{Type: "ECR", RegistryHost: hostPtr(" ")}, true},
		{ComponentAuth{Type: "CREDS", RegistryHost: hostPtr("registry.example.com\n")}, true},
	} {
		if err := CheckCredentialHost(addr, c.auth); (err != nil) != c.refused {
			t.Errorf("%+v: %v", c.auth, err)
		}
	}
	if got := countWithoutNamedHost(); got != 2 {
		t.Errorf("counted %d, want 2 (CREDS without a host, ECR with an empty one)", got)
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
		err = CheckCredentialHost(addr, ComponentAuth{Type: "CREDS", RegistryHost: hostPtr(host)})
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
		err := CheckCredentialHost(addr, ComponentAuth{Type: "CREDS", RegistryHost: hostPtr(host)})
		var re *RuleError
		if !(errors.As(err, &re) && re.Rule == RuleCredentialHost) {
			t.Errorf("%q: %v", host, err)
		}
	}
}

// The rule of the host stands last in the order of the reported rules.
func TestTheRuleOfTheHostIsKeptByTheOrderOfRules(t *testing.T) {
	got := sortRules([]Rule{RuleCredentialHost, RuleChartArchive})
	if len(got) != 2 || got[0] != RuleChartArchive || got[1] != RuleCredentialHost {
		t.Errorf("%v", got)
	}
}
