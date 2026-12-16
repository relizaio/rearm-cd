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
package cli_test

// TPF-366 (TPF-344 architecture round 2, 3.6.1, 3.7, 3.7.1 to 3.7.3): whole
// passes over the agent's own objects. The cluster of the tests answers the
// reads and writes; the objects an earlier agent left are written out in each
// test as that agent leaves them. T-4150, T-4160 to T-4164, T-4170 to T-4172,
// T-4182 to T-4188.

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"go.uber.org/zap/zaptest/observer"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const (
	ownUID    = "11111111-1111-4111-8111-111111111111"
	otherUID  = "22222222-2222-4222-8222-222222222222"
	thirdUID  = "33333333-3333-4333-8333-333333333333"
	fourthUID = "44444444-4444-4444-8444-444444444444"

	sealedR = "sealedsecrets.bitnami.com"
	secretR = "secret"
	appR    = "applications.argoproj.io"

	credsHub   = `{"deliverableDownloadSecrets":{"login":"sealed-u","password":"sealed-p","type":"CREDS"}}`
	ecrHub     = `{"deliverableDownloadSecrets":{"login":"sealed-u","password":"sealed-p","type":"ECR"}}`
	notOwnSS   = "refused by rearm-cd before anything was written, rule OBJECT_NOT_OWN. A SealedSecret with the name this deployment needs exists in the namespace where rearm-cd keeps its secrets, and rearm-cd has no record of having made it. It was not read and not changed. The deployment is left as it runs. Before removing or adopting that object, see objects ReARM CD owns in the rearm-cd README."
	notOwnSecr = "refused by rearm-cd before any credentials are used, rule SECRET_NOT_OWN. A Secret with the name this deployment needs exists and was not made by the sealed-secrets controller from the SealedSecret of rearm-cd. Its content was not used and no credentials were sent anywhere. The deployment is left as it runs. Remove that Secret and the controller makes the right one."
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// ownWorld answers a pass: the hub, the pull, a replacetags that writes its
// output file, and a helm list that names the release when listed is set.
func ownWorld(w world, listed bool) func(program string, args []string) (string, bool) {
	return func(program string, args []string) (string, bool) {
		joined := strings.Join(args, " ")
		switch {
		case program == string(cli.RearmCliApp) && strings.HasPrefix(joined, "devops replacetags"):
			if out := optionOf(args, "--outfile="); out != "" {
				os.WriteFile(out, []byte("a: 1\n"), 0600)
			}
		case program == string(cli.HelmApp) && strings.HasPrefix(joined, "list") && listed:
			return "NAME\nshop\n", false
		}
		return w.answer(program, args)
	}
}

// sealedLeft is a SealedSecret as today's agent leaves it: the two labels with
// its own name, kubectl's last-applied annotation, no annotation of the agent's
// namespace, synced at generation 1. data is its encryptedData.
func sealedLeft(ns, name, uid, data string) string {
	return `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","metadata":{"name":"` + name + `","namespace":"` + ns + `","uid":"` + uid + `","generation":1,` +
		`"labels":{"reliza.io/type":"cdresource","reliza.io/name":"` + name + `"},` +
		`"annotations":{"kubectl.kubernetes.io/last-applied-configuration":"{}","sealedsecrets.bitnami.com/namespace-wide":"true"}},` +
		`"spec":{"encryptedData":` + data + `},"status":{"observedGeneration":1,"conditions":[{"type":"Synced","status":"True"}]}}`
}

// unsealedLeft is the Secret the controller made from the SealedSecret of
// sealedUID ("" leaves the owner reference out), with the template's labels.
func unsealedLeft(ns, name, sealedUID, username, password string) string {
	refs := ""
	if sealedUID != "" {
		refs = `"ownerReferences":[{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","name":"` + name + `","uid":"` + sealedUID + `","controller":true}],`
	}
	return `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"` + name + `","namespace":"` + ns + `","uid":"55555555-5555-4555-8555-555555555555",` + refs +
		`"labels":{"argocd.argoproj.io/secret-type":"repository","reliza.io/type":"cdresource","reliza.io/name":"` + name + `"}},` +
		`"data":{"username":"` + username + `","password":"` + password + `"}}`
}

// recordOf is a record file of one entry, as the agent writes it.
func writeObjects(t *testing.T, dir, entries string) {
	t.Helper()
	if err := os.MkdirAll("workspace/"+dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("workspace/"+dir+"/objects.json", []byte(`{"version":1,"objects":[`+entries+`]}`), 0600); err != nil {
		t.Fatal(err)
	}
}

func entryOf(kind, ns, name, uid, origin string) string {
	return `{"kind":"` + kind + `","namespace":"` + ns + `","name":"` + name + `","uid":"` + uid + `","origin":"` + origin + `","at":"2026-12-10T03:00:00Z"}`
}

// objectsOf is the record of a deployment directory as plain maps, without
// the instants.
func objectsOf(t *testing.T, dir string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile("workspace/" + dir + "/objects.json")
	if err != nil {
		t.Fatalf("no record: %v", err)
	}
	var rec struct {
		Version int              `json:"version"`
		Objects []map[string]any `json:"objects"`
	}
	if err := json.Unmarshal(data, &rec); err != nil || rec.Version != 1 {
		t.Fatalf("the record %s: %v", data, err)
	}
	for _, o := range rec.Objects {
		if at, _ := o["at"].(string); !strings.HasSuffix(at, "Z") {
			t.Fatalf("the instant %q", at)
		}
		delete(o, "at")
	}
	return rec.Objects
}

// lineFields are the fields of the lines of a message.
func lineFields(logs *observer.ObservedLogs, message string) []map[string]any {
	var out []map[string]any
	for _, e := range logs.All() {
		if e.Message == message {
			out = append(out, e.ContextMap())
		}
	}
	return out
}

// writesOf are the writes of a verb to a name.
func writesTo(p *cli.PassRecorder, verb, name string) []cli.ClusterWrite {
	var out []cli.ClusterWrite
	for _, w := range p.Cluster().Writes(verb) {
		if w.Name == name {
			out = append(out, w)
		}
	}
	return out
}

func metaField(w cli.ClusterWrite, key string) any {
	m, _ := w.Manifest["metadata"].(map[string]any)
	return m[key]
}

func annotationOf(w cli.ClusterWrite) any {
	a, _ := metaField(w, "annotations").(map[string]any)
	return a["reliza.io/agent-namespace"]
}

// noMarker fails when a text of the pass holds one of the markers.
func noMarker(t *testing.T, p *cli.PassRecorder, logs *observer.ObservedLogs, markers ...string) {
	t.Helper()
	var texts []string
	for _, c := range p.Full() {
		texts = append(texts, strings.Join(c.Args, " "), c.SecretInput)
	}
	for _, e := range p.Events() {
		texts = append(texts, e.Message, e.Detail)
	}
	for _, e := range logs.All() {
		data, _ := json.Marshal(e.ContextMap())
		texts = append(texts, e.Message, string(data))
	}
	for _, m := range markers {
		for _, text := range texts {
			if strings.Contains(text, m) || strings.Contains(text, b64(m)) {
				t.Fatalf("%s is in %q", m, text)
			}
		}
	}
}

// T-4150, the task's first test: a CREDS deployment whose own SealedSecret
// stands beside a Secret of its name that the controller did not make (both
// labels, no owner reference, the markers in its data): no helm command, one
// refusal with the sentence of SECRET_NOT_OWN, the markers nowhere, the
// directory kept and nothing uninstalled or deleted.
func TestTheTasksFirstTestASecretTheControllerDidNotMakeIsNeverRead(t *testing.T) {
	inWorkspace(t)
	logs := cli.ObserveLog(t)
	writeObjects(t, "ns-a---shop", entryOf("SEALED_SECRET", agentNs, "ns-a---shop", ownUID, "CREATED"))
	w := world{export: cli.ExportJSON(credsEntry("ns-a---shop", chartAddress)), delsecrets: credsHub, namespaces: "ns-a"}
	p := cli.RecordPass(t, ownWorld(w, false))
	p.Cluster().Put(sealedR, agentNs, "ns-a---shop", sealedLeft(agentNs, "ns-a---shop", ownUID, `{"username":"x","password":"y"}`))
	p.Cluster().Put(secretR, agentNs, "ns-a---shop", unsealedLeft(agentNs, "ns-a---shop", "", b64("MARKER-03"), b64("MARKER-04")))
	controller.RunPass()
	for _, c := range p.Full() {
		if c.Program == cli.HelmApp && strings.Contains(strings.Join(c.Args, " "), "shop") && !strings.Contains(strings.Join(c.Args, " "), "rearm-watcher") {
			t.Errorf("a helm command for the refused entry: %v", c)
		}
		if c.Args[0] == "delete" || c.Args[0] == "uninstall" {
			t.Errorf("a removal: %v", c)
		}
	}
	events := eventsOf(p, "ns-a---shop")
	if len(events) != 1 || events[0].Message != notOwnSecr || events[0].Phase != "SECRETS" || events[0].FailureClass != "UNKNOWN" || events[0].Detail != "" {
		t.Fatalf("events %+v", events)
	}
	noMarker(t, p, logs, "MARKER-03", "MARKER-04")
	if !exists(t, "workspace/ns-a---shop") {
		t.Fatal("the directory of the refused entry is gone")
	}
}

// commandsNaming are the kubectl and helm commands of a pass that name the
// deployment, a registry login and a pull, as texts.
func commandsNaming(p *cli.PassRecorder, names ...string) []string {
	var out []string
	for _, c := range p.Full() {
		if c.InputLabel == "Secret rearm-watcher" {
			continue
		}
		joined := strings.TrimPrefix(string(c.Program), "tools/") + " " + strings.Join(c.Args, " ")
		hit := strings.HasPrefix(joined, "helm registry login") || strings.HasPrefix(joined, "helm pull") || c.Program == cli.KubectlApp && strings.HasPrefix(c.Args[1], "--filename=-")
		for _, n := range names {
			hit = hit || c.Program == cli.KubectlApp && strings.Contains(joined, n)
		}
		if hit && !strings.Contains(joined, "rearm-watcher") && !strings.Contains(joined, " ns ") {
			out = append(out, joined)
		}
	}
	return out
}

// T-4160: a whole pass of a CREDS deployment whose objects are its own.
func TestAWholePassOverOwnObjectsOfTypeCreds(t *testing.T) {
	inWorkspace(t)
	writeObjects(t, "ns-a---shop", entryOf("SEALED_SECRET", agentNs, "ns-a---shop", ownUID, "CREATED"))
	w := world{export: cli.ExportJSON(credsEntry("ns-a---shop", chartAddress)), delsecrets: credsHub, namespaces: "ns-a"}
	p := cli.RecordPass(t, ownWorld(w, false))
	p.Cluster().Put(sealedR, agentNs, "ns-a---shop", sealedLeft(agentNs, "ns-a---shop", ownUID, `{"username":"x","password":"y"}`))
	p.Cluster().Put(secretR, agentNs, "ns-a---shop", unsealedLeft(agentNs, "ns-a---shop", ownUID, b64("alice"), b64("s3cret")))
	controller.RunPass()
	want := []string{
		"kubectl get sealedsecrets.bitnami.com --namespace=rearm-cd --ignore-not-found --output=json -- ns-a---shop",
		"kubectl replace --filename=workspace/ns-a---shop/reposecret.yaml --output=jsonpath={.metadata.uid}/{.metadata.generation}",
		"kubectl get sealedsecrets.bitnami.com --namespace=rearm-cd --ignore-not-found --output=json -- ns-a---shop",
		"kubectl get secret --namespace=rearm-cd --ignore-not-found --output=json -- ns-a---shop",
		"helm registry login --username=alice --password-stdin -- registry.example.com",
		"helm pull --version=1.2.3 --destination=workspace/ns-a---shop/.pull/pad/out -- oci://registry.example.com/charts/shop",
	}
	if got := commandsNaming(p, "ns-a---shop"); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands\n got %q\nwant %q", got, want)
	}
	if len(p.Events()) != 0 {
		t.Fatalf("events %+v", p.Events())
	}
}

// T-4161: a whole pass of an ECR deployment whose objects are its own.
func TestAWholePassOverOwnObjectsOfTypeEcr(t *testing.T) {
	inWorkspace(t)
	r2EcrServer(t)
	writeObjects(t, "ns-a---shop", entryOf("SEALED_SECRET", agentNs, "ecr-ns-a---shop", ownUID, "CREATED")+","+entryOf("SECRET", agentNs, "ns-a---shop", thirdUID, "CREATED"))
	w := world{export: cli.ExportJSON(credsEntry("ns-a---shop", ecrChartAddress)), delsecrets: ecrHub, namespaces: "ns-a"}
	p := cli.RecordPass(t, ownWorld(w, false))
	p.Cluster().Put(sealedR, agentNs, "ecr-ns-a---shop", sealedLeft(agentNs, "ecr-ns-a---shop", ownUID, `{"username":"x","password":"y"}`))
	p.Cluster().Put(secretR, agentNs, "ecr-ns-a---shop", unsealedLeft(agentNs, "ecr-ns-a---shop", ownUID, b64("AKIDTEST"), b64("sekret")))
	p.Cluster().Put(secretR, agentNs, "ns-a---shop", `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"ns-a---shop","namespace":"rearm-cd","uid":"`+thirdUID+`"}}`)
	controller.RunPass()
	want := []string{
		"kubectl get sealedsecrets.bitnami.com --namespace=rearm-cd --ignore-not-found --output=json -- ecr-ns-a---shop",
		"kubectl replace --filename=workspace/ns-a---shop/ecrreposecret.yaml --output=jsonpath={.metadata.uid}/{.metadata.generation}",
		"kubectl get sealedsecrets.bitnami.com --namespace=rearm-cd --ignore-not-found --output=json -- ecr-ns-a---shop",
		"kubectl get secret --namespace=rearm-cd --ignore-not-found --output=json -- ecr-ns-a---shop",
		"kubectl get secret --namespace=rearm-cd --ignore-not-found --output=json -- ns-a---shop",
		"kubectl replace --filename=- --output=jsonpath={.metadata.uid}/{.metadata.generation}",
		"helm registry login --username=AWS --password-stdin -- 123456789012.dkr.ecr.us-east-1.amazonaws.com",
		"helm pull --version=1.2.3 --destination=workspace/ns-a---shop/.pull/pad/out -- oci://123456789012.dkr.ecr.us-east-1.amazonaws.com/charts/shop",
	}
	if got := commandsNaming(p, "ns-a---shop"); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands\n got %q\nwant %q", got, want)
	}
}

