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

// TPF-366 (TPF-344 architecture round 2, 3.4 and 3.5): the record of the
// agent's objects and the one function that writes them, created or
// replaced, never merged. T-4130 to T-4141.

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The sentences of the two rules, written out (architecture 3.6.2).
const (
	sentenceNotOwnSealed = "refused by rearm-cd before anything was written, rule OBJECT_NOT_OWN. A SealedSecret with the name this deployment needs exists in the namespace where rearm-cd keeps its secrets, and rearm-cd has no record of having made it. It was not read and not changed. The deployment is left as it runs. Before removing or adopting that object, see objects ReARM CD owns in the rearm-cd README."
	sentenceNotOwnSecret = "refused by rearm-cd before anything was written, rule OBJECT_NOT_OWN. A Secret with the name this deployment needs exists in the namespace where rearm-cd keeps its secrets, and rearm-cd has no record of having made it. It was not read and not changed. The deployment is left as it runs. Before removing or adopting that object, see objects ReARM CD owns in the rearm-cd README."
	sentenceNotOwnApp    = "refused by rearm-cd before anything was written, rule OBJECT_NOT_OWN. An Application with the name this deployment needs exists in the namespace where rearm-cd keeps its secrets, and rearm-cd has no record of having made it. It was not read and not changed. The deployment is left as it runs. Before removing or adopting that object, see objects ReARM CD owns in the rearm-cd README."
	sentenceSecretNotOwn = "refused by rearm-cd before any credentials are used, rule SECRET_NOT_OWN. A Secret with the name this deployment needs exists and was not made by the sealed-secrets controller from the SealedSecret of rearm-cd. Its content was not used and no credentials were sent anywhere. The deployment is left as it runs. Remove that Secret and the controller makes the right one."
)

// sealedAsLeft is the SealedSecret ns-a---shop with the given uid as today's
// agent leaves it: the two labels, kubectl's last-applied annotation, no
// annotation of the agent's namespace, synced.
const sealedAsLeft = `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","metadata":{"name":"ns-a---shop","namespace":"rearm-cd","uid":"UID","generation":1,` +
	`"labels":{"reliza.io/type":"cdresource","reliza.io/name":"ns-a---shop"},` +
	`"annotations":{"kubectl.kubernetes.io/last-applied-configuration":"{}","sealedsecrets.bitnami.com/namespace-wide":"true"}},` +
	`"spec":{"encryptedData":{"username":"sealed-login","password":"sealed-password"}},` +
	`"status":{"observedGeneration":1,"conditions":[{"type":"Synced","status":"True"}]}}`

func withUID(text, uid string) string {
	return strings.Replace(text, `"uid":"UID"`, `"uid":"`+uid+`"`, 1)
}

// repositorySpec is the SealedSecret of the golden deployment as the CREDS
// and NOCREDS path make it the agent's own.
func repositorySpec() objectSpec {
	rd := goldenDeployment()
	path := goldenDir + RepositorySecretManifest
	return sealedSecretObject(rd, goldenName, path, func(uid, requestedAt string) error {
		return WriteRepositorySecret(path, rd, sealedAuth, SecretsNamespace, GetHelmRepoInfoFromDeployment(rd), uid, requestedAt)
	})
}

// manifestUID is the metadata.uid of the manifest file, or the empty text.
func manifestUID(t *testing.T, path string) string {
	t.Helper()
	var m struct {
		Metadata map[string]any `json:"metadata"`
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	uid, _ := m.Metadata["uid"].(string)
	return uid
}

// T-4130: a create records the uid of the answer with CREATED and a UTC instant.
func TestACreatedObjectIsRecordedWithItsUidAndAUtcInstant(t *testing.T) {
	withObjectState(t)
	os.MkdirAll(goldenDir, 0o700)
	clockNow = func() time.Time { return time.Date(2026, 12, 10, 4, 0, 0, 0, time.FixedZone("x", 3600)) }
	t.Cleanup(func() { clockNow = time.Now })
	record(t, func(c command, _ int) (runResult, error) {
		if c.args[0] == "create" {
			return runResult{Stdout: uidAgent + "/1"}, nil
		}
		return runResult{}, nil
	})
	if _, err := ensureObject(repositorySpec()); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"version": float64(1), "objects": []any{map[string]any{
		"kind": "SEALED_SECRET", "namespace": "rearm-cd", "name": "ns-a---shop", "uid": "11111111-1111-4111-8111-111111111111",
		"origin": "CREATED", "at": "2026-12-10T03:00:00Z"}}}
	if got := recordFile(t, goldenDir); !reflect.DeepEqual(got, want) {
		t.Fatalf("the record\n got %v\nwant %v", got, want)
	}
}

