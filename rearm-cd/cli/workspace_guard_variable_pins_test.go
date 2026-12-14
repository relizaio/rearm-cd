/*
The MIT License (MIT)

Copyright (c) 2022-2023 Reliza Incorporated (Reliza (tm), https://reliza.io)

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
	"strings"
	"testing"
)

// variableName is the name of a declaration of one package-level variable, or
// the empty string for any other declaration.
func variableName(decl ast.Decl) string {
	gen, ok := decl.(*ast.GenDecl)
	if !ok || gen.Tok != token.VAR || len(gen.Specs) != 1 {
		return ""
	}
	spec := gen.Specs[0].(*ast.ValueSpec)
	if len(spec.Names) != 1 {
		return ""
	}
	return spec.Names[0].Name
}

// An exempt variable exempts itself in its own file and nothing else, and each
// entry of the list names a variable that exists.
func TestAnExemptVariableExemptsItselfInItsOwnFileOnly(t *testing.T) {
	sources := moduleSources(t)
	// os.Remove is a file call for the plain guard and for the strict one.
	for guard, check := range map[string]func(map[string][]byte) ([]violation, error){"plain": checkFileCalls, "strict": strictFileCalls} {
		for key := range elsewhereVariables {
			file, name, _ := strings.Cut(key, ":")
			planted := func(in, as string) []violation {
				src := "package cli\nimport \"os\"\nvar " + as + " = func() { os.Remove(\"x\") }"
				found, err := check(map[string][]byte{in: []byte(src)})
				if err != nil {
					t.Fatal(err)
				}
				return found
			}
			if found := planted(file, name); len(found) != 0 {
				t.Errorf("%s: %s is not exempt: %v", guard, key, found)
			}
			if found := planted(file, name+"Again"); len(found) != 1 {
				t.Errorf("%s: a variable beside %s is exempt: %v", guard, key, found)
			}
			if found := planted("cli/planted.go", name); len(found) != 1 {
				t.Errorf("%s: the variable name %s is exempt in another file: %v", guard, name, found)
			}
		}
	}

	for key := range elsewhereVariables {
		file, name, _ := strings.Cut(key, ":")
		f, err := parser.ParseFile(token.NewFileSet(), file, sources[file], parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		exists := false
		for _, decl := range f.Decls {
			exists = exists || variableName(decl) == name
		}
		if !exists {
			t.Errorf("%s: no such variable", key)
		}
	}
}
