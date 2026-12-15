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

// TPF-366 (TPF-344 architecture round 2, 3.6): the checked wait for the
// sealed-secrets controller and the one read of its Secret. T-4151 to T-4156,
// and the reads of the earlier doors (T-3819, T-4102, T-4103) at their new site.

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// ownedSealed is the agent's own SealedSecret ns-a---shop of uid 1111...
// at generation 1.
var ownedSealed = ownedObject{kind: kindSealedSecret, namespace: "rearm-cd", name: "ns-a---shop", uid: uidAgent, generation: 1, dir: goldenDir}

// sealedAt is the SealedSecret ns-a---shop at a generation with a status.
func sealedAt(generation, observed string, synced string) string {
	status := `,"status":{"observedGeneration":` + observed + `,"conditions":[{"type":"Synced","status":"` + synced + `","message":"no key could decrypt secret (password, username)"}]}`
	if observed == "" {
		status = ""
	}
	return `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","metadata":{"name":"ns-a---shop","namespace":"rearm-cd","uid":"11111111-1111-4111-8111-111111111111","generation":` + generation + `}` + status + `}`
}

// secretOwnedBy is the Secret ns-a---shop with one owner reference and the
// data username and password (base64 already).
func secretOwnedBy(ref, username, password string) string {
	refs := ""
	if ref != "" {
		refs = `,"ownerReferences":[` + ref + `]`
	}
	return `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"ns-a---shop","namespace":"rearm-cd","uid":"33333333-3333-4333-8333-333333333333"` + refs + `},"data":{"username":"` + username + `","password":"` + password + `"}}`
}

const controllerRef = `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","name":"ns-a---shop","uid":"11111111-1111-4111-8111-111111111111","controller":true}`

// unsealCluster is a recorder over a cluster that answers the reads of the
// SealedSecret one after the other from sealed, the last one again after
// them, and the Secret from secret ("" is no Secret).
func unsealCluster(t *testing.T, secret string, sealed ...string) *recorder {
	t.Helper()
	polls := 0
	return record(t, func(c command, _ int) (runResult, error) {
		switch {
		case c.args[0] == "get" && c.args[1] == sealedRes:
			text := sealed[min(polls, len(sealed)-1)]
			polls++
			return runResult{Stdout: text}, nil
		case c.args[0] == "get" && c.args[1] == secretRes:
			if secret == "" {
				return runResult{}, nil
			}
			return runResult{Stdout: secret}, nil
		}
		return runResult{}, nil
	})
}

