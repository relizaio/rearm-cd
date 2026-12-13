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

// Mutation pins of TPF-358: the fields of the builders (every field stays
// present when its text is empty; the two sealed texts are decided one by
// one; the base64 of the plain Secret), the values text, the lines of
// Chart.yaml, and what a writer does when it fails.

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// present is true when the decoded manifest holds the keys, one inside the other.
func present(m map[string]any, keys ...string) bool {
	var cur any = m
	for _, k := range keys {
		obj, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		if cur, ok = obj[k]; !ok {
			return false
		}
	}
	return true
}

// A text that is empty is written as an empty string, never left out: the
// keys of every document stay, whatever the values hold.
func TestEveryFieldStaysInTheManifestWhenItsTextIsEmpty(t *testing.T) {
	empty := uncheckedDeployment("", "", "", "", "", "", "")
	none := HelmRepoInfo{}
	check := func(what string, doc any, paths ...[]string) {
		t.Helper()
		data, err := encodeJSON(doc, true)
		if err != nil {
			t.Fatal(err)
		}
		m := decodeManifest(t, data)
		for _, p := range paths {
			if !present(m, p...) {
				t.Errorf("%s: %v is left out when its text is empty:\n%s", what, p, data)
			}
		}
	}
	sealed := [][]string{{"apiVersion"}, {"kind"}, {"metadata", "name"}, {"metadata", "namespace"}, {"metadata", "annotations"}, {"metadata", "labels"},
		{"metadata", "labels", "reliza.io/name"}, {"spec", "encryptedData", "username"}, {"spec", "encryptedData", "password"},
		{"spec", "template", "data"}, {"spec", "template", "data", "url"}, {"spec", "template", "metadata", "labels", "reliza.io/name"}}
	check("the repository secret", repositorySecretOf(empty, ComponentAuth{}, "", none), append(sealed, []string{"spec", "template", "data", "name"},
		[]string{"spec", "template", "data", "type"}, []string{"spec", "template", "data", "enableOCI"})...)
	doc, err := ecrSecretOf(uncheckedDeployment("x", "", "", "", "", "", ""), ComponentAuth{}, "")
	if err != nil {
		t.Fatal(err)
	}
	check("the ECR key pair", doc, sealed...)
	check("the plain secret", plainSecretOf(empty, ComponentAuth{}, "", none), []string{"apiVersion"}, []string{"kind"}, []string{"type"},
		[]string{"metadata", "name"}, []string{"metadata", "namespace"}, []string{"metadata", "labels"}, []string{"data"}, []string{"data", "type"},
		[]string{"data", "url"}, []string{"data", "name"}, []string{"data", "username"}, []string{"data", "password"}, []string{"data", "enableOCI"})
	check("the Application", argoApplicationOf(empty, "", none, ""), []string{"apiVersion"}, []string{"kind"}, []string{"metadata", "name"},
		[]string{"metadata", "namespace"}, []string{"metadata", "finalizers"}, []string{"metadata", "labels"}, []string{"spec", "syncPolicy", "automated"},
		[]string{"spec", "destination", "namespace"}, []string{"spec", "destination", "server"}, []string{"spec", "project"}, []string{"spec", "source", "chart"},
		[]string{"spec", "source", "helm", "values"}, []string{"spec", "source", "repoURL"}, []string{"spec", "source", "targetRevision"})
}

