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

// TPF-366: the Application and the watcher's Secret as the agent's own
// objects, the manifests' uid and annotation, the setting, the case of a
// plain Secret of the ECR path in the way, dry run, and the guard. T-4142,
// T-4143, T-4165, T-4173, T-4175, T-4180, T-4181, T-4186.

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

// T-4142: an Application that is absent is created with its last-applied
// annotation; an own one is applied with its uid; a foreign one is refused
// with Application in the sentence and the phase HELM_INSTALL, and the values
// file of the pass is removed so that the install stays due.
func TestTheApplicationIsCreatedThenAppliedWithItsUidAndAForeignOneIsRefused(t *testing.T) {
	withObjectState(t)
	writeEvidence(t, goldenDir, LastVersionFile)
	writeFile(t, goldenDir+InstallValues, "a: 1\n")
	SecretsNamespace = "argocd"
	r := record(t, nil)
	rd := goldenDeployment()
	if err := installArgoApplication(goldenDir, rd); err != nil {
		t.Fatal(err)
	}
	read := readOf(appRes, "argocd", goldenName)
	create := cmdOf(KubectlApp, "create", "--filename=workspace/ns-a---shop/argo-app.yaml", "--save-config=true", "--output=jsonpath={.metadata.uid}")
	apply := cmdOf(KubectlApp, "apply", "--filename=workspace/ns-a---shop/argo-app.yaml", "--output=jsonpath={.metadata.uid}")
	if got := r.lists(); !reflect.DeepEqual(got[len(got)-2:], []rec{read, create}) {
		t.Fatalf("absent: %v", got)
	}
	uid := metaOf(r.cluster.get(appRes, "argocd", goldenName))["uid"].(string)
	r.reset()
	if err := installArgoApplication(goldenDir, rd); err != nil {
		t.Fatal(err)
	}
	if got := r.lists(); !reflect.DeepEqual(got[len(got)-2:], []rec{read, apply}) {
		t.Fatalf("own: %v", got)
	}
	if got := manifestUID(t, goldenDir+ArgoApplicationManifest); got != uid {
		t.Fatalf("the manifest holds the uid %q, want %q", got, uid)
	}
	// Someone put another Application in the place of the agent's own.
	r.cluster.put(appRes, "argocd", goldenName, `{"apiVersion":"argoproj.io/v1alpha1","kind":"Application","metadata":{"name":"ns-a---shop","namespace":"argocd","uid":"22222222-2222-4222-8222-222222222222",`+
		`"labels":{"reliza.io/type":"cdresource","reliza.io/name":"ns-a---shop"}}}`)
	writeFile(t, goldenDir+ValuesDiff, "a: 1\n")
	r.reset()
	DrainDeployFailures()
	err := installArgoApplication(goldenDir, rd)
	if !ReportObjectRefusal(goldenName, goldenNs, PhaseHelmInstall, err) {
		t.Fatalf("not a refusal: %v", err)
	}
	// The write removes nothing itself: the controller keeps the install due
	// and removes the values file of the pass (TPF-372; T-4263).
	if _, serr := os.Lstat(goldenDir + ValuesDiff); serr != nil {
		t.Errorf("the values file of the pass is gone after the refusal: %v", serr)
	}
	events := DrainDeployFailures()
	if len(events) != 1 || events[0].Message != sentenceNotOwnApp || events[0].Phase != "HELM_INSTALL" {
		t.Fatalf("events %+v", events)
	}
	for _, c := range r.cmds {
		if isObjectWrite(c) {
			t.Fatalf("a write over the foreign Application: %v", c)
		}
	}
}

