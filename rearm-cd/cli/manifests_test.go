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

// Tests of the manifests written by an encoder (T-3760 to T-3769): every
// expected manifest is a JSON text written out here, and the file and that
// text are compared after both were decoded into plain maps.

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
)

// decodeManifest decodes a manifest file: its first non-blank byte is {, it
// holds exactly one JSON object, and the object is returned as a plain map.
func decodeManifest(t *testing.T, data []byte) map[string]any {
	t.Helper()
	if trimmed := bytes.TrimLeft(data, " \t\r\n"); len(trimmed) == 0 || trimmed[0] != '{' {
		t.Fatalf("the manifest does not begin with {: %q", data)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("the manifest is no JSON object: %v\n%s", err, data)
	}
	var more any
	if err := dec.Decode(&more); err != io.EOF {
		t.Fatalf("the manifest holds more than one object: %v\n%s", err, data)
	}
	return m
}

// manifestFile reads and decodes a manifest file.
func manifestFile(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return decodeManifest(t, data)
}

// jsonText decodes an expected manifest written in a test.
func jsonText(t *testing.T, text string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatalf("the expected text of the test is no JSON: %v", err)
	}
	return m
}

func assertManifest(t *testing.T, path, want string) map[string]any {
	t.Helper()
	got := manifestFile(t, path)
	if w := jsonText(t, want); !reflect.DeepEqual(got, w) {
		gotText, _ := json.MarshalIndent(got, "", "  ")
		t.Fatalf("the manifest %s:\n%s\nwant:\n%s", path, gotText, want)
	}
	return got
}

// field walks a decoded manifest along keys.
func field(m map[string]any, keys ...string) any {
	var cur any = m
	for _, k := range keys {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = obj[k]
	}
	return cur
}

// sealedAuth is a pair of sealed texts as the hub answers them.
var sealedAuth = ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "CREDS"}

// derivedNameRows are the groups of T-3713's table with the derived name
// each gives, written out.
var derivedNameRows = []struct{ group, name string }{
	{"ns-a---shop", "ns-a---shop"},
	{"ns-a---Shop", "ns-a---shop"},
	{"ns-a---My Shop", "ns-a---my-shop"},
	{"rearm-cd---ReARM CD", "rearm-cd---rearm-cd"},
	{"ns-a---shop.v2", "ns-a---shop.v2"},
	{"ns-a---shop-2", "ns-a---shop-2"},
	{"ns-a--- shop", "ns-a----shop"},
	{"ns-a---a---b", "ns-a---a---b"},
}

// decodedDeployment is the one deployment an export of the entry gives.
func decodedDeployment(t *testing.T, e testEntry) *RearmDeployment {
	t.Helper()
	d, err := DecodeExport(exportJSON(e))
	if err != nil || len(d.Deployments) != 1 {
		t.Fatalf("the export of %q: %+v %v", e.Group, d, err)
	}
	return &d.Deployments[0]
}

