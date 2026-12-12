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

// Guard N3 (T-3770): no non-test file of the agent imports text/template, so
// manifests stay written by the encoder.

import (
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

const templateImportPath = "text/template"

// checkNoTemplates reports every file of the given sources that imports
// text/template, under any name.
func checkNoTemplates(sources map[string][]byte) ([]violation, error) {
	var found []violation
	for name, src := range sources {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.ImportsOnly)
		if err != nil {
			return nil, err
		}
		for _, imp := range f.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == templateImportPath {
				found = append(found, violation{rule: "N3", file: name, line: fset.Position(imp.Pos()).Line, what: "imports " + templateImportPath})
			}
		}
	}
	return found, nil
}

func TestNoFileOfTheAgentImportsTextTemplate(t *testing.T) {
	sources := moduleSources(t)
	if len(sources) < 10 {
		t.Fatalf("only %d sources read: the guard would pass on nothing", len(sources))
	}
	found, err := checkNoTemplates(sources)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("%s is imported again: %v", templateImportPath, found)
	}
}

func TestTheTemplateGuardFailsOnAnImport(t *testing.T) {
	for _, c := range []struct {
		file, src string
		want      int
	}{
		{"cli/bad.go", "package cli\nimport \"text/template\"\nvar _ = template.New\n", 1},
		{"controller/bad.go", "package controller\nimport tt \"text/template\"\nvar _ = tt.New\n", 1},
		{"cli/bad.go", "package cli\nimport (\n\t\"os\"\n\t_ \"text/template\"\n)\nvar _ = os.Getenv\n", 1},
		{"cli/ok.go", "package cli\nimport \"encoding/json\"\nvar _ = json.Marshal\n", 0},
		{"cli/ok.go", "package cli\n// text/template is not imported here\nvar s = \"text/template\"\n", 0},
	} {
		found, err := checkNoTemplates(map[string][]byte{c.file: []byte(c.src)})
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != c.want {
			t.Errorf("%s: %v, want %d", c.src, found, c.want)
		}
		for _, v := range found {
			if v.rule != "N3" || v.file != c.file {
				t.Errorf("%s: %v", c.src, v)
			}
		}
	}
}
