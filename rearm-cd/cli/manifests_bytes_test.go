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

// Mutation pins of TPF-358: the bytes a writer puts into a manifest file (the
// indent, the order of the keys, the line feed at the end, the characters
// < > & as they are), the file names, and the encoder helpers. A manifest
// holds every value as one string in its field, whatever the value holds.

import (
	"os"
	"strings"
	"testing"
)

// writtenBytes writes one manifest to a new file and gives its bytes.
func writtenBytes(t *testing.T, write func(path string) error) string {
	t.Helper()
	path := t.TempDir() + "/manifest"
	if err := write(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestTheFileNamesOfTheManifestsAreTheOnesTheApplyLinesNameWrittenOut(t *testing.T) {
	for got, want := range map[string]string{
		RepositorySecretManifest: "reposecret.yaml",
		EcrSecretManifest:        "ecrreposecret.yaml",
		ArgoApplicationManifest:  "argo-app.yaml",
	} {
		if got != want {
			t.Errorf("the file name %q, want %q", got, want)
		}
	}
}

const repositorySecretBytes = `{
  "apiVersion": "bitnami.com/v1alpha1",
  "kind": "SealedSecret",
  "metadata": {
    "name": "ns-a---shop",
    "namespace": "rearm-cd",
    "annotations": {
      "sealedsecrets.bitnami.com/namespace-wide": "true"
    },
    "labels": {
      "reliza.io/name": "ns-a---shop",
      "reliza.io/type": "cdresource"
    }
  },
  "spec": {
    "encryptedData": {
      "username": "l<>&",
      "password": "p"
    },
    "template": {
      "data": {
        "enableOCI": "true",
        "name": "ns-a---shop",
        "type": "helm",
        "url": "registry.example.com/charts"
      },
      "metadata": {
        "labels": {
          "argocd.argoproj.io/secret-type": "repository",
          "reliza.io/name": "ns-a---shop",
          "reliza.io/type": "cdresource"
        }
      }
    }
  }
}
`

const classicSecretBytes = `{
  "apiVersion": "bitnami.com/v1alpha1",
  "kind": "SealedSecret",
  "metadata": {
    "name": "ns-a---shop",
    "namespace": "rearm-cd",
    "annotations": {
      "sealedsecrets.bitnami.com/namespace-wide": "true"
    },
    "labels": {
      "reliza.io/name": "ns-a---shop",
      "reliza.io/type": "cdresource"
    }
  },
  "spec": {
    "encryptedData": {
      "username": null,
      "password": null
    },
    "template": {
      "data": {
        "enableOCI": "false",
        "name": "ns-a---shop",
        "type": "helm",
        "url": "https://charts.example.com/a&b"
      },
      "metadata": {
        "labels": {
          "argocd.argoproj.io/secret-type": "repository",
          "reliza.io/name": "ns-a---shop",
          "reliza.io/type": "cdresource"
        }
      }
    }
  }
}
`

const ecrSecretBytes = `{
  "apiVersion": "bitnami.com/v1alpha1",
  "kind": "SealedSecret",
  "metadata": {
    "name": "ecr-ns-a---shop",
    "namespace": "rearm-cd",
    "annotations": {
      "sealedsecrets.bitnami.com/namespace-wide": "true"
    },
    "labels": {
      "reliza.io/name": "ecr-ns-a---shop",
      "reliza.io/type": "cdresource"
    }
  },
  "spec": {
    "encryptedData": {
      "username": "u<1>",
      "password": "&p"
    },
    "template": {
      "data": {
        "url": "registry.example.com/charts/shop"
      },
      "metadata": {
        "labels": {
          "reliza.io/name": "ecr-ns-a---shop",
          "reliza.io/type": "cdresource"
        }
      }
    }
  }
}
`

const plainSecretBytes = `{
  "apiVersion": "v1",
  "kind": "Secret",
  "metadata": {
    "name": "ns-a---shop",
    "namespace": "rearm-cd",
    "labels": {
      "argocd.argoproj.io/secret-type": "repository",
      "reliza.io/name": "ns-a---shop",
      "reliza.io/type": "cdresource"
    }
  },
  "type": "Opaque",
  "data": {
    "enableOCI": "dHJ1ZQ==",
    "name": "bnMtYS0tLXNob3A=",
    "password": "fn5+Pz4=",
    "type": "aGVsbQ==",
    "url": "cmVnaXN0cnkuZXhhbXBsZS5jb20vY2hhcnRz",
    "username": "QVdT"
  }
}
`

const argoApplicationBytes = `{
  "apiVersion": "argoproj.io/v1alpha1",
  "kind": "Application",
  "metadata": {
    "name": "ns-a---shop",
    "namespace": "argocd",
    "finalizers": [
      "resources-finalizer.argocd.argoproj.io"
    ],
    "labels": {
      "reliza.io/name": "ns-a---shop",
      "reliza.io/type": "cdresource"
    }
  },
  "spec": {
    "syncPolicy": {
      "automated": {}
    },
    "destination": {
      "namespace": "ns-a",
      "server": "https://kubernetes.default.svc"
    },
    "project": "default",
    "source": {
      "chart": "shop",
      "helm": {
        "values": "a: <&>\nb: 2\n"
      },
      "repoURL": "registry.example.com/charts",
      "targetRevision": "1.2.3"
    }
  }
}
`

// The bytes of every document, whole: the indent of two blanks, the keys in
// the order of the structs and of the sorted maps, and one line feed at the
// end. < > & are written as they are, not as \u003c-style escapes.
func TestEveryManifestIsWrittenAsTheseBytes(t *testing.T) {
	withAgentState(t)
	rd := goldenDeployment()
	registry := GetHelmRepoInfoFromDeployment(rd)
	classic := uncheckedDeployment(goldenName, goldenNs, goldenProduct, "https://charts.example.com/a&b/shop", goldenVersion, goldenValues, goldenAppVer)
	dir := t.TempDir() + "/"
	if err := os.WriteFile(dir+InstallValues, []byte("\r\n a: <&>\r\nb: 2\r\n\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		what, want string
		write      func(path string) error
	}{
		{"the repository secret", repositorySecretBytes, func(p string) error {
			return WriteRepositorySecret(p, rd, ComponentAuth{Login: "l<>&", Password: "p"}, goldenAgentNs, registry)
		}},
		{"the repository secret of a classic repository without credentials", classicSecretBytes, func(p string) error {
			return WriteRepositorySecret(p, classic, ComponentAuth{}, goldenAgentNs, GetHelmRepoInfoFromDeployment(classic))
		}},
		{"the ECR key pair", ecrSecretBytes, func(p string) error {
			return WriteEcrSecret(p, rd, ComponentAuth{Login: "u<1>", Password: "&p"}, goldenAgentNs)
		}},
		{"the plain secret", plainSecretBytes, func(p string) error {
			return WritePlainSecret(p, rd, ComponentAuth{Login: "AWS", Password: "~~~?>"}, goldenAgentNs, registry)
		}},
		{"the Application", argoApplicationBytes, func(p string) error {
			return writeArgoApplication(p, rd, "argocd", dir)
		}},
	} {
		if got := writtenBytes(t, c.write); got != c.want {
			t.Errorf("%s is\n%s\nwant\n%s", c.what, got, c.want)
		}
	}
}

// The bytes after the last closing brace: one line feed, not none, not two.
func TestEveryManifestEndsWithOneLineFeed(t *testing.T) {
	withAgentState(t)
	rd := goldenDeployment()
	for what, write := range map[string]func(path string) error{
		"repository": func(p string) error {
			return WriteRepositorySecret(p, rd, sealedAuth, goldenAgentNs, GetHelmRepoInfoFromDeployment(rd))
		},
		"ecr": func(p string) error { return WriteEcrSecret(p, rd, sealedAuth, goldenAgentNs) },
		"plain": func(p string) error {
			return WritePlainSecret(p, rd, sealedAuth, goldenAgentNs, GetHelmRepoInfoFromDeployment(rd))
		},
	} {
		got := writtenBytes(t, write)
		if !strings.HasSuffix(got, "}\n") || strings.HasSuffix(got, "\n\n") || strings.Contains(got, "\\u003c") || strings.Contains(got, "\\u00") {
			t.Errorf("%s: the end of the file is %q", what, got[max(0, len(got)-12):])
		}
	}
}

// A longer file of an earlier pass is replaced wholly, not overwritten in its
// first bytes.
func TestAWriterReplacesALongerFileWholly(t *testing.T) {
	withAgentState(t)
	path := t.TempDir() + "/" + RepositorySecretManifest
	if err := os.WriteFile(path, []byte(strings.Repeat("old content of an earlier pass\n", 400)), 0600); err != nil {
		t.Fatal(err)
	}
	rd := goldenDeployment()
	if err := WriteRepositorySecret(path, rd, ComponentAuth{Login: "l<>&", Password: "p"}, goldenAgentNs, GetHelmRepoInfoFromDeployment(rd)); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != repositorySecretBytes {
		t.Errorf("the file is %d bytes, want %d:\n%.200s", len(got), len(repositorySecretBytes), got)
	}
}

// encodeJSON: the indent, the keys of a map sorted, < > & raw, the escapes
// that remain, an invalid byte as U+FFFD, and one line feed at the end.
func TestEncodeJsonWritesTheseBytes(t *testing.T) {
	doc := map[string]any{"b": []string{"x<y", "p&q", "r>s"}, "a": map[string]string{"k": "v"}}
	got, err := encodeJSON(doc, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\n  \"a\": {\n    \"k\": \"v\"\n  },\n  \"b\": [\n    \"x<y\",\n    \"p&q\",\n    \"r>s\"\n  ]\n}\n"; string(got) != want {
		t.Errorf("indented: %q, want %q", got, want)
	}
	flat, err := encodeJSON(doc, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\"a\":{\"k\":\"v\"},\"b\":[\"x<y\",\"p&q\",\"r>s\"]}\n"; string(flat) != want {
		t.Errorf("flat: %q, want %q", flat, want)
	}
	if _, err := encodeJSON(make(chan int), true); err == nil {
		t.Error("a value that cannot be encoded gave no error")
	}
}

// jsonString: a text as one JSON string; the text of every class of
// character that can reach an app version, written out.
func TestJsonStringIsOneJsonStringForEveryClassOfCharacter(t *testing.T) {
	for in, want := range map[string]string{
		"":               `""`,
		"2.0.1":          `"2.0.1"`,
		"a: b":           `"a: b"`,
		"a #b":           `"a #b"`,
		`a"b`:            `"a\"b"`,
		`a\b`:            `"a\\b"`,
		`\`:              `"\\"`,
		`"`:              `"\""`,
		"<a&b>":          `"<a&b>"`,
		"a\tb":           `"a\tb"`,
		"a\rb":           `"a\rb"`,
		"a\nb":           `"a\nb"`,
		"a\x01b":         `"a\u0001b"`,
		"a\x7fb":         "\"a\x7fb\"",
		"caf\u00e9":      "\"caf\u00e9\"",
		"a\u2028b":       `"a\u2028b"`,
		"a\xffb":         `"a\ufffdb"`,
		"'x'":            `"'x'"`,
		"%d":             `"%d"`,
		"a\"b\\c\"d":     `"a\"b\\c\"d"`,
		"line\nbreaks\n": `"line\nbreaks\n"`,
	} {
		if got := jsonString(in); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
}
