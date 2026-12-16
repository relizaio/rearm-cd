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

// The cluster of the tests of own objects (TPF-366). It answers the reads
// and writes of cli/owned.go the way the design reads kubectl, the API server
// and the sealed-secrets controller (architecture of TPF-344, 3.1): a get
// with --ignore-not-found prints the object as JSON or nothing; a create
// fails when the name is taken; a replace or an apply whose manifest names
// another uid than the live object's fails; the controller makes the Secret
// of a SealedSecret with one controlling owner reference and writes its
// status. Objects are plain JSON maps, so a test can put an object in
// literally, as today's agent leaves it.

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// The uids of the tests.
const (
	uidAgent   = "11111111-1111-4111-8111-111111111111"
	uidOther   = "22222222-2222-4222-8222-222222222222"
	uidThird   = "33333333-3333-4333-8333-333333333333"
	uidFourth  = "44444444-4444-4444-8444-444444444444"
	secretRes  = "secret"
	sealedRes  = "sealedsecrets.bitnami.com"
	appRes     = "applications.argoproj.io"
	sealedKind = "SealedSecret"
)

// clusterWrite is one write the cluster received: its verb and the manifest
// as a plain map.
type clusterWrite struct {
	Verb     string
	Resource string
	Name     string
	Manifest map[string]any
	Text     string
}

// fakeCluster holds the objects by resource, namespace and name.
type fakeCluster struct {
	t       testing.TB
	objects map[string]map[string]any
	writes  []clusterWrite
	next    int
	// controllerOff: the controller makes no Secret and writes no status.
	controllerOff bool
	// noStatus: the controller makes the Secret and writes no status.
	noStatus bool
	// specRule: the API server and the controller as fact 8 of the design
	// reads them (TPF-366 architecture round 1): a replace whose spec is
	// equal to the live one keeps the generation, and the controller acts on
	// a SealedSecret only when it is created or its spec changes.
	specRule bool
	// secretOff: the controller writes the status and makes no Secret.
	secretOff bool
	// unsealed is the data the controller puts into the Secret it makes, as
	// plain texts; nil is a username and a password of the tests.
	unsealed map[string]string
	// unsealedByName is the data of the Secret of one name, before unsealed.
	unsealedByName map[string]map[string]string
}

func newFakeCluster(t testing.TB) *fakeCluster {
	return &fakeCluster{t: t, objects: map[string]map[string]any{}}
}

func objectKey(resource, namespace, name string) string {
	return resource + "/" + namespace + "/" + name
}

// put puts an object, given as JSON, into the cluster.
func (fc *fakeCluster) put(resource, namespace, name, text string) {
	fc.t.Helper()
	var obj map[string]any
	if err := json.Unmarshal([]byte(text), &obj); err != nil {
		fc.t.Fatalf("not JSON: %v", err)
	}
	fc.objects[objectKey(resource, namespace, name)] = obj
}

// get is an object of the cluster, or nil.
func (fc *fakeCluster) get(resource, namespace, name string) map[string]any {
	return fc.objects[objectKey(resource, namespace, name)]
}

func (fc *fakeCluster) remove(resource, namespace, name string) {
	delete(fc.objects, objectKey(resource, namespace, name))
}

// writesOf are the writes of one verb.
func (fc *fakeCluster) writesOf(verb string) []clusterWrite {
	var out []clusterWrite
	for _, w := range fc.writes {
		if w.Verb == verb {
			out = append(out, w)
		}
	}
	return out
}

func (fc *fakeCluster) newUID() string {
	fc.next++
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", fc.next)
}

func metaOf(obj map[string]any) map[string]any {
	m, _ := obj["metadata"].(map[string]any)
	if m == nil {
		m = map[string]any{}
		obj["metadata"] = m
	}
	return m
}

func generationOf(obj map[string]any) int64 {
	g, _ := metaOf(obj)["generation"].(float64)
	return int64(g)
}

func resourceOfKind(kind string) string {
	switch kind {
	case sealedKind:
		return sealedRes
	case "Application":
		return appRes
	}
	return secretRes
}

// argValue is the value of --flag= in the arguments.
func argValue(args []string, flag string) (string, bool) {
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, flag+"="); ok {
			return v, true
		}
	}
	return "", false
}