// manifestMap is a manifest text as a plain map.
func manifestMap(t *testing.T, text string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// T-4143: every manifest carries the annotation of the agent's namespace,
// a SealedSecret also in its template; NOCREDS has an empty encryptedData and
// no null; no uid without one given, and the given uid when given.
func TestEveryManifestCarriesTheAgentsAnnotationAndAUidOnlyWhenGiven(t *testing.T) {
	withObjectState(t)
	rd := goldenDeployment()
	hri := GetHelmRepoInfoFromDeployment(rd)
	writeFile(t, goldenDir+InstallValues, "a: 1\n")
	for _, uid := range []string{"", uidAgent} {
		files := map[string]func(p string) error{
			"NOCREDS": func(p string) error {
				return WriteRepositorySecret(p, rd, ComponentAuth{Type: "NOCREDS"}, "rearm-cd", hri, uid, "")
			},
			"CREDS": func(p string) error { return WriteRepositorySecret(p, rd, sealedAuth, "rearm-cd", hri, uid, "") },
			"ECR":   func(p string) error { return WriteEcrSecret(p, rd, sealedAuth, "rearm-cd", uid, "") },
			"Application": func(p string) error {
				return writeArgoApplication(p, rd, "argocd", goldenDir, uid)
			},
		}
		for what, write := range files {
			text := writtenBytes(t, write)
			m := manifestMap(t, text)
			meta := m["metadata"].(map[string]any)
			if ann, _ := meta["annotations"].(map[string]any); ann["reliza.io/agent-namespace"] != "rearm-cd" {
				t.Errorf("%s: the annotations %v", what, meta["annotations"])
			}
			if got, has := meta["uid"]; (uid == "" && has) || (uid != "" && got != "11111111-1111-4111-8111-111111111111") {
				t.Errorf("%s with the uid %q: metadata.uid %v %v", what, uid, got, has)
			}
			if what == "Application" {
				continue
			}
			tmpl := m["spec"].(map[string]any)["template"].(map[string]any)["metadata"].(map[string]any)
			if ann, _ := tmpl["annotations"].(map[string]any); ann["reliza.io/agent-namespace"] != "rearm-cd" {
				t.Errorf("%s: the template's annotations %v", what, tmpl["annotations"])
			}
			if what == "NOCREDS" {
				if enc := m["spec"].(map[string]any)["encryptedData"]; !reflect.DeepEqual(enc, map[string]any{}) || strings.Contains(text, "null") {
					t.Errorf("NOCREDS: encryptedData %v in\n%s", enc, text)
				}
			}
		}
		for what, secret := range map[string]func() (Secret, error){
			"the plain Secret": func() (Secret, error) {
				return plainSecretManifest(secretMeta{Name: goldenName, Namespace: "rearm-cd", UID: uid, Annotations: agentAnnotation()}, map[string]string{"a": "b"}, nil)
			},
		} {
			s, err := secret()
			if err != nil {
				t.Fatal(err)
			}
			meta := manifestMap(t, s.reveal())["metadata"].(map[string]any)
			if ann, _ := meta["annotations"].(map[string]any); ann["reliza.io/agent-namespace"] != "rearm-cd" {
				t.Errorf("%s: the annotations %v", what, meta["annotations"])
			}
			if got, has := meta["uid"]; (uid == "" && has) || (uid != "" && got != "11111111-1111-4111-8111-111111111111") {
				t.Errorf("%s with the uid %q: metadata.uid %v %v", what, uid, got, has)
			}
		}
	}
}

// watcherSecretAsLeft is the Secret rearm-watcher as today's agent leaves it:
// made by kubectl create secret generic and applied, no label at all.
const watcherSecretAsLeft = `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"rearm-watcher","namespace":"rearm-cd","uid":"UID",` +
	`"annotations":{"kubectl.kubernetes.io/last-applied-configuration":"{}"}},"data":{"rearm-api-id":"eA==","rearm-api-key":"eQ=="}}`

// T-4165: the watcher's Secret: absent, created; own, replaced; there
// without a record and with the watcher's version file, adopted into the
// watcher's record and replaced by stdin with the live uid; there without
// both, refused: no helm upgrade, one event WATCHER_INSTALL.
func TestTheWatchersSecretIsCreatedReplacedAdoptedOrRefused(t *testing.T) {
	inWatcherWorkspace(t)
	withObjectState(t)
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	withHubKeyOf(t, "id-1", "key-1")
	r := record(t, nil)
	if err := applyWatcherSecret(); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r, watcherSecretRead("rearm-cd"), createFromInput)
	r.reset()
	if err := applyWatcherSecret(); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r, watcherSecretRead("rearm-cd"), replaceFromInput)

	// Adopted: no record, the version file there.
	os.Remove(watcherPath + objectsFile)
	writeEvidence(t, watcherPath, "lastKnownWatcherHelmVersion")
	r.cluster.put(secretRes, "rearm-cd", "rearm-watcher", withUID(watcherSecretAsLeft, uidOther))
	r.reset()
	logs := observeLog(t)
	if err := applyWatcherSecret(); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r, watcherSecretRead("rearm-cd"), replaceFromInput)
	if len(logHolding(logs, "object adopted")) != 1 {
		t.Fatalf("lines %v", logs.All())
	}
	rec := readRecord(watcherPath)
	if len(rec) != 1 || rec[0].Origin != originAdopted || rec[0].UID != uidOther || rec[0].Kind != kindSecret || rec[0].Name != "rearm-watcher" {
		t.Fatalf("the watcher's record %+v", rec)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(r.cmds[1].SecretInput), &m); err != nil || metaOf(m)["uid"] != uidOther {
		t.Fatalf("the replace's manifest %v %v", err, m)
	}
}

