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

// T-4018, further: the guard of the checked archive also keeps the ways round
// a literal shut. No type is declared as another name for checkedArchive or
// out of it (an alias, a defined type, a struct that embeds it, a slice or a
// map of it) because a literal of such a type is a literal of it; and no file
// of the package imports unsafe or reflect, through which the fields of a
// value could be written without a name. Each way is planted into a copy of
// the sources and must be found.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// forbiddenImports are the packages with which a field could be written
// without its name.
var forbiddenImports = map[string]bool{"unsafe": true, "reflect": true}

func checkArchiveGuardWays(sources map[string][]byte) ([]violation, error) {
	var found []violation
	for name, src := range sources {
		if !strings.HasPrefix(name, "cli/") || strings.Contains(strings.TrimPrefix(name, "cli/"), "/") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if forbiddenImports[path] {
				found = append(found, violation{rule: "D4", file: name, line: fset.Position(imp.Pos()).Line, what: "an import of " + path})
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok || spec.Name.Name == checkedArchiveTyp {
				return true
			}
			mentions := false
			ast.Inspect(spec.Type, func(m ast.Node) bool {
				if id, ok := m.(*ast.Ident); ok && id.Name == checkedArchiveTyp {
					mentions = true
				}
				return true
			})
			if mentions {
				found = append(found, violation{rule: "D4", file: name, line: fset.Position(spec.Pos()).Line, what: "the type " + spec.Name.Name + " is made out of checkedArchive"})
			}
			return true
		})
	}
	return found, nil
}

func TestNoWayRoundTheLiteralOfTheCheckedArchiveIsOpen(t *testing.T) {
	sources := moduleSources(t)
	found, err := checkArchiveGuardWays(sources)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("the checked archive is made or bypassed elsewhere: %v", found)
	}
	if _, ok := sources[chartVerifyFile]; !ok {
		t.Fatalf("no %s among %d sources", chartVerifyFile, len(sources))
	}
}

func TestTheGuardOfTheWaysRoundTheLiteralFindsEachPlantedWay(t *testing.T) {
	base := moduleSources(t)
	plant := func(src string) map[string][]byte {
		out := map[string][]byte{}
		for k, v := range base {
			out[k] = v
		}
		out["cli/planted.go"] = []byte(src)
		return out
	}
	for name, src := range map[string]string{
		"an alias":                   "package cli\n\ntype planted = checkedArchive\n",
		"a defined type":             "package cli\n\ntype planted checkedArchive\n",
		"a struct that embeds it":    "package cli\n\ntype planted struct{ checkedArchive }\n",
		"a struct that holds it":     "package cli\n\ntype planted struct{ a checkedArchive }\n",
		"a slice of it":              "package cli\n\ntype planted []checkedArchive\n",
		"a map of it":                "package cli\n\ntype planted map[string]checkedArchive\n",
		"a function type with it":    "package cli\n\ntype planted func([]byte) checkedArchive\n",
		"a type in a group":          "package cli\n\ntype (\n\tfine int\n\tplanted = checkedArchive\n)\n",
		"an import of unsafe":        "package cli\n\nimport \"unsafe\"\n\nvar planted = unsafe.Sizeof(0)\n",
		"an import of reflect":       "package cli\n\nimport \"reflect\"\n\nvar planted = reflect.TypeOf(0)\n",
		"a renamed import of unsafe": "package cli\n\nimport u \"unsafe\"\n\nvar planted = u.Sizeof(0)\n",
	} {
		found, err := checkArchiveGuardWays(plant(src))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(found) != 1 {
			t.Errorf("%s: the guard found %v, want one", name, found)
		}
	}
	for name, src := range map[string]string{
		"a type of its own":        "package cli\n\ntype planted struct{ a []byte }\n",
		"a function that takes it": "package cli\n\nfunc planted(a checkedArchive) {}\n",
		"an import of bytes":       "package cli\n\nimport \"bytes\"\n\nvar planted = bytes.MinRead\n",
	} {
		found, err := checkArchiveGuardWays(plant(src))
		if err != nil || len(found) != 0 {
			t.Errorf("%s: found %v, %v", name, found, err)
		}
	}
}
