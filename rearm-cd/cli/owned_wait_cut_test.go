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

import (
	"testing"
	"time"
)

// cutCluster (called before FakeWaitClock, as record replaces the wait)
// answers the reads of the SealedSecret with sealed and of the
// Secret with secret ("" is none). A read of kind cut, made with at most a
// second of the wait left, uses up the rest of the wait and more, and fails
// as kubectl killed by its limit does; failAt > 0 fails that SealedSecret
// read at once, with time left.
func cutCluster(t *testing.T, sealed, secret, cut string, failAt int) {
	t.Helper()
	var start time.Time
	polls := 0
	record(t, func(c command, _ int) (runResult, error) {
		if c.args[0] != "get" {
			return runResult{}, nil
		}
		if start.IsZero() {
			start = clockNow()
		}
		if c.args[1] == sealedRes {
			polls++
		}
		if c.args[1] == cut && clockNow().Sub(start) >= unsealWaitLimit-time.Second {
			waitBeforeRetry(2 * time.Second)
			return failWith("", "command timed out after 64.643695ms running tools/kubectl; process group killed")
		}
		if failAt > 0 && c.args[1] == sealedRes && polls == failAt {
			return failWith("", "Error from server (Forbidden): sealedsecrets.bitnami.com is forbidden")
		}
		switch c.args[1] {
		case sealedRes:
			return runResult{Stdout: sealed}, nil
		case secretRes:
			if secret != "" {
				return runResult{Stdout: secret}, nil
			}
		}
		return runResult{}, nil
	})
}

func TestAReadCutByTheEndOfTheWaitIsTheTimeout(t *testing.T) {
	t.Run("(a) the SealedSecret's read is cut, the last whole poll saw the status behind", func(t *testing.T) {
		withObjectState(t)
		cutCluster(t, sealedAt("44", "41", "True"), "", sealedRes, 0)
		FakeWaitClock(t)
		logs := observeLog(t)
		_, _, err := awaitUnsealed(askOwned(t, 44), false)
		wantPhaseError(t, err, PhaseSecrets, "timed out after 60s waiting for the sealed-secrets controller", "")
		lines := logs.FilterMessage("sealed-secrets controller status stayed behind").All()
		if len(lines) != 1 || lines[0].Level.String() != "warn" {
			t.Fatalf("the lines %v", logs.All())
		}
		if got := lines[0].ContextMap(); got["generation"] != int64(44) || got["observedGeneration"] != int64(41) {
			t.Fatalf("the fields %v", got)
		}
	})
	t.Run("(b) the Secret's read is cut, the status current: no warning", func(t *testing.T) {
		withObjectState(t)
		owned := ownedSealed
		owned.generation = 44
		cutCluster(t, sealedAt("44", "44", "True"), "", secretRes, 0)
		FakeWaitClock(t)
		logs := observeLog(t)
		_, _, err := awaitUnsealed(owned, false)
		wantPhaseError(t, err, PhaseSecrets, "timed out after 60s waiting for the sealed-secrets controller", "")
		if n := logs.FilterMessage("sealed-secrets controller status stayed behind").Len(); n != 0 {
			t.Fatalf("%d warnings", n)
		}
	})
	t.Run("(c) a read that fails with time left is the read's error", func(t *testing.T) {
		withObjectState(t)
		cutCluster(t, sealedAt("44", "41", "True"), "", "never", 3)
		FakeWaitClock(t)
		_, _, err := awaitUnsealed(askOwned(t, 44), false)
		wantPhaseError(t, err, PhaseSecrets, "the SealedSecret could not be read", "Error from server (Forbidden): sealedsecrets.bitnami.com is forbidden")
	})
}