// T-4162: a whole pass of a NOCREDS deployment whose objects are its own; the
// data of the Secret is not base64 and nothing fails, as nothing of it is
// decoded.
func TestAWholePassOverOwnObjectsOfTypeNocreds(t *testing.T) {
	inWorkspace(t)
	writeObjects(t, "ns-a---shop", entryOf("SEALED_SECRET", agentNs, "ns-a---shop", ownUID, "CREATED"))
	p := cli.RecordPass(t, ownWorld(world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress)), namespaces: "ns-a"}, false))
	p.Cluster().Put(sealedR, agentNs, "ns-a---shop", sealedLeft(agentNs, "ns-a---shop", ownUID, `{}`))
	p.Cluster().Put(secretR, agentNs, "ns-a---shop", unsealedLeft(agentNs, "ns-a---shop", ownUID, "!not base64", "!not base64"))
	controller.RunPass()
	want := []string{
		"kubectl get sealedsecrets.bitnami.com --namespace=rearm-cd --ignore-not-found --output=json -- ns-a---shop",
		"kubectl replace --filename=workspace/ns-a---shop/reposecret.yaml --output=jsonpath={.metadata.uid}/{.metadata.generation}",
		"kubectl get sealedsecrets.bitnami.com --namespace=rearm-cd --ignore-not-found --output=json -- ns-a---shop",
		"kubectl get secret --namespace=rearm-cd --ignore-not-found --output=json -- ns-a---shop",
		"helm pull --version=1.2.3 --destination=workspace/ns-a---shop/.pull/pad/out -- oci://registry.example.com/charts/shop",
	}
	if got := commandsNaming(p, "ns-a---shop"); !reflect.DeepEqual(got, want) || len(p.Events()) != 0 {
		t.Fatalf("commands\n got %q\nwant %q\nevents %+v", got, want, p.Events())
	}
}