// T-4131: a record that cannot be used counts as no record for what breaks,
// with one line that names the path and nothing of the content.
func TestARecordThatCannotBeUsedCountsAsNoRecordAndIsOneLineWithoutContent(t *testing.T) {
	for name, text := range map[string]string{
		"not JSON":       `{"version":1,"objects":[MARKER-RECORD`,
		"65 KiB":         `{"version":1,"objects":[],"pad":"` + strings.Repeat("x", 65*1024) + `"}`,
		"a quote in uid": `{"version":1,"objects":[{"kind":"SEALED_SECRET","namespace":"rearm-cd","name":"ns-a---shop","uid":"1111\"MARKER-RECORD","origin":"CREATED","at":"x"}]}`,
		"unknown kind":   `{"version":1,"objects":[{"kind":"CONFIG_MAP","namespace":"rearm-cd","name":"ns-a---shop","uid":"11111111-1111-4111-8111-111111111111","origin":"CREATED","at":"x"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			withObjectState(t)
			writeRecordText(t, goldenDir, text)
			logs := observeLog(t)
			if got := readRecord(goldenDir); len(got) != 0 {
				t.Fatalf("entries %v", got)
			}
			lines := logHolding(logs, "object record unreadable")
			if len(lines) != 1 || lines[0].ContextMap()["path"] != "workspace/ns-a---shop/objects.json" {
				t.Fatalf("lines %v", logs.All())
			}
			if len(logHolding(logs, "MARKER-RECORD")) != 0 {
				t.Fatal("the content of the record is on a line")
			}
		})
	}
	// A good entry beside a broken one is kept.
	withObjectState(t)
	writeRecordText(t, goldenDir, `{"version":1,"objects":[{"kind":"SECRET","namespace":"rearm-cd","name":"x","uid":"bad uid","origin":"CREATED","at":"x"},`+
		`{"kind":"SEALED_SECRET","namespace":"rearm-cd","name":"ns-a---shop","uid":"11111111-1111-4111-8111-111111111111","origin":"ADOPTED","at":"x"}]}`)
	got := readRecord(goldenDir)
	if len(got) != 1 || got[0].Name != "ns-a---shop" || got[0].Origin != originAdopted {
		t.Fatalf("entries %v", got)
	}
}

// T-4132: an object that is not there is read, then created from a manifest
// without a uid; nothing is applied or replaced.
func TestAnObjectThatIsNotThereIsReadThenCreatedWithoutAUid(t *testing.T) {
	withObjectState(t)
	os.MkdirAll(goldenDir, 0o700)
	r := record(t, nil)
	if _, err := ensureObject(repositorySpec()); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r,
		cmdOf(KubectlApp, "get", "sealedsecrets.bitnami.com", "--namespace=rearm-cd", "--ignore-not-found", "--output=json", "--", "ns-a---shop"),
		cmdOf(KubectlApp, "create", "--filename=workspace/ns-a---shop/reposecret.yaml", "--output=jsonpath={.metadata.uid}/{.metadata.generation}"))
	if !r.cmds[0].SecretOut {
		t.Error("the read is not a secret output")
	}
	if uid := manifestUID(t, goldenDir+RepositorySecretManifest); uid != "" {
		t.Fatalf("the manifest of a create holds the uid %q", uid)
	}
}

// T-4133: an own object is replaced with the recorded uid in its manifest.
func TestAnOwnObjectIsReplacedWithTheRecordedUid(t *testing.T) {
	withObjectState(t)
	writeRecordText(t, goldenDir, `{"version":1,"objects":[{"kind":"SEALED_SECRET","namespace":"rearm-cd","name":"ns-a---shop","uid":"11111111-1111-4111-8111-111111111111","origin":"CREATED","at":"2026-12-10T03:00:00Z"}]}`)
	r := record(t, nil)
	r.cluster.put(sealedRes, "rearm-cd", goldenName, withUID(sealedAsLeft, uidAgent))
	owned, err := ensureObject(repositorySpec())
	if err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r,
		cmdOf(KubectlApp, "get", "sealedsecrets.bitnami.com", "--namespace=rearm-cd", "--ignore-not-found", "--output=json", "--", "ns-a---shop"),
		cmdOf(KubectlApp, "replace", "--filename=workspace/ns-a---shop/reposecret.yaml", "--output=jsonpath={.metadata.uid}/{.metadata.generation}"))
	if uid := manifestUID(t, goldenDir+RepositorySecretManifest); uid != "11111111-1111-4111-8111-111111111111" {
		t.Fatalf("the manifest holds the uid %q", uid)
	}
	if owned.uid != uidAgent || owned.generation != 2 {
		t.Fatalf("owned %+v", owned)
	}
}

// T-4134: a record that names another uid refuses the object under both
// settings, writes nothing, leaves the record as it was, and one object
// alone gives no warning of a record that no longer matches.
func TestARecordOfAnotherUidRefusesUnderBothSettings(t *testing.T) {
	const recordText = `{"version":1,"objects":[{"kind":"SEALED_SECRET","namespace":"rearm-cd","name":"ns-a---shop","uid":"11111111-1111-4111-8111-111111111111","origin":"CREATED","at":"2026-12-10T03:00:00Z"}]}`
	for _, mode := range []AdoptionMode{AdoptKnown, AdoptLabelled} {
		t.Run(string(mode), func(t *testing.T) {
			withObjectState(t)
			AdoptObjects = mode
			writeRecordText(t, goldenDir, recordText)
			writeEvidence(t, goldenDir, LastVersionFile)
			r := record(t, nil)
			r.cluster.put(sealedRes, "rearm-cd", goldenName, withUID(sealedAsLeft, uidOther))
			logs := observeLog(t)
			DrainDeployFailures()
			_, err := ensureObject(repositorySpec())
			if !ReportObjectRefusal(goldenName, goldenNs, PhaseSecrets, err) {
				t.Fatalf("not a refusal: %v", err)
			}
			for _, c := range r.cmds {
				if isObjectWrite(c) {
					t.Fatalf("a write: %v", c)
				}
			}
			events := DrainDeployFailures()
			if len(events) != 1 || events[0].Message != sentenceNotOwnSealed || events[0].Phase != "SECRETS" || events[0].FailureClass != "UNKNOWN" || events[0].Detail != "" {
				t.Fatalf("events %+v", events)
			}
			lines := logHolding(logs, "object refused")
			if len(lines) != 1 || lines[0].ContextMap()["record"] != "DIFFERS" || lines[0].ContextMap()["rule"] != "OBJECT_NOT_OWN" || lines[0].ContextMap()["kind"] != "SEALED_SECRET" {
				t.Fatalf("lines %v", logs.All())
			}
			LogObjectsChecked()
			if len(logHolding(logs, "no recorded object matches the cluster")) != 0 {
				t.Fatal("one object gave the warning")
			}
			if data, _ := os.ReadFile(goldenDir + objectsFile); string(data) != recordText {
				t.Fatalf("the record changed: %s", data)
			}
		})
	}
}

// T-4135: an object without a record, with both labels, no annotation and
// the deployment's last_version, is adopted: recorded with ADOPTED, one line,
// then replaced with its uid.
func TestALabelledObjectOfAKnownDeploymentIsAdoptedThenReplaced(t *testing.T) {
	withObjectState(t)
	writeEvidence(t, goldenDir, LastVersionFile)
	r := record(t, nil)
	r.cluster.put(sealedRes, "rearm-cd", goldenName, withUID(sealedAsLeft, uidAgent))
	logs := observeLog(t)
	if _, err := ensureObject(repositorySpec()); err != nil {
		t.Fatal(err)
	}
	rec := readRecord(goldenDir)
	if len(rec) != 1 || rec[0].UID != uidAgent || rec[0].Origin != originAdopted || rec[0].Kind != kindSealedSecret {
		t.Fatalf("the record %+v", rec)
	}
	lines := logHolding(logs, "object adopted")
	if len(lines) != 1 || lines[0].ContextMap()["kind"] != "SEALED_SECRET" || lines[0].ContextMap()["name"] != "ns-a---shop" || lines[0].ContextMap()["namespace"] != "rearm-cd" {
		t.Fatalf("lines %v", logs.All())
	}
	if last := r.cmds[len(r.cmds)-1]; strings.Join(last.Args, " ") != "replace --filename=workspace/ns-a---shop/reposecret.yaml --output=jsonpath={.metadata.uid}/{.metadata.generation}" {
		t.Fatalf("the write %v", last)
	}
	if uid := manifestUID(t, goldenDir+RepositorySecretManifest); uid != "11111111-1111-4111-8111-111111111111" {
		t.Fatalf("the manifest holds the uid %q", uid)
	}
}

// T-4136: without last_version, KNOWN refuses and LABELLED adopts.
func TestWithoutTheEvidenceKnownRefusesAndLabelledAdopts(t *testing.T) {
	for mode, adopted := range map[AdoptionMode]bool{AdoptKnown: false, AdoptLabelled: true} {
		t.Run(string(mode), func(t *testing.T) {
			withObjectState(t)
			AdoptObjects = mode
			os.MkdirAll(goldenDir, 0o700)
			r := record(t, nil)
			r.cluster.put(sealedRes, "rearm-cd", goldenName, withUID(sealedAsLeft, uidAgent))
			_, err := ensureObject(repositorySpec())
			if adopted != (err == nil) {
				t.Fatalf("adopted %v, err %v", adopted, err)
			}
			wrote := false
			for _, c := range r.cmds {
				wrote = wrote || isObjectWrite(c)
			}
			if wrote != adopted || (len(readRecord(goldenDir)) == 1) != adopted {
				t.Fatalf("wrote %v, record %v", wrote, readRecord(goldenDir))
			}
		})
	}
}

// T-4137, T-4138: an object without both labels, with another name in its
// label, with another value of the type label, or with the annotation of
// another agent is refused under both settings; with this agent's namespace
// in the annotation it is adopted.
func TestLabelsAndTheAgentsAnnotationDecideTheAdoption(t *testing.T) {
	for _, row := range []struct {
		name, metadata string
		adopted        bool
	}{
		{"one label", `"labels":{"reliza.io/name":"ns-a---shop"}`, false},
		{"another name", `"labels":{"reliza.io/type":"cdresource","reliza.io/name":"ns-a---cart"}`, false},
		{"another type", `"labels":{"reliza.io/type":"other","reliza.io/name":"ns-a---shop"},"annotations":{"reliza.io/agent-namespace":"rearm-cd"}`, false},
		{"another agent", `"labels":{"reliza.io/type":"cdresource","reliza.io/name":"ns-a---shop"},"annotations":{"reliza.io/agent-namespace":"other-ns"}`, false},
		{"this agent", `"labels":{"reliza.io/type":"cdresource","reliza.io/name":"ns-a---shop"},"annotations":{"reliza.io/agent-namespace":"rearm-cd"}`, true},
	} {
		for _, mode := range []AdoptionMode{AdoptKnown, AdoptLabelled} {
			t.Run(row.name+" "+string(mode), func(t *testing.T) {
				withObjectState(t)
				AdoptObjects = mode
				writeEvidence(t, goldenDir, LastVersionFile)
				r := record(t, nil)
				r.cluster.put(sealedRes, "rearm-cd", goldenName, `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","metadata":{"name":"ns-a---shop","namespace":"rearm-cd","uid":"11111111-1111-4111-8111-111111111111","generation":1,`+row.metadata+`}}`)
				_, err := ensureObject(repositorySpec())
				if row.adopted != (err == nil) {
					t.Fatalf("adopted %v: %v", row.adopted, err)
				}
				if !row.adopted {
					var refusal *ObjectRefusal
					if !errors.As(err, &refusal) || refusal.Rule != RuleObjectNotOwn || refusal.Record != recordNone {
						t.Fatalf("the refusal %#v", err)
					}
				}
			})
		}
	}
}