// answer answers a command of cli/owned.go; handled is false for any other.
func (fc *fakeCluster) answer(c command) (runResult, error, bool) {
	if c.program != KubectlApp || len(c.args) == 0 {
		return runResult{}, nil, false
	}
	switch c.args[0] {
	case "get":
		if len(c.args) < 2 || !holdsExactArg(c.args, "--ignore-not-found") {
			return runResult{}, nil, false
		}
		ns, _ := argValue(c.args, "--namespace")
		obj := fc.get(c.args[1], ns, c.args[len(c.args)-1])
		if obj == nil {
			return runResult{}, nil, true
		}
		if holdsExactArg(c.args, "--output=jsonpath={.metadata.uid}") {
			// The Application read of an Argo mode (cli/argo.go): the uid.
			uid, _ := metaOf(obj)["uid"].(string)
			return runResult{Stdout: uid}, nil, true
		}
		data, _ := json.Marshal(obj)
		return runResult{Stdout: string(data)}, nil, true
	case "create", "replace", "apply":
		file, ok := argValue(c.args, "--filename")
		if !ok {
			return runResult{}, nil, false
		}
		var text string
		if file == "-" {
			text = c.secretIn.reveal()
		} else {
			data, err := os.ReadFile(file)
			if err != nil {
				fc.t.Errorf("the manifest %s cannot be read: %v", file, err)
				res, err := failWith("", "error: the path does not exist")
				return res, err, true
			}
			text = string(data)
		}
		var manifest map[string]any
		if err := json.Unmarshal([]byte(text), &manifest); err != nil {
			fc.t.Errorf("the manifest is not JSON: %v", err)
			res, err := failWith("", "error: not JSON")
			return res, err, true
		}
		res, err := fc.write(c.args[0], manifest, text)
		return res, err, true
	}
	return runResult{}, nil, false
}

func holdsExactArg(args []string, a string) bool {
	for _, x := range args {
		if x == a {
			return true
		}
	}
	return false
}

// write is a create, a replace or an apply of a manifest.
func (fc *fakeCluster) write(verb string, manifest map[string]any, text string) (runResult, error) {
	meta := metaOf(manifest)
	kind, _ := manifest["kind"].(string)
	name, _ := meta["name"].(string)
	ns, _ := meta["namespace"].(string)
	resource := resourceOfKind(kind)
	fc.writes = append(fc.writes, clusterWrite{Verb: verb, Resource: resource, Name: name, Manifest: manifest, Text: text})
	live := fc.get(resource, ns, name)
	manifestUID, _ := meta["uid"].(string)
	switch {
	case verb == "create" && live != nil:
		return failWith("", fmt.Sprintf("Error from server (AlreadyExists): %s %q already exists", resource, name))
	case verb != "create" && live == nil && verb == "replace":
		return failWith("", fmt.Sprintf("Error from server (NotFound): %s %q not found", resource, name))
	case live != nil && manifestUID != "" && manifestUID != metaOf(live)["uid"]:
		return failWith("", "Error from server (Conflict): Precondition failed: UID in precondition does not match the UID in record")
	}
	obj := cloneMap(manifest)
	m := metaOf(obj)
	specChanged := true
	if live == nil {
		m["uid"] = fc.newUID()
		m["generation"] = float64(1)
	} else {
		m["uid"] = metaOf(live)["uid"]
		specChanged = !fc.specRule || !reflect.DeepEqual(live["spec"], obj["spec"])
		m["generation"] = float64(generationOf(live))
		if specChanged {
			m["generation"] = float64(generationOf(live) + 1)
		}
		if st, ok := live["status"]; ok && kind == sealedKind {
			obj["status"] = st
		}
	}
	fc.objects[objectKey(resource, ns, name)] = obj
	if kind == sealedKind && specChanged {
		fc.unseal(obj)
	}
	uid := m["uid"].(string)
	if kind == "Application" {
		return runResult{Stdout: uid}, nil
	}
	gen := ""
	if kind == sealedKind {
		gen = fmt.Sprint(generationOf(obj))
	}
	return runResult{Stdout: uid + "/" + gen}, nil
}

// unseal is the controller: it makes the Secret of the SealedSecret when none
// is there, and writes the status.
func (fc *fakeCluster) unseal(sealed map[string]any) {
	if fc.controllerOff {
		return
	}
	meta := metaOf(sealed)
	name, ns, uid := meta["name"].(string), meta["namespace"].(string), meta["uid"].(string)
	existing := fc.get(secretRes, ns, name)
	synced, message := "True", ""
	if existing != nil && !ownedByForTest(existing, uid) {
		synced, message = "False", fmt.Sprintf("Resource %q already exists and is not managed by SealedSecret", name)
	} else if existing == nil && !fc.secretOff {
		data := map[string]any{}
		unsealed := fc.unsealed
		if byName, ok := fc.unsealedByName[name]; ok {
			unsealed = byName
		}
		if unsealed == nil && strings.HasPrefix(name, "ecr-") {
			// The ECR key pair of the tests.
			unsealed = map[string]string{"username": "MARKER-E-5", "password": "MARKER-E-6"}
		}
		if unsealed == nil {
			unsealed = map[string]string{"username": "user", "password": "pass"}
		}
		for k, v := range unsealed {
			data[k] = base64.StdEncoding.EncodeToString([]byte(v))
		}
		var labels, annotations any
		if spec, ok := sealed["spec"].(map[string]any); ok {
			if tmpl, ok := spec["template"].(map[string]any); ok {
				if tm, ok := tmpl["metadata"].(map[string]any); ok {
					labels, annotations = tm["labels"], tm["annotations"]
				}
			}
		}
		secretMeta := map[string]any{
			"name": name, "namespace": ns, "uid": fc.newUID(),
			"ownerReferences": []any{map[string]any{
				"apiVersion": "bitnami.com/v1alpha1", "kind": sealedKind, "name": name, "uid": uid, "controller": true,
			}},
		}
		if labels != nil {
			secretMeta["labels"] = labels
		}
		if annotations != nil {
			secretMeta["annotations"] = annotations
		}
		fc.objects[objectKey(secretRes, ns, name)] = map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": secretMeta, "data": data}
	}
	if fc.noStatus {
		delete(sealed, "status")
		return
	}
	cond := map[string]any{"type": "Synced", "status": synced}
	if message != "" {
		cond["message"] = message
	}
	sealed["status"] = map[string]any{"observedGeneration": float64(generationOf(sealed)), "conditions": []any{cond}}
}