// foreignSealed is a SealedSecret without the labels of the agent.
func foreignSealed(name string) string {
	return `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","metadata":{"name":"` + name + `","namespace":"rearm-cd","uid":"` + otherUID + `","generation":1}}`
}

// T-4163, T-4164: the first entry refused (a SealedSecret without the labels),
// the second processed, the pass's error flag clear, the obsolete directory
// cleaned, the refused one's directory kept; the same refusal on two passes
// sends the same bytes.
func TestARefusedEntryIsNoErrorOfThePassAndSendsTheSameBytesEveryPass(t *testing.T) {
	cleanupWorld(t)
	installed(t, "ns-a---cart", "cart", "1.2.3")
	refusedEntry := entry("ns-a---shop", chartAddress)
	next := entry("ns-a---cart", "registry.example.com/charts/cart")
	w := world{export: cli.ExportJSON(refusedEntry, next), namespaces: "ns-a"}
	var sent [][]byte
	for pass := 0; pass < 2; pass++ {
		p := cli.RecordPass(t, ownWorld(w, false))
		p.Cluster().Put(sealedR, agentNs, "ns-a---shop", foreignSealed("ns-a---shop"))
		controller.RunPass()
		events := eventsOf(p, "ns-a---shop")
		if len(events) != 1 || events[0].Message != notOwnSS {
			t.Fatalf("pass %d: events %+v", pass+1, events)
		}
		data, _ := json.Marshal(events[0])
		sent = append(sent, data)
		if len(naming(p.Commands(), "ns-a---cart")) == 0 {
			t.Errorf("pass %d: the next entry was not processed", pass+1)
		}
		if len(eventsOf(p, "ns-a---cart")) != 0 {
			t.Errorf("pass %d: the next entry failed: %+v", pass+1, eventsOf(p, "ns-a---cart"))
		}
		if pass == 0 && !holds(p.Commands(), uninstallGone) {
			t.Error("the refusal held back the cleanup")
		}
		if !exists(t, "workspace/ns-a---shop") {
			t.Error("the refused deployment's directory was removed")
		}
	}
	if string(sent[0]) != string(sent[1]) {
		t.Fatalf("the two refusals differ:\n%s\n%s", sent[0], sent[1])
	}
}

