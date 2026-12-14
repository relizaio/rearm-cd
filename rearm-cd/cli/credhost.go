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
	"errors"
	"regexp"
	"sync"
)

// The host the registry credentials go to (rule CREDENTIAL_HOST). The hub's
// answer for a digest holds the sealed credentials and, from a hub that knows
// the field, the host of the deliverable it resolved. The agent compares that
// host with the host of the entry's chart address before anything is done with
// the credentials: no Secret is written, no login is made, no pull is run and
// no AWS key is used for a chart whose hosts differ.

// maxNamedHost bounds the text of a named host: a DNS name and a port.
const maxNamedHost = 260

// namedHostRe is the form of a named host: lower case, no scheme, no path,
// the port when the address names one.
var namedHostRe = regexp.MustCompile(`^` + labelExpr + `(\.` + labelExpr + `)*(:[0-9]{1,5})?$`)

// hostKey says what the key registryHost of the answer was.
type hostKey int

const (
	// hostAbsent: the key was not there. An older hub, or an older CLI in the
	// image, was never asked for a host. It is the zero value on purpose.
	hostAbsent hostKey = iota
	// hostNull: the key was there and null. The hub knows the field and names
	// no host.
	hostNull
	// hostText: the key held a text, the empty text included.
	hostText
	// hostOther: the key held a JSON value that is neither a text nor null.
	hostOther
)

// NamedHost is the key registryHost of the hub's answer, read so that absent,
// null, a text and any other JSON value stay apart. A pointer to a text cannot
// do it: it is nil for an absent key and for a null.
type NamedHost struct {
	key  hostKey
	text string
}

// NamedHostText is a key that holds this text.
func NamedHostText(text string) NamedHost { return NamedHost{key: hostText, text: text} }

// NamedHostNull is a key that is present and null.
func NamedHostNull() NamedHost { return NamedHost{key: hostNull} }

// UnmarshalJSON is called only when the key is present, null included.
func (h *NamedHost) UnmarshalJSON(data []byte) error {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	switch v := value.(type) {
	case nil:
		*h = NamedHost{key: hostNull}
	case string:
		*h = NamedHost{key: hostText, text: v}
	default:
		*h = NamedHost{key: hostOther}
	}
	return nil
}

// IsAbsent says the key was not in the answer.
func (h NamedHost) IsAbsent() bool { return h.key == hostAbsent }

// IsNull says the key was in the answer and null.
func (h NamedHost) IsNull() bool { return h.key == hostNull }

// Text is the text under the key, and whether the key held a text.
func (h NamedHost) Text() (string, bool) { return h.text, h.key == hostText }

// typeHoldsCredentials says whether an answer of this type carries credentials.
func typeHoldsCredentials(t string) bool { return t == "CREDS" || t == "ECR" }

var (
	namedHostMu      sync.Mutex
	withoutNamedHost int
)

// ResetNamedHostCount empties the count of the pass. The controller calls it
// at the top of every pass.
func ResetNamedHostCount() {
	namedHostMu.Lock()
	withoutNamedHost = 0
	namedHostMu.Unlock()
}

func countWithoutNamedHost() int {
	namedHostMu.Lock()
	defer namedHostMu.Unlock()
	return withoutNamedHost
}

// CheckCredentialHost compares the host the hub names for the credentials of
// a deliverable with the host of the entry's chart address. The order is:
//  1. a type other than CREDS and ECR: nil, whatever the key holds;
//  2. the key absent (an older hub or CLI): counted for the summary line of
//     the pass, nil, as before this check;
//  3. the key null (the hub names no host): refused, CREDENTIAL_NO_HOST;
//  4. a text of the stated form, equal to the host of the address: nil;
//  5. anything else (another text, a malformed text, the empty text, another
//     JSON value): refused, CREDENTIAL_HOST.
//
// A default port is not added or removed: registry.example.com and
// registry.example.com:443 differ.
func CheckCredentialHost(address ChartAddress, auth ComponentAuth) error {
	if !typeHoldsCredentials(auth.Type) {
		return nil
	}
	if auth.RegistryHost.IsAbsent() {
		namedHostMu.Lock()
		withoutNamedHost++
		namedHostMu.Unlock()
		return nil
	}
	if auth.RegistryHost.IsNull() {
		return refused(RuleCredentialNoHost)
	}
	named, isText := auth.RegistryHost.Text()
	if !isText || len(named) > maxNamedHost || !namedHostRe.MatchString(named) || named != address.Host() {
		return refused(RuleCredentialHost)
	}
	return nil
}

// ReportCredentialHostRefusal writes the line of a refused chart and buffers
// its report for ReARM: a fixed sentence in the phase SECRETS, with the key
// and the namespace only. The rule is the one the check returned.
func ReportCredentialHostRefusal(name DeploymentName, namespace Namespace, rule Rule) {
	RecordRefusal(name.String(), namespace.String(), PhaseSecrets, []Rule{rule})
	sugar.Warnw("chart refused", "key", name.String(), "namespace", namespace.String(), "rule", string(rule))
}

// RuleOfRefusal is the rule a refusal of CheckCredentialHost names.
func RuleOfRefusal(err error) Rule {
	var ruleErr *RuleError
	if errors.As(err, &ruleErr) {
		return ruleErr.Rule
	}
	return RuleCredentialHost
}