func ownedByForTest(secret map[string]any, uid string) bool {
	refs, _ := metaOf(secret)["ownerReferences"].([]any)
	for _, r := range refs {
		ref, _ := r.(map[string]any)
		if c, _ := ref["controller"].(bool); c {
			return ref["uid"] == uid && ref["kind"] == sealedKind
		}
	}
	return false
}

func cloneMap(m map[string]any) map[string]any {
	data, _ := json.Marshal(m)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return out
}

// recordCluster replaces the runner with one that answers by answer and then
// by the given cluster, for one test.
func recordCluster(t *testing.T, fc *fakeCluster, answer func(c command, n int) (runResult, error)) *recorder {
	t.Helper()
	r := record(t, answer)
	r.cluster = fc
	return r
}

// recordFile is the record of a directory, decoded into plain maps.
func recordFile(t *testing.T, dir string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(dir + objectsFile)
	if err != nil {
		t.Fatalf("no record in %s: %v", dir, err)
	}
	var rec map[string]any
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatalf("the record is not JSON: %v", err)
	}
	return rec
}

// writeRecordText writes a record file as the test gives it.
func writeRecordText(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+objectsFile, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

// writeEvidence writes the evidence file of a directory.
func writeEvidence(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+name, []byte("1.2.3"), 0600); err != nil {
		t.Fatal(err)
	}
}

// withObjectState runs a test in an empty workspace with the golden agent
// state, a fresh count of objects, KNOWN and a clock of the test.
func withObjectState(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("workspace", 0700); err != nil {
		t.Fatal(err)
	}
	withAgentState(t)
	origAdopt := AdoptObjects
	AdoptObjects = AdoptKnown
	noStatusLogged = new(sync.Once)
	objectCountsMu.Lock()
	origLast := lastObjectCounts
	passObjectCounts, lastObjectCounts = objectCounts{}, nil
	objectCountsMu.Unlock()
	t.Cleanup(func() {
		AdoptObjects = origAdopt
		objectCountsMu.Lock()
		passObjectCounts, lastObjectCounts = objectCounts{}, origLast
		objectCountsMu.Unlock()
	})
}

// The commands of the watcher's Secret: the read, then the create or the
// replace from the standard input.
func watcherSecretRead(ns string) rec {
	return cmdOf(KubectlApp, "get", "secret", "--namespace="+ns, "--ignore-not-found", "--output=json", "--", "rearm-watcher")
}

var (
	createFromInput  = cmdOf(KubectlApp, "create", "--filename=-", "--output=jsonpath={.metadata.uid}/{.metadata.generation}")
	replaceFromInput = cmdOf(KubectlApp, "replace", "--filename=-", "--output=jsonpath={.metadata.uid}/{.metadata.generation}")
)

// writesObject says whether a command is a write of an object from a
// manifest: a create, a replace or an apply.
func writesObject(c command) bool {
	return len(c.args) > 1 && (c.args[0] == "create" || c.args[0] == "replace" || c.args[0] == "apply") && strings.HasPrefix(c.args[1], "--filename=")
}

// isObjectWrite is writesObject for a recorded command.
func isObjectWrite(c rec) bool {
	return len(c.Args) > 1 && (c.Args[0] == "create" || c.Args[0] == "replace" || c.Args[0] == "apply") && strings.HasPrefix(c.Args[1], "--filename=")
}

// readOf is the read of one object by its resource, namespace and name.
func readOf(resource, ns, name string) rec {
	return cmdOf(KubectlApp, "get", resource, "--namespace="+ns, "--ignore-not-found", "--output=json", "--", name)
}

// createOf and replaceOf are the create and the replace of a manifest file.
func createOf(path string) rec {
	return cmdOf(KubectlApp, "create", "--filename="+path, "--output=jsonpath={.metadata.uid}/{.metadata.generation}")
}

func replaceOf(path string) rec {
	return cmdOf(KubectlApp, "replace", "--filename="+path, "--output=jsonpath={.metadata.uid}/{.metadata.generation}")
}

// labelledInput is the secret input of the last command shown by label.
func labelledInput(t *testing.T, r *recorder, label word) string {
	t.Helper()
	for i := len(r.cmds) - 1; i >= 0; i-- {
		if r.cmds[i].InputLabel == label {
			return r.cmds[i].SecretInput
		}
	}
	t.Fatalf("no command with the input %s: %v", label, r.cmds)
	return ""
}