// earlierWorkspace is the workspace of an earlier version for ns-a---shop:
// the chart of 1.2.2 and the deployment's record, no objects.json.
func earlierWorkspace(t *testing.T, version string) {
	t.Helper()
	installed(t, "ns-a---shop", "shop", version)
	cli.WriteRecord(t, "ns-a---shop", "ns-a", "shop", chartAddress)
}

// T-4170, the task's third test: the first pass after the upgrade adopts the
// SealedSecret an earlier version made, replaces it with its uid and the
// annotation, reads the login; the second pass adopts nothing and replaces
// with the recorded uid.
func TestTheTasksThirdTestTheFirstPassAdoptsWhatAnEarlierVersionMade(t *testing.T) {
	inWorkspace(t)
	earlierWorkspace(t, "1.2.2")
	logs := cli.ObserveLog(t)
	w := world{export: cli.ExportJSON(credsEntry("ns-a---shop", chartAddress)), delsecrets: credsHub, namespaces: "ns-a"}
	p := cli.RecordPass(t, ownWorld(w, false))
	p.Cluster().Put(sealedR, agentNs, "ns-a---shop", sealedLeft(agentNs, "ns-a---shop", ownUID, `{"username":"x","password":"y"}`))
	p.Cluster().Put(secretR, agentNs, "ns-a---shop", unsealedLeft(agentNs, "ns-a---shop", ownUID, b64("alice"), b64("s3cret")))
	controller.RunPass()
	if got := lineFields(logs, "object adopted"); len(got) != 1 || got[0]["name"] != "ns-a---shop" || got[0]["kind"] != "SEALED_SECRET" {
		t.Fatalf("adopted %v", got)
	}
	replaces := writesTo(p, "replace", "ns-a---shop")
	if len(replaces) != 1 || metaField(replaces[0], "uid") != ownUID || annotationOf(replaces[0]) != agentNs {
		t.Fatalf("the replace %+v", replaces)
	}
	if !holds(p.Commands(), cli.CmdOf(cli.HelmApp, "registry", "login", "--username=alice", "--password-stdin", "--", "registry.example.com")) {
		t.Fatalf("the login was not read: %v", p.Commands())
	}
	checked := lineFields(logs, "objects checked")
	if len(checked) != 1 || checked[0]["adopted"] != int64(1) || checked[0]["refused"] != int64(0) {
		t.Fatalf("objects checked %v", checked)
	}
	logs.TakeAll()
	p2 := cli.RecordPass(t, ownWorld(w, false))
	controller.RunPass()
	if got := lineFields(logs, "object adopted"); len(got) != 0 {
		t.Fatalf("the second pass adopted %v", got)
	}
	if replaces := writesTo(p2, "replace", "ns-a---shop"); len(replaces) != 2 || metaField(replaces[1], "uid") != ownUID {
		t.Fatalf("the second replace %+v", replaces)
	}
}

// T-4171: as T-4170, the Secret without an owner reference: the SealedSecret
// is adopted and the entry refused with SECRET_NOT_OWN.
func TestTheFirstPassAdoptsTheSealedSecretAndRefusesASecretTheControllerDidNotMake(t *testing.T) {
	inWorkspace(t)
	earlierWorkspace(t, "1.2.2")
	logs := cli.ObserveLog(t)
	w := world{export: cli.ExportJSON(credsEntry("ns-a---shop", chartAddress)), delsecrets: credsHub, namespaces: "ns-a"}
	p := cli.RecordPass(t, ownWorld(w, false))
	p.Cluster().Put(sealedR, agentNs, "ns-a---shop", sealedLeft(agentNs, "ns-a---shop", ownUID, `{"username":"x","password":"y"}`))
	p.Cluster().Put(secretR, agentNs, "ns-a---shop", unsealedLeft(agentNs, "ns-a---shop", "", b64("MARKER-03"), b64("MARKER-04")))
	controller.RunPass()
	if len(lineFields(logs, "object adopted")) != 1 {
		t.Fatalf("lines %v", logs.All())
	}
	if events := eventsOf(p, "ns-a---shop"); len(events) != 1 || events[0].Message != notOwnSecr {
		t.Fatalf("events %+v", events)
	}
	noMarker(t, p, logs, "MARKER-03", "MARKER-04")
}

