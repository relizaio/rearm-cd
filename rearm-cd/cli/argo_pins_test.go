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

// Pins for the Argo CD application the agent writes and applies: every name
// and version in it comes from its own field of the deployment.

import (
	"os"
	"strings"
	"testing"
)

func TestTheArgoApplicationCarriesTheNamesOfTheDeployment(t *testing.T) {
	withAgentState(t)
	dir := t.TempDir() + "/"
	if err := os.WriteFile(dir+InstallValues, []byte("replicas: 2\nimage: x\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeArgoApplication(dir+ArgoApplicationManifest, goldenDeployment(), "argocd", dir, ""); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, dir+ArgoApplicationManifest, `{
  "apiVersion": "argoproj.io/v1alpha1",
  "kind": "Application",
  "metadata": {
    "name": "ns-a---shop",
    "namespace": "argocd",
    "annotations": {"reliza.io/agent-namespace": "rearm-cd"},
    "finalizers": ["resources-finalizer.argocd.argoproj.io"],
    "labels": {"reliza.io/type": "cdresource", "reliza.io/name": "ns-a---shop"}
  },
  "spec": {
    "syncPolicy": {"automated": {}},
    "destination": {"namespace": "ns-a", "server": "https://kubernetes.default.svc"},
    "project": "default",
    "source": {
      "chart": "shop",
      "helm": {"values": "replicas: 2\nimage: x\n"},
      "repoURL": "registry.example.com/charts",
      "targetRevision": "1.2.3"
    }
  }
}`)
}

func TestTheArgoApplicationIsAppliedAfterItsNamespaceIsMade(t *testing.T) {
	withAgentState(t)
	dir := t.TempDir() + "/"
	r := record(t, nil)
	if err := os.WriteFile(dir+InstallValues, []byte("a: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := installArgoApplication(dir, goldenDeployment(), "argocd"); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r,
		cmdOf(KubectlApp, "get", "ns", "--", "ns-a"),
		cmdOf(KubectlApp, "create", "ns", "ns-a"),
		cmdOf(KubectlApp, "get", "applications.argoproj.io", "--namespace="+goldenAgentNs, "--ignore-not-found", "--output=json", "--", goldenName),
		cmdOf(KubectlApp, "create", "--filename="+dir+"argo-app.yaml", "--save-config=true", "--output=jsonpath={.metadata.uid}"))
	if got, err := os.ReadFile(dir + "argo-app.yaml"); err != nil || !strings.Contains(string(got), `"name": "ns-a---shop"`) {
		t.Errorf("the application file: %v %q", err, got)
	}
}
