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

// TPF-366 mutation round 5: the seams of the ask (architecture round 2, D20
// and D23) that the tests of T-5940 to T-5949 left open. Each test names the
// rule it holds; the cluster is the fake cluster of owned_rig_test.go with the
// rule of fact 8 (specRule).

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"
)

// askedAt is the instant in the annotation of the ask of a SealedSecret's
// manifest, or "" when the manifest has none.
func askedAt(t *testing.T, manifest string) string {
	t.Helper()
	var doc struct {
		Spec struct {
			Template struct {
				Metadata struct {
					Annotations map[string]string `json:"annotations"`
				} `json:"metadata"`
			} `json:"template"`
		} `json:"spec"`
	}
	if err := json.Unmarshal([]byte(manifest), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, manifest)
	}
	return doc.Spec.Template.Metadata.Annotations["reliza.io/unseal-requested-at"]
}

const failedStatusMessage = "no key could decrypt secret (password, username)"

// The ask is written only while more than one second of the wait is left: a
// write that could not be followed by one more poll is not made.
func TestTheAskIsMadeOnlyWhileMoreThanOneSecondOfTheWaitIsLeft(t *testing.T) {
	for _, c := range []struct {
		name  string
		limit time.Duration
		asked bool
	}{
		{"(a) half a second", 500 * time.Millisecond, false},
		{"(b) exactly one second", time.Second, false},
		{"(c) one and a half seconds", 1500 * time.Millisecond, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			withObjectState(t)
			origTimeout := commandTimeout
			commandTimeout = func() time.Duration { return c.limit }
			t.Cleanup(func() { commandTimeout = origTimeout })
			_, r, _ := askCluster(t, sealedLive("3", "3", "False", failedStatusMessage))
			FakeWaitClock(t)
			_, _, err := awaitUnsealed(askOwned(t, 3), false)
			if c.asked {
				if err != nil || len(replaces(r)) != 1 {
					t.Fatalf("the wait ended with %v after %d replaces", err, len(replaces(r)))
				}
				return
			}
			wantPhaseError(t, err, PhaseSecrets, "the sealed-secrets controller could not open the sealed secret", failedStatusMessage)
			if n := len(replaces(r)); n != 0 {
				t.Fatalf("%d replaces with no time left to follow them", n)
			}
		})
	}
}

// A SealedSecret that carries no spec of the ask is waited for as before,
// with no ask and no panic, in both states that would ask.
func TestAnObjectWithoutTheSpecOfTheAskIsWaitedForButNeverAsked(t *testing.T) {
	without := map[string]func(*testing.T) ownedObject{
		"no spec": func(t *testing.T) ownedObject {
			owned := askOwned(t, 1)
			owned.spec = nil
			return owned
		},
		"a spec that cannot ask": func(t *testing.T) ownedObject {
			owned := askOwned(t, 1)
			spec := *owned.spec
			spec.requested = nil
			owned.spec = &spec
			return owned
		},
	}
	for name, mk := range without {
		for _, state := range []struct {
			name, synced string
			err          func(*testing.T, error)
		}{
			{"synced after five seconds", "True", func(t *testing.T, err error) {
				wantPhaseError(t, err, PhaseSecrets, "timed out after 60s waiting for the sealed-secrets controller", "")
			}},
			{"failed at once", "False", func(t *testing.T, err error) {
				wantPhaseError(t, err, PhaseSecrets, "the sealed-secrets controller could not open the sealed secret", failedStatusMessage)
			}},
		} {
			t.Run(name+", "+state.name, func(t *testing.T) {
				withObjectState(t)
				_, r, _ := askCluster(t, sealedLive("1", "1", state.synced, failedStatusMessage))
				owned := mk(t)
				FakeWaitClock(t)
				defer func() {
					if p := recover(); p != nil {
						t.Fatalf("the wait panicked: %v", p)
					}
				}()
				_, _, err := awaitUnsealed(owned, false)
				state.err(t, err)
				if n := len(replaces(r)); n != 0 {
					t.Fatalf("%d replaces", n)
				}
			})
		}
	}
}

// The instant of the ask is the agent's clock in UTC and whole seconds,
// whatever the zone and the fraction of the clock.
func TestTheInstantOfTheAskIsUtcInWholeSeconds(t *testing.T) {
	withObjectState(t)
	fc, _, _ := askCluster(t, sealedLive("3", "3", "False", failedStatusMessage))
	FakeWaitClock(t)
	now := time.Date(2023, 11, 14, 22, 13, 20, 987654321, time.FixedZone("east", 5*3600+1800))
	clockNow = func() time.Time { return now }
	waitBeforeRetry = func(d time.Duration) { now = now.Add(d) }
	if _, _, err := awaitUnsealed(askOwned(t, 3), false); err != nil {
		t.Fatalf("the wait failed: %v", err)
	}
	writes := fc.writesOf("replace")
	if len(writes) != 1 || askedAt(t, writes[0].Text) != "2023-11-14T16:43:20Z" {
		t.Fatalf("the replaces %+v", writes)
	}
}