// T-4172: as T-4170 without last_version: refused under KNOWN.
func TestWithoutLastVersionTheFirstPassRefusesUnderKnown(t *testing.T) {
	inWorkspace(t)
	cli.WriteRecord(t, "ns-a---shop", "ns-a", "shop", chartAddress)
	w := world{export: cli.ExportJSON(credsEntry("ns-a---shop", chartAddress)), delsecrets: credsHub, namespaces: "ns-a"}
	p := cli.RecordPass(t, ownWorld(w, false))
	p.Cluster().Put(sealedR, agentNs, "ns-a---shop", sealedLeft(agentNs, "ns-a---shop", ownUID, `{"username":"x","password":"y"}`))
	controller.RunPass()
	if events := eventsOf(p, "ns-a---shop"); len(events) != 1 || events[0].Message != notOwnSS {
		t.Fatalf("events %+v", events)
	}
	if len(writesTo(p, "replace", "ns-a---shop")) != 0 {
		t.Fatal("a refused object was written")
	}
}

// ecrPairLeft puts the ECR pair of an earlier version into the cluster: the
// SealedSecret ecr-ns-a---shop labelled with its own name (uid 1111), its
// Secret controlled by it with MARKER-05 and MARKER-06, and the plain Secret
// ns-a---shop labelled with the deployment's name, no owner reference (uid
// 3333). sealedName is the label value of the SealedSecret.
func ecrPairLeft(p *cli.PassRecorder, sealedName string) {
	sealed := sealedLeft(agentNs, "ecr-ns-a---shop", ownUID, `{"username":"x","password":"y"}`)
	sealed = strings.Replace(sealed, `"reliza.io/name":"ecr-ns-a---shop"`, `"reliza.io/name":"`+sealedName+`"`, 1)
	p.Cluster().Put(sealedR, agentNs, "ecr-ns-a---shop", sealed)
	p.Cluster().Put(secretR, agentNs, "ecr-ns-a---shop", unsealedLeft(agentNs, "ecr-ns-a---shop", ownUID, b64("MARKER-05"), b64("MARKER-06")))
	p.Cluster().Put(secretR, agentNs, "ns-a---shop", `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"ns-a---shop","namespace":"rearm-cd","uid":"`+thirdUID+`",`+
		`"labels":{"argocd.argoproj.io/secret-type":"repository","reliza.io/type":"cdresource","reliza.io/name":"ns-a---shop"},`+
		`"annotations":{"kubectl.kubernetes.io/last-applied-configuration":"{}"}},"type":"Opaque","data":{"password":"b2xk"}}`)
}

// T-4182: the first pass over the ECR pair of an earlier version: both
// objects adopted into the deployment's record, replaced with their uids and
// the annotation; the token asked for with the key pair; the second pass
// adopts nothing. Fails when the label is compared with the deployment's name,
// or the evidence or the record is looked for under the object's name.
func TestTheFirstPassAdoptsTheEcrPairIntoTheDeploymentsRecord(t *testing.T) {
	inWorkspace(t)
	mu, requests := r2EcrServer(t)
	earlierWorkspace(t, "1.2.2")
	logs := cli.ObserveLog(t)
	w := world{export: cli.ExportJSON(credsEntry("ns-a---shop", ecrChartAddress)), delsecrets: ecrHub, namespaces: "ns-a"}
	p := cli.RecordPass(t, ownWorld(w, false))
	ecrPairLeft(p, "ecr-ns-a---shop")
	controller.RunPass()
	adopted := lineFields(logs, "object adopted")
	if len(adopted) != 2 || adopted[0]["kind"] != "SEALED_SECRET" || adopted[0]["name"] != "ecr-ns-a---shop" || adopted[1]["kind"] != "SECRET" || adopted[1]["name"] != "ns-a---shop" {
		t.Fatalf("adopted %v", adopted)
	}
	if len(p.Events()) != 0 {
		t.Fatalf("events %+v", p.Events())
	}
	want := []map[string]any{
		{"kind": "SEALED_SECRET", "namespace": "rearm-cd", "name": "ecr-ns-a---shop", "uid": ownUID, "origin": "ADOPTED"},
		{"kind": "SECRET", "namespace": "rearm-cd", "name": "ns-a---shop", "uid": thirdUID, "origin": "ADOPTED"},
	}
	if got := objectsOf(t, "ns-a---shop"); !reflect.DeepEqual(got, want) {
		t.Fatalf("the record\n got %v\nwant %v", got, want)
	}
	if exists(t, "workspace/ecr-ns-a---shop") {
		t.Fatal("a directory was made under the object's name")
	}
	sealed, plain := writesTo(p, "replace", "ecr-ns-a---shop"), writesTo(p, "replace", "ns-a---shop")
	if len(sealed) != 1 || metaField(sealed[0], "uid") != ownUID || annotationOf(sealed[0]) != agentNs {
		t.Fatalf("the sealed replace %+v", sealed)
	}
	if labels, _ := metaField(sealed[0], "labels").(map[string]any); labels["reliza.io/name"] != "ecr-ns-a---shop" {
		t.Fatalf("the replaced SealedSecret's labels %v", labels)
	}
	if len(plain) != 1 || metaField(plain[0], "uid") != thirdUID || annotationOf(plain[0]) != agentNs {
		t.Fatalf("the plain replace %+v", plain)
	}
	mu.Lock()
	if len(*requests) != 1 || !strings.Contains((*requests)[0].Get("Authorization"), "Credential=MARKER-05/") {
		t.Errorf("the token was not asked for with the key pair")
	}
	mu.Unlock()
	checked := lineFields(logs, "objects checked")
	if len(checked) != 1 || checked[0]["adopted"] != int64(2) || checked[0]["refused"] != int64(0) {
		t.Fatalf("objects checked %v", checked)
	}
	logs.TakeAll()
	p2 := cli.RecordPass(t, ownWorld(w, false))
	controller.RunPass()
	if len(lineFields(logs, "object adopted")) != 0 {
		t.Fatal("the second pass adopted")
	}
	if len(writesTo(p2, "replace", "ecr-ns-a---shop")) != 2 || len(writesTo(p2, "replace", "ns-a---shop")) != 2 {
		t.Fatal("the second pass did not replace both")
	}
	// Own: the pair and the watcher's Secret, which the first pass created.
	if checked := lineFields(logs, "objects checked"); len(checked) != 1 || checked[0]["own"] != int64(3) {
		t.Fatalf("objects checked %v", checked)
	}
}