// T-3760: every field of the repository SealedSecret, for a registry and
// for a classic repository, and the derived name of every row of T-3713.
func TestTheRepositorySealedSecretHoldsEveryFieldAsAJsonText(t *testing.T) {
	withAgentState(t)
	dir := t.TempDir() + "/"
	path := dir + RepositorySecretManifest
	rd := goldenDeployment()
	if err := WriteRepositorySecret(path, rd, sealedAuth, goldenAgentNs, GetHelmRepoInfoFromDeployment(rd)); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, path, `{
  "apiVersion": "bitnami.com/v1alpha1",
  "kind": "SealedSecret",
  "metadata": {
    "name": "ns-a---shop",
    "namespace": "rearm-cd",
    "annotations": {"sealedsecrets.bitnami.com/namespace-wide": "true"},
    "labels": {"reliza.io/type": "cdresource", "reliza.io/name": "ns-a---shop"}
  },
  "spec": {
    "encryptedData": {"username": "sealed-login", "password": "sealed-password"},
    "template": {
      "data": {"url": "registry.example.com/charts", "name": "ns-a---shop", "type": "helm", "enableOCI": "true"},
      "metadata": {"labels": {"reliza.io/type": "cdresource", "reliza.io/name": "ns-a---shop", "argocd.argoproj.io/secret-type": "repository"}}
    }
  }
}`)

	classic := uncheckedDeployment(goldenName, goldenNs, goldenProduct, "https://charts.example.com/stable/shop", goldenVersion, goldenValues, goldenAppVer)
	if err := WriteRepositorySecret(path, classic, sealedAuth, goldenAgentNs, GetHelmRepoInfoFromDeployment(classic)); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, path, `{
  "apiVersion": "bitnami.com/v1alpha1",
  "kind": "SealedSecret",
  "metadata": {
    "name": "ns-a---shop",
    "namespace": "rearm-cd",
    "annotations": {"sealedsecrets.bitnami.com/namespace-wide": "true"},
    "labels": {"reliza.io/type": "cdresource", "reliza.io/name": "ns-a---shop"}
  },
  "spec": {
    "encryptedData": {"username": "sealed-login", "password": "sealed-password"},
    "template": {
      "data": {"url": "https://charts.example.com/stable", "name": "ns-a---shop", "type": "helm", "enableOCI": "false"},
      "metadata": {"labels": {"reliza.io/type": "cdresource", "reliza.io/name": "ns-a---shop", "argocd.argoproj.io/secret-type": "repository"}}
    }
  }
}`)

	for _, row := range derivedNameRows {
		e := goldenEntry()
		e.Group = row.group
		rd := decodedDeployment(t, e)
		if err := WriteRepositorySecret(path, rd, sealedAuth, goldenAgentNs, GetHelmRepoInfoFromDeployment(rd)); err != nil {
			t.Fatalf("%q: %v", row.group, err)
		}
		m := manifestFile(t, path)
		for _, keys := range [][]string{
			{"metadata", "name"},
			{"metadata", "labels", "reliza.io/name"},
			{"spec", "template", "metadata", "labels", "reliza.io/name"},
			{"spec", "template", "data", "name"},
		} {
			if got := field(m, keys...); got != row.name {
				t.Errorf("%q: %v is %v, want %q", row.group, keys, got, row.name)
			}
		}
	}
}