// T-4186: the watcher's Secret after a switch-off: no record and no version
// file. KNOWN: no write, no helm, no version file, one event WATCHER_INSTALL
// with the sentence of OBJECT_NOT_OWN for a Secret. LABELLED: adopted, the
// replace by stdin with its uid, then the pull of the chart and the install.
func TestTheWatchersSecretAfterASwitchOffIsRefusedUnlessLabelled(t *testing.T) {
	for _, mode := range []AdoptionMode{AdoptKnown, AdoptLabelled} {
		t.Run(string(mode), func(t *testing.T) {
			inWatcherWorkspace(t)
			withObjectState(t)
			AdoptObjects = mode
			t.Setenv("REARM_URI", goldenWatcherUri)
			withClusterNamespaces(t, []string{"ns-a"}, nil)
			r := record(t, nil)
			r.cluster.put(secretRes, "rearm-cd", "rearm-watcher", withUID(watcherSecretAsLeft, uidOther))
			logs := observeLog(t)
			DrainDeployFailures()
			InstallWatcher(namespaceSet("ns-a"))
			helm := helmOnly(r)
			events := DrainDeployFailures()
			if mode == AdoptKnown {
				for _, c := range r.cmds {
					if isObjectWrite(c) {
						t.Fatalf("a write: %v", c)
					}
				}
				if len(helm) != 0 || exists(watcherHelmLastKnownVersion) {
					t.Fatalf("helm %v, version file %v", helm, exists(watcherHelmLastKnownVersion))
				}
				if len(events) != 1 || events[0].Phase != "WATCHER_INSTALL" || events[0].DeploymentName != "rearm-watcher" || events[0].Namespace != "rearm-cd" || events[0].Message != sentenceNotOwnSecret {
					t.Fatalf("events %+v", events)
				}
				return
			}
			// The pull of the watcher's chart (TPF-371), then the install.
			if len(logHolding(logs, "object adopted")) != 1 || len(helm) != 2 || helm[0].Args[0] != "pull" || helm[1].Args[0] != "upgrade" || len(events) != 0 {
				t.Fatalf("adopted lines %d, helm %v, events %+v", len(logHolding(logs, "object adopted")), helm, events)
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(labelledInput(t, r, "Secret rearm-watcher")), &m); err != nil || metaOf(m)["uid"] != uidOther {
				t.Fatalf("the replace's manifest %v %v", err, m)
			}
		})
	}
}

// T-4173: CREDS, the record holds the agent's plain Secret ns-a---shop of the
// ECR path, and the controller reports False: a failure with the message of
// E12, no write to that Secret and no delete.
func TestThePlainSecretOfAnEarlierEcrPathInTheWayIsAFailureThatNamesTheHandStep(t *testing.T) {
	withObjectState(t)
	writeRecordText(t, goldenDir, `{"version":1,"objects":[`+
		`{"kind":"SECRET","namespace":"rearm-cd","name":"ns-a---shop","uid":"33333333-3333-4333-8333-333333333333","origin":"CREATED","at":"x"}]}`)
	r := unsealCluster(t, secretOwnedBy("", b64("AWS"), b64("token")), sealedAt("1", "1", "False"))
	_, _, err := awaitUnsealed(ownedSealed, true)
	wantPhaseError(t, err, PhaseSecrets, "a Secret that rearm-cd wrote for an ECR registry stands in the way, delete it once", "")
	for _, c := range r.cmds {
		if c.Args[0] != "get" {
			t.Fatalf("a command other than a read: %v", c)
		}
	}
}

// T-4175: the setting ADOPT_OBJECTS.
func TestTheAdoptionSettingIsKnownUnlessItSaysLabelled(t *testing.T) {
	for text, want := range map[string]AdoptionMode{"": AdoptKnown, "KNOWN": AdoptKnown, "LABELLED": AdoptLabelled, "labelled": AdoptLabelled, "yes": AdoptKnown} {
		logs := observeLog(t)
		if got := readAdoptionMode(text); got != want {
			t.Errorf("%q gave %s, want %s", text, got, want)
		}
		warnings := logs.FilterLevelExact(zapcore.WarnLevel).All()
		if wantWarn := text == "yes"; (len(warnings) == 1) != wantWarn || len(warnings) > 1 {
			t.Errorf("%q: warnings %v", text, warnings)
		}
		if text == "yes" && strings.Contains(warnings[0].Message, "yes") {
			t.Errorf("the warning names the value: %q", warnings[0].Message)
		}
	}
}