// T-4139: a create that fails (the name was taken since the read) is a
// failure, not a refusal: no replace, no apply, no record.
func TestACreateThatFailsIsAFailureAndNothingIsMerged(t *testing.T) {
	withObjectState(t)
	os.MkdirAll(goldenDir, 0o700)
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.args[0] == "create" {
			return failWith("", `Error from server (AlreadyExists): sealedsecrets.bitnami.com "ns-a---shop" already exists`)
		}
		return runResult{}, nil
	})
	_, err := ensureObject(repositorySpec())
	var pe *PhaseError
	if !errors.As(err, &pe) || IsObjectRefusal(err) || pe.Error() != "the SealedSecret could not be created: exit status 1" {
		t.Fatalf("the error %#v", err)
	}
	if len(r.cmds) != 2 || exists(goldenDir+objectsFile) {
		t.Fatalf("commands %v, record %v", r.cmds, exists(goldenDir+objectsFile))
	}
}

// T-4140: the write over an own object is tried once more from the read; a
// second failure is the failure.
func TestAFailedWriteIsTriedOnceMoreFromTheRead(t *testing.T) {
	for _, fails := range []int{1, 2} {
		t.Run(map[int]string{1: "once", 2: "twice"}[fails], func(t *testing.T) {
			withObjectState(t)
			writeRecordText(t, goldenDir, `{"version":1,"objects":[{"kind":"SEALED_SECRET","namespace":"rearm-cd","name":"ns-a---shop","uid":"11111111-1111-4111-8111-111111111111","origin":"CREATED","at":"x"}]}`)
			left := fails
			r := record(t, func(c command, _ int) (runResult, error) {
				if c.args[0] == "replace" && left > 0 {
					left--
					return failWith("", "Error from server (Conflict): the object has been modified")
				}
				return runResult{}, nil
			})
			r.cluster.put(sealedRes, "rearm-cd", goldenName, withUID(sealedAsLeft, uidAgent))
			_, err := ensureObject(repositorySpec())
			var verbs []string
			for _, c := range r.cmds {
				verbs = append(verbs, c.Args[0])
			}
			if got := strings.Join(verbs, ","); got != "get,replace,get,replace" {
				t.Fatalf("commands %s", got)
			}
			if (err != nil) != (fails == 2) {
				t.Fatalf("fails %d: %v", fails, err)
			}
			objectCountsMu.Lock()
			own := passObjectCounts.Own
			objectCountsMu.Unlock()
			if own != 1 {
				t.Fatalf("the object is counted %d times", own)
			}
		})
	}
}