// T-4183: the first pass without credentials: the SealedSecret with an empty
// encryptedData is adopted and replaced with an empty object and no null; the
// Secret is accepted and nothing of its data decoded; the download needs no
// login.
func TestTheFirstPassAdoptsTheSealedSecretWithoutCredentials(t *testing.T) {
	inWorkspace(t)
	earlierWorkspace(t, "1.2.2")
	logs := cli.ObserveLog(t)
	p := cli.RecordPass(t, ownWorld(world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress)), namespaces: "ns-a"}, false))
	p.Cluster().Put(sealedR, agentNs, "ns-a---shop", sealedLeft(agentNs, "ns-a---shop", ownUID, `{}`))
	p.Cluster().Put(secretR, agentNs, "ns-a---shop", unsealedLeft(agentNs, "ns-a---shop", ownUID, "!not base64", "!not base64"))
	controller.RunPass()
	replaces := writesTo(p, "replace", "ns-a---shop")
	if len(replaces) != 1 || metaField(replaces[0], "uid") != ownUID || annotationOf(replaces[0]) != agentNs || strings.Contains(replaces[0].Text, "null") ||
		!reflect.DeepEqual(replaces[0].Manifest["spec"].(map[string]any)["encryptedData"], map[string]any{}) {
		t.Fatalf("the replace %+v", replaces)
	}
	for _, c := range p.Commands() {
		if c.Program == cli.HelmApp && c.Args[0] == "registry" {
			t.Fatalf("a login: %v", c)
		}
	}
	if !holds(p.Commands(), cli.CmdOf(cli.HelmApp, "pull", "--version=1.2.3", "--destination=workspace/ns-a---shop/.pull/pad/out", "--", "oci://registry.example.com/charts/shop")) {
		t.Fatalf("no download: %v", p.Commands())
	}
	checked := lineFields(logs, "objects checked")
	if len(p.Events()) != 0 || len(checked) != 1 || checked[0]["adopted"] != int64(1) || checked[0]["refused"] != int64(0) {
		t.Fatalf("events %+v, objects checked %v", p.Events(), checked)
	}
}

// appLeft is the Application of an earlier version in argocd.
const appLeft = `{"apiVersion":"argoproj.io/v1alpha1","kind":"Application","metadata":{"name":"ns-a---shop","namespace":"argocd","uid":"` + fourthUID + `",` +
	`"finalizers":["resources-finalizer.argocd.argoproj.io"],"labels":{"reliza.io/type":"cdresource","reliza.io/name":"ns-a---shop"},` +
	`"annotations":{"kubectl.kubernetes.io/last-applied-configuration":"{}"}},"status":{"sync":{"status":"Synced"}}}`

// T-4184: the first pass in an Argo mode. (a) An install is due: the
// SealedSecret and then the Application are adopted, the Application is
// applied with its uid and never created. (b) Nothing changed: the
// Application is not adopted and not written.
func TestTheFirstPassAdoptsTheApplicationOnlyWhenAnInstallIsDue(t *testing.T) {
	for _, due := range []bool{true, false} {
		t.Run(map[bool]string{true: "an install is due", false: "nothing changed"}[due], func(t *testing.T) {
			inWorkspace(t)
			cli.WithArgo(t)
			cli.SecretsNamespace = "argocd"
			version := "1.2.2"
			if !due {
				version = "1.2.3"
			}
			earlierWorkspace(t, version)
			for _, f := range []string{"values-diff.yaml", "install-values.yaml"} {
				os.WriteFile("workspace/ns-a---shop/"+f, []byte("a: 1\n"), 0600)
			}
			logs := cli.ObserveLog(t)
			p := cli.RecordPass(t, ownWorld(world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress)), namespaces: "ns-a"}, !due))
			p.Cluster().Put(sealedR, "argocd", "ns-a---shop", sealedLeft("argocd", "ns-a---shop", ownUID, `{}`))
			p.Cluster().Put(secretR, "argocd", "ns-a---shop", unsealedLeft("argocd", "ns-a---shop", ownUID, "eA==", "eA=="))
			p.Cluster().Put(appR, "argocd", "ns-a---shop", appLeft)
			controller.RunPass()
			adopted := lineFields(logs, "object adopted")
			if !due {
				if len(adopted) != 1 || adopted[0]["kind"] != "SEALED_SECRET" || len(writesTo(p, "apply", "ns-a---shop")) != 0 {
					t.Fatalf("adopted %v, writes %+v", adopted, p.Cluster().Writes("apply"))
				}
				for _, o := range objectsOf(t, "ns-a---shop") {
					if o["kind"] == "APPLICATION" {
						t.Fatalf("the record holds the Application: %v", o)
					}
				}
				return
			}
			if len(adopted) != 2 || adopted[1]["kind"] != "APPLICATION" || adopted[1]["namespace"] != "argocd" || adopted[1]["name"] != "ns-a---shop" {
				t.Fatalf("adopted %v", adopted)
			}
			if !holds(p.Commands(), cli.CmdOf(cli.KubectlApp, "apply", "--filename=workspace/ns-a---shop/argo-app.yaml", "--output=jsonpath={.metadata.uid}")) || len(writesTo(p, "create", "ns-a---shop")) != 0 {
				t.Fatalf("the Application's write: %v", p.Commands())
			}
			applies := writesTo(p, "apply", "ns-a---shop")
			if len(applies) != 1 || metaField(applies[0], "uid") != fourthUID || annotationOf(applies[0]) != agentNs {
				t.Fatalf("the apply %+v", applies)
			}
			found := false
			for _, o := range objectsOf(t, "ns-a---shop") {
				found = found || o["kind"] == "APPLICATION" && o["origin"] == "ADOPTED" && o["uid"] == fourthUID
			}
			if !found || len(p.Events()) != 0 || !exists(t, "workspace/ns-a---shop/recorded-deployed-data.json") {
				t.Fatalf("record %v, events %+v", objectsOf(t, "ns-a---shop"), p.Events())
			}
		})
	}
}

