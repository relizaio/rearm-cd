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

// The checks of the agent's own objects, each on its own: every rule of an
// entry of the record, the key an entry is found and replaced by, the uid of
// what the cluster answers, every part of the controller's owner reference,
// the states of the controller's status, the line objects checked, the
// adoption rule of the Application and of the plain Secret of the ECR path,
// and the setting ADOPT_OBJECTS read at start.

import (
	"errors"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

// An entry of the record as a JSON text.
func recordEntryText(kind, ns, name, uid, origin string) string {
	return `{"kind":"` + kind + `","namespace":"` + ns + `","name":"` + name + `","uid":"` + uid + `","origin":"` + origin + `","at":"2026-12-01T00:00:00Z"}`
}

// The decoded form of an entry, as recordFile gives it.
func recordEntryMap(kind, ns, name, uid, origin, at string) map[string]any {
	return map[string]any{"kind": kind, "namespace": ns, "name": name, "uid": uid, "origin": origin, "at": at}
}

// fixedObjectClock makes the record's instant 2026-12-10T03:00:00Z.
func fixedObjectClock(t *testing.T) {
	t.Helper()
	orig := clockNow
	clockNow = func() time.Time { return time.Date(2026, 12, 10, 4, 0, 0, 0, time.FixedZone("x", 3600)) }
	t.Cleanup(func() { clockNow = orig })
}

// Every rule of an entry on its own: the version of the file, a name, a
// namespace, and a uid of 1 to 64 characters. An entry that breaks one counts
// as no record, with one line; a uid of 64 characters is kept.
func TestEachRuleOfTheRecordOnItsOwnMakesAnEntryNoRecord(t *testing.T) {
	uid64 := strings.Repeat("a", 64)
	for name, text := range map[string]string{
		"version 2":      `{"version":2,"objects":[` + recordEntryText("SEALED_SECRET", "rearm-cd", "ns-a---shop", uidAgent, "CREATED") + `]}`,
		"no name":        `{"version":1,"objects":[` + recordEntryText("SEALED_SECRET", "rearm-cd", "", uidAgent, "CREATED") + `]}`,
		"no namespace":   `{"version":1,"objects":[` + recordEntryText("SEALED_SECRET", "", "ns-a---shop", uidAgent, "CREATED") + `]}`,
		"an empty uid":   `{"version":1,"objects":[` + recordEntryText("SEALED_SECRET", "rearm-cd", "ns-a---shop", "", "CREATED") + `]}`,
		"a uid of 65":    `{"version":1,"objects":[` + recordEntryText("SEALED_SECRET", "rearm-cd", "ns-a---shop", uid64+"a", "CREATED") + `]}`,
		"unknown origin": `{"version":1,"objects":[` + recordEntryText("SEALED_SECRET", "rearm-cd", "ns-a---shop", uidAgent, "FOUND") + `]}`,
	} {
		t.Run(name, func(t *testing.T) {
			withObjectState(t)
			writeRecordText(t, goldenDir, text)
			logs := observeLog(t)
			if got := readRecord(goldenDir); len(got) != 0 {
				t.Fatalf("entries %v", got)
			}
			if lines := logHolding(logs, "object record unreadable"); len(lines) != 1 {
				t.Fatalf("lines %v", logs.All())
			}
		})
	}
	withObjectState(t)
	writeRecordText(t, goldenDir, `{"version":1,"objects":[`+recordEntryText("SECRET", "rearm-cd", "ns-a---shop", uid64, "ADOPTED")+`]}`)
	logs := observeLog(t)
	want := []objectEntry{{Kind: kindSecret, Namespace: "rearm-cd", Name: "ns-a---shop", UID: uid64, Origin: originAdopted, At: "2026-12-01T00:00:00Z"}}
	if got := readRecord(goldenDir); !reflect.DeepEqual(got, want) || len(logs.All()) != 0 {
		t.Fatalf("entries %v, lines %v", got, logs.All())
	}
}

// An entry is found by its kind, its namespace and its name together, and a
// new entry takes the place of the entry of the same three only: entries of
// another kind, another namespace or another name under the same words stay.
func TestAnEntryIsFoundAndReplacedByKindNamespaceAndNameTogether(t *testing.T) {
	withObjectState(t)
	fixedObjectClock(t)
	writeEvidence(t, goldenDir, LastVersionFile)
	others := []string{
		recordEntryText("SEALED_SECRET", "other-ns", "ns-a---shop", uidOther, "CREATED"),
		recordEntryText("SEALED_SECRET", "rearm-cd", "ns-a---cart", uidOther, "CREATED"),
		recordEntryText("SECRET", "rearm-cd", "ns-a---shop", uidThird, "ADOPTED"),
	}
	writeRecordText(t, goldenDir, `{"version":1,"objects":[`+strings.Join(others, ",")+`]}`)
	r := record(t, nil)
	r.cluster.put(sealedRes, "rearm-cd", goldenName, withUID(sealedAsLeft, uidAgent))
	logs := observeLog(t)
	owned, err := ensureObject(repositorySpec())
	if err != nil {
		t.Fatalf("the object was not taken as unrecorded: %v", err)
	}
	if owned.uid != uidAgent || len(logHolding(logs, "object adopted")) != 1 {
		t.Fatalf("owned %+v, lines %v", owned, logs.All())
	}
	want := map[string]any{"version": float64(1), "objects": []any{
		recordEntryMap("SEALED_SECRET", "other-ns", "ns-a---shop", uidOther, "CREATED", "2026-12-01T00:00:00Z"),
		recordEntryMap("SEALED_SECRET", "rearm-cd", "ns-a---cart", uidOther, "CREATED", "2026-12-01T00:00:00Z"),
		recordEntryMap("SECRET", "rearm-cd", "ns-a---shop", uidThird, "ADOPTED", "2026-12-01T00:00:00Z"),
		recordEntryMap("SEALED_SECRET", "rearm-cd", "ns-a---shop", uidAgent, "ADOPTED", "2026-12-10T03:00:00Z"),
	}}
	if got := recordFile(t, goldenDir); !reflect.DeepEqual(got, want) {
		t.Fatalf("the record\n got %v\nwant %v", got, want)
	}
}

// A recorded object that is gone is created again: its new uid takes the place
// of the old entry, which is not kept beside it.
func TestACreateOverAGoneObjectReplacesItsEntryAndKeepsTheOthers(t *testing.T) {
	withObjectState(t)
	fixedObjectClock(t)
	writeRecordText(t, goldenDir, `{"version":1,"objects":[`+
		recordEntryText("SEALED_SECRET", "rearm-cd", "ns-a---shop", uidOther, "CREATED")+","+
		recordEntryText("SECRET", "rearm-cd", "ns-a---shop", uidThird, "CREATED")+`]}`)
	record(t, nil)
	owned, err := ensureObject(repositorySpec())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"version": float64(1), "objects": []any{
		recordEntryMap("SECRET", "rearm-cd", "ns-a---shop", uidThird, "CREATED", "2026-12-01T00:00:00Z"),
		recordEntryMap("SEALED_SECRET", "rearm-cd", "ns-a---shop", owned.uid, "CREATED", "2026-12-10T03:00:00Z"),
	}}
	if got := recordFile(t, goldenDir); owned.uid == uidOther || !reflect.DeepEqual(got, want) {
		t.Fatalf("the record\n got %v\nwant %v", got, want)
	}
}

