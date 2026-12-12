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

// Mutation pins of TPF-358, round 2 (item T-1 of the mutant tester): the
// manifests are pinned with texts of the shapes real input has, not only the
// plain texts of the fixtures. Capital letters in an address, a chart part and
// a version, a plus and a dash in a version, sealed texts of the hub that end
// in = or ==, a mixed-case token with + / and =, and a values text with a
// comment without a blank, tabs, a no-break space, runs of blank lines and
// characters that are not ASCII reach each field of each manifest as they are:
// a value is one string in its field and is never edited on its way.

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const shapeAppVersion = "V2.0.1+Build.5"

func shapeDeployment(address, version string) *RearmDeployment {
	return uncheckedDeployment(goldenName, goldenNs, goldenProduct, address, version, goldenValues, shapeAppVersion)
}

// shapeDecode writes one manifest to a new file and reads the file as JSON.
func shapeDecode(t *testing.T, write func(path string) error) map[string]any {
	t.Helper()
	m := map[string]any{}
	if err := json.Unmarshal([]byte(writtenBytes(t, write)), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// shapeField follows a path of keys such as spec/source/chart.
func shapeField(m map[string]any, path string) any {
	return shapeAt(m, strings.Split(path, "/")...)
}

// shapeAt follows the keys one by one (a key may hold a slash).
func shapeAt(m map[string]any, keys ...string) any {
	var v any = m
	for _, k := range keys {
		obj, ok := v.(map[string]any)
		if !ok {
			return "<no object before " + k + ">"
		}
		v = obj[k]
	}
	return v
}

// shapeApplication writes the Application of rd over a values file with the
// given content and reads it back as JSON.
func shapeApplication(t *testing.T, rd *RearmDeployment, values string) map[string]any {
	t.Helper()
	dir := t.TempDir() + "/"
	if err := os.WriteFile(dir+InstallValues, []byte(values), 0600); err != nil {
		t.Fatal(err)
	}
	return shapeDecode(t, func(path string) error { return writeArgoApplication(path, rd, goldenAgentNs, dir) })
}

// shapeText decodes a field of a plain Secret.
func shapeText(t *testing.T, m map[string]any, key string) string {
	t.Helper()
	enc, _ := shapeField(m, "data/"+key).(string)
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		t.Errorf("data.%s is no base64: %v", key, err)
	}
	return string(raw)
}

func TestAVersionOfEveryRealShapeIsTheTargetRevisionAsItIs(t *testing.T) {
	long := "v" + strings.Repeat("1.", 63) + "X"
	if len(long) != 128 {
		t.Fatalf("the long version has %d characters", len(long))
	}
	for _, version := range []string{
		"V1.2.3-RC.1+Build.5", "v1.0", "1.2.0", "v1.2.3", "1.0.0-rc.1+build.5", "1.0.0-RC.1",
		"1.2.3+20240101.Ab", "A", "0", "1.10", "V9", "1.0.0-RC.1+Build.5-x", "1.0.0--rc.1", "1.0.0-rc--1+build--5", long,
	} {
		app := shapeApplication(t, shapeDeployment("Registry.Example.com/Charts/Shop-UI", version), "a: 1\n")
		if got := shapeField(app, "spec/source/targetRevision"); got != version {
			t.Errorf("the version %q is the targetRevision %v", version, got)
		}
	}
}

func TestAnAddressWithCapitalsReachesEveryUrlAndTheChartAsItIs(t *testing.T) {
	for _, row := range []struct{ address, chart, url, oci string }{
		{"Registry.Example.com:5000/Charts/Team/Shop-UI", "Shop-UI", "Registry.Example.com:5000/Charts/Team", "true"},
		{"oci://Registry.Example.com/Charts/Shop-UI", "Shop-UI", "Registry.Example.com/Charts", "true"},
		{"https://Charts.Example.com/Team/Shop-UI", "Shop-UI", "https://Charts.Example.com/Team", "false"},
		{"http://Charts.Example.com:8080/Team/Shop-UI", "Shop-UI", "http://Charts.Example.com:8080/Team", "false"},
		{"Harbor.Example.com/chartrepo/Team/Shop-UI", "Shop-UI", "https://Harbor.Example.com/chartrepo/Team", "false"},
		{"Registry.Example.com/Shop-UI", "Shop-UI", "Registry.Example.com", "true"},
		{"My-Registry.Example.com:5000/Team-A/Charts.v2/Shop-UI", "Shop-UI", "My-Registry.Example.com:5000/Team-A/Charts.v2", "true"},
		// not addresses the rules let in: a writer passes on what it is given
		{"Registry.Example.com/Team//Shop-UI", "Shop-UI", "Registry.Example.com/Team/", "true"},
		{"Registry.Example.com/Team/Shop-UI/", "", "Registry.Example.com/Team/Shop-UI", "true"},
	} {
		rd := shapeDeployment(row.address, "V1.2.3-RC.1+Build.5")
		hi := GetHelmRepoInfoFromDeployment(rd)
		auth := ComponentAuth{Login: "AgBy3i4OJSWK+/Qz9aZ+k==", Password: "AgCz9x8Q+/AAbCdEfGh/Z="}
		repo := shapeDecode(t, func(p string) error { return WriteRepositorySecret(p, rd, auth, goldenAgentNs, hi) })
		if got := shapeField(repo, "spec/template/data/url"); got != row.url {
			t.Errorf("%s: the url of the repository secret is %v, want %s", row.address, got, row.url)
		}
		if got := shapeField(repo, "spec/template/data/enableOCI"); got != row.oci {
			t.Errorf("%s: enableOCI of the repository secret is %v, want %s", row.address, got, row.oci)
		}
		ecr := shapeDecode(t, func(p string) error { return WriteEcrSecret(p, rd, auth, goldenAgentNs) })
		if got := shapeField(ecr, "spec/template/data/url"); got != row.address {
			t.Errorf("%s: the url of the ECR secret is %v", row.address, got)
		}
		plain := shapeDecode(t, func(p string) error {
			return WritePlainSecret(p, rd, ComponentAuth{Login: "AWS", Password: "T"}, goldenAgentNs, hi)
		})
		if got := shapeText(t, plain, "url"); got != row.url {
			t.Errorf("%s: the url of the plain secret is %q, want %s", row.address, got, row.url)
		}
		if got := shapeText(t, plain, "enableOCI"); got != row.oci {
			t.Errorf("%s: enableOCI of the plain secret is %q, want %s", row.address, got, row.oci)
		}
		app := shapeApplication(t, rd, "a: 1\n")
		if got := shapeField(app, "spec/source/chart"); got != row.chart {
			t.Errorf("%s: the chart is %v, want %s", row.address, got, row.chart)
		}
		if got := shapeField(app, "spec/source/repoURL"); got != row.url {
			t.Errorf("%s: the repoURL is %v, want %s", row.address, got, row.url)
		}
	}
}

func TestSealedTextsOfTheHubReachBothSealedSecretsAsTheyAre(t *testing.T) {
	long := strings.Repeat("AbCd+/Zz09", 150) + "=="
	for _, auth := range []ComponentAuth{
		{Login: "AgBy3i4OJSWK+/Qz9aZ+k==", Password: "AgCz9x8Q+/AAbCdEfGh/Z="},
		{Login: "AgCz9x8Q+/AAbCdEfGh/Z=", Password: "AgBy3i4OJSWK+/Qz9aZ+k=="},
		{Login: "A=", Password: "=="},
		{Login: "=A", Password: "=="},
		{Login: "==", Password: "=A="},
		{Login: "Zm9v+/YmFy", Password: long},
		{Login: long, Password: "AbCdEfGh="},
	} {
		rd := shapeDeployment("Registry.Example.com/Charts/Shop-UI", "1.2.3")
		hi := GetHelmRepoInfoFromDeployment(rd)
		for kind, write := range map[string]func(p string) error{
			"repository secret": func(p string) error { return WriteRepositorySecret(p, rd, auth, goldenAgentNs, hi) },
			"ECR secret":        func(p string) error { return WriteEcrSecret(p, rd, auth, goldenAgentNs) },
		} {
			data := writtenBytes(t, write)
			m := map[string]any{}
			if err := json.Unmarshal([]byte(data), &m); err != nil {
				t.Fatal(err)
			}
			if got := shapeField(m, "spec/encryptedData/username"); got != auth.Login {
				t.Errorf("the %s: the sealed login is %v, want %q", kind, got, auth.Login)
			}
			if got := shapeField(m, "spec/encryptedData/password"); got != auth.Password {
				t.Errorf("the %s: the sealed password is %v, want %q", kind, got, auth.Password)
			}
			for _, line := range []string{"\"username\": \"" + auth.Login + "\",\n", "\"password\": \"" + auth.Password + "\"\n"} {
				if !strings.Contains(data, line) {
					t.Errorf("the %s does not hold the line %.60q", kind, line)
				}
			}
		}
	}
}

func TestTheTokenAndTheLoginOfThePlainSecretAreEncodedAsTheyAre(t *testing.T) {
	long := strings.Repeat("AbCd+/Zz09", 150) + "=="
	for _, auth := range []ComponentAuth{
		{Login: "AWS", Password: "eyJwYXlsb2FkIjoiK/8rIn0=AbC+/Zz"},
		{Login: "Aws", Password: "AbCdEf+/=="},
		{Login: "AWS", Password: long},
		{Login: "AWS", Password: "Zz"},
		{Login: "aWs", Password: "X"},
		{Login: "AWS", Password: "=Zz="},
	} {
		rd := shapeDeployment("Registry.Example.com:5000/Charts/Team/Shop-UI", "V1.2.3")
		hi := GetHelmRepoInfoFromDeployment(rd)
		data := writtenBytes(t, func(p string) error { return WritePlainSecret(p, rd, auth, goldenAgentNs, hi) })
		m := map[string]any{}
		if err := json.Unmarshal([]byte(data), &m); err != nil {
			t.Fatal(err)
		}
		if got := shapeText(t, m, "password"); got != auth.Password {
			t.Errorf("the token %.40q is %.40q in the plain secret", auth.Password, got)
		}
		if got := shapeText(t, m, "username"); got != auth.Login {
			t.Errorf("the login %q is %q in the plain secret", auth.Login, got)
		}
		for key, want := range map[string]string{"name": goldenName, "type": "helm", "url": "Registry.Example.com:5000/Charts/Team", "enableOCI": "true"} {
			if got := shapeText(t, m, key); got != want {
				t.Errorf("data.%s of the plain secret is %q, want %q", key, got, want)
			}
		}
		want := "\"password\": \"" + base64.StdEncoding.EncodeToString([]byte(auth.Password)) + "\",\n"
		if !strings.Contains(data, want) {
			t.Errorf("the plain secret does not hold the line %.60q", want)
		}
	}
}

// The values text keeps every byte inside: it loses only the blanks and line
// breaks at its two ends, and every line ends with one line feed.
func TestTheValuesTextKeepsEveryByteInsideItInTheApplication(t *testing.T) {
	const nbsp, eAcute, ls = "\xc2\xa0", "\xc3\xa9", "\xe2\x80\xa8"
	for _, row := range []struct{ in, want string }{
		{"#nospace\nkey:\t1\n\n\n\nb: " + nbsp + "x\n# comment\n\n\nc: 'it''s'", "#nospace\nkey:\t1\n\n\n\nb: " + nbsp + "x\n# comment\n\n\nc: 'it''s'\n"},
		{"\n  \n#nospace\n#x\n  \n", "#nospace\n#x\n"},
		{"a:\t1\nb:\t\t2\n", "a:\t1\nb:\t\t2\n"},
		{"a: 1\n\n\nb: 2\n\n\n\n\nc: 3\n", "a: 1\n\n\nb: 2\n\n\n\n\nc: 3\n"},
		{"a: " + nbsp + "\nb: " + nbsp + nbsp + "1\n", "a: " + nbsp + "\nb: " + nbsp + nbsp + "1\n"},
		{"name: Zo" + eAcute + " " + eAcute + "\xe4\xb8\xad\xe6\x96\x87 \xf0\x9f\x98\x80\n", "name: Zo" + eAcute + " " + eAcute + "\xe4\xb8\xad\xe6\x96\x87 \xf0\x9f\x98\x80\n"},
		{"a: x" + ls + "y\n", "a: x" + ls + "y\n"},
		{"a: 1  \nb: 2\t\n", "a: 1  \nb: 2\n"},
		{"  a: 1\n  b: 2", "a: 1\n  b: 2\n"},
		{"a: 1\r\n\r\n\r\nb: 2\r\n", "a: 1\n\n\nb: 2\n"},
		{"a: <&>\nb: \"x\\y\" + / =\nc: 'a=b'\n", "a: <&>\nb: \"x\\y\" + / =\nc: 'a=b'\n"},
		{"---\na: 1\n...\n", "---\na: 1\n...\n"},
		{"a: " + strings.Repeat("Ab+/=", 400) + "\n", "a: " + strings.Repeat("Ab+/=", 400) + "\n"},
		{"k: v # c\n#\n# \n#x\n", "k: v # c\n#\n# \n#x\n"},
		{"\xef\xbb\xbfa: 1\n", "\xef\xbb\xbfa: 1\n"},
		// a byte that is no UTF-8 is written as U+FFFD by the encoder: the text is a JSON string
		{"a: \xffb\n", "a: \xef\xbf\xbdb\n"},
	} {
		app := shapeApplication(t, shapeDeployment("Registry.Example.com/Charts/Shop-UI", "1.2.3"), row.in)
		if got := shapeField(app, "spec/source/helm/values"); got != row.want {
			t.Errorf("the values %.60q are %.60q in the Application, want %.60q", row.in, got, row.want)
		}
	}
}

func TestAnAppVersionOfEveryRealShapeIsOneJsonStringOnTheChartLine(t *testing.T) {
	const eAcute = "\xc3\xa9"
	long := "V" + strings.Repeat("2.", 63) + "x"
	for _, row := range []struct{ version, line string }{
		{"V2.0.1+Build.5", `appVersion: "V2.0.1+Build.5"`},
		{"V2.0.0", `appVersion: "V2.0.0"`},
		{"1.0", `appVersion: "1.0"`},
		{"1.0.0.0", `appVersion: "1.0.0.0"`},
		{"2.0.1--rc.1+Build--5", `appVersion: "2.0.1--rc.1+Build--5"`},
		{"1.0.0-RC.1+build.5", `appVersion: "1.0.0-RC.1+build.5"`},
		{"v1.2.3", `appVersion: "v1.2.3"`},
		{"A", `appVersion: "A"`},
		{"2.0.1+<b>&c", `appVersion: "2.0.1+<b>&c"`},
		{"1.0+a/b=c", `appVersion: "1.0+a/b=c"`},
		{"V1.0" + eAcute, `appVersion: "V1.0` + eAcute + `"`},
		{"V1\xe2\x80\xa8x", `appVersion: "V1\u2028x"`},
		{"a\tb", `appVersion: "a\tb"`},
		{long, `appVersion: "` + long + `"`},
	} {
		path := t.TempDir() + "/Chart.yaml"
		writeFile(t, path, "name: x\nappVersion: 1\nversion: 0.1.0\n")
		if err := setChartAppVersion(path, row.version); err != nil {
			t.Fatal(err)
		}
		if got, want := readFile(t, path), "name: x\n"+row.line+"\nversion: 0.1.0\n"; got != want {
			t.Errorf("the version %.40q: the chart is %.100q, want %.100q", row.version, got, want)
		}
	}
}

// A text that is edited by no field: markup characters, non-ASCII text, a line
// separator, a plus, a run of dashes, blanks at both ends, a tab, quotes and a
// backslash reach every field of every manifest as the one string they are.
func TestAHostileTextStaysOneStringInEveryFieldOfEveryManifest(t *testing.T) {
	for _, h := range []string{
		"<&>", "a<b>c&d", "AbC", "\xc3\xa9\xe4\xb8\xad", "x\xe2\x80\xa8y", "a+b=c", "x--y", " x ", "x\ty",
		"'q' \"d\" \\b", "\xef\xbb\xbfz",
	} {
		name, agentNs, ns := "n-"+h, "a-"+h, "ns-"+h
		rd := uncheckedDeployment(name, ns, goldenProduct, h+"/Team/Shop", h, goldenValues, "x")
		hi := GetHelmRepoInfoFromDeployment(rd)
		auth := ComponentAuth{Login: h, Password: h + "2"}
		want := func(kind string, m map[string]any, field string, w string, keys ...string) {
			t.Helper()
			if got := shapeAt(m, keys...); got != w {
				t.Errorf("the text %q: the %s %s is %q, want %q", h, kind, field, got, w)
			}
		}
		check := func(kind string, m map[string]any, ecr bool) {
			t.Helper()
			n := name
			if ecr {
				n = "ecr-" + name
			}
			want(kind, m, "name", n, "metadata", "name")
			want(kind, m, "namespace", agentNs, "metadata", "namespace")
			want(kind, m, "label name", n, "metadata", "labels", "reliza.io/name")
		}
		repo := shapeDecode(t, func(p string) error { return WriteRepositorySecret(p, rd, auth, agentNs, hi) })
		check("repository secret", repo, false)
		want("repository secret", repo, "login", h, "spec", "encryptedData", "username")
		want("repository secret", repo, "password", h+"2", "spec", "encryptedData", "password")
		want("repository secret", repo, "url", h+"/Team", "spec", "template", "data", "url")
		want("repository secret", repo, "name", name, "spec", "template", "data", "name")
		want("repository secret", repo, "template label", name, "spec", "template", "metadata", "labels", "reliza.io/name")
		ecr := shapeDecode(t, func(p string) error { return WriteEcrSecret(p, rd, auth, agentNs) })
		check("ECR secret", ecr, true)
		want("ECR secret", ecr, "login", h, "spec", "encryptedData", "username")
		want("ECR secret", ecr, "password", h+"2", "spec", "encryptedData", "password")
		want("ECR secret", ecr, "url", h+"/Team/Shop", "spec", "template", "data", "url")
		want("ECR secret", ecr, "template label", "ecr-"+name, "spec", "template", "metadata", "labels", "reliza.io/name")
		plain := shapeDecode(t, func(p string) error { return WritePlainSecret(p, rd, auth, agentNs, hi) })
		check("plain secret", plain, false)
		for key, w := range map[string]string{"name": name, "username": h, "password": h + "2", "url": h + "/Team"} {
			if got := shapeText(t, plain, key); got != w {
				t.Errorf("the text %q: data.%s of the plain secret is %q, want %q", h, key, got, w)
			}
		}
		dir := t.TempDir() + "/"
		if err := os.WriteFile(dir+InstallValues, []byte("k: ["+h+"]\n"), 0600); err != nil {
			t.Fatal(err)
		}
		app := shapeDecode(t, func(p string) error { return writeArgoApplication(p, rd, agentNs, dir) })
		check("application", app, false)
		want("application", app, "destination namespace", ns, "spec", "destination", "namespace")
		want("application", app, "chart", "Shop", "spec", "source", "chart")
		want("application", app, "repoURL", h+"/Team", "spec", "source", "repoURL")
		want("application", app, "targetRevision", h, "spec", "source", "targetRevision")
		want("application", app, "values", "k: ["+h+"]\n", "spec", "source", "helm", "values")
		// the chart is the last part of the address
		rdc := uncheckedDeployment(name, ns, goldenProduct, "Registry.Example.com/Team/"+h, "1", goldenValues, "x")
		app = shapeApplication(t, rdc, "k: 1\n")
		want("application", app, "chart", h, "spec", "source", "chart")
	}
}
