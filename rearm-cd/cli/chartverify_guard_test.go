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

// T-4018: the guard of the checked archive (TPF-343, D4). What is unpacked is
// what was compared: a checkedArchive is built only by compareArchive in
// cli/chartverify.go, its fields are written nowhere else, and the unpacking
// takes the content of the chart as a checkedArchive and as nothing else.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

const (
	chartVerifyFile   = "cli/chartverify.go"
	checkedArchiveMk  = "compareArchive"
	checkedArchiveTyp = "checkedArchive"
)

// checkedArchiveFields are the fields of checkedArchive, which nothing but
// compareArchive writes.
var checkedArchiveFields = map[string]bool{"checkedBytes": true, "checkedAlgorithm": true, "checkedValue": true}

// unpackFunctions are the functions that take the content of a chart: each
// has exactly the parameters (checkedArchive, string), the string being the
// name of the chart.
var unpackFunctions = map[string]bool{"unpackChart": true, "unpackInto": true}

func checkArchiveGuard(sources map[string][]byte) ([]violation, error) {
	var found []violation
	seen := map[string]bool{}
	for name, src := range sources {
		if !strings.HasPrefix(name, "cli/") || strings.Contains(strings.TrimPrefix(name, "cli/"), "/") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		add := func(pos token.Pos, what string) {
			found = append(found, violation{rule: "D4", file: name, line: fset.Position(pos).Line, what: what})
		}
		isChecked := func(e ast.Expr) bool {
			id, ok := ast.Unparen(e).(*ast.Ident)
			return ok && id.Name == checkedArchiveTyp
		}
		// inMaker tells whether a position is inside compareArchive of
		// cli/chartverify.go.
		var maker *ast.FuncDecl
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == checkedArchiveMk && name == chartVerifyFile {
				maker = fn
			}
		}
		inMaker := func(n ast.Node) bool {
			return maker != nil && n.Pos() >= maker.Pos() && n.End() <= maker.End()
		}
		writesField := func(e ast.Expr) bool {
			sel, ok := ast.Unparen(e).(*ast.SelectorExpr)
			return ok && checkedArchiveFields[sel.Sel.Name]
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CompositeLit:
				// An empty literal is the zero value, which holds no bytes; it
				// may stand in the file of the type as the value of a refusal.
				if isChecked(x.Type) && !inMaker(x) && (name != chartVerifyFile || len(x.Elts) > 0) {
					add(x.Pos(), "a literal of checkedArchive")
				}
			case *ast.CallExpr:
				if id, ok := ast.Unparen(x.Fun).(*ast.Ident); ok && id.Name == "new" && len(x.Args) == 1 && isChecked(x.Args[0]) && !inMaker(x) {
					add(x.Pos(), "new(checkedArchive)")
				}
				if len(x.Args) == 1 && isChecked(x.Fun) && !inMaker(x) {
					add(x.Pos(), "a conversion to checkedArchive")
				}
			case *ast.AssignStmt:
				for _, lhs := range x.Lhs {
					if writesField(lhs) && !inMaker(x) {
						add(x.Pos(), "a write of a field of checkedArchive")
					}
				}
			case *ast.IncDecStmt:
				if writesField(x.X) && !inMaker(x) {
					add(x.Pos(), "a write of a field of checkedArchive")
				}
			case *ast.UnaryExpr:
				if x.Op == token.AND && writesField(x.X) && !inMaker(x) {
					add(x.Pos(), "the address of a field of checkedArchive")
				}
			case *ast.FuncDecl:
				if !unpackFunctions[x.Name.Name] || x.Recv == nil {
					return true
				}
				seen[x.Name.Name] = true
				var types []ast.Expr
				for _, field := range x.Type.Params.List {
					n := len(field.Names)
					if n == 0 {
						n = 1
					}
					for i := 0; i < n; i++ {
						types = append(types, field.Type)
					}
				}
				str, _ := func() (*ast.Ident, bool) {
					if len(types) != 2 {
						return nil, false
					}
					id, ok := types[1].(*ast.Ident)
					return id, ok
				}()
				if len(types) != 2 || !isChecked(types[0]) || str == nil || str.Name != "string" {
					add(x.Pos(), x.Name.Name+" takes other parameters than (checkedArchive, string)")
				}
			}
			return true
		})
	}
	for fn := range unpackFunctions {
		if !seen[fn] {
			found = append(found, violation{rule: "D4", file: "cli", what: "no function " + fn})
		}
	}
	return found, nil
}

func TestTheCheckedArchiveIsMadeByTheComparisonOnlyAndIsAllTheUnpackingTakes(t *testing.T) {
	sources := moduleSources(t)
	found, err := checkArchiveGuard(sources)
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

func TestTheGuardOfTheCheckedArchiveFindsEachPlantedBypass(t *testing.T) {
	base := moduleSources(t)
	plant := func(file, from, to string) map[string][]byte {
		t.Helper()
		out := map[string][]byte{}
		for k, v := range base {
			out[k] = v
		}
		src := string(out[file])
		if from == "" {
			src = to
		} else {
			if strings.Count(src, from) != 1 {
				t.Fatalf("the anchor %q is not in %s once", from, file)
			}
			src = strings.Replace(src, from, to, 1)
		}
		out[file] = []byte(src)
		return out
	}
	other := "package cli\n\nfunc planted(b []byte) checkedArchive {\n\treturn checkedArchive{checkedBytes: b}\n}\n"
	for name, sources := range map[string]map[string][]byte{
		"a literal in another file":        plant("cli/planted.go", "", other),
		"an empty literal in another file": plant("cli/planted.go", "", "package cli\n\nvar planted = checkedArchive{}\n"),
		"new in another file":              plant("cli/planted.go", "", "package cli\n\nvar planted = new(checkedArchive)\n"),
		"a field written in another file":  plant("cli/planted.go", "", "package cli\n\nfunc planted(a *checkedArchive, b []byte) {\n\ta.checkedBytes = b\n}\n"),
		"a literal in another function of chartverify.go": plant(chartVerifyFile,
			"func sha256Text(data []byte) string {", "func planted(b []byte) checkedArchive { return checkedArchive{checkedBytes: b} }\n\nfunc sha256Text(data []byte) string {"),
		"a second content parameter on unpackChart": plant("cli/unpack.go",
			"func (d *deploymentDir) unpackChart(archive checkedArchive, chart string)", "func (d *deploymentDir) unpackChart(archive checkedArchive, chart string, data []byte)"),
		"bytes in place of the checked archive": plant("cli/unpack.go",
			"func (d *deploymentDir) unpackInto(archive checkedArchive, chart string)", "func (d *deploymentDir) unpackInto(archive []byte, chart string)"),
	} {
		found, err := checkArchiveGuard(sources)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(found) == 0 {
			t.Errorf("%s: the guard passed", name)
		}
	}
}