// T-4181: under dry run, an absent SealedSecret: the create is logged and not
// run, nothing is recorded, the step ends with DRY_RUN: no sealed secret yet;
// an own one: the replace is logged, the poll and the read run.
func TestUnderDryRunAnAbsentSealedSecretEndsTheStepAndAnOwnOneIsRead(t *testing.T) {
	withObjectState(t)
	os.MkdirAll(goldenDir, 0o700)
	DryRun = true
	r := record(t, nil)
	logs := observeLog(t)
	rd := goldenDeployment()
	_, err := ResolveSealedCredentials(rd, sealedAuth, GetHelmRepoInfoFromDeployment(rd), CredentialsCreds)
	if !IsDryRunWithoutSealedSecret(err) {
		t.Fatalf("the error %v", err)
	}
	assertCommands(t, r, readOf(sealedRes, "rearm-cd", goldenName))
	if len(logHolding(logs, "DRY_RUN: would execute: tools/kubectl create --filename=workspace/ns-a---shop/reposecret.yaml")) != 1 ||
		len(logHolding(logs, "DRY_RUN: no sealed secret yet")) != 1 || exists(goldenDir+objectsFile) {
		t.Fatalf("lines %v, record %v", logs.All(), exists(goldenDir+objectsFile))
	}

	// Own: made by a pass that is not dry.
	DryRun = false
	if _, err := ResolveSealedCredentials(rd, sealedAuth, GetHelmRepoInfoFromDeployment(rd), CredentialsCreds); err != nil {
		t.Fatal(err)
	}
	DryRun = true
	r.reset()
	logs.TakeAll()
	creds, err := ResolveSealedCredentials(rd, sealedAuth, GetHelmRepoInfoFromDeployment(rd), CredentialsCreds)
	if err != nil || creds.Login != "user" {
		t.Fatalf("%q %v", creds.Login, err)
	}
	assertCommands(t, r, readOf(sealedRes, "rearm-cd", goldenName), readOf(sealedRes, "rearm-cd", goldenName), readOf(secretRes, "rearm-cd", goldenName))
	if len(logHolding(logs, "DRY_RUN: would execute: tools/kubectl replace --filename=workspace/ns-a---shop/reposecret.yaml")) != 1 {
		t.Fatalf("lines %v", logs.All())
	}
}

// T-4180: decodeClusterObject is called only in cli/owned.go; the old doors
// do not exist; a kubectl create, replace or apply is built only in
// cli/owned.go (and create ns in cli/helm.go).
func TestEveryWriteOfTheAgentsObjectsIsInOwnedGo(t *testing.T) {
	sources := moduleSources(t)
	gone := map[string]bool{"KubectlApply": true, "WaitUntilSecretCreated": true, "ResolveHelmAuthSecret": true, "getRegionFromPaUrl": true, "applySecretManifest": true}
	for name, src := range sources {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				if gone[x.Name.Name] {
					t.Errorf("%s declares %s", name, x.Name.Name)
				}
			case *ast.CallExpr:
				id, ok := ast.Unparen(x.Fun).(*ast.Ident)
				if !ok {
					return true
				}
				if id.Name == "decodeClusterObject" && name != "cli/owned.go" {
					t.Errorf("%s calls decodeClusterObject at %v", name, fset.Position(x.Pos()))
				}
				if id.Name != "newCommand" || len(x.Args) < 2 {
					return true
				}
				prog, ok := x.Args[0].(*ast.Ident)
				lit, ok2 := x.Args[1].(*ast.BasicLit)
				if !ok || !ok2 || prog.Name != "KubectlApp" {
					return true
				}
				verb := strings.Trim(lit.Value, `"`)
				if verb != "create" && verb != "replace" && verb != "apply" {
					return true
				}
				createNs := verb == "create" && len(x.Args) > 2 && name == "cli/helm.go"
				if name != "cli/owned.go" && !createNs {
					t.Errorf("%s builds kubectl %s at %v", name, verb, fset.Position(x.Pos()))
				}
			}
			return true
		})
	}
}