// T-3761: without credentials both sealed fields are present and null.
func TestWithoutCredentialsTheSealedFieldsArePresentAndNull(t *testing.T) {
	withAgentState(t)
	path := t.TempDir() + "/" + RepositorySecretManifest
	rd := goldenDeployment()
	if err := WriteRepositorySecret(path, rd, ComponentAuth{Type: "NOCREDS"}, goldenAgentNs, GetHelmRepoInfoFromDeployment(rd)); err != nil {
		t.Fatal(err)
	}
	m := manifestFile(t, path)
	enc, ok := field(m, "spec", "encryptedData").(map[string]any)
	if !ok || len(enc) != 2 {
		t.Fatalf("encryptedData %v", field(m, "spec", "encryptedData"))
	}
	for _, k := range []string{"username", "password"} {
		v, present := enc[k]
		if !present || v != nil {
			t.Errorf("%s: present %v, value %v; want present and null", k, present, v)
		}
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"username": null`) || !strings.Contains(string(data), `"password": null`) {
		t.Errorf("the nulls are not written as JSON null:\n%s", data)
	}
}

// T-3762: the plain Secret of the ECR path.
func TestThePlainSecretHoldsTheBase64OfEachField(t *testing.T) {
	withAgentState(t)
	path := t.TempDir() + "/" + RepositorySecretManifest
	rd := goldenDeployment()
	auth := ComponentAuth{Login: "AWS", Password: "tok", Type: "ECR"}
	if err := WritePlainSecret(path, rd, auth, goldenAgentNs, GetHelmRepoInfoFromDeployment(rd)); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, path, `{
  "apiVersion": "v1",
  "kind": "Secret",
  "metadata": {
    "name": "ns-a---shop",
    "namespace": "rearm-cd",
    "labels": {"argocd.argoproj.io/secret-type": "repository", "reliza.io/type": "cdresource", "reliza.io/name": "ns-a---shop"}
  },
  "type": "Opaque",
  "data": {
    "type": "aGVsbQ==",
    "name": "bnMtYS0tLXNob3A=",
    "url": "cmVnaXN0cnkuZXhhbXBsZS5jb20vY2hhcnRz",
    "username": "QVdT",
    "password": "dG9r",
    "enableOCI": "dHJ1ZQ=="
  }
}`)
}

// T-3763: the SealedSecret of the ECR key pair.
func TestTheEcrSealedSecretIsNamedEcrAndHoldsTheWholeAddress(t *testing.T) {
	withAgentState(t)
	path := t.TempDir() + "/" + EcrSecretManifest
	if err := WriteEcrSecret(path, goldenDeployment(), sealedAuth, goldenAgentNs); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, path, `{
  "apiVersion": "bitnami.com/v1alpha1",
  "kind": "SealedSecret",
  "metadata": {
    "name": "ecr-ns-a---shop",
    "namespace": "rearm-cd",
    "annotations": {"sealedsecrets.bitnami.com/namespace-wide": "true"},
    "labels": {"reliza.io/type": "cdresource", "reliza.io/name": "ecr-ns-a---shop"}
  },
  "spec": {
    "encryptedData": {"username": "sealed-login", "password": "sealed-password"},
    "template": {
      "data": {"url": "registry.example.com/charts/shop"},
      "metadata": {"labels": {"reliza.io/name": "ecr-ns-a---shop", "reliza.io/type": "cdresource"}}
    }
  }
}`)
}

// writeValues writes install-values.yaml into a deployment directory.
func writeValues(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(dir+InstallValues, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

// T-3764: every field of the Application; the values text equals what the
// earlier template's block gave; the derived name of every row of T-3713.
func TestTheArgoApplicationHoldsEveryFieldAndTheValuesText(t *testing.T) {
	withAgentState(t)
	dir := t.TempDir() + "/"
	path := dir + ArgoApplicationManifest
	writeValues(t, dir, "\r\n\r\n  \r\na: 1\r\nb: 2\r\nc: 3\r\n\r\n \r\n")
	if err := writeArgoApplication(path, goldenDeployment(), "argocd", dir); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, path, `{
  "apiVersion": "argoproj.io/v1alpha1",
  "kind": "Application",
  "metadata": {
    "name": "ns-a---shop",
    "namespace": "argocd",
    "finalizers": ["resources-finalizer.argocd.argoproj.io"],
    "labels": {"reliza.io/type": "cdresource", "reliza.io/name": "ns-a---shop"}
  },
  "spec": {
    "syncPolicy": {"automated": {}},
    "destination": {"namespace": "ns-a", "server": "https://kubernetes.default.svc"},
    "project": "default",
    "source": {
      "chart": "shop",
      "helm": {"values": "a: 1\nb: 2\nc: 3\n"},
      "repoURL": "registry.example.com/charts",
      "targetRevision": "1.2.3"
    }
  }
}`)

	writeValues(t, dir, "")
	if err := writeArgoApplication(path, goldenDeployment(), "argocd", dir); err != nil {
		t.Fatal(err)
	}
	if got := field(manifestFile(t, path), "spec", "source", "helm", "values"); got != "" {
		t.Errorf("the values of an empty file: %q", got)
	}

	writeValues(t, dir, "a: 1\n")
	for _, row := range derivedNameRows {
		e := goldenEntry()
		e.Group = row.group
		if err := writeArgoApplication(path, decodedDeployment(t, e), "argocd", dir); err != nil {
			t.Fatalf("%q: %v", row.group, err)
		}
		m := manifestFile(t, path)
		for _, keys := range [][]string{{"metadata", "name"}, {"metadata", "labels", "reliza.io/name"}} {
			if got := field(m, keys...); got != row.name {
				t.Errorf("%q: %v is %v, want %q", row.group, keys, got, row.name)
			}
		}
	}
}

// The values text in more layouts: a lone carriage return is a line end,
// blanks inside a line and blank lines inside stay.
func TestTheArgoValuesTextIsTodaysBlock(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "",
		" \n\t\r\n":              "",
		"a: 1":                   "a: 1\n",
		"a: 1\rb: 2\r":           "a: 1\nb: 2\n",
		"  a:\n    b: 1\n\nc: 2": "a:\n    b: 1\n\nc: 2\n",
		"a: x  \nb: 2\n":         "a: x  \nb: 2\n",
	} {
		if got := argoValuesText(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// designShapes are the shapes of the design: a blank, a slash, a parent
// directory, a quote, a colon with a blank, a line break.
var designShapes = []string{"a b", "a/b", "..", "a'b", "a: b", "a\nb"}

// T-3765: every writer with every shape in every field a value reaches; the
// deployments are built by the test-only constructors, so the rules do not
// stop the shapes. Each file is one object and the field holds the shape.
func TestEveryShapeStaysOneStringInItsField(t *testing.T) {
	withAgentState(t)
	dir := t.TempDir() + "/"
	path := dir + "manifest.yaml"
	for _, s := range designShapes {
		rd := uncheckedDeployment(s, s, goldenProduct, "registry.example.com/charts/shop", s, goldenValues, goldenAppVer)
		auth := ComponentAuth{Login: s, Password: s}
		oci := HelmRepoInfo{RepoHost: s, UseOci: true}
		classic := HelmRepoInfo{RepoUri: s, UseOci: false}

		check := func(what string, m map[string]any, want string, keys ...string) {
			t.Helper()
			if got := field(m, keys...); got != want {
				t.Errorf("%s with %q: %v is %#v, want %q", what, s, keys, got, want)
			}
		}

		if err := WriteRepositorySecret(path, rd, auth, s, oci); err != nil {
			t.Fatal(err)
		}
		m := manifestFile(t, path)
		for _, keys := range [][]string{{"metadata", "name"}, {"metadata", "namespace"}, {"metadata", "labels", "reliza.io/name"},
			{"spec", "encryptedData", "username"}, {"spec", "encryptedData", "password"}, {"spec", "template", "data", "url"},
			{"spec", "template", "data", "name"}, {"spec", "template", "metadata", "labels", "reliza.io/name"}} {
			check("the repository secret", m, s, keys...)
		}
		if err := WriteRepositorySecret(path, rd, auth, s, classic); err != nil {
			t.Fatal(err)
		}
		check("the repository secret of a classic repository", manifestFile(t, path), s, "spec", "template", "data", "url")

		ecr := uncheckedDeployment(goldenName, goldenNs, goldenProduct, s, goldenVersion, goldenValues, goldenAppVer)
		if err := WriteEcrSecret(path, ecr, auth, s); err != nil {
			t.Fatal(err)
		}
		m = manifestFile(t, path)
		for _, keys := range [][]string{{"metadata", "namespace"}, {"spec", "encryptedData", "username"},
			{"spec", "encryptedData", "password"}, {"spec", "template", "data", "url"}} {
			check("the ECR secret", m, s, keys...)
		}

		if err := WritePlainSecret(path, rd, auth, s, oci); err != nil {
			t.Fatal(err)
		}
		m = manifestFile(t, path)
		for _, keys := range [][]string{{"metadata", "name"}, {"metadata", "namespace"}, {"metadata", "labels", "reliza.io/name"}} {
			check("the plain secret", m, s, keys...)
		}
		// The data of a Secret are base64 texts; they decode to the shape.
		for _, k := range []string{"name", "url", "username", "password"} {
			text, _ := field(m, "data", k).(string)
			if got := decodeBase64Text(text); got != s {
				t.Errorf("the plain secret with %q: data.%s decodes to %q", s, k, got)
			}
		}

		writeValues(t, dir, s)
		if err := writeArgoApplication(path, rd, s, dir); err != nil {
			t.Fatal(err)
		}
		m = manifestFile(t, path)
		for _, keys := range [][]string{{"metadata", "name"}, {"metadata", "namespace"}, {"metadata", "labels", "reliza.io/name"},
			{"spec", "destination", "namespace"}, {"spec", "source", "targetRevision"}} {
			check("the application", m, s, keys...)
		}
		check("the application", m, s+"\n", "spec", "source", "helm", "values")
		// The chart and the repository come from the address.
		chartRd := uncheckedDeployment(goldenName, goldenNs, goldenProduct, "registry.example.com/"+s+"/x", goldenVersion, goldenValues, goldenAppVer)
		if err := writeArgoApplication(path, chartRd, "argocd", dir); err != nil {
			t.Fatal(err)
		}
		check("the application", manifestFile(t, path), "registry.example.com/"+s, "spec", "source", "repoURL")
		if !strings.Contains(s, "/") {
			chartRd = uncheckedDeployment(goldenName, goldenNs, goldenProduct, "registry.example.com/charts/"+s, goldenVersion, goldenValues, goldenAppVer)
			if err := writeArgoApplication(path, chartRd, "argocd", dir); err != nil {
				t.Fatal(err)
			}
			check("the application", manifestFile(t, path), s, "spec", "source", "chart")
		}
	}
}

// T-3766: a version and a namespace that look like numbers stay texts.
func TestAValueThatLooksLikeANumberStaysAText(t *testing.T) {
	withAgentState(t)
	dir := t.TempDir() + "/"
	path := dir + ArgoApplicationManifest
	writeValues(t, dir, "a: 1\n")
	rd := uncheckedDeployment("123---shop", "123", goldenProduct, goldenChartUri, "1.10", goldenValues, goldenAppVer)
	if err := writeArgoApplication(path, rd, "argocd", dir); err != nil {
		t.Fatal(err)
	}
	m := manifestFile(t, path)
	if got, ok := field(m, "spec", "source", "targetRevision").(string); !ok || got != "1.10" {
		t.Errorf("targetRevision %#v", field(m, "spec", "source", "targetRevision"))
	}
	if got, ok := field(m, "spec", "destination", "namespace").(string); !ok || got != "123" {
		t.Errorf("destination.namespace %#v", field(m, "spec", "destination", "namespace"))
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"targetRevision": "1.10"`) || !strings.Contains(string(data), `"namespace": "123"`) {
		t.Errorf("the texts are not written as JSON strings:\n%s", data)
	}
}

