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
// a deliverable with the host of the entry's chart address. It returns nil
// when the credentials may be used: the host is the same text, or the hub
// names none (an older hub or CLI: counted for the summary line of the pass),
// or the answer holds no credentials. A named host that is not of the stated
// form (a blank in it, a scheme, a path) or that differs is refused with rule
// CREDENTIAL_HOST. A default port is not added or removed:
// registry.example.com and registry.example.com:443 differ.
func CheckCredentialHost(address ChartAddress, auth ComponentAuth) error {
	if !typeHoldsCredentials(auth.Type) {
		return nil
	}
	if auth.RegistryHost == nil || *auth.RegistryHost == "" {
		namedHostMu.Lock()
		withoutNamedHost++
		namedHostMu.Unlock()
		return nil
	}
	named := *auth.RegistryHost
	if len(named) > maxNamedHost || !namedHostRe.MatchString(named) || named != address.Host() {
		return refused(RuleCredentialHost)
	}
	return nil
}

// ReportCredentialHostRefusal writes the line of a refused chart and buffers
// its report for ReARM: a fixed sentence in the phase SECRETS, with the key
// and the namespace only.
func ReportCredentialHostRefusal(name DeploymentName, namespace Namespace) {
	RecordRefusal(name.String(), namespace.String(), PhaseSecrets, []Rule{RuleCredentialHost})
	sugar.Warnw("chart refused", "key", name.String(), "namespace", namespace.String(), "rule", string(RuleCredentialHost))
}