// T-4151: an owner reference of another uid, one that is not the
// controller's, and one of another kind are refused.
func TestASecretNotControlledByTheAgentsSealedSecretIsRefused(t *testing.T) {
	for name, ref := range map[string]string{
		"another uid":    `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","name":"ns-a---shop","uid":"22222222-2222-4222-8222-222222222222","controller":true}`,
		"not controller": `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","name":"ns-a---shop","uid":"11111111-1111-4111-8111-111111111111","controller":false}`,
		"a Deployment":   `{"apiVersion":"apps/v1","kind":"Deployment","name":"ns-a---shop","uid":"11111111-1111-4111-8111-111111111111","controller":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			withObjectState(t)
			unsealCluster(t, secretOwnedBy(ref, b64("MARKER-03"), b64("MARKER-04")), sealedAt("1", "1", "True"))
			_, _, err := awaitUnsealed(ownedSealed, true)
			var refusal *ObjectRefusal
			if !errors.As(err, &refusal) || refusal.Rule != RuleSecretNotOwn {
				t.Fatalf("the error %#v", err)
			}
		})
	}
}

// T-4152: the status one behind for two polls, then synced: three reads of
// the SealedSecret, one read of the Secret, the login trimmed, the password
// as a Secret.
func TestTheSecretIsReadOnceWhenTheControllerConfirmedTheGeneration(t *testing.T) {
	withObjectState(t)
	t.Cleanup(clearSecretSetsForTest)
	r := unsealCluster(t, secretOwnedBy(controllerRef, b64(" MARKER-03\n"), b64("MARKER-04\n")),
		sealedAt("1", "0", "True"), sealedAt("1", "0", "True"), sealedAt("1", "1", "True"))
	FakeWaitClock(t)
	login, password, err := awaitUnsealed(ownedSealed, true)
	if err != nil || login != "MARKER-03" || password.reveal() != "MARKER-04" {
		t.Fatalf("%q %v", login, err)
	}
	assertCommands(t, r,
		readOf(sealedRes, "rearm-cd", "ns-a---shop"), readOf(sealedRes, "rearm-cd", "ns-a---shop"), readOf(sealedRes, "rearm-cd", "ns-a---shop"),
		readOf(secretRes, "rearm-cd", "ns-a---shop"))
	for _, c := range r.cmds {
		if !c.SecretOut {
			t.Fatalf("a read that is not a secret output: %v", c)
		}
	}
}

// T-4153: Synced False and no Secret: the controller is asked once, at the
// first poll (architecture round 2, D23); it answers the new generation 2
// with Synced False and the same message, and that is a failure with the
// controller's message as the detail, not a refusal; no second replace.
func TestAControllerThatCannotOpenTheSealedSecretIsAFailure(t *testing.T) {
	withObjectState(t)
	r := unsealCluster(t, "", sealedAt("1", "1", "False"), sealedAt("2", "2", "False"))
	r.cluster.put(sealedRes, "rearm-cd", "ns-a---shop", sealedAt("1", "1", "False"))
	r.cluster.controllerOff = true
	logs := observeLog(t)
	_, _, err := awaitUnsealed(askOwned(t, 1), true)
	wantPhaseError(t, err, PhaseSecrets, "the sealed-secrets controller could not open the sealed secret", "no key could decrypt secret (password, username)")
	assertCommands(t, r,
		readOf(sealedRes, "rearm-cd", "ns-a---shop"), readOf(secretRes, "rearm-cd", "ns-a---shop"),
		cmdOf(KubectlApp, "replace", "--filename=workspace/ns-a---shop/reposecret.yaml", "--output=jsonpath={.metadata.uid}/{.metadata.generation}"),
		readOf(sealedRes, "rearm-cd", "ns-a---shop"), readOf(secretRes, "rearm-cd", "ns-a---shop"))
	writes := r.cluster.writesOf("replace")
	if len(writes) != 1 || !strings.Contains(writes[0].Text, `"reliza.io/unseal-requested-at"`) {
		t.Fatalf("the replaces %+v", writes)
	}
	if logs.FilterMessage("sealed secret written again for the controller").Len() != 1 {
		t.Fatalf("the lines %v", logs.All())
	}
}

// T-4154: a controller that writes no status: the Secret is accepted by its
// owner reference, and the line is logged once for two deployments.
func TestAControllerWithoutStatusIsAcceptedByTheOwnerReferenceWithOneLine(t *testing.T) {
	withObjectState(t)
	unsealCluster(t, secretOwnedBy(controllerRef, b64("u"), b64("p")), sealedAt("1", "", ""))
	logs := observeLog(t)
	for i := 0; i < 2; i++ {
		if _, _, err := awaitUnsealed(ownedSealed, true); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(logHolding(logs, "sealed-secrets controller writes no status")); n != 1 {
		t.Fatalf("%d lines", n)
	}
}

// T-4155: a generation higher than the one the write returned is a failure.
func TestAGenerationThatMovedDuringThePassIsAFailure(t *testing.T) {
	withObjectState(t)
	unsealCluster(t, secretOwnedBy(controllerRef, b64("u"), b64("p")), sealedAt("2", "2", "True"))
	_, _, err := awaitUnsealed(ownedSealed, true)
	wantPhaseError(t, err, PhaseSecrets, "the sealed secret was changed by another writer during the pass", "")
}

// T-4156 (and T-4102 at its new site): a status that stays behind: 60 polls,
// then TIMEOUT; each poll's limit is not larger than the time left.
func TestAStatusThatStaysBehindTimesOutAfterSixtyPolls(t *testing.T) {
	withObjectState(t)
	var limits []time.Duration
	r := record(t, func(c command, _ int) (runResult, error) {
		limits = append(limits, c.timeout)
		return runResult{Stdout: sealedAt("1", "0", "True")}, nil
	})
	FakeWaitClock(t)
	_, _, err := awaitUnsealed(ownedSealed, true)
	wantPhaseError(t, err, PhaseSecrets, "timed out after 60s waiting for the sealed-secrets controller", "")
	if got := ClassifyFailure(err.Error()); got != ClassTimeout {
		t.Fatalf("the cause %s", got)
	}
	if len(r.cmds) != 60 {
		t.Fatalf("%d polls", len(r.cmds))
	}
	for i, l := range limits {
		if left := time.Duration(60-i) * time.Second; l > left || l <= 0 {
			t.Fatalf("poll %d had the limit %s with %s left", i, l, left)
		}
	}
}

// The wait is not longer than the limit of a command when that is shorter
// than 60 seconds.
func TestTheWaitForTheControllerIsNeverLongerThanTheCommandLimit(t *testing.T) {
	withObjectState(t)
	origTimeout := commandTimeout
	commandTimeout = func() time.Duration { return 5 * time.Second }
	t.Cleanup(func() { commandTimeout = origTimeout })
	r := unsealCluster(t, "", sealedAt("1", "0", "True"))
	FakeWaitClock(t)
	_, _, err := awaitUnsealed(ownedSealed, true)
	wantPhaseError(t, err, PhaseSecrets, "timed out after 5s waiting for the sealed-secrets controller", "")
	if len(r.cmds) != 5 {
		t.Fatalf("%d polls", len(r.cmds))
	}
}

// The SealedSecret gone, or of another uid, during the wait is refused; a
// read that fails is a failure with kubectl's standard error as detail.
func TestTheSealedSecretGoneOrSwappedDuringTheWaitIsRefusedAndAFailedReadFails(t *testing.T) {
	for name, sealed := range map[string]string{
		"gone":    "",
		"swapped": strings.Replace(sealedAt("1", "1", "True"), uidAgent, uidOther, 1),
	} {
		t.Run(name, func(t *testing.T) {
			withObjectState(t)
			record(t, func(c command, _ int) (runResult, error) { return runResult{Stdout: sealed}, nil })
			_, _, err := awaitUnsealed(ownedSealed, true)
			var refusal *ObjectRefusal
			if !errors.As(err, &refusal) || refusal.Rule != RuleObjectNotOwn || refusal.Kind != kindSealedSecret {
				t.Fatalf("the error %#v", err)
			}
		})
	}
	const forbidden = "Error from server (Forbidden): secrets is forbidden"
	withObjectState(t)
	record(t, func(c command, _ int) (runResult, error) {
		if c.args[1] == secretRes {
			return failWith("", forbidden)
		}
		return runResult{Stdout: sealedAt("1", "1", "True")}, nil
	})
	_, _, err := awaitUnsealed(ownedSealed, true)
	wantPhaseError(t, err, PhaseSecrets, "the Secret could not be read", forbidden)
}

// T-4103 at its new site: a login or a password that is empty or not base64
// is a failure of the phase SECRETS, and no credentials come with it.
func TestAnEmptyOrUnreadableLoginOrPasswordIsAFailure(t *testing.T) {
	for name, row := range map[string]struct{ username, password, message string }{
		"an empty login":          {"", b64("p"), "the Secret holds no login or no password"},
		"an empty password":       {b64("u"), "", "the Secret holds no login or no password"},
		"a blank password":        {b64("u"), b64(" \n"), "the Secret holds no login or no password"},
		"a login not base64":      {"!MARKER-NB", b64("p"), "the repository secret could not be decoded"},
		"a password not base64":   {b64("u"), "!MARKER-NB", "the repository secret could not be decoded"},
		"a password cut in a run": {b64("u"), b64("PW-OK-000001")[:15] + "*", "the repository secret could not be decoded"},
	} {
		t.Run(name, func(t *testing.T) {
			withObjectState(t)
			t.Cleanup(clearSecretSetsForTest)
			logs := observeLog(t)
			unsealCluster(t, secretOwnedBy(controllerRef, row.username, row.password), sealedAt("1", "1", "True"))
			login, password, err := awaitUnsealed(ownedSealed, true)
			wantPhaseError(t, err, PhaseSecrets, row.message, "")
			if login != "" || !password.IsEmpty() {
				t.Fatalf("credentials came with the error: %q", login)
			}
			if len(logHolding(logs, "MARKER-NB")) != 0 {
				t.Fatal("a text of the Secret is on a line")
			}
		})
	}
}

// The login and the password are trimmed of blanks, tabs and line breaks at
// both ends and of no other byte (the cases of TPF-341's read-back, at its new
// site); the login is not registered for masking, the password is.
func TestTheLoginAndThePasswordAreTrimmedAtTheirEndsOnly(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{" \t\r\nMARKER-LOGIN\r\n\t ", "MARKER-LOGIN"},
		{"\n\nMARKER-LOGIN", "MARKER-LOGIN"},
		{"MARKER-LOGIN \n", "MARKER-LOGIN"},
		{"\vMARKER-LOGIN\f", "\vMARKER-LOGIN\f"},
		{"xMARKER-LOGINx", "xMARKER-LOGINx"},
		{"MARKER LOGIN", "MARKER LOGIN"},
		{"\u00a0MARKER-LOGIN\u00a0", "\u00a0MARKER-LOGIN\u00a0"},
	} {
		withObjectState(t)
		clearSecretSetsForTest()
		unsealCluster(t, secretOwnedBy(controllerRef, b64(c.in), b64(" \tMARKER-PW-0001\r\n")), sealedAt("1", "1", "True"))
		login, password, err := awaitUnsealed(ownedSealed, true)
		if err != nil || login != c.want || password.reveal() != "MARKER-PW-0001" {
			t.Fatalf("%q gave %q %q %v", c.in, login, password.reveal(), err)
		}
		if maskValues(c.want) != c.want && c.want != "" && len(c.want) >= minMaskedBytes {
			t.Fatalf("the login %q is registered for masking", c.want)
		}
	}
	clearSecretSetsForTest()
}

// T-4183's unit: without read, a Secret whose data is not base64 is
// accepted and nothing of it is decoded.
func TestWithoutTheReadNothingOfTheSecretIsDecoded(t *testing.T) {
	withObjectState(t)
	unsealCluster(t, secretOwnedBy(controllerRef, "!not base64", "!not base64"), sealedAt("1", "1", "True"))
	login, password, err := awaitUnsealed(ownedSealed, false)
	if err != nil || login != "" || !password.IsEmpty() {
		t.Fatalf("%q %v", login, err)
	}
}
