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

// TPF-366 (architecture round 2, 3.6.3, 3.7.2 E5): whole passes after a
// Secret refused with SECRET_NOT_OWN is removed. T-5945 and T-5948. The
// cluster keeps the generation of a replace with an equal spec and its
// controller acts only on a create or a change of spec (fact 8).

import (
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const askAnnotation = "reliza.io/unseal-requested-at"

// sealedAsWritten is the SealedSecret ns-a---shop as this agent writes it,
// with encryptedData data and the template of the type, at generation 1 and
// synced: a replace of the same manifest does not move it.
func sealedAsWritten(data, templateData string) string {
	return `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","metadata":{"name":"ns-a---shop","namespace":"rearm-cd","uid":"` + ownUID + `","generation":1,` +
		`"annotations":{"reliza.io/agent-namespace":"rearm-cd","sealedsecrets.bitnami.com/namespace-wide":"true"},` +
		`"labels":{"reliza.io/name":"ns-a---shop","reliza.io/type":"cdresource"}},` +
		`"spec":{"encryptedData":` + data + `,"template":{"data":` + templateData + `,` +
		`"metadata":{"annotations":{"reliza.io/agent-namespace":"rearm-cd"},` +
		`"labels":{"argocd.argoproj.io/secret-type":"repository","reliza.io/name":"ns-a---shop","reliza.io/type":"cdresource"}}}},` +
		`"status":{"observedGeneration":1,"conditions":[{"type":"Synced","status":"True"}]}}`
}

const repositoryTemplateData = `{"url":"registry.example.com/charts","name":"ns-a---shop","type":"helm","enableOCI":"true"}`

// askPass runs one pass over the cluster of the test with the hub's answer
// delsecrets ("" is no credentials) and returns its recorder.
func askPass(t *testing.T, export cli.TestEntry, delsecrets string) *cli.PassRecorder {
	t.Helper()
	p := askRecorder(t, export, delsecrets)
	controller.RunPass()
	return p
}

// askRecorder is the recorder of a pass over the cluster of the test, with
// the rule of fact 8 and the clock of the test, before the pass runs.
func askRecorder(t *testing.T, export cli.TestEntry, delsecrets string) *cli.PassRecorder {
	t.Helper()
	p := cli.RecordPass(t, ownWorld(world{export: cli.ExportJSON(export), delsecrets: delsecrets, namespaces: "ns-a"}, false))
	p.Cluster().SetSpecRule(true)
	cli.FakeWaitClock(t)
	return p
}

// pulled says whether the pass reached the chart step of ns-a---shop: the
// download, or the install from the stored chart.
func pulled(p *cli.PassRecorder) bool {
	for _, c := range p.Commands() {
		joined := strings.Join(c.Args, " ")
		if c.Program == cli.HelmApp && (strings.HasPrefix(joined, "pull ") && strings.Contains(joined, "charts/shop") ||
			strings.HasPrefix(joined, "upgrade --install --namespace=ns-a ") && strings.HasSuffix(joined, "-- shop workspace/ns-a---shop/shop")) {
			return true
		}
	}
	return false
}

// askReplaces are the replaces of ns-a---shop of a pass that carry the
// annotation of the ask, and all its replaces.
func askReplaces(p *cli.PassRecorder, before int) (asked, all int) {
	for _, w := range p.Cluster().Writes("replace")[before:] {
		if w.Name != "ns-a---shop" {
			continue
		}
		all++
		if strings.Contains(w.Text, askAnnotation) {
			asked++
		}
	}
	return asked, all
}

// pollsBeforeAsk counts the reads of the SealedSecret between the pass's
// normal replace of reposecret.yaml and the replace of the ask; askAt is the
// index of the ask, -1 when there is none.
func pollsBeforeAsk(p *cli.PassRecorder) (polls, askAt int) {
	firstReplace := -1
	askAt = -1
	for i, c := range p.Full() {
		if c.Program != cli.KubectlApp {
			continue
		}
		joined := strings.Join(c.Args, " ")
		switch {
		case c.Args[0] == "replace" && strings.Contains(joined, "reposecret.yaml") && firstReplace < 0:
			firstReplace = i
		case c.Args[0] == "replace" && strings.Contains(joined, "reposecret.yaml") && askAt < 0:
			askAt = i
		case firstReplace >= 0 && askAt < 0 && strings.HasPrefix(joined, "get sealedsecrets.bitnami.com"):
			polls++
		}
	}
	return polls, askAt
}

// noSealedRemovalOrCreate says that no pass deleted or created the
// SealedSecret.
func noSealedRemovalOrCreate(t *testing.T, p *cli.PassRecorder) {
	t.Helper()
	if n := len(writesTo(p, "create", "ns-a---shop")); n != 0 {
		t.Fatalf("%d creates", n)
	}
	for _, c := range p.Full() {
		if c.Args[0] == "delete" {
			t.Fatalf("a removal: %v", c)
		}
	}
}

// T-5945: (a) a NOCREDS deployment whose own SealedSecret is synced at
// generation 1, beside a Secret of its name with no owner reference. Pass 1
// is refused with SECRET_NOT_OWN and asks nothing; the test removes the
// Secret; pass 2 writes the same manifest, which leaves the generation, asks
// the controller once five seconds into its wait, accepts the Secret the
// controller makes and reaches the chart step; pass 3 writes the normal
// manifest without the annotation and asks nothing. (b) CREDS: the hub's new
// sealed texts change the SealedSecret, so pass 2 goes on without an ask.
func TestAfterTheForeignSecretOfAChartWithoutCredentialsIsRemovedTheNextPassGoesOn(t *testing.T) {
	t.Run("(a) NOCREDS", func(t *testing.T) {
		inWorkspace(t)
		logs := cli.ObserveLog(t)
		record := entryOf("SEALED_SECRET", agentNs, "ns-a---shop", ownUID, "CREATED")
		writeObjects(t, "ns-a---shop", record)
		nocreds := entry("ns-a---shop", chartAddress)

		p := askRecorder(t, nocreds, "")
		p.Cluster().Put(sealedR, agentNs, "ns-a---shop", sealedAsWritten(`{}`, repositoryTemplateData))
		p.Cluster().Put(secretR, agentNs, "ns-a---shop", unsealedLeft(agentNs, "ns-a---shop", "", b64("MARKER-03"), b64("MARKER-04")))
		controller.RunPass()
		if events := eventsOf(p, "ns-a---shop"); len(events) != 1 || events[0].Message != notOwnSecr {
			t.Fatalf("pass 1: events %+v", events)
		}
		if asked, _ := askReplaces(p, 0); asked != 0 || len(lineFields(logs, "sealed secret written again for the controller")) != 0 {
			t.Fatal("pass 1 asked")
		}

		p.Cluster().Remove(secretR, agentNs, "ns-a---shop")
		writes := len(p.Cluster().Writes("replace"))
		p2 := askPass(t, nocreds, "")
		if asked, all := askReplaces(p2, writes); asked != 1 || all != 2 {
			t.Fatalf("pass 2: %d replaces with the annotation of %d", asked, all)
		}
		if polls, askAt := pollsBeforeAsk(p2); askAt < 0 || polls != 6 {
			t.Fatalf("pass 2: the ask after %d polls", polls)
		}
		if gen := p2.Cluster().Get(sealedR, agentNs, "ns-a---shop")["metadata"].(map[string]any)["generation"]; gen != float64(2) {
			t.Fatalf("pass 2: the generation %v", gen)
		}
		if !pulled(p2) || len(eventsOf(p2, "ns-a---shop")) != 0 || len(lineFields(logs, "sealed secret written again for the controller")) != 1 {
			t.Fatalf("pass 2: events %+v", p2.Events())
		}

		writes = len(p2.Cluster().Writes("replace"))
		p3 := askPass(t, nocreds, "")
		if asked, all := askReplaces(p3, writes); asked != 0 || all != 1 {
			t.Fatalf("pass 3: %d replaces with the annotation of %d", asked, all)
		}
		if !pulled(p3) || len(eventsOf(p3, "ns-a---shop")) != 0 || len(lineFields(logs, "sealed secret written again for the controller")) != 1 {
			t.Fatalf("pass 3: events %+v", p3.Events())
		}
		noSealedRemovalOrCreate(t, p3)
		if got := objectsOf(t, "ns-a---shop"); len(got) != 1 || got[0]["uid"] != ownUID || got[0]["origin"] != "CREATED" {
			t.Fatalf("the record %v", got)
		}
	})
	t.Run("(b) CREDS", func(t *testing.T) {
		inWorkspace(t)
		logs := cli.ObserveLog(t)
		writeObjects(t, "ns-a---shop", entryOf("SEALED_SECRET", agentNs, "ns-a---shop", ownUID, "CREATED"))
		creds := credsEntry("ns-a---shop", chartAddress)

		p := askRecorder(t, creds, credsHub)
		p.Cluster().Put(sealedR, agentNs, "ns-a---shop", sealedAsWritten(`{"username":"sealed-u","password":"sealed-p"}`, repositoryTemplateData))
		p.Cluster().Put(secretR, agentNs, "ns-a---shop", unsealedLeft(agentNs, "ns-a---shop", "", b64("MARKER-03"), b64("MARKER-04")))
		controller.RunPass()
		if events := eventsOf(p, "ns-a---shop"); len(events) != 1 || events[0].Message != notOwnSecr {
			t.Fatalf("pass 1: events %+v", events)
		}

		p.Cluster().Remove(secretR, agentNs, "ns-a---shop")
		writes := len(p.Cluster().Writes("replace"))
		p2 := askPass(t, creds, `{"deliverableDownloadSecrets":{"login":"sealed-u2","password":"sealed-p2","type":"CREDS"}}`)
		if asked, all := askReplaces(p2, writes); asked != 0 || all != 1 {
			t.Fatalf("pass 2: %d replaces with the annotation of %d", asked, all)
		}
		if !pulled(p2) || len(eventsOf(p2, "ns-a---shop")) != 0 || len(lineFields(logs, "sealed secret written again for the controller")) != 0 {
			t.Fatalf("pass 2: events %+v", p2.Events())
		}
	})
}

// T-5948: the upgrade path of E5. A NOCREDS SealedSecret that an earlier
// version left (its labels, no template annotation of the agent) beside a
// Secret of its name with no owner reference. Pass 1 adopts and replaces it,
// which changes the template, so the controller acts and reports Synced False
// because of that Secret: refused with SECRET_NOT_OWN, no ask. The test
// removes the Secret. Pass 2 asks at its first poll, the controller makes the
// Secret and the chart step is reached. Pass 3 asks nothing. The uid in the
// record is the same in every pass.
func TestAfterTheForeignSecretIsRemovedAFailedStatusDoesNotHoldTheDeployment(t *testing.T) {
	inWorkspace(t)
	earlierWorkspace(t, "1.2.2")
	logs := cli.ObserveLog(t)
	nocreds := entry("ns-a---shop", chartAddress)
	p := askRecorder(t, nocreds, "")
	p.Cluster().Put(sealedR, agentNs, "ns-a---shop", sealedLeft(agentNs, "ns-a---shop", ownUID, `{}`))
	p.Cluster().Put(secretR, agentNs, "ns-a---shop", unsealedLeft(agentNs, "ns-a---shop", "", b64("MARKER-03"), b64("MARKER-04")))
	controller.RunPass()
	if events := eventsOf(p, "ns-a---shop"); len(events) != 1 || events[0].Message != notOwnSecr {
		t.Fatalf("pass 1: events %+v", events)
	}
	sealed := p.Cluster().Get(sealedR, agentNs, "ns-a---shop")
	if cond := sealed["status"].(map[string]any)["conditions"].([]any)[0].(map[string]any); cond["status"] != "False" {
		t.Fatalf("pass 1: the status %v", sealed["status"])
	}
	if asked, _ := askReplaces(p, 0); asked != 0 || len(lineFields(logs, "object adopted")) != 1 {
		t.Fatalf("pass 1: asked %d, lines %v", asked, logs.All())
	}
	uidAfter := func() any { return objectsOf(t, "ns-a---shop")[0]["uid"] }
	if uidAfter() != ownUID {
		t.Fatalf("pass 1: the record %v", objectsOf(t, "ns-a---shop"))
	}

	p.Cluster().Remove(secretR, agentNs, "ns-a---shop")
	writes := len(p.Cluster().Writes("replace"))
	p2 := askPass(t, nocreds, "")
	if asked, all := askReplaces(p2, writes); asked != 1 || all != 2 {
		t.Fatalf("pass 2: %d replaces with the annotation of %d", asked, all)
	}
	polls, askAt := pollsBeforeAsk(p2)
	if askAt < 0 || polls != 1 {
		t.Fatalf("pass 2: the ask after %d polls", polls)
	}
	if !pulled(p2) || len(eventsOf(p2, "ns-a---shop")) != 0 || len(lineFields(logs, "sealed secret written again for the controller")) != 1 {
		t.Fatalf("pass 2: events %+v", p2.Events())
	}

	writes = len(p2.Cluster().Writes("replace"))
	p3 := askPass(t, nocreds, "")
	if asked, _ := askReplaces(p3, writes); asked != 0 {
		t.Fatalf("pass 3: %d replaces with the annotation", asked)
	}
	if !pulled(p3) || len(eventsOf(p3, "ns-a---shop")) != 0 || len(lineFields(logs, "sealed secret written again for the controller")) != 1 {
		t.Fatalf("pass 3: events %+v", p3.Events())
	}
	noSealedRemovalOrCreate(t, p3)
	if uidAfter() != ownUID {
		t.Fatalf("pass 3: the record %v", objectsOf(t, "ns-a---shop"))
	}
}
