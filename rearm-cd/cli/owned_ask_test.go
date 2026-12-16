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

// TPF-366 (architecture round 2, 3.6.3 and 3.6.4): the agent asks the
// sealed-secrets controller once more per wait when the Secret of its own
// SealedSecret is missing, and names a status that stayed behind at the end
// of a wait. T-5940 to T-5944, T-5946, T-5947 and T-5949. The cluster is the
// fake cluster of owned_rig_test.go with the rule of fact 8 (specRule): a
// replace with an equal spec keeps the generation, and the controller acts
// only on a create or a change of spec.

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The instants of the test clock (FakeWaitClock starts at 1700000000): the
// first poll, and five seconds into the wait.
const (
	askAtFirstPoll = "2023-11-14T22:13:20Z"
	askAtFive      = "2023-11-14T22:13:25Z"
)

// askManifestOf is the manifest of the SealedSecret ns-a---shop without
// credentials as the agent writes it with the uid 1111..., written out, with
// the annotation of the ask in its template when requestedAt is not empty.
func askManifestOf(requestedAt string) string {
	ask := ""
	if requestedAt != "" {
		ask = `,"reliza.io/unseal-requested-at":"` + requestedAt + `"`
	}
	return `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret",` +
		`"metadata":{"name":"ns-a---shop","namespace":"rearm-cd","uid":"11111111-1111-4111-8111-111111111111",` +
		`"annotations":{"reliza.io/agent-namespace":"rearm-cd","sealedsecrets.bitnami.com/namespace-wide":"true"},` +
		`"labels":{"reliza.io/name":"ns-a---shop","reliza.io/type":"cdresource"}},` +
		`"spec":{"encryptedData":{},"template":{` +
		`"data":{"url":"registry.example.com/charts","name":"ns-a---shop","type":"helm","enableOCI":"true"},` +
		`"metadata":{"annotations":{"reliza.io/agent-namespace":"rearm-cd"` + ask + `},` +
		`"labels":{"argocd.argoproj.io/secret-type":"repository","reliza.io/name":"ns-a---shop","reliza.io/type":"cdresource"}}}}}`
}

// decodedText is a JSON text as plain maps.
func decodedText(t *testing.T, text string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, text)
	}
	return m
}

// askSpec is the SealedSecret ns-a---shop without credentials as the NOCREDS
// path makes it the agent's own.
func askSpec(t *testing.T) objectSpec {
	t.Helper()
	if err := os.MkdirAll(goldenDir, 0700); err != nil {
		t.Fatal(err)
	}
	rd := goldenDeployment()
	path := goldenDir + RepositorySecretManifest
	return sealedSecretObject(rd, goldenName, path, func(uid, requestedAt string) error {
		return WriteRepositorySecret(path, rd, ComponentAuth{Type: "NOCREDS"}, SecretsNamespace, GetHelmRepoInfoFromDeployment(rd), uid, requestedAt)
	})
}

// askOwned is the agent's own SealedSecret ns-a---shop at a generation, with
// the spec it was written by, so that the wait can ask.
func askOwned(t *testing.T, generation int64) ownedObject {
	t.Helper()
	spec := askSpec(t)
	owned := ownedSealed
	owned.generation = generation
	owned.spec = &spec
	return owned
}

// sealedLive is the SealedSecret ns-a---shop of uid 1111... in the cluster at
// a generation, with the normal manifest's spec, and a status of observed
// and synced with message ("" observed is no status).
func sealedLive(generation, observed, synced, message string) string {
	status := ""
	if observed != "" {
		status = `,"status":{"observedGeneration":` + observed + `,"conditions":[{"type":"Synced","status":"` + synced + `","message":"` + message + `"}]}`
	}
	m := askManifestOf("")
	m = strings.Replace(m, `"uid":"11111111-1111-4111-8111-111111111111",`, `"uid":"11111111-1111-4111-8111-111111111111","generation":`+generation+`,`, 1)
	return strings.TrimSuffix(m, "}") + status + "}"
}

// askCluster is a fake cluster with the rule of fact 8, the SealedSecret in
// it, and the record of the SealedSecret; it returns the cluster, the
// recorder and the record's bytes.
func askCluster(t *testing.T, sealed string) (*fakeCluster, *recorder, []byte) {
	t.Helper()
	fc := newFakeCluster(t)
	fc.specRule = true
	fc.put(sealedRes, "rearm-cd", "ns-a---shop", sealed)
	writeRecordText(t, goldenDir, `{"version":1,"objects":[{"kind":"SEALED_SECRET","namespace":"rearm-cd","name":"ns-a---shop","uid":"11111111-1111-4111-8111-111111111111","origin":"CREATED","at":"2026-12-10T03:00:00Z"}]}`)
	before, err := os.ReadFile(goldenDir + objectsFile)
	if err != nil {
		t.Fatal(err)
	}
	r := recordCluster(t, fc, nil)
	return fc, r, before
}