// The two sealed texts are decided one by one: a text that is empty is null,
// a text that is not empty is written as it is, a blank is a text.
func TestEachSealedTextIsNullOrTheTextOnItsOwn(t *testing.T) {
	rd := goldenDeployment()
	for _, c := range []struct {
		auth     ComponentAuth
		user, pw any
	}{
		{ComponentAuth{}, nil, nil},
		{ComponentAuth{Login: "", Password: "p"}, nil, "p"},
		{ComponentAuth{Login: "l", Password: ""}, "l", nil},
		{ComponentAuth{Login: "l", Password: "p"}, "l", "p"},
		{ComponentAuth{Login: " ", Password: " "}, " ", " "},
		{ComponentAuth{Login: "x", Password: "y"}, "x", "y"},
	} {
		for what, doc := range map[string]sealedSecretManifest{
			"the repository secret": repositorySecretOf(rd, c.auth, goldenAgentNs, GetHelmRepoInfoFromDeployment(rd)),
			"the ECR key pair": func() sealedSecretManifest {
				d, err := ecrSecretOf(rd, c.auth, goldenAgentNs)
				if err != nil {
					t.Fatal(err)
				}
				return d
			}(),
		} {
			data, err := encodeJSON(doc, false)
			if err != nil {
				t.Fatal(err)
			}
			enc := field(decodeManifest(t, data), "spec", "encryptedData")
			obj, _ := enc.(map[string]any)
			if len(obj) != 2 || obj["username"] != c.user || obj["password"] != c.pw {
				t.Errorf("%s with %+v: encryptedData is %v, want username %v and password %v", what, c.auth, enc, c.user, c.pw)
			}
		}
	}
}

// The data of the plain Secret are the standard base64 with its padding, of
// the text as it is: no trimming, no URL alphabet, an empty text stays "".
func TestThePlainSecretHoldsTheStandardBase64OfEachTextAsItIs(t *testing.T) {
	rd := goldenDeployment()
	for _, c := range []struct{ login, password, wantLogin, wantPassword string }{
		{"~~~", "???", "fn5+", "Pz8/"},
		{"a", "tok\n ", "YQ==", "dG9rCiA="},
		{"caf\xc3\xa9", "~~~?>", "Y2Fmw6k=", "fn5+Pz4="},
		{"", "", "", ""},
		{"u\n\n", "tok\n", "dQoK", "dG9rCg=="},
	} {
		doc := plainSecretOf(rd, ComponentAuth{Login: c.login, Password: c.password}, goldenAgentNs, GetHelmRepoInfoFromDeployment(rd))
		if doc.Data["username"] != c.wantLogin || doc.Data["password"] != c.wantPassword {
			t.Errorf("login %q and password %q: %q and %q, want %q and %q", c.login, c.password, doc.Data["username"], doc.Data["password"], c.wantLogin, c.wantPassword)
		}
	}
}