// noPanic runs f and fails the test if it panics.
func noPanic(t *testing.T, what string, f func() error) error {
	t.Helper()
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("%s panicked: %v", what, r)
			}
		}()
		err = f()
	}()
	return err
}

// T-3767, the writers: a directory at the path of the file is an error, and
// nothing panics. The test of the pass (manifests_pass_test.go) shows the one
// event each such error gives.
func TestAManifestThatCannotBeWrittenIsAnErrorAndNoPanic(t *testing.T) {
	withAgentState(t)
	rd := goldenDeployment()
	helmInfo := GetHelmRepoInfoFromDeployment(rd)
	writers := map[string]func(dir string) error{
		RepositorySecretManifest: func(dir string) error {
			return WriteRepositorySecret(dir+RepositorySecretManifest, rd, sealedAuth, goldenAgentNs, helmInfo)
		},
		"the plain " + RepositorySecretManifest: func(dir string) error {
			return WritePlainSecret(dir+RepositorySecretManifest, rd, ComponentAuth{Login: "AWS", Password: "tok"}, goldenAgentNs, helmInfo)
		},
		EcrSecretManifest: func(dir string) error {
			return WriteEcrSecret(dir+EcrSecretManifest, rd, sealedAuth, goldenAgentNs)
		},
		ArgoApplicationManifest: func(dir string) error {
			writeValues(t, dir, "a: 1\n")
			return writeArgoApplication(dir+ArgoApplicationManifest, rd, "argocd", dir)
		},
	}
	for what, write := range writers {
		dir := t.TempDir() + "/"
		file := strings.TrimPrefix(what, "the plain ")
		if err := os.Mkdir(dir+file, 0700); err != nil {
			t.Fatal(err)
		}
		if err := noPanic(t, what, func() error { return write(dir) }); err == nil {
			t.Errorf("%s: no error with a directory at the path", what)
		}
		if info, err := os.Lstat(dir + file); err != nil || !info.IsDir() {
			t.Errorf("%s: the directory at the path was changed: %v", what, err)
		}
	}
}