// recordUnchanged says that the record file has the bytes it had.
func recordUnchanged(t *testing.T, before []byte) {
	t.Helper()
	after, err := os.ReadFile(goldenDir + objectsFile)
	if err != nil || string(after) != string(before) {
		t.Fatalf("the record changed:\n%s\n%s", before, after)
	}
}

// noRemovalOrCreate says that no command deletes, creates or forces.
func noRemovalOrCreate(t *testing.T, r *recorder) {
	t.Helper()
	for _, c := range r.cmds {
		joined := strings.Join(c.Args, " ")
		if c.Args[0] == "delete" || c.Args[0] == "create" || strings.Contains(joined, "--force") {
			t.Fatalf("a command that deletes, creates or forces: %v", c)
		}
	}
}

// replaces are the recorded replaces.
func replaces(r *recorder) []rec {
	var out []rec
	for _, c := range r.cmds {
		if c.Args[0] == "replace" {
			out = append(out, c)
		}
	}
	return out
}

// T-5940: an unchanged SealedSecret, synced at its generation, with no Secret:
// nothing is written for five seconds, then one replace with the annotation
// and the recorded uid; the answer's generation is taken, the Secret the
// controller then makes is accepted, one line names the ask, and the record
// is unchanged.
func TestTheControllerIsAskedOnceMoreWhenTheSecretOfAnUnchangedSealedSecretIsMissing(t *testing.T) {
	withObjectState(t)
	fc, r, before := askCluster(t, sealedLive("1", "1", "True", ""))
	FakeWaitClock(t)
	logs := observeLog(t)
	_, _, err := awaitUnsealed(askOwned(t, 1), false)
	if err != nil {
		t.Fatalf("the wait failed: %v", err)
	}
	var want []rec
	for i := 0; i < 6; i++ {
		want = append(want, readOf(sealedRes, "rearm-cd", "ns-a---shop"), readOf(secretRes, "rearm-cd", "ns-a---shop"))
	}
	want = append(want,
		cmdOf(KubectlApp, "replace", "--filename=workspace/ns-a---shop/reposecret.yaml", "--output=jsonpath={.metadata.uid}/{.metadata.generation}"),
		readOf(sealedRes, "rearm-cd", "ns-a---shop"), readOf(secretRes, "rearm-cd", "ns-a---shop"))
	assertCommands(t, r, want...)
	writes := fc.writesOf("replace")
	if len(writes) != 1 || !reflect.DeepEqual(writes[0].Manifest, decodedText(t, askManifestOf(askAtFive))) {
		t.Fatalf("the replace %+v", writes)
	}
	lines := logs.FilterMessage(askedAgainMessage).All()
	if len(lines) != 1 || lines[0].ContextMap()["namespace"] != "rearm-cd" || lines[0].ContextMap()["name"] != "ns-a---shop" || lines[0].Level.String() != "info" {
		t.Fatalf("the lines %v", logs.All())
	}
	if logs.FilterMessage("sealed secret written again for the controller").Len() != 1 {
		t.Fatal("the line's text")
	}
	recordUnchanged(t, before)
	noRemovalOrCreate(t, r)
}