// Under dry run an adoption is logged and nothing is written to the record.
func TestUnderDryRunAnAdoptionIsLoggedAndNotRecorded(t *testing.T) {
	withObjectState(t)
	writeEvidence(t, goldenDir, LastVersionFile)
	DryRun = true
	r := record(t, nil)
	r.cluster.put(sealedRes, "rearm-cd", goldenName, withUID(sealedAsLeft, uidAgent))
	logs := observeLog(t)
	if _, err := ensureObject(repositorySpec()); err != nil {
		t.Fatal(err)
	}
	if len(logHolding(logs, "object adopted")) != 1 || exists(goldenDir+objectsFile) {
		t.Fatalf("lines %v, a record: %v", logs.All(), exists(goldenDir+objectsFile))
	}
	if len(r.cluster.writes) != 0 {
		t.Fatalf("writes under dry run: %+v", r.cluster.writes)
	}
}

// A create whose answer holds no valid uid is a failure, and nothing is
// recorded.
func TestACreateThatAnswersNoValidUidIsAFailureAndRecordsNothing(t *testing.T) {
	for _, out := range []string{"/1", "not a uid/1", strings.Repeat("a", 65) + "/1"} {
		t.Run(out, func(t *testing.T) {
			withObjectState(t)
			os.MkdirAll(goldenDir, 0o700)
			record(t, func(c command, _ int) (runResult, error) {
				if c.args[0] == "create" {
					return runResult{Stdout: out}, nil
				}
				return runResult{}, nil
			})
			_, err := ensureObject(repositorySpec())
			wantPhaseError(t, err, "", "the cluster answered no valid uid for the SealedSecret", "")
			if exists(goldenDir + objectsFile) {
				t.Fatal("a record was written")
			}
		})
	}
}

