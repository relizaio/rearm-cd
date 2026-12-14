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
	"testing"
)

// A value under registryHost that is no text is never read as an absent key,
// which would let the credentials be used and counted. This one is valid JSON
// that Go cannot decode into a value: the answer may fail as a whole, or be
// refused by the rule of the host, and nothing else.
func TestAHostValueThatCannotBeDecodedIsNeverReadAsAnAbsentKey(t *testing.T) {
	withAgentState(t)
	const answer = `{"deliverableDownloadSecrets":{"login":"l","password":"p","type":"CREDS","registryHost":1e999}}`
	record(t, func(command, int) (runResult, error) { return runResult{Stdout: answer}, nil })
	auth, err := GetComponentAuthByDeliverableDigest(goldenDigest, goldenNs)
	if err != nil {
		if auth != (ComponentAuth{}) {
			t.Errorf("a failed answer holds values: type %q", auth.Type)
		}
		return
	}
	addr, addrErr := parseChartAddress("registry.example.com/charts/shop", false)
	if addrErr != nil {
		t.Fatal(addrErr)
	}
	if auth.RegistryHost.IsAbsent() || CheckCredentialHost(addr, auth) == nil {
		t.Errorf("the credentials may be used: absent %v", auth.RegistryHost.IsAbsent())
	}
}

// A value that is no text never passes, whatever text it carries: the kind of
// the value is looked at, not only its text.
func TestAHostThatIsNoTextIsRefusedWhateverItHolds(t *testing.T) {
	addr, err := parseChartAddress("registry.example.com/charts/shop", false)
	if err != nil {
		t.Fatal(err)
	}
	host := NamedHost{key: hostOther, text: "registry.example.com"}
	err = CheckCredentialHost(addr, ComponentAuth{Type: "CREDS", RegistryHost: host})
	var ruleErr *RuleError
	if !(errors.As(err, &ruleErr) && ruleErr.Rule == RuleCredentialHost) {
		t.Errorf("%v", err)
	}
}

// The fixed sentences of the two host rules are each of one rule alone, and an
// error that names no rule is reported as the first of them.
func TestTheSentenceOfTheNullHostIsOfThatRuleAlone(t *testing.T) {
	const want = "refused by rearm-cd before any command, rules CREDENTIAL_NO_HOST, CHART_ARCHIVE." +
		" The value does not pass the rule of that name in the rearm-cd README." +
		" The deployment is left as it runs and rearm-cd does nothing for this entry," +
		" neither an upgrade nor an uninstall, until the value is corrected on ReARM."
	if got := refusalMessage([]Rule{RuleCredentialNoHost, RuleChartArchive}); got != want {
		t.Errorf("%q", got)
	}
	if got := RuleOfRefusal(errors.New("no rule")); got != RuleCredentialHost {
		t.Errorf("%q", got)
	}
}