// T-5941: the controller writes its status for every generation and never
// makes the Secret: one replace with the annotation in the 60 seconds, then
// the timeout as it was, with no line of a status behind; the next wait,
// after the next pass's normal write, again asks at most once.
func TestTheControllerIsAskedAtMostOncePerWaitAndTheTimeoutStaysAsItWas(t *testing.T) {
	withObjectState(t)
	fc, r, _ := askCluster(t, sealedLive("1", "1", "True", ""))
	fc.secretOff = true
	FakeWaitClock(t)
	logs := observeLog(t)
	owned := askOwned(t, 1)
	_, _, err := awaitUnsealed(owned, false)
	wantPhaseError(t, err, PhaseSecrets, "timed out after 60s waiting for the sealed-secrets controller", "")
	if got := ClassifyFailure(err.Error()); got != ClassTimeout {
		t.Fatalf("the cause %s", got)
	}
	if n := len(replaces(r)); n != 1 {
		t.Fatalf("%d replaces in the first wait", n)
	}
	if logs.FilterMessage("sealed secret written again for the controller").Len() != 1 || logs.FilterMessage("sealed-secrets controller status stayed behind").Len() != 0 {
		t.Fatalf("the lines %v", logs.All())
	}
	// The next pass: the normal write, then its wait.
	live, _, err := readObject(kindSealedSecret, "rearm-cd", "ns-a---shop", 0)
	if err != nil {
		t.Fatal(err)
	}
	next, err := writeOwnObject(*owned.spec, live)
	if err != nil {
		t.Fatal(err)
	}
	if next.generation != 3 {
		t.Fatalf("the normal write moved the generation to %d", next.generation)
	}
	if _, _, err := awaitUnsealed(next, false); err == nil {
		t.Fatal("the second wait did not fail")
	}
	writes := fc.writesOf("replace")
	if len(writes) != 3 {
		t.Fatalf("%d replaces", len(writes))
	}
	asked := 0
	for _, w := range writes {
		if strings.Contains(w.Text, "reliza.io/unseal-requested-at") {
			asked++
		}
	}
	if asked != 2 || strings.Contains(writes[1].Text, "reliza.io/unseal-requested-at") {
		t.Fatalf("the replaces %+v", writes)
	}
}

// T-5942: no ask while the controller works or while a Secret is there.
func TestTheControllerIsNotAskedWhileItWorksOrWhileASecretIsThere(t *testing.T) {
	controlled := secretOwnedBy(controllerRef, b64("u"), b64("p"))
	byOther := secretOwnedBy(strings.Replace(controllerRef, uidAgent, uidOther, 1), b64("u"), b64("p"))
	notOwned := secretOwnedBy("", b64("u"), b64("p"))
	timedOut := func(limit string) func(t *testing.T, err error) {
		return func(t *testing.T, err error) {
			wantPhaseError(t, err, PhaseSecrets, "timed out after "+limit+" waiting for the sealed-secrets controller", "")
		}
	}
	accepted := func(t *testing.T, err error) {
		if err != nil {
			t.Fatalf("the wait failed: %v", err)
		}
	}
	for _, c := range []struct {
		name     string
		sealed   string
		secrets  func(poll int) string
		limit    time.Duration
		commands int
		check    func(t *testing.T, err error)
	}{
		{"(a) the status behind", sealedAt("1", "0", "True"), func(int) string { return "" }, 0, 60, timedOut("60s")},
		{"(b) Synced False with a controlled Secret", sealedAt("1", "1", "False"), func(int) string { return controlled }, 0, 2, func(t *testing.T, err error) {
			wantPhaseError(t, err, PhaseSecrets, "the sealed-secrets controller could not open the sealed secret", "no key could decrypt secret (password, username)")
		}},
		{"(c) Synced Unknown", sealedAt("1", "1", "Unknown"), func(int) string { return "" }, 0, 60, timedOut("60s")},
		{"(d) a controlled Secret", sealedAt("1", "1", "True"), func(int) string { return controlled }, 0, 2, accepted},
		{"(e) a Secret with no owner reference", sealedAt("1", "1", "True"), func(int) string { return notOwned }, 0, 2, func(t *testing.T, err error) {
			var refusal *ObjectRefusal
			if !errors.As(err, &refusal) || refusal.Rule != RuleSecretNotOwn {
				t.Fatalf("the error %#v", err)
			}
		}},
		{"(f) no status and a Secret of another uid", sealedAt("1", "", ""), func(int) string { return byOther }, 0, 120, timedOut("60s")},
		{"(g) the Secret after four polls", sealedAt("1", "1", "True"), func(poll int) string {
			if poll < 4 {
				return ""
			}
			return controlled
		}, 0, 10, accepted},
		{"(h) a command limit of five seconds", sealedAt("1", "1", "True"), func(int) string { return "" }, 5 * time.Second, 10, timedOut("5s")},
	} {
		t.Run(c.name, func(t *testing.T) {
			withObjectState(t)
			if c.limit != 0 {
				origTimeout := commandTimeout
				commandTimeout = func() time.Duration { return c.limit }
				t.Cleanup(func() { commandTimeout = origTimeout })
			}
			owned := askOwned(t, 1)
			secretReads := 0
			r := record(t, func(cmd command, _ int) (runResult, error) {
				switch {
				case cmd.args[0] == "get" && cmd.args[1] == sealedRes:
					return runResult{Stdout: c.sealed}, nil
				case cmd.args[0] == "get" && cmd.args[1] == secretRes:
					text := c.secrets(secretReads)
					secretReads++
					return runResult{Stdout: text}, nil
				}
				return failWith("", "not expected")
			})
			FakeWaitClock(t)
			_, _, err := awaitUnsealed(owned, false)
			c.check(t, err)
			if n := len(replaces(r)); n != 0 {
				t.Fatalf("%d replaces", n)
			}
			if len(r.cmds) != c.commands {
				t.Fatalf("%d commands: %v", len(r.cmds), r.lists())
			}
		})
	}
}