// An object in the cluster whose uid is not valid is a failure of the read:
// nothing is adopted, recorded or written.
func TestAnObjectWithoutAValidUidIsAFailureOfTheReadAndNothingIsWritten(t *testing.T) {
	withObjectState(t)
	writeEvidence(t, goldenDir, LastVersionFile)
	r := record(t, nil)
	r.cluster.put(sealedRes, "rearm-cd", goldenName, withUID(sealedAsLeft, "not a uid"))
	_, err := ensureObject(repositorySpec())
	wantPhaseError(t, err, "", "the SealedSecret in the cluster has no valid uid", "")
	if len(r.cluster.writes) != 0 || exists(goldenDir+objectsFile) {
		t.Fatalf("writes %+v, record %v", r.cluster.writes, exists(goldenDir+objectsFile))
	}
}

// Each part of the controlling owner reference on its own: the apiVersion,
// the kind and the name, besides the uid and the controller flag. A reference
// that is not the controller's is passed over, and the first controller's
// reference after it decides.
func TestEachPartOfTheControllersOwnerReferenceIsCheckedOnItsOwn(t *testing.T) {
	refused := map[string]string{
		"another apiVersion":                   `{"apiVersion":"bitnami.com/v1beta1","kind":"SealedSecret","name":"ns-a---shop","uid":"11111111-1111-4111-8111-111111111111","controller":true}`,
		"another kind":                         `{"apiVersion":"bitnami.com/v1alpha1","kind":"Secret","name":"ns-a---shop","uid":"11111111-1111-4111-8111-111111111111","controller":true}`,
		"another name":                         `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","name":"ns-a---cart","uid":"11111111-1111-4111-8111-111111111111","controller":true}`,
		"the agent's after another controller": `{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"x","uid":"22222222-2222-4222-8222-222222222222","controller":true},` + controllerRef,
	}
	for name, ref := range refused {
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
	accepted := map[string]string{
		"after one that is not the controller": `{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"x","uid":"22222222-2222-4222-8222-222222222222","controller":false},` + controllerRef,
		"after one without the flag":           `{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"x","uid":"22222222-2222-4222-8222-222222222222"},` + controllerRef,
	}
	for name, ref := range accepted {
		t.Run(name, func(t *testing.T) {
			withObjectState(t)
			unsealCluster(t, secretOwnedBy(ref, b64("MARKER-03"), b64("MARKER-04")), sealedAt("1", "1", "True"))
			login, password, err := awaitUnsealed(ownedSealed, true)
			if err != nil || login != "MARKER-03" || password.reveal() != "MARKER-04" {
				t.Fatalf("%q %v", login, err)
			}
		})
	}
}

// sealedWithConditions is the SealedSecret ns-a---shop at generation 1,
// observed, with the given conditions.
func sealedWithConditions(conditions string) string {
	return `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","metadata":{"name":"ns-a---shop","namespace":"rearm-cd","uid":"11111111-1111-4111-8111-111111111111","generation":1},` +
		`"status":{"observedGeneration":1,"conditions":[` + conditions + `]}}`
}

// A status for the generation without Synced True or False is waited on until
// the limit, and the Secret is never read. Synced is the one condition read:
// another condition after it changes nothing.
func TestOnlyTheSyncedConditionOfTheGenerationDecidesTheWait(t *testing.T) {
	for name, conditions := range map[string]string{
		"no Synced":      `{"type":"Ready","status":"True"}`,
		"Synced Unknown": `{"type":"Synced","status":"Unknown"}`,
	} {
		t.Run(name, func(t *testing.T) {
			withObjectState(t)
			r := unsealCluster(t, secretOwnedBy(controllerRef, b64("u"), b64("p")), sealedWithConditions(conditions))
			FakeWaitClock(t)
			_, _, err := awaitUnsealed(ownedSealed, true)
			wantPhaseError(t, err, PhaseSecrets, "timed out after 60s waiting for the sealed-secrets controller", "")
			for _, c := range r.cmds {
				if c.Args[1] != sealedRes {
					t.Fatalf("a read other than the SealedSecret's: %v", c)
				}
			}
			if len(r.cmds) != 60 {
				t.Fatalf("%d polls", len(r.cmds))
			}
		})
	}
	withObjectState(t)
	unsealCluster(t, secretOwnedBy(controllerRef, b64("u"), b64("p")),
		sealedWithConditions(`{"type":"Synced","status":"True"},{"type":"Ready","status":"False","message":"x"}`))
	if login, _, err := awaitUnsealed(ownedSealed, true); err != nil || login != "u" {
		t.Fatalf("%q %v", login, err)
	}
}

// A controller that writes no status: a Secret that is not controlled by the
// agent's SealedSecret is waited on until the limit, never refused at once and
// never read.
func TestWithoutAStatusASecretNotControlledYetIsWaitedOnUntilTheLimit(t *testing.T) {
	withObjectState(t)
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	foreign := `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","name":"ns-a---shop","uid":"22222222-2222-4222-8222-222222222222","controller":true}`
	r := unsealCluster(t, secretOwnedBy(foreign, b64("MARKER-FOREIGN-LOGIN"), b64("MARKER-FOREIGN-PASSWORD")), sealedAt("1", "", ""))
	FakeWaitClock(t)
	_, _, err := awaitUnsealed(ownedSealed, true)
	wantPhaseError(t, err, PhaseSecrets, "timed out after 60s waiting for the sealed-secrets controller", "")
	if len(r.cmds) != 120 {
		t.Fatalf("%d reads, want 60 polls of two reads", len(r.cmds))
	}
	if containsText(passTexts, "MARKER-FOREIGN-PASSWORD") {
		t.Fatal("the password of a Secret that was not accepted was decoded")
	}
}

// Synced False for the generation while the Secret is the agent's own (the
// controller made it from an earlier write): the controller could not open
// the sealed secret, a failure and not a refusal.
func TestSyncedFalseBesideTheControllersOwnSecretIsAFailureNotARefusal(t *testing.T) {
	withObjectState(t)
	unsealCluster(t, secretOwnedBy(controllerRef, b64("u"), b64("p")), sealedAt("1", "1", "False"))
	_, _, err := awaitUnsealed(ownedSealed, true)
	if IsObjectRefusal(err) {
		t.Fatalf("a refusal: %v", err)
	}
	wantPhaseError(t, err, PhaseSecrets, "the sealed-secrets controller could not open the sealed secret", "no key could decrypt secret (password, username)")
}

// A Secret that is refused is not decoded: nothing of its data becomes a text
// the agent masks.
func TestARefusedSecretIsNotDecoded(t *testing.T) {
	withObjectState(t)
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	foreign := `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","name":"ns-a---shop","uid":"22222222-2222-4222-8222-222222222222","controller":true}`
	unsealCluster(t, secretOwnedBy(foreign, b64("MARKER-FOREIGN-LOGIN"), b64("MARKER-FOREIGN-PASSWORD")), sealedAt("1", "1", "True"))
	_, _, err := awaitUnsealed(ownedSealed, true)
	var refusal *ObjectRefusal
	if !errors.As(err, &refusal) || refusal.Rule != RuleSecretNotOwn {
		t.Fatalf("the error %#v", err)
	}
	if containsText(passTexts, "MARKER-FOREIGN-PASSWORD") {
		t.Fatal("the password of the refused Secret was decoded")
	}
}

// The line objects checked: written on the first pass, not again while the
// counts stay, again when one changes; its field adoption is the setting.
func TestTheLineObjectsCheckedIsWrittenWhenTheCountsChangeWithTheSetting(t *testing.T) {
	withObjectState(t)
	AdoptObjects = AdoptLabelled
	logs := observeLog(t)
	passes := []func(c *objectCounts){
		func(c *objectCounts) { c.Own++ },
		func(c *objectCounts) { c.Own++ },
		func(c *objectCounts) { c.Own++ },
		func(c *objectCounts) { c.Own++; c.Created++ },
		func(c *objectCounts) { c.Own++; c.Created++ },
	}
	for _, change := range passes {
		ResetObjectCounts()
		countObject(change)
		LogObjectsChecked()
	}
	lines := logHolding(logs, "objects checked")
	want := []map[string]any{
		{"own": int64(1), "created": int64(0), "adopted": int64(0), "refused": int64(0), "mismatched": int64(0), "adoption": "LABELLED"},
		{"own": int64(1), "created": int64(1), "adopted": int64(0), "refused": int64(0), "mismatched": int64(0), "adoption": "LABELLED"},
	}
	if len(lines) != len(want) {
		t.Fatalf("%d lines: %v", len(lines), logs.All())
	}
	for i, l := range lines {
		if got := l.ContextMap(); !reflect.DeepEqual(got, want[i]) {
			t.Fatalf("line %d\n got %v\nwant %v", i+1, got, want[i])
		}
	}
}

// applicationLeft is an Application ns-a---shop in argocd of another uid,
// labelled or not.
func applicationLeft(labelled bool) string {
	labels := ""
	if labelled {
		labels = `,"labels":{"reliza.io/type":"cdresource","reliza.io/name":"ns-a---shop"}`
	}
	return `{"apiVersion":"argoproj.io/v1alpha1","kind":"Application","metadata":{"name":"ns-a---shop","namespace":"argocd","uid":"` + uidFourth + `"` + labels + `}}`
}

// The adoption rule of the Application: the labels under both settings, and
// with KNOWN the deployment's last_version, not the values file of the pass.
func TestTheApplicationIsAdoptedByItsLabelsAndTheLastVersionOnly(t *testing.T) {
	for _, c := range []struct {
		name        string
		mode        AdoptionMode
		labelled    bool
		lastVersion bool
		adopted     bool
	}{
		{"no labels, KNOWN", AdoptKnown, false, true, false},
		{"no labels, LABELLED", AdoptLabelled, false, true, false},
		{"no last_version, KNOWN", AdoptKnown, true, false, false},
		{"no last_version, LABELLED", AdoptLabelled, true, false, true},
		{"labels and last_version, KNOWN", AdoptKnown, true, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			withObjectState(t)
			AdoptObjects = c.mode
			os.MkdirAll(goldenDir, 0o700)
			if c.lastVersion {
				writeEvidence(t, goldenDir, LastVersionFile)
			}
			writeFile(t, goldenDir+InstallValues, "a: 1\n")
			writeFile(t, goldenDir+ValuesDiff, "a: 1\n")
			SecretsNamespace = "argocd"
			r := record(t, nil)
			r.cluster.put(appRes, "argocd", goldenName, applicationLeft(c.labelled))
			err := installArgoApplication(goldenDir, goldenDeployment(), "argocd")
			applies := r.cluster.writesOf("apply")
			if !c.adopted {
				var refusal *ObjectRefusal
				if !errors.As(err, &refusal) || refusal.Rule != RuleObjectNotOwn || refusal.Kind != kindApplication || refusal.Record != recordNone {
					t.Fatalf("the error %#v", err)
				}
				if len(r.cluster.writes) != 0 {
					t.Fatalf("writes %+v", r.cluster.writes)
				}
				return
			}
			if err != nil || len(applies) != 1 || metaOf(applies[0].Manifest)["uid"] != uidFourth {
				t.Fatalf("%v, applies %+v", err, applies)
			}
		})
	}
}

