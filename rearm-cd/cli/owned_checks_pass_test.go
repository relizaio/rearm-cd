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

// A whole pass over an Application that is not the agent's own: the entry is
// refused in the phase HELM_INSTALL with the sentence of an Application, and
// the pass goes on without an error.

import (
	"os"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const notOwnApp = "refused by rearm-cd before anything was written, rule OBJECT_NOT_OWN. An Application with the name this deployment needs exists in the namespace where rearm-cd keeps its secrets, and rearm-cd has no record of having made it. It was not read and not changed. The deployment is left as it runs. Before removing or adopting that object, see objects ReARM CD owns in the rearm-cd README."

// An Application without the labels in argocd, an install due: one event, in
// the phase HELM_INSTALL, no write of the Application, and the cleanup of an
// obsolete deployment runs.
func TestAPassRefusesAForeignApplicationInThePhaseOfTheInstall(t *testing.T) {
	inWorkspace(t)
	cli.WithArgo(t)
	cli.SecretsNamespace = "argocd"
	earlierWorkspace(t, "1.2.2")
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
	for _, f := range []string{"values-diff.yaml", "install-values.yaml"} {
		os.WriteFile("workspace/ns-a---shop/"+f, []byte("a: 1\n"), 0600)
	}
	p := cli.RecordPass(t, ownWorld(world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress)), namespaces: "ns-a"}, false))
	p.Cluster().Put(sealedR, "argocd", "ns-a---shop", sealedLeft("argocd", "ns-a---shop", ownUID, `{}`))
	p.Cluster().Put(secretR, "argocd", "ns-a---shop", unsealedLeft("argocd", "ns-a---shop", ownUID, "eA==", "eA=="))
	p.Cluster().Put(appR, "argocd", "ns-a---shop", `{"apiVersion":"argoproj.io/v1alpha1","kind":"Application","metadata":{"name":"ns-a---shop","namespace":"argocd","uid":"`+fourthUID+`"}}`)
	controller.RunPass()
	events := eventsOf(p, "ns-a---shop")
	if len(events) != 1 || events[0].Phase != "HELM_INSTALL" || events[0].Message != notOwnApp {
		t.Fatalf("events %+v", events)
	}
	if len(writesTo(p, "apply", "ns-a---shop")) != 0 || len(writesTo(p, "create", "ns-a---shop")) != 0 {
		t.Fatalf("writes of the Application: %+v", p.Cluster().Writes("apply"))
	}
	// The refusal is no error of the pass: the obsolete deployment is cleaned
	// up, and the refused one's directory is kept.
	deleteGone := cli.CmdOf(cli.KubectlApp, "delete", "application", "--selector=reliza.io/type=cdresource,reliza.io/name=ns-a---gone", "--namespace=argocd")
	if !holds(p.Commands(), deleteGone) || !exists(t, "workspace/ns-a---shop") {
		t.Fatalf("the cleanup was held back: %v", naming(p.Commands(), "gone"))
	}
}