// T-5943: a replace of the ask that fails ends the wait at that write, in the
// phase SECRETS with kubectl's standard error as the detail; no second
// replace, no poll after it, the record unchanged.
func TestAFailedAskEndsTheWaitAndChangesNothingElse(t *testing.T) {
	for _, c := range []struct {
		name, stderr, class string
	}{
		{"(a) a uid precondition", "Error from server (Conflict): Precondition failed: UID in precondition", ClassUnknown},
		{"(b) forbidden", "Error from server (Forbidden): sealedsecrets.bitnami.com is forbidden", ClassRbacForbidden},
	} {
		t.Run(c.name, func(t *testing.T) {
			withObjectState(t)
			fc, r, before := askCluster(t, sealedLive("1", "1", "True", ""))
			r.answer = func(cmd command, _ int) (runResult, error) {
				if cmd.args[0] == "replace" {
					return failWith("", c.stderr)
				}
				return runResult{}, nil
			}
			FakeWaitClock(t)
			_, _, err := awaitUnsealed(askOwned(t, 1), false)
			wantPhaseError(t, err, PhaseSecrets, "the SealedSecret could not be written: exit status 1", c.stderr)
			if got := ClassifyFailure(err.(*PhaseError).Detail); got != c.class {
				t.Fatalf("the cause %s", got)
			}
			if n := len(replaces(r)); n != 1 || r.cmds[len(r.cmds)-1].Args[0] != "replace" {
				t.Fatalf("the commands %v", r.lists())
			}
			if len(fc.writes) != 0 {
				t.Fatalf("the cluster took a write: %+v", fc.writes)
			}
			recordUnchanged(t, before)
		})
	}
}

// T-5944: a controller that writes no status and makes the Secret when the
// spec changes: one replace with the annotation after five seconds, then the
// Secret is accepted; the line of no status once, the line of the ask once.
func TestWithoutAStatusTheControllerIsAskedOnceWhenTheSecretIsMissing(t *testing.T) {
	withObjectState(t)
	fc, r, _ := askCluster(t, sealedLive("1", "", "", ""))
	fc.noStatus = true
	FakeWaitClock(t)
	logs := observeLog(t)
	if _, _, err := awaitUnsealed(askOwned(t, 1), false); err != nil {
		t.Fatalf("the wait failed: %v", err)
	}
	writes := fc.writesOf("replace")
	if len(writes) != 1 || !reflect.DeepEqual(writes[0].Manifest, decodedText(t, askManifestOf(askAtFive))) || len(replaces(r)) != 1 {
		t.Fatalf("the replaces %+v", writes)
	}
	if logs.FilterMessage("sealed-secrets controller writes no status").Len() != 1 || logs.FilterMessage("sealed secret written again for the controller").Len() != 1 {
		t.Fatalf("the lines %v", logs.All())
	}
}

// T-5946: a wait that ends at the limit while its last poll saw the status
// behind writes one warning with both numbers and the README passage; a
// timeout with the status synced and a wait that is accepted write none.
func TestATimeoutWithTheStatusBehindNamesTheStateOnce(t *testing.T) {
	t.Run("(a) the status behind for the whole wait", func(t *testing.T) {
		withObjectState(t)
		unsealCluster(t, "", sealedAt("44", "41", "True"))
		FakeWaitClock(t)
		logs := observeLog(t)
		owned := askOwned(t, 44)
		_, _, err := awaitUnsealed(owned, false)
		wantPhaseError(t, err, PhaseSecrets, "timed out after 60s waiting for the sealed-secrets controller", "")
		lines := logs.FilterMessage("sealed-secrets controller status stayed behind").All()
		if len(lines) != 1 || lines[0].Level.String() != "warn" {
			t.Fatalf("the lines %v", logs.All())
		}
		want := map[string]any{"namespace": "rearm-cd", "name": "ns-a---shop", "generation": int64(44), "observedGeneration": int64(41),
			"see": "README, Objects ReARM CD owns, When the status stays behind"}
		if got := lines[0].ContextMap(); !reflect.DeepEqual(got, want) {
			t.Fatalf("the fields %v", got)
		}
	})
	t.Run("(b) the fixture of T-5941", func(t *testing.T) {
		withObjectState(t)
		fc, _, _ := askCluster(t, sealedLive("1", "1", "True", ""))
		fc.secretOff = true
		FakeWaitClock(t)
		logs := observeLog(t)
		if _, _, err := awaitUnsealed(askOwned(t, 1), false); err == nil {
			t.Fatal("the wait did not fail")
		}
		if logs.FilterMessage("sealed-secrets controller status stayed behind").Len() != 0 {
			t.Fatalf("the lines %v", logs.All())
		}
	})
	t.Run("(c) behind for three polls, then synced", func(t *testing.T) {
		withObjectState(t)
		unsealCluster(t, secretOwnedBy(controllerRef, b64("u"), b64("p")),
			sealedAt("1", "0", "True"), sealedAt("1", "0", "True"), sealedAt("1", "0", "True"), sealedAt("1", "1", "True"))
		FakeWaitClock(t)
		logs := observeLog(t)
		if _, _, err := awaitUnsealed(askOwned(t, 1), false); err != nil {
			t.Fatalf("the wait failed: %v", err)
		}
		if logs.FilterMessage("sealed-secrets controller status stayed behind").Len() != 0 {
			t.Fatalf("the lines %v", logs.All())
		}
	})
}