// The plain Secret of the ECR path is adopted by its labels only: one without
// them is refused under both settings, after the token, and is not written.
func TestThePlainSecretOfTheEcrPathWithoutTheLabelsIsRefused(t *testing.T) {
	for _, mode := range []AdoptionMode{AdoptKnown, AdoptLabelled} {
		t.Run(string(mode), func(t *testing.T) {
			withObjectState(t)
			AdoptObjects = mode
			t.Cleanup(clearSecretSetsForTest)
			rd := ecrDeployment()
			writeEvidence(t, goldenDir, LastVersionFile)
			r := record(t, nil)
			r.cluster.put(secretRes, "rearm-cd", goldenName, `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"ns-a---shop","namespace":"rearm-cd","uid":"`+uidOther+`"},"data":{}}`)
			var calls []tokenCall
			_, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
				GetHelmRepoInfoFromDeployment(rd), markerToken(&calls))
			var refusal *ObjectRefusal
			if !errors.As(err, &refusal) || refusal.Rule != RuleObjectNotOwn || refusal.Kind != kindSecret || refusal.Record != recordNone {
				t.Fatalf("the error %#v", err)
			}
			if len(calls) != 1 {
				t.Fatalf("the token was asked %d times", len(calls))
			}
			for _, w := range r.cluster.writes {
				if w.Name == goldenName {
					t.Fatalf("a write of the plain Secret: %+v", w)
				}
			}
		})
	}
}

