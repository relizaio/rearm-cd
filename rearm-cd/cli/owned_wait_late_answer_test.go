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

// TPF-366, tester run 5 F-8: a poll whose read is cut by the end of the wait
// (the read got the time that was left, 3.6) ends the wait as the limit does:
// TIMEOUT, with the warning of D21 when the last whole poll saw the status
// behind. A read that fails with time left is still the read's error.

// TPF-366, F-8: only a read that failed once the wait's limit is reached is
// the timeout. What a poll read, however late it was answered, keeps its own
// error.

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const otherSealedSecretRef = `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","name":"ns-a---shop","uid":"22222222-2222-4222-8222-222222222222","controller":true}`

// lateCluster (called before FakeWaitClock, as record replaces the wait)
// answers the reads of the SealedSecret with sealed and of the Secret with
// secret ("" is none). The first read of kind slow takes took, and then
// fails when fails.
func lateCluster(t *testing.T, sealed, secret, slow string, took time.Duration, fails bool) {
	t.Helper()
	done := false
	record(t, func(c command, _ int) (runResult, error) {
		if c.args[0] != "get" {
			return runResult{}, nil
		}
		if c.args[1] == slow && !done {
			done = true
			waitBeforeRetry(took)
			if fails {
				return failWith("", "command timed out after 60s running tools/kubectl; process group killed")
			}
		}
		switch c.args[1] {
		case sealedRes:
			return runResult{Stdout: sealed}, nil
		case secretRes:
			return runResult{Stdout: secret}, nil
		}
		return runResult{}, nil
	})
}

const waitTimedOut = "timed out after 60s waiting for the sealed-secrets controller"

func TestAReadThatFailsAtTheVeryLimitIsTheTimeout(t *testing.T) {
	for name, row := range map[string]struct {
		synced, slow string
		took         time.Duration
	}{
		"the SealedSecret's read ends at the limit":            {"True", sealedRes, unsealWaitLimit},
		"the Secret's read of a failed status, past the limit": {"False", secretRes, unsealWaitLimit + time.Second},
		"the Secret's read of a failed status, at the limit":   {"False", secretRes, unsealWaitLimit},
	} {
		t.Run(name, func(t *testing.T) {
			withObjectState(t)
			lateCluster(t, sealedAt("1", "1", row.synced), "", row.slow, row.took, true)
			FakeWaitClock(t)
			_, _, err := awaitUnsealed(ownedSealed, false)
			wantPhaseError(t, err, PhaseSecrets, waitTimedOut, "")
		})
	}
}

func TestWhatAPollReadPastTheLimitKeepsItsOwnError(t *testing.T) {
	const late = unsealWaitLimit + time.Second
	foreign := secretOwnedBy(otherSealedSecretRef, b64("u"), b64("p"))
	wantRefusal := func(rule Rule, kind objectKind) func(*testing.T, error) {
		return func(t *testing.T, err error) {
			t.Helper()
			var refusal *ObjectRefusal
			if !errors.As(err, &refusal) || refusal.Rule != rule || refusal.Kind != kind {
				t.Fatalf("the error %#v", err)
			}
		}
	}
	wantFailure := func(message, detail string) func(*testing.T, error) {
		return func(t *testing.T, err error) {
			t.Helper()
			wantPhaseError(t, err, PhaseSecrets, message, detail)
		}
	}
	const cannotOpen = "the sealed-secrets controller could not open the sealed secret"
	const condition = "no key could decrypt secret (password, username)"
	for name, row := range map[string]struct {
		sealed, secret, record, slow string
		want                         func(*testing.T, error)
	}{
		"another SealedSecret of the name": {
			sealed: strings.ReplaceAll(sealedAt("1", "1", "True"), uidAgent, "22222222-2222-4222-8222-222222222222"),
			slow:   sealedRes, want: wantRefusal(RuleObjectNotOwn, kindSealedSecret),
		},
		"a foreign Secret under a failed status": {
			sealed: sealedAt("1", "1", "False"), secret: foreign, slow: secretRes,
			want: wantRefusal(RuleSecretNotOwn, kindSecret),
		},
		"the plain Secret of the ECR path in the way": {
			sealed: sealedAt("1", "1", "False"), secret: secretOwnedBy("", b64("AWS"), b64("t")), slow: secretRes,
			record: `{"version":1,"objects":[{"kind":"SECRET","namespace":"rearm-cd","name":"ns-a---shop","uid":"33333333-3333-4333-8333-333333333333","origin":"CREATED","at":"x"}]}`,
			want:   wantFailure("a Secret that rearm-cd wrote for an ECR registry stands in the way, delete it once", ""),
		},
		"the controller's own Secret under a failed status": {
			sealed: sealedAt("1", "1", "False"), secret: secretOwnedBy(controllerRef, b64("u"), b64("p")), slow: secretRes,
			want: wantFailure(cannotOpen, condition),
		},
		"a foreign Secret under a good status": {
			sealed: sealedAt("1", "1", "True"), secret: foreign, slow: secretRes,
			want: wantRefusal(RuleSecretNotOwn, kindSecret),
		},
	} {
		t.Run(name, func(t *testing.T) {
			withObjectState(t)
			if row.record != "" {
				writeRecordText(t, goldenDir, row.record)
			}
			lateCluster(t, row.sealed, row.secret, row.slow, late, false)
			FakeWaitClock(t)
			_, _, err := awaitUnsealed(ownedSealed, false)
			row.want(t, err)
		})
	}
}