// The values text in the layouts that tell the steps of the function apart.
func TestTheArgoValuesTextTrimsEveryBlankAndMakesEveryLineEndAFeed(t *testing.T) {
	for in, want := range map[string]string{
		"x":                                  "x\n",
		"\xc2\xa0\v\fa: 1\xe2\x80\x83\u0085": "a: 1\n",
		"\r":                                 "",
		"\r\n\r\n":                           "",
		"x\r\n":                              "x\n",
		"a\r\r\nb":                           "a\n\nb\n",
		"a\n\rb":                             "a\n\nb\n",
		"a\r\n\r\nb":                         "a\n\nb\n",
		"a\r\nb\rc\nd":                       "a\nb\nc\nd\n",
		"  a: 1\n  b: 2":                     "a: 1\n  b: 2\n",
		"a: <&>":                             "a: <&>\n",
		"\n\n\na\n\n\n":                      "a\n",
	} {
		if got := argoValuesText(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// The line of the app version is one JSON string for every class of text; the
// text after the key decodes to the version, and no other line changes.
func TestTheAppVersionLineIsOneJsonStringForEveryClassOfText(t *testing.T) {
	const head, tail = "apiVersion: v2\nname: shop\n", "version: 1.0.0\ntype: application\n"
	rows := map[string]string{ // the printable ASCII classes: only the backslash and the quote are escaped
		"colon": "a: b", "hash": "a #b", "hash first": "#b", "colon last": "a:", "quote": `a"b`, "backslash": `a\b`, "only a backslash": `\`,
		"only a quote": `"`, "leading blank": " x", "trailing blank": "x ", "number": "7", "decimal": "1.10", "hex": "0x1F", "exponent": "1e3",
		"octal-like": "007", "true": "true", "false": "false", "yes": "yes", "no": "no", "on": "on", "null": "null", "tilde": "~", "one character": "x",
		"a dash": "-", "a colon": ":", "brace": "{x}", "bracket": "[x]", "star": "*x", "ampersand": "&x", "bang": "!x", "percent": "%x",
		"at": "@x", "backtick": "`x", "pipe": "|", "greater": ">", "list": "- x", "question": "? x", "html": "<a&b>", "single quote": "'x'",
		"128 characters": strings.Repeat("v", 128), "a url": "https://x.example.com/a?b=c&d=e#f",
	}
	for what, version := range rows {
		dir := t.TempDir() + "/"
		writeFile(t, dir+"Chart.yaml", head+"appVersion: 0.0.1\n"+tail)
		if err := setChartAppVersion(dir+"Chart.yaml", version); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		want := head + `appVersion: "` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(version) + `"` + "\n" + tail
		if got := readFile(t, dir+"Chart.yaml"); got != want {
			t.Errorf("%s: the chart is\n%s\nwant\n%s", what, got, want)
		}
	}
	for version, line := range map[string]string{ // the characters the rule refuses, still one string
		"a\tb": `"a\tb"`, "a\rb": `"a\rb"`, "a\x01b": `"a\u0001b"`, "a\x7fb": "\"a\x7fb\"", "caf\xc3\xa9": "\"caf\xc3\xa9\"", "a\xe2\x80\xa8b": "\"a\x5cu2028b\"", "a\xffb": "\"a\x5cufffdb\"",
	} {
		dir := t.TempDir() + "/"
		writeFile(t, dir+"Chart.yaml", head+"appVersion: 0.0.1\n"+tail)
		if err := setChartAppVersion(dir+"Chart.yaml", version); err != nil {
			t.Fatalf("%q: %v", version, err)
		}
		if got, want := readFile(t, dir+"Chart.yaml"), head+"appVersion: "+line+"\n"+tail; got != want {
			t.Errorf("%q: the chart is %q, want %q", version, got, want)
		}
		var back string
		if err := json.Unmarshal([]byte(line), &back); err != nil || strings.Contains(line, "\n") {
			t.Errorf("%q: %s is no one-line JSON string: %v", version, line, err)
		}
	}
}

// Only a line that begins with appVersion: changes; the file keeps its mode,
// its other lines, and the lack of a line feed at its end.
func TestOnlyTheLinesThatBeginWithAppVersionChange(t *testing.T) {
	dir := t.TempDir() + "/"
	path := dir + "Chart.yaml"
	// The temporary file is made beside the chart, never in the system's directory
	// for temporary files (another volume: a rename across volumes fails).
	t.Setenv("TMPDIR", dir+"no-such-directory")
	in := "appVersion: 1\n  appVersion: 2\n# appVersion: 3\nxappVersion: 4\nappVersionX: 5\nappVersion:6\nappVersion: 7 # c\nname: appVersion: 8\nappVersion: 9"
	writeFile(t, path, in)
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	if err := setChartAppVersion(path, "v:1"); err != nil {
		t.Fatal(err)
	}
	want := "appVersion: \"v:1\"\n  appVersion: 2\n# appVersion: 3\nxappVersion: 4\nappVersionX: 5\nappVersion: \"v:1\"\nappVersion: \"v:1\"\nname: appVersion: 8\nappVersion: \"v:1\""
	if got := readFile(t, path); got != want {
		t.Errorf("the chart is\n%q\nwant\n%q", got, want)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0640 {
		t.Errorf("the mode of the chart file: %v %v", info, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("a temporary file was left: %v", entries)
	}
}

// A version with a line feed is refused whole, the file stays, and nothing is
// left beside it; a carriage return is no line break of the refusal.
func TestAVersionWithALineFeedIsRefusedAndTheChartStays(t *testing.T) {
	dir := t.TempDir() + "/"
	path := dir + "Chart.yaml"
	const in = "name: shop\nappVersion: 0.0.1\n"
	for _, version := range []string{"a\nb", "\n", "a\n", "\na", "a\nb\nc"} {
		writeFile(t, path, in)
		err := setChartAppVersion(path, version)
		if err == nil || err.Error() != "refused to set the chart's appVersion: the version holds a line break" {
			t.Errorf("%q: the error is %v", version, err)
		}
		if got := readFile(t, path); got != in {
			t.Errorf("%q: the chart changed to %q", version, got)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("a file was left: %v", entries)
	}
	writeFile(t, path, in)
	if err := setChartAppVersion(path, "a\rb"); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "name: shop\nappVersion: \"a\\rb\"\n" {
		t.Errorf("the chart is %q", got)
	}
}

// A writer that fails says so with a text that names the file and keeps the
// cause; nothing is made for it and the file that was there stays.
func TestAWriterThatFailsNamesTheFileAndKeepsTheCause(t *testing.T) {
	withAgentState(t)
	rd := goldenDeployment()
	helmInfo := GetHelmRepoInfoFromDeployment(rd)
	dir := t.TempDir() + "/"
	writeValues(t, dir, "a: 1\n")
	for what, write := range map[string]func(path string) error{
		"the repository secret": func(p string) error { return WriteRepositorySecret(p, rd, sealedAuth, goldenAgentNs, helmInfo) },
		"the ECR key pair":      func(p string) error { return WriteEcrSecret(p, rd, sealedAuth, goldenAgentNs) },
		"the plain secret":      func(p string) error { return WritePlainSecret(p, rd, sealedAuth, goldenAgentNs, helmInfo) },
		"the Application":       func(p string) error { return writeArgoApplication(p, rd, "argocd", dir) },
	} {
		blocked := dir + "blocked"
		if err := os.Mkdir(blocked, 0700); err != nil {
			t.Fatal(err)
		}
		cause := os.WriteFile(blocked, nil, 0600)
		err := write(blocked)
		var pathErr *fs.PathError
		if err == nil || cause == nil || err.Error() != "write the manifest "+blocked+": "+cause.Error() || !errors.As(err, &pathErr) || pathErr.Path != blocked {
			t.Errorf("%s with a directory at the path: %v, want the text of %v and its cause", what, err, cause)
		}
		os.Remove(blocked)
		missing := dir + "no-such-directory/" + RepositorySecretManifest
		err = write(missing)
		if err == nil || !errors.As(err, &pathErr) || !strings.HasPrefix(err.Error(), "write the manifest "+missing+": ") {
			t.Errorf("%s without its directory: %v", what, err)
		}
		if _, statErr := os.Stat(dir + "no-such-directory"); statErr == nil {
			t.Errorf("%s made the directory", what)
		}
	}
}

// A values file that cannot be read fails the Application before anything is
// written: the manifest that was there stays as it was, the text names the
// cause.
func TestAnApplicationWithoutReadableValuesWritesNothingAndKeepsTheFileThatWasThere(t *testing.T) {
	withAgentState(t)
	rd := goldenDeployment()
	for what, prepare := range map[string]func(dir string){
		"missing":     func(dir string) {},
		"a directory": func(dir string) { os.Mkdir(dir+InstallValues, 0700) },
	} {
		dir := t.TempDir() + "/"
		prepare(dir)
		path := dir + ArgoApplicationManifest
		writeFile(t, path, "OLD")
		_, cause := os.ReadFile(dir + InstallValues)
		err := writeArgoApplication(path, rd, "argocd", dir)
		if err == nil || cause == nil || err.Error() != "read the values of the Argo CD application: "+cause.Error() {
			t.Errorf("%s: the error is %v, want the text of %v behind the text of the step", what, err, cause)
		}
		var pathErr *fs.PathError
		if !errors.As(err, &pathErr) {
			t.Errorf("%s: the cause is lost: %v", what, err)
		}
		if got := readFile(t, path); got != "OLD" {
			t.Errorf("%s: the manifest was written over: %q", what, got)
		}
	}
}

// installArgoApplication names the Application for the secrets namespace, and
// a failure is one line at error level with the three fields.
func TestTheApplicationLivesInTheSecretsNamespaceAndAFailureIsOneErrorLine(t *testing.T) {
	withAgentState(t)
	record(t, nil)
	logs := observeLog(t)
	dir := t.TempDir() + "/"
	if err := installArgoApplication(dir, goldenDeployment(), "argocd"); err == nil {
		t.Fatal("no error without a values file")
	}
	var lines []string
	for _, e := range logs.All() {
		if e.Level.String() != "error" || e.Message != "Failed to write the Argo CD application" {
			t.Errorf("a line that is not the failure: %s %q", e.Level, e.Message)
			continue
		}
		fields := e.ContextMap()
		if len(fields) != 3 || fields["deploymentName"] != goldenName || fields["namespace"] != goldenNs ||
			fields["error"] != "read the values of the Argo CD application: open "+dir+InstallValues+": no such file or directory" {
			t.Errorf("the fields of the line: %v", fields)
		}
		lines = append(lines, e.Message)
	}
	if len(lines) != 1 {
		t.Errorf("%d lines, want one", len(lines))
	}
	writeValues(t, dir, "a: 1\n")
	if err := installArgoApplication(dir, goldenDeployment(), "argocd"); err != nil {
		t.Fatal(err)
	}
	if got := field(manifestFile(t, dir+ArgoApplicationManifest), "metadata", "namespace"); got != goldenAgentNs {
		t.Errorf("metadata.namespace is %v, want the secrets namespace %s", got, goldenAgentNs)
	}
}

// The plain Secret of a classic repository names the repository URL and
// enableOCI false, each as base64.
func TestThePlainSecretOfAClassicRepositoryHoldsItsUrlAndFalse(t *testing.T) {
	classic := uncheckedDeployment(goldenName, goldenNs, goldenProduct, "https://charts.example.com/stable/shop", goldenVersion, goldenValues, goldenAppVer)
	doc := plainSecretOf(classic, ComponentAuth{Login: "AWS", Password: "tok"}, goldenAgentNs, GetHelmRepoInfoFromDeployment(classic))
	want := map[string]string{"type": "aGVsbQ==", "name": "bnMtYS0tLXNob3A=", "url": "aHR0cHM6Ly9jaGFydHMuZXhhbXBsZS5jb20vc3RhYmxl",
		"username": "QVdT", "password": "dG9r", "enableOCI": "ZmFsc2U="}
	if !reflect.DeepEqual(doc.Data, want) {
		t.Errorf("data %v, want %v", doc.Data, want)
	}
}

// ecr-<name> is a label value of at most 63: a name of 59 gets its key pair
// written, a name of 60 is refused as the rule NAME, and the file that was
// there stays as it was.
func TestTheEcrKeyPairIsWrittenForAName59LongAndRefusedFor60(t *testing.T) {
	withAgentState(t)
	for _, c := range []struct {
		length  int
		refused bool
	}{{1, false}, {58, false}, {59, false}, {60, true}, {61, true}, {63, true}} {
		name := strings.Repeat("a", c.length)
		rd := uncheckedDeployment(name, goldenNs, goldenProduct, goldenChartUri, goldenVersion, goldenValues, goldenAppVer)
		path := t.TempDir() + "/" + EcrSecretManifest
		writeFile(t, path, "OLD")
		err := WriteEcrSecret(path, rd, sealedAuth, goldenAgentNs)
		var ruleErr *RuleError
		if c.refused {
			if !errors.As(err, &ruleErr) || ruleErr.Rule != RuleName || readFile(t, path) != "OLD" {
				t.Errorf("a name of %d: %v and the file %q, want the rule NAME and the file as it was", c.length, err, readFile(t, path))
			}
			continue
		}
		if err != nil {
			t.Errorf("a name of %d: %v", c.length, err)
			continue
		}
		m := manifestFile(t, path)
		if field(m, "metadata", "name") != "ecr-"+name || field(m, "metadata", "labels", "reliza.io/name") != "ecr-"+name ||
			field(m, "spec", "template", "metadata", "labels", "reliza.io/name") != "ecr-"+name {
			t.Errorf("a name of %d: the manifest is named %v", c.length, field(m, "metadata", "name"))
		}
	}
}

// The Application of a classic repository names the repository URL with its
// scheme, and of a registry the host and path without one.
func TestTheApplicationNamesTheRepositoryAsItsKindOfAddressSays(t *testing.T) {
	for address, want := range map[string]string{
		"https://charts.example.com/stable/shop": "https://charts.example.com/stable",
		"http://charts.example.com/shop":         "http://charts.example.com",
		"registry.example.com/charts/shop":       "registry.example.com/charts",
		"oci://registry.example.com/charts/shop": "registry.example.com/charts",
	} {
		rd := uncheckedDeployment(goldenName, goldenNs, goldenProduct, address, goldenVersion, goldenValues, goldenAppVer)
		doc := argoApplicationOf(rd, "argocd", GetHelmRepoInfoFromDeployment(rd), "")
		if doc.Spec.Source.RepoURL != want || doc.Spec.Source.Chart != "shop" {
			t.Errorf("%s: repoURL %q and chart %q, want %q and shop", address, doc.Spec.Source.RepoURL, doc.Spec.Source.Chart, want)
		}
		secret := repositorySecretOf(rd, ComponentAuth{}, goldenAgentNs, GetHelmRepoInfoFromDeployment(rd))
		if secret.Spec.Template.Data["url"] != want {
			t.Errorf("%s: the url of the repository secret is %q, want %q", address, secret.Spec.Template.Data["url"], want)
		}
	}
}

// A chart file that is a link is replaced by a file with the mode of the file
// it pointed at, as before; the file it pointed at stays.
func TestAChartFileThatIsALinkIsReplacedByAFileWithTheModeOfItsTarget(t *testing.T) {
	dir := t.TempDir() + "/"
	writeFile(t, dir+"target.yaml", "name: shop\nappVersion: 0.0.1\n")
	if err := os.Chmod(dir+"target.yaml", 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target.yaml", dir+"Chart.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := setChartAppVersion(dir+"Chart.yaml", "2.0.1"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(dir + "Chart.yaml")
	if err != nil || info.Mode() != 0640 {
		t.Errorf("the chart file is %v (%v), want a plain file of mode -rw-r-----", info.Mode(), err)
	}
	if got := readFile(t, dir+"Chart.yaml"); got != "name: shop\nappVersion: \"2.0.1\"\n" {
		t.Errorf("the chart is %q", got)
	}
	if got := readFile(t, dir+"target.yaml"); got != "name: shop\nappVersion: 0.0.1\n" {
		t.Errorf("the file the link pointed at changed: %q", got)
	}
}

// A chart file without an appVersion line is not touched at all: it is the
// same file afterwards (no replacement through a temporary file) and its
// modification time stays.
func TestAChartFileWithoutAnAppVersionLineIsTheSameFileAfterwards(t *testing.T) {
	dir := t.TempDir() + "/"
	path := dir + "Chart.yaml"
	writeFile(t, path, "name: shop\nversion: 1.0.0\n")
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := setChartAppVersion(path, "2.0.1"); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || !after.ModTime().Equal(old) {
		t.Errorf("the chart file was replaced or written: %v %v", after, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("a file was left: %v", entries)
	}
}

// A document that cannot be encoded is an error that names the file and keeps
// its cause, and no file is made or changed.
func TestADocumentThatCannotBeEncodedIsAnErrorAndNoFileIsMade(t *testing.T) {
	dir := t.TempDir() + "/"
	err := writeManifest(dir+"new.yaml", make(chan int))
	var unsupported *json.UnsupportedTypeError
	if err == nil || err.Error() != "encode the manifest "+dir+"new.yaml: json: unsupported type: chan int" || !errors.As(err, &unsupported) {
		t.Errorf("the error is %v", err)
	}
	if _, statErr := os.Stat(dir + "new.yaml"); statErr == nil {
		t.Error("a file was made")
	}
	writeFile(t, dir+"old.yaml", "OLD")
	if err := writeManifest(dir+"old.yaml", make(chan int)); err == nil || readFile(t, dir+"old.yaml") != "OLD" {
		t.Errorf("the file that was there: %v %q", err, readFile(t, dir+"old.yaml"))
	}
}