// assertNoForceNorMerge is T-4141 over the commands of a test: no --force,
// no server-side apply, and apply only with the Application's manifest.
func assertNoForceNorMerge(t *testing.T, cmds []rec) {
	t.Helper()
	for _, c := range cmds {
		for _, a := range c.Args {
			if strings.HasPrefix(a, "--force") || strings.HasPrefix(a, "--server-side") {
				t.Fatalf("%v holds %s", c, a)
			}
		}
		if c.Program == KubectlApp && len(c.Args) > 1 && c.Args[0] == "apply" && !strings.HasSuffix(c.Args[1], "/"+ArgoApplicationManifest) {
			t.Fatalf("an apply that is not of an Application: %v", c)
		}
	}
}

// T-4141: every write of the agent's objects, over every kind and outcome.
func TestNoWriteOfAnObjectForcesOrMergesAndApplyIsForApplicationsOnly(t *testing.T) {
	withObjectState(t)
	writeEvidence(t, goldenDir, LastVersionFile)
	writeFile(t, goldenDir+InstallValues, "a: 1\n")
	r := record(t, nil)
	ForceConflicts = true
	rd := goldenDeployment()
	for i := 0; i < 2; i++ {
		ResolveSealedCredentials(rd, sealedAuth, GetHelmRepoInfoFromDeployment(rd), CredentialsCreds)
		installArgoApplication(goldenDir, rd, "argocd")
		applyWatcherSecret()
	}
	ecr := ecrDeployment()
	for i := 0; i < 2; i++ {
		ResolveEcrCredentials(ecr, sealedAuth, GetHelmRepoInfoFromDeployment(ecr), markerToken(&[]tokenCall{}))
	}
	verbs := map[string]bool{}
	for _, c := range r.cmds {
		verbs[c.Args[0]] = true
	}
	if !verbs["create"] || !verbs["replace"] || !verbs["apply"] {
		t.Fatalf("not every write ran: %v", verbs)
	}
	assertNoForceNorMerge(t, r.lists())
}
