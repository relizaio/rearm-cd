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
	var b strings.Builder
	if err := ProduceArgoApplicationYaml(&b, goldenDeployment(), "argocd", dir); err != nil {
		t.Fatal(err)
	}
	want := "apiVersion: argoproj.io/v1alpha1\t\nkind: Application\nmetadata:\n  name: ns-a---shop\n  namespace: argocd\n" +
		"  finalizers:\n    - resources-finalizer.argocd.argoproj.io\n  labels:\n    reliza.io/type: cdresource\n    reliza.io/name: ns-a---shop\n" +
		"spec:\n  syncPolicy:\n    automated: {}\n  destination:\n    namespace: ns-a\n    server: https://kubernetes.default.svc\n  project: default\n" +
		"  source:\n    chart: shop\n    helm:\n      values: |\n        replicas: 2\n        image: x\n" +
		"    repoURL: registry.example.com/charts\n    targetRevision: 1.2.3"
	if b.String() != want {
		t.Errorf("the application:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestTheArgoApplicationIsAppliedAfterItsNamespaceIsMade(t *testing.T) {
	withAgentState(t)
	dir := t.TempDir() + "/"
	r := record(t, nil)
	if err := installArgoApplication(dir, goldenDeployment(), "argocd"); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r,
		cmdOf(KubectlApp, "get", "ns", "--", "ns-a"),
		cmdOf(KubectlApp, "create", "ns", "ns-a"),
		cmdOf(KubectlApp, "apply", "--filename="+dir+"argo-app.yaml"))
	if got, err := os.ReadFile(dir + "argo-app.yaml"); err != nil || !strings.Contains(string(got), "name: ns-a---shop\n") {
		t.Errorf("the application file: %v %q", err, got)
	}
}
