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

// Mutation pin of TPF-358 for guard N3 (manifests_guard_test.go): the guard
// reads every .go file of the module except those under testdata, vendor and
// directories that begin with a dot, and the go tool builds a package from
// testdata when a file imports it by its whole path. So the module's own
// packages that are imported must stand where the guard reads.

import (
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

const modulePathOfTheAgent = "github.com/relizaio/rearm-cd/"

// importsOfUnreadDirectories lists the imports of the given sources that name
// a package of the module in a directory the guard does not read.
func importsOfUnreadDirectories(sources map[string][]byte) ([]string, error) {
	var found []string
	for name, src := range sources {
		f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
		if err != nil {
			return nil, err
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			rest, ok := strings.CutPrefix(path, modulePathOfTheAgent)
			if !ok {
				continue
			}
			for _, element := range strings.Split(rest, "/") {
				if element == "testdata" || element == "vendor" || strings.HasPrefix(element, ".") || strings.HasPrefix(element, "_") {
					found = append(found, name+" imports "+path)
					break
				}
			}
		}
	}
	return found, nil
}

func TestNoFileOfTheAgentImportsAPackageOfADirectoryTheGuardDoesNotRead(t *testing.T) {
	sources := moduleSources(t)
	if len(sources) < 10 {
		t.Fatalf("only %d sources read", len(sources))
	}
	found, err := importsOfUnreadDirectories(sources)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("a package that guard N3 does not read is imported: %v", found)
	}
}

func TestTheGuardOfUnreadDirectoriesSeesWhatItShould(t *testing.T) {
	for _, c := range []struct {
		src  string
		want int
	}{
		{"package x\nimport _ \"github.com/relizaio/rearm-cd/testdata/tpl\"\n", 1},
		{"package x\nimport t \"github.com/relizaio/rearm-cd/cli/testdata/tpl\"\nvar _ = t.X\n", 1},
		{"package x\nimport \"github.com/relizaio/rearm-cd/vendor/tpl\"\n", 1},
		{"package x\nimport \"github.com/relizaio/rearm-cd/_tpl\"\n", 1},
		{"package x\nimport \"github.com/relizaio/rearm-cd/.tpl\"\n", 1},
		{"package x\nimport \"github.com/relizaio/rearm-cd/cli\"\nimport \"github.com/other/testdata/x\"\nimport \"os\"\n", 0},
		{"package x\nimport \"github.com/relizaio/rearm-cd/controller\"\n", 0},
	} {
		found, err := importsOfUnreadDirectories(map[string][]byte{"x.go": []byte(c.src)})
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != c.want {
			t.Errorf("%s: %v, want %d", c.src, found, c.want)
		}
	}
}

// The template engines of the standard library: the design names text/template
// (guard N3); html/template is the same engine with escaping, and
// text/template/parse is its parser, so none of them comes back either.
func TestNoFileOfTheAgentImportsAnyTemplatePackageOfTheStandardLibrary(t *testing.T) {
	forbidden := map[string]bool{"text/template": true, "html/template": true, "text/template/parse": true, "html/template/parse": true}
	for _, c := range []struct {
		src  string
		want int
	}{
		{"package x\nimport \"html/template\"\nvar _ = template.New\n", 1},
		{"package x\nimport _ \"text/template/parse\"\n", 1},
		{"package x\nimport h \"html/template\"\nimport _ \"text/template\"\nvar _ = h.New\n", 2},
		{"package x\nimport \"encoding/json\"\nvar _ = json.Marshal\n", 0},
	} {
		if got := len(templateImportsOf(t, map[string][]byte{"x.go": []byte(c.src)}, forbidden)); got != c.want {
			t.Errorf("%s: %d imports found, want %d", c.src, got, c.want)
		}
	}
	if found := templateImportsOf(t, moduleSources(t), forbidden); len(found) > 0 {
		t.Fatalf("a template engine is imported: %v", found)
	}
}

// templateImportsOf lists the imports of the sources that are in the set.
func templateImportsOf(t *testing.T, sources map[string][]byte, forbidden map[string]bool) []string {
	t.Helper()
	var found []string
	for name, src := range sources {
		f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if path, _ := strconv.Unquote(imp.Path.Value); forbidden[path] {
				found = append(found, name+" imports "+path)
			}
		}
	}
	return found
}
