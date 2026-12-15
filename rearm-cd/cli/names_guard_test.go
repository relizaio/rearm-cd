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

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

// namesFile is the one file that may make a checked value.
const namesFile = "cli/names.go"

// typeRuleFile is the one file that may make an integration type.
const typeRuleFile = "cli/typerule.go"

// cliImportPath is the import path of this package, for the other packages.
const cliImportPath = "github.com/relizaio/rearm-cd/cli"

var checkedTypes = map[string]bool{
	"Namespace": true, "ProductName": true, "DeploymentName": true, "ChartAddress": true, "ChartPart": true,
	"Version": true, "Digest": true, "Digests": true, "ValuesFiles": true, "AppVersion": true,
}

// integrationTypeName is the type of the integration type, made only in
// cli/typerule.go.
const integrationTypeName = "IntegrationType"

// madeIn is the one file that may make a value of a guarded type.
func madeIn(typeName string) string {
	if typeName == integrationTypeName {
		return typeRuleFile
	}
	return namesFile
}

// checkNamesGuard reports every place that makes a checked value outside
// cli/names.go, or an integration type outside cli/typerule.go, by a composite
// literal, a conversion, a declaration of that type with a value, or a text
// literal given to a field IntegrationType (N1), and every field of
// RearmDeployment whose type is neither a checked one nor the integration type
// (N2).
func checkNamesGuard(sources map[string][]byte) ([]violation, error) {
	var found []violation
	for name, src := range sources {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		add := func(rule string, pos token.Pos, what string) {
			found = append(found, violation{rule: rule, file: name, line: fset.Position(pos).Line, what: what})
		}
		inCli := f.Name.Name == "cli"
		cliNames := map[string]bool{}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if p != cliImportPath {
				continue
			}
			local := "cli"
			if imp.Name != nil {
				local = imp.Name.Name
			}
			cliNames[local] = true
		}
		guarded := func(typeName string) bool {
			return checkedTypes[typeName] || typeName == integrationTypeName
		}
		// guardedType says whether an expression names a guarded type.
		guardedType := func(e ast.Expr) (string, bool) {
			switch x := ast.Unparen(e).(type) {
			case *ast.Ident:
				return x.Name, inCli && guarded(x.Name)
			case *ast.SelectorExpr:
				if pkg, ok := x.X.(*ast.Ident); ok && cliNames[pkg.Name] && guarded(x.Sel.Name) {
					return x.Sel.Name, true
				}
			}
			return "", false
		}
		outside := func(typeName string) bool { return name != madeIn(typeName) }
		// textToIntegrationType says whether a field IntegrationType is given a
		// text literal, which Go turns into the type without a conversion.
		textToIntegrationType := func(field ast.Expr, value ast.Expr) bool {
			lit, ok := ast.Unparen(value).(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return false
			}
			switch x := ast.Unparen(field).(type) {
			case *ast.Ident:
				return x.Name == integrationTypeName
			case *ast.SelectorExpr:
				return x.Sel.Name == integrationTypeName
			}
			return false
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CompositeLit:
				if t, ok := guardedType(x.Type); ok && outside(t) {
					add("N1", x.Pos(), "a literal of "+t)
				}
			case *ast.CallExpr:
				if t, ok := guardedType(x.Fun); ok && len(x.Args) == 1 && outside(t) {
					add("N1", x.Pos(), "a conversion to "+t)
				}
			case *ast.ValueSpec:
				if t, ok := guardedType(x.Type); ok && t == integrationTypeName && len(x.Values) > 0 && outside(t) {
					add("N1", x.Pos(), "a declaration of "+t)
				}
			case *ast.KeyValueExpr:
				if textToIntegrationType(x.Key, x.Value) && outside(integrationTypeName) {
					add("N1", x.Pos(), "a text given to "+integrationTypeName)
				}
			case *ast.AssignStmt:
				for i, lhs := range x.Lhs {
					if i < len(x.Rhs) && textToIntegrationType(lhs, x.Rhs[i]) && outside(integrationTypeName) {
						add("N1", x.Pos(), "a text given to "+integrationTypeName)
					}
				}
			case *ast.TypeSpec:
				st, ok := x.Type.(*ast.StructType)
				if !inCli || x.Name.Name != "RearmDeployment" || !ok {
					return true
				}
				for _, field := range st.Fields.List {
					for _, id := range field.Names {
						if t, ok := field.Type.(*ast.Ident); !ok || !guarded(t.Name) {
							add("N2", id.Pos(), "the field "+id.Name+" has no checked type")
						}
					}
				}
			}
			return true
		})
	}
	return found, nil
}