// T-5947: the controller reported a failure for the generation and no Secret
// of the name is there: one replace with the annotation at the first poll, no
// five seconds; the answer's generation is taken and the Secret the
// controller then makes is accepted; no failure, the record unchanged.
func TestAFailedStatusWithNoSecretAsksAtOnce(t *testing.T) {
	withObjectState(t)
	fc, r, before := askCluster(t, sealedLive("3", "3", "False", `Resource \"ns-a---shop\" already exists and is not managed by SealedSecret`))
	FakeWaitClock(t)
	logs := observeLog(t)
	_, _, err := awaitUnsealed(askOwned(t, 3), false)
	if err != nil {
		t.Fatalf("the wait failed: %v", err)
	}
	assertCommands(t, r,
		readOf(sealedRes, "rearm-cd", "ns-a---shop"), readOf(secretRes, "rearm-cd", "ns-a---shop"),
		cmdOf(KubectlApp, "replace", "--filename=workspace/ns-a---shop/reposecret.yaml", "--output=jsonpath={.metadata.uid}/{.metadata.generation}"),
		readOf(sealedRes, "rearm-cd", "ns-a---shop"), readOf(secretRes, "rearm-cd", "ns-a---shop"))
	writes := fc.writesOf("replace")
	if len(writes) != 1 || !reflect.DeepEqual(writes[0].Manifest, decodedText(t, askManifestOf(askAtFirstPoll))) {
		t.Fatalf("the replace %+v", writes)
	}
	if g := generationOf(fc.get(sealedRes, "rearm-cd", "ns-a---shop")); g != 4 {
		t.Fatalf("the generation %d", g)
	}
	if logs.FilterMessage("sealed secret written again for the controller").Len() != 1 || len(logHolding(logs, "could not open")) != 0 {
		t.Fatalf("the lines %v", logs.All())
	}
	recordUnchanged(t, before)
	noRemovalOrCreate(t, r)
}

// T-5949: as T-5947 with the controller down from the start: one replace at
// the first poll, then the status stays at generation 3 behind the answer 4;
// the wait ends in the timeout with one warning that names both numbers.
func TestAnAskOnAFailedStatusWithTheControllerDownEndsInATimeoutThatSaysSo(t *testing.T) {
	withObjectState(t)
	fc, r, _ := askCluster(t, sealedLive("3", "3", "False", `Resource \"ns-a---shop\" already exists and is not managed by SealedSecret`))
	fc.controllerOff = true
	FakeWaitClock(t)
	logs := observeLog(t)
	_, _, err := awaitUnsealed(askOwned(t, 3), false)
	wantPhaseError(t, err, PhaseSecrets, "timed out after 60s waiting for the sealed-secrets controller", "")
	if n := len(replaces(r)); n != 1 || r.cmds[2].Args[0] != "replace" {
		t.Fatalf("the commands %v", r.lists())
	}
	lines := logs.FilterMessage("sealed-secrets controller status stayed behind").All()
	if len(lines) != 1 {
		t.Fatalf("the lines %v", logs.All())
	}
	fields := lines[0].ContextMap()
	if fields["generation"] != int64(4) || fields["observedGeneration"] != int64(3) || fields["see"] != "README, Objects ReARM CD owns, When the status stays behind" {
		t.Fatalf("the fields %v", fields)
	}
}