// A Secret that the controller did not make and that stands there from the
// sixth poll on is refused at once: the ask of the fifth second is not made
// while a Secret of the name is there.
func TestAForeignSecretThatAppearsAtTheFifthSecondIsRefusedWithoutAnAsk(t *testing.T) {
	withObjectState(t)
	owned := askOwned(t, 1)
	reads := 0
	r := record(t, func(c command, _ int) (runResult, error) {
		switch {
		case c.args[0] == "get" && c.args[1] == sealedRes:
			return runResult{Stdout: sealedLive("1", "1", "True", "")}, nil
		case c.args[0] == "get" && c.args[1] == secretRes:
			reads++
			if reads <= 5 {
				return runResult{}, nil
			}
			return runResult{Stdout: secretOwnedBy("", b64("u"), b64("p"))}, nil
		}
		return failWith("", "not expected")
	})
	FakeWaitClock(t)
	_, _, err := awaitUnsealed(owned, false)
	var refusal *ObjectRefusal
	if !errors.As(err, &refusal) || refusal.Rule != RuleSecretNotOwn || refusal.Kind != kindSecret {
		t.Fatalf("the error %#v", err)
	}
	if n := len(replaces(r)); n != 0 || len(r.cmds) != 12 {
		t.Fatalf("%d replaces in %d commands: %v", n, len(r.cmds), r.lists())
	}
}

// The plain Secret of the ECR path that the record names stands in the way
// of a failed status: it is a failure that names the hand step, with no ask
// and no write.
func TestThePlainSecretOfTheEcrPathInTheWayIsNotAskedAbout(t *testing.T) {
	withObjectState(t)
	writeRecordText(t, goldenDir, `{"version":1,"objects":[`+
		`{"kind":"SECRET","namespace":"rearm-cd","name":"ns-a---shop","uid":"33333333-3333-4333-8333-333333333333","origin":"CREATED","at":"x"}]}`)
	r := unsealCluster(t, secretOwnedBy("", b64("AWS"), b64("token")), sealedAt("1", "1", "False"))
	FakeWaitClock(t)
	_, _, err := awaitUnsealed(askOwned(t, 1), true)
	wantPhaseError(t, err, PhaseSecrets, "a Secret that rearm-cd wrote for an ECR registry stands in the way, delete it once", "")
	for _, c := range r.cmds {
		if c.Args[0] != "get" {
			t.Fatalf("a command other than a read: %v", c)
		}
	}
}

// A SealedSecret that the agent created in this pass can be asked again as
// well: the controller failed on a Secret that was removed after the create.
func TestACreatedSealedSecretIsAskedAtOnceWhenTheSecretInTheWayIsGone(t *testing.T) {
	withObjectState(t)
	if err := os.MkdirAll(goldenDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fc := newFakeCluster(t)
	fc.specRule = true
	fc.put(secretRes, "rearm-cd", "ns-a---shop", secretOwnedBy("", b64("u"), b64("p")))
	created, removed := false, false
	r := recordCluster(t, fc, func(c command, _ int) (runResult, error) {
		if c.args[0] == "create" {
			created = true
		}
		if c.args[0] == "get" && c.args[1] == secretRes && created && !removed {
			removed = true
			fc.remove(secretRes, "rearm-cd", "ns-a---shop")
		}
		return runResult{}, nil
	})
	FakeWaitClock(t)
	owned, err := ensureObject(repositorySpec())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := awaitUnsealed(owned, false); err != nil {
		t.Fatalf("the wait failed: %v", err)
	}
	if n, c := len(replaces(r)), len(fc.writesOf("create")); n != 1 || c != 1 {
		t.Fatalf("%d replaces and %d creates", n, c)
	}
}

// The SealedSecret of the ECR key pair is asked again like the repository
// one, with the annotation in its own manifest.
func TestTheEcrSealedSecretIsAskedAgainWithTheAnnotationInItsOwnManifest(t *testing.T) {
	withObjectState(t)
	rd := ecrDeployment()
	fc := newFakeCluster(t)
	fc.specRule = true
	fc.secretOff = true
	recordCluster(t, fc, nil)
	FakeWaitClock(t)
	var calls []tokenCall
	_, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
		GetHelmRepoInfoFromDeployment(rd), markerToken(&calls))
	wantPhaseError(t, err, PhaseSecrets, "timed out after 60s waiting for the sealed-secrets controller", "")
	creates, replaced := fc.writesOf("create"), fc.writesOf("replace")
	if len(creates) != 1 || len(replaced) != 1 || creates[0].Name != "ecr-ns-a---shop" || replaced[0].Name != "ecr-ns-a---shop" {
		t.Fatalf("creates %+v, replaces %+v", creates, replaced)
	}
	if askedAt(t, creates[0].Text) != "" || askedAt(t, replaced[0].Text) != "2023-11-14T22:13:25Z" {
		t.Fatalf("the manifests\n%s\n%s", creates[0].Text, replaced[0].Text)
	}
	if len(calls) != 0 {
		t.Fatalf("the token was asked %d times", len(calls))
	}
}

// In a dry run the ask is shown and not run, and the wait goes on with the
// generation it had.
func TestInADryRunTheAskIsOnlyShownAndTheWaitGoesOnAtTheSameGeneration(t *testing.T) {
	withObjectState(t)
	fc, r, _ := askCluster(t, sealedLive("1", "1", "True", ""))
	FakeWaitClock(t)
	DryRun = true
	t.Cleanup(func() { DryRun = false })
	_, _, err := awaitUnsealed(askOwned(t, 1), false)
	wantPhaseError(t, err, PhaseSecrets, "timed out after 60s waiting for the sealed-secrets controller", "")
	if len(fc.writes) != 0 || len(replaces(r)) != 0 {
		t.Fatalf("writes %+v, replaces %v", fc.writes, replaces(r))
	}
}