func TestCheckedValuesAreMadeInOneFileOnly(t *testing.T) {
	found, err := checkNamesGuard(moduleSources(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("checked values made outside %s: %v", namesFile, found)
	}
}

func namesGuardRules(t *testing.T, sources map[string][]byte) []string {
	t.Helper()
	found, err := checkNamesGuard(sources)
	if err != nil {
		t.Fatal(err)
	}
	var rules []string
	for _, v := range found {
		rules = append(rules, v.rule+" "+v.file)
	}
	return rules
}

func TestTheNamesGuardFailsOnABypass(t *testing.T) {
	cases := []struct {
		file, src, want string
	}{
		{"cli/bad.go", `package cli
func f(s string) Namespace { return Namespace{text: s} }`, "N1 cli/bad.go"},
		{"cli/bad.go", `package cli
func f(p *ChartPart) { _ = &ChartAddress{} }`, "N1 cli/bad.go"},
		{"cli/bad.go", `package cli
type raw struct{ text string }
func f(r raw) Version { return Version(r) }`, "N1 cli/bad.go"},
		{"controller/bad.go", `package controller
import "github.com/relizaio/rearm-cd/cli"
var x = cli.DeploymentName{}`, "N1 controller/bad.go"},
		{"cli/bad.go", `package cli
type RearmDeployment struct {
	Name DeploymentName
	ArtVersion Version
	IntegrationType string
}`, "N2 cli/bad.go"},
		{"cli/bad.go", `package cli
func f(s string) IntegrationType { return IntegrationType(s) }`, "N1 cli/bad.go"},
		{"controller/bad.go", `package controller
import "github.com/relizaio/rearm-cd/cli"
func f(s string) cli.IntegrationType { return cli.IntegrationType(s) }`, "N1 controller/bad.go"},
		{"cli/bad.go", `package cli
const hold IntegrationType = "NONE"`, "N1 cli/bad.go"},
		{"cli/bad.go", `package cli
func f() RearmDeployment { return RearmDeployment{IntegrationType: "UNINSTALL"} }`, "N1 cli/bad.go"},
		{"controller/bad.go", `package controller
import "github.com/relizaio/rearm-cd/cli"
func f(rd *cli.RearmDeployment) { rd.IntegrationType = "NONE" }`, "N1 controller/bad.go"},
		{"cli/names.go", `package cli
func f(s string) IntegrationType { return IntegrationType(s) }`, "N1 cli/names.go"},
	}
	for _, c := range cases {
		got := namesGuardRules(t, map[string][]byte{c.file: []byte(c.src)})
		if len(got) != 1 || got[0] != c.want {
			t.Fatalf("%s: %v", c.src, got)
		}
	}
	// The same literal is allowed in cli/names.go, and a method call is no
	// conversion.
	if got := namesGuardRules(t, map[string][]byte{
		namesFile: []byte(`package cli
func f(s string) Namespace { return Namespace{text: s} }`),
		"controller/ok.go": []byte(`package controller
import "github.com/relizaio/rearm-cd/cli"
func g(n cli.DeploymentName) string { return n.Namespace().String() }`),
	}); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	// An integration type is made in cli/typerule.go only, and compared with
	// its constants or handed on as a value anywhere.
	if got := namesGuardRules(t, map[string][]byte{
		typeRuleFile: []byte(`package cli
const hold IntegrationType = "NONE"
func f(s string) IntegrationType { return IntegrationType(s) }`),
		"controller/ok.go": []byte(`package controller
import "github.com/relizaio/rearm-cd/cli"
func g(rd cli.RearmDeployment) bool { return rd.IntegrationType == cli.TypeUninstall }`),
		"cli/ok.go": []byte(`package cli
func h(t IntegrationType) RearmDeployment { return RearmDeployment{IntegrationType: t} }`),
	}); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}