// T-3768: no Application without its values file.
func TestNoApplicationIsWrittenOrAppliedWithoutItsValuesFile(t *testing.T) {
	withAgentState(t)
	r := record(t, nil)
	dir := t.TempDir() + "/"
	err := noPanic(t, "the application", func() error { return installArgoApplication(dir, goldenDeployment(), "argocd") })
	if err == nil {
		t.Fatal("no error without install-values.yaml")
	}
	if _, statErr := os.Lstat(dir + ArgoApplicationManifest); !os.IsNotExist(statErr) {
		t.Errorf("an application file was written: %v", statErr)
	}
	assertCommands(t, r)
}

// T-3769: the appVersion line is a double-quoted text; the other lines stay.
func TestTheAppVersionLineIsQuoted(t *testing.T) {
	withAgentState(t)
	record(t, nil)
	dir := t.TempDir() + "/"
	chartFile := dir + goldenChart + "/Chart.yaml"
	// Five lines: the appVersion line and four others.
	const head = "apiVersion: v2\nname: shop\n"
	const tail = "version: 1.0.0\ntype: application\n"
	for _, row := range []struct{ version, line string }{
		{"2.0.1", `appVersion: "2.0.1"`},
		{"7", `appVersion: "7"`},
		{"a: b", `appVersion: "a: b"`},
		{`a"b`, `appVersion: "a\"b"`},
	} {
		writeFile(t, chartFile, head+"appVersion: 0.0.1\n"+tail)
		rd := goldenDeployment()
		rd.AppVersion = uncheckedAppVersion(row.version)
		if err := SetHelmChartAppVersion(dir, rd); err != nil {
			t.Fatalf("%q: %v", row.version, err)
		}
		if got, want := readFile(t, chartFile), head+row.line+"\n"+tail; got != want {
			t.Errorf("%q: the chart is\n%s\nwant\n%s", row.version, got, want)
		}
	}
}