const adoptChildEnv = "TPF366_ADOPT_CHILD"

// The setting is read from ADOPT_OBJECTS when the agent starts: a child of
// this test binary prints the value it started with.
func TestTheSettingIsReadFromAdoptObjectsAtStart(t *testing.T) {
	if os.Getenv(adoptChildEnv) != "" {
		os.Stdout.WriteString("\nadoption=" + string(AdoptObjects) + "\n")
		return
	}
	for value, want := range map[string]string{"labelled": "LABELLED", "": "KNOWN", "LABELLED ": "LABELLED"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestTheSettingIsReadFromAdoptObjectsAtStart$", "-test.count=1")
		cmd.Env = append(os.Environ(), adoptChildEnv+"=1", "ADOPT_OBJECTS="+value)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("the child with %q: %v", value, err)
		}
		if !strings.Contains(string(out), "\nadoption="+want+"\n") {
			t.Fatalf("ADOPT_OBJECTS=%q: the child printed %q, want adoption=%s", value, out, want)
		}
	}
}

// A write whose answer names another uid than the object that was read is a
// failure, beside the uid the manifest carries: the record is not taken as
// confirmed by a write of something else.
func TestAWriteThatAnswersAnotherUidThanTheReadIsAFailure(t *testing.T) {
	withObjectState(t)
	writeRecordText(t, goldenDir, `{"version":1,"objects":[`+recordEntryText("SEALED_SECRET", "rearm-cd", "ns-a---shop", uidAgent, "CREATED")+`]}`)
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.args[0] == "replace" {
			return runResult{Stdout: uidOther + "/2"}, nil
		}
		return runResult{}, nil
	})
	r.cluster.put(sealedRes, "rearm-cd", goldenName, withUID(sealedAsLeft, uidAgent))
	_, err := ensureObject(repositorySpec())
	wantPhaseError(t, err, "", "the SealedSecret written has another uid than the one read", "")
}

// Synced False and a Secret in the way that the record names, but with
// another uid: it is not the agent's plain Secret of the ECR path, so it is
// refused as a Secret the controller did not make.
func TestASecretInTheWayWithAnotherUidThanTheRecordsIsRefused(t *testing.T) {
	withObjectState(t)
	writeRecordText(t, goldenDir, `{"version":1,"objects":[`+recordEntryText("SECRET", "rearm-cd", "ns-a---shop", uidOther, "CREATED")+`]}`)
	unsealCluster(t, secretOwnedBy("", b64("AWS"), b64("token")), sealedAt("1", "1", "False"))
	_, _, err := awaitUnsealed(ownedSealed, true)
	var refusal *ObjectRefusal
	if !errors.As(err, &refusal) || refusal.Rule != RuleSecretNotOwn || refusal.Kind != kindSecret {
		t.Fatalf("the error %#v", err)
	}
}