// T-4185: the two wrong readings of the ECR pair. (a) The SealedSecret
// ecr-ns-a---shop labelled with the deployment's name: refused, record NONE,
// no write, under both settings. (b) last_version only under
// workspace/ecr-ns-a---shop: KNOWN refuses, LABELLED adopts both.
func TestTheEcrPairIsNotTakenByTheDeploymentsNameNorByTheObjectsDirectory(t *testing.T) {
	for _, mode := range []cli.AdoptionMode{cli.AdoptKnown, cli.AdoptLabelled} {
		t.Run("the label, "+string(mode), func(t *testing.T) {
			inWorkspace(t)
			r2EcrServer(t)
			earlierWorkspace(t, "1.2.2")
			cli.ResetObjectState(t, mode)
			logs := cli.ObserveLog(t)
			p := cli.RecordPass(t, ownWorld(world{export: cli.ExportJSON(credsEntry("ns-a---shop", ecrChartAddress)), delsecrets: ecrHub, namespaces: "ns-a"}, false))
			ecrPairLeft(p, "ns-a---shop")
			controller.RunPass()
			refused := lineFields(logs, "object refused")
			if len(refused) != 1 || refused[0]["record"] != "NONE" || refused[0]["kind"] != "SEALED_SECRET" {
				t.Fatalf("refused %v", refused)
			}
			if events := eventsOf(p, "ns-a---shop"); len(events) != 1 || events[0].Message != notOwnSS {
				t.Fatalf("events %+v", events)
			}
			for _, name := range []string{"ecr-ns-a---shop", "ns-a---shop"} {
				if len(writesTo(p, "replace", name))+len(writesTo(p, "create", name)) != 0 {
					t.Fatalf("a write to %s", name)
				}
			}
		})
		t.Run("the directory, "+string(mode), func(t *testing.T) {
			inWorkspace(t)
			r2EcrServer(t)
			cli.WriteRecord(t, "ns-a---shop", "ns-a", "shop", chartAddress)
			os.MkdirAll("workspace/ecr-ns-a---shop", 0700)
			os.WriteFile("workspace/ecr-ns-a---shop/last_version", []byte("1.2.2"), 0600)
			cli.ResetObjectState(t, mode)
			logs := cli.ObserveLog(t)
			p := cli.RecordPass(t, ownWorld(world{export: cli.ExportJSON(credsEntry("ns-a---shop", ecrChartAddress)), delsecrets: ecrHub, namespaces: "ns-a"}, false))
			ecrPairLeft(p, "ecr-ns-a---shop")
			controller.RunPass()
			adopted := lineFields(logs, "object adopted")
			if mode == cli.AdoptKnown {
				if len(adopted) != 0 || len(eventsOf(p, "ns-a---shop")) != 1 || len(writesTo(p, "replace", "ecr-ns-a---shop")) != 0 {
					t.Fatalf("adopted %v, events %+v", adopted, eventsOf(p, "ns-a---shop"))
				}
				return
			}
			if len(adopted) != 2 {
				t.Fatalf("adopted %v", adopted)
			}
		})
	}
}

