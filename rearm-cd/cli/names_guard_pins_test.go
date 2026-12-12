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

// Two more guards beside N1 and N2 of names_guard_test.go, for the ways round
// the checked types that those two do not see: a function in cli/names.go that
// makes a checked value and returns it without a refusal, and a field of a
// checked value written from another file. Each guard is shown to fail on a
// fixture of its own.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"testing"
)

// pinCheckedFields are the fields of the structs of the checked types in
// cli/names.go, read from the source given.
func pinCheckedFields(f *ast.File) map[string]bool {
	fields := map[string]bool{}
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, s := range gd.Specs {
			ts, ok := s.(*ast.TypeSpec)
			if !ok || !checkedTypes[ts.Name.Name] {
				continue
			}
			if st, ok := ts.Type.(*ast.StructType); ok {
				for _, fl := range st.Fields.List {
					for _, id := range fl.Names {
						fields[id.Name] = true
					}
				}
			}
		}
	}
	return fields
}

func pinMentionsChecked(fl *ast.FieldList) bool {
	if fl == nil {
		return false
	}
	found := false
	for _, f := range fl.List {
		ast.Inspect(f.Type, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && checkedTypes[id.Name] {
				found = true
			}
			return true
		})
	}
	return found
}

// pinConstructors lists the functions of the file that are no methods, have a
// checked type among their results and give no error as the last result.
func pinConstructors(name string, src []byte) ([]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || !pinMentionsChecked(fn.Type.Results) {
			continue
		}
		res := fn.Type.Results.List
		last, ok := res[len(res)-1].Type.(*ast.Ident)
		if !ok || last.Name != "error" {
			found = append(found, fn.Name.Name)
		}
	}
	sort.Strings(found)
	return found, nil
}

// pinFieldWrites lists the places in the sources, but for cli/names.go, that
// assign to, count on or take the address of a field of a checked value.
func pinFieldWrites(sources map[string][]byte) ([]string, error) {
	names, ok := sources[namesFile]
	if !ok {
		return nil, fmt.Errorf("no %s among the sources", namesFile)
	}
	nf, err := parser.ParseFile(token.NewFileSet(), namesFile, names, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	fields := pinCheckedFields(nf)
	var found []string
	for name, src := range sources {
		if name == namesFile {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		field := func(e ast.Expr) bool {
			sel, ok := ast.Unparen(e).(*ast.SelectorExpr)
			return ok && fields[sel.Sel.Name]
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				for _, l := range x.Lhs {
					if field(l) {
						found = append(found, fmt.Sprintf("%s:%d", name, fset.Position(x.Pos()).Line))
					}
				}
			case *ast.IncDecStmt:
				if field(x.X) {
					found = append(found, fmt.Sprintf("%s:%d", name, fset.Position(x.Pos()).Line))
				}
			case *ast.UnaryExpr:
				if x.Op == token.AND && field(x.X) {
					found = append(found, fmt.Sprintf("%s:%d", name, fset.Position(x.Pos()).Line))
				}
			}
			return true
		})
	}
	sort.Strings(found)
	return found, nil
}

func TestNoFunctionOfNamesGoMakesACheckedValueWithoutARefusal(t *testing.T) {
	src, ok := moduleSources(t)[namesFile]
	if !ok {
		t.Fatalf("no %s among the sources", namesFile)
	}
	found, err := pinConstructors(namesFile, src)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("functions of %s that make a checked value and cannot refuse: %v", namesFile, found)
	}
}

func TestTheConstructorGuardFailsOnAFunctionThatCannotRefuse(t *testing.T) {
	for _, c := range []struct {
		src  string
		want []string
	}{
		{`package cli
func MakeNamespace(s string) Namespace { return Namespace{text: s} }`, []string{"MakeNamespace"}},
		{`package cli
func makeVersion(s string) (Version, bool) { return Version{text: s}, true }`, []string{"makeVersion"}},
		{`package cli
func many(s string) []ChartPart { return nil }`, []string{"many"}},
		{`package cli
func ParseNamespace(s string) (Namespace, error) { return Namespace{text: s}, nil }
func (d DeploymentName) Namespace() Namespace { return Namespace{text: d.ns} }
func helper(s string) string { return s }`, nil},
	} {
		got, err := pinConstructors("cli/x.go", []byte(c.src))
		if err != nil || fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: %v %v", c.src, got, err)
		}
	}
}

func TestNoFileButNamesGoWritesAFieldOfACheckedValue(t *testing.T) {
	found, err := pinFieldWrites(moduleSources(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("fields of checked values written outside %s: %v", namesFile, found)
	}
}

func TestTheFieldGuardFailsOnAWriteFromAnotherFile(t *testing.T) {
	names := []byte(`package cli
type Namespace struct{ text string }
type DeploymentName struct{ text, ns string }
type Digest struct{ algorithm, hex string }
type other struct{ note string }`)
	for _, c := range []struct {
		src  string
		want string
	}{
		{"package cli\nfunc f(n *Namespace) { n.text = \"x\" }", "[cli/x.go:2]"},
		{"package cli\nfunc f(d *DeploymentName) { d.ns += \"x\" }", "[cli/x.go:2]"},
		{"package cli\nfunc f(d *Digest) { d.hex, d.algorithm = \"a\", \"b\" }", "[cli/x.go:2 cli/x.go:2]"},
		{"package cli\nfunc f(d *Digest) *string { return &d.hex }", "[cli/x.go:2]"},
		{"package cli\nfunc f(n *Namespace) { (n).text = \"x\" }", "[cli/x.go:2]"},
		{"package cli\nfunc f(o *other, d Digest) string { o.note = \"x\"; return d.hex }", "[]"},
	} {
		got, err := pinFieldWrites(map[string][]byte{namesFile: names, "cli/x.go": []byte(c.src)})
		if err != nil || fmt.Sprint(got) != c.want {
			t.Errorf("%s: %v %v", c.src, got, err)
		}
	}
	if got, err := pinFieldWrites(map[string][]byte{"cli/x.go": []byte("package cli")}); err == nil {
		t.Errorf("without %s: %v", namesFile, got)
	}
}