// T-4187: two deployments whose records no longer match the cluster: under
// both settings every object refused with DIFFERS, one warning that names the
// state, the records unchanged; the second pass gives no second warning;
// after the records are removed, with no restart, both are adopted.
func TestARecordThatNoLongerMatchesIsRefusedNamedAndClearedByRemovingTheRecord(t *testing.T) {
	for _, mode := range []cli.AdoptionMode{cli.AdoptKnown, cli.AdoptLabelled} {
		t.Run(string(mode), func(t *testing.T) {
			inWorkspace(t)
			cli.ResetObjectState(t, mode)
			for _, g := range []string{"ns-a---shop", "ns-a---cart"} {
				installed(t, g, strings.TrimPrefix(g, "ns-a---"), "1.2.3")
				writeObjects(t, g, entryOf("SEALED_SECRET", agentNs, g, ownUID, "CREATED"))
			}
			logs := cli.ObserveLog(t)
			w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress), entry("ns-a---cart", "registry.example.com/charts/cart")), namespaces: "ns-a"}
			p := cli.RecordPass(t, ownWorld(w, false))
			p.Cluster().Put(sealedR, agentNs, "ns-a---shop", sealedLeft(agentNs, "ns-a---shop", otherUID, `{}`))
			p.Cluster().Put(sealedR, agentNs, "ns-a---cart", sealedLeft(agentNs, "ns-a---cart", thirdUID, `{}`))
			before, _ := os.ReadFile("workspace/ns-a---shop/objects.json")
			controller.RunPass()
			for _, c := range p.Commands() {
				if len(c.Args) > 1 && (c.Args[0] == "create" || c.Args[0] == "replace") && strings.HasPrefix(c.Args[1], "--filename=workspace/") {
					t.Fatalf("a write: %v", c)
				}
			}
			for _, g := range []string{"ns-a---shop", "ns-a---cart"} {
				if events := eventsOf(p, g); len(events) != 1 || events[0].Message != notOwnSS {
					t.Fatalf("%s: events %+v", g, events)
				}
			}
			refused := lineFields(logs, "object refused")
			if len(refused) != 2 || refused[0]["record"] != "DIFFERS" || refused[1]["record"] != "DIFFERS" {
				t.Fatalf("refused %v", refused)
			}
			checked := lineFields(logs, "objects checked")
			if len(checked) != 1 || checked[0]["own"] != int64(0) || checked[0]["mismatched"] != int64(2) || checked[0]["refused"] != int64(2) {
				t.Fatalf("objects checked %v", checked)
			}
			warned := lineFields(logs, "no recorded object matches the cluster")
			if len(warned) != 1 || warned[0]["mismatched"] != int64(2) || warned[0]["see"] != "README, Objects ReARM CD owns, After a restore" {
				t.Fatalf("warning %v", warned)
			}
			if after, _ := os.ReadFile("workspace/ns-a---shop/objects.json"); string(after) != string(before) {
				t.Fatal("the record changed")
			}
			logs.TakeAll()
			cli.RecordPass(t, ownWorld(w, false))
			controller.RunPass()
			if len(lineFields(logs, "no recorded object matches the cluster")) != 0 {
				t.Fatal("a second warning")
			}
			// The way out: the records removed, no restart.
			os.Remove("workspace/ns-a---shop/objects.json")
			os.Remove("workspace/ns-a---cart/objects.json")
			logs.TakeAll()
			p3 := cli.RecordPass(t, ownWorld(w, false))
			controller.RunPass()
			if len(lineFields(logs, "object adopted")) != 2 || len(lineFields(logs, "no recorded object matches the cluster")) != 0 {
				t.Fatalf("lines %v", logs.All())
			}
			if s, c := writesTo(p3, "replace", "ns-a---shop"), writesTo(p3, "replace", "ns-a---cart"); len(s) != 1 || len(c) != 1 || metaField(s[0], "uid") != otherUID || metaField(c[0], "uid") != thirdUID {
				t.Fatalf("the replaces %+v %+v", s, c)
			}
			checked = lineFields(logs, "objects checked")
			if len(checked) != 1 || checked[0]["refused"] != int64(0) || checked[0]["mismatched"] != int64(0) {
				t.Fatalf("objects checked %v", checked)
			}
			for _, g := range []string{"ns-a---shop", "ns-a---cart"} {
				if o := objectsOf(t, g); len(o) != 1 || o[0]["origin"] != "ADOPTED" {
					t.Fatalf("%s: the new record %v", g, o)
				}
			}
		})
	}
}

// T-4188: no warning for one record that differs, for one that differs beside
// one that matches, nor for two objects without labels and without records.
func TestTheWarningOfARecordThatNoLongerMatchesNeedsTwoAndNoMatch(t *testing.T) {
	for _, row := range []struct {
		name   string
		setup  func(t *testing.T, p *cli.PassRecorder)
		record string
	}{
		{"one differs", func(t *testing.T, p *cli.PassRecorder) {
			writeObjects(t, "ns-a---shop", entryOf("SEALED_SECRET", agentNs, "ns-a---shop", ownUID, "CREATED"))
			p.Cluster().Put(sealedR, agentNs, "ns-a---shop", sealedLeft(agentNs, "ns-a---shop", otherUID, `{}`))
		}, "DIFFERS"},
		{"one differs, one matches", func(t *testing.T, p *cli.PassRecorder) {
			writeObjects(t, "ns-a---shop", entryOf("SEALED_SECRET", agentNs, "ns-a---shop", ownUID, "CREATED"))
			writeObjects(t, "ns-a---cart", entryOf("SEALED_SECRET", agentNs, "ns-a---cart", thirdUID, "CREATED"))
			p.Cluster().Put(sealedR, agentNs, "ns-a---shop", sealedLeft(agentNs, "ns-a---shop", otherUID, `{}`))
			p.Cluster().Put(sealedR, agentNs, "ns-a---cart", sealedLeft(agentNs, "ns-a---cart", thirdUID, `{}`))
		}, "DIFFERS"},
		{"two without labels", func(t *testing.T, p *cli.PassRecorder) {
			p.Cluster().Put(sealedR, agentNs, "ns-a---shop", foreignSealed("ns-a---shop"))
			p.Cluster().Put(sealedR, agentNs, "ns-a---cart", foreignSealed("ns-a---cart"))
		}, "NONE"},
	} {
		t.Run(row.name, func(t *testing.T) {
			inWorkspace(t)
			logs := cli.ObserveLog(t)
			w := world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress), entry("ns-a---cart", "registry.example.com/charts/cart")), namespaces: "ns-a"}
			p := cli.RecordPass(t, ownWorld(w, false))
			row.setup(t, p)
			controller.RunPass()
			if len(lineFields(logs, "no recorded object matches the cluster")) != 0 {
				t.Fatal("the warning was logged")
			}
			refused := lineFields(logs, "object refused")
			if len(refused) == 0 {
				t.Fatal("nothing refused")
			}
			for _, f := range refused {
				if f["record"] != row.record {
					t.Fatalf("refused %v, want record %s", refused, row.record)
				}
			}
		})
	}
}
