package cli

// More rules for the secret guard, in a file of their own: a door that is
// held as a value instead of called, the environment read as a value, a Secret
// made with its type left out, the text holder touched, a write beside the
// masked logger, a command made without the builder, and the set of functions
// of secret.go that open a text. The rules read the module the same way
// secret_guard_test.go does, and each is shown on a planted source.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// valueReaders are the functions of os and syscall that read the environment
// by a text given at run time or whole.
var valueReaders = map[string]map[string]bool{
	"os":      {"Environ": true, "Getenv": true, "LookupEnv": true, "ExpandEnv": true, "Expand": true},
	"syscall": {"Environ": true, "Getenv": true},
}

func importsOf(f *ast.File) map[string]string {
	imports := map[string]string{}
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		local := path.Base(p)
		if imp.Name != nil {
			local = imp.Name.Name
		}
		imports[local] = p
	}
	return imports
}

func elidedSecretLiteral(elt ast.Expr) bool {
	if kv, ok := elt.(*ast.KeyValueExpr); ok {
		elt = kv.Value
	}
	lit, ok := elt.(*ast.CompositeLit)
	return ok && lit.Type == nil
}

func secretElement(e ast.Expr) bool {
	if star, ok := ast.Unparen(e).(*ast.StarExpr); ok {
		e = star.X
	}
	return isSecretType(e)
}

// checkMoreGuard reports the findings of the rules of this file.
func checkMoreGuard(sources map[string][]byte) ([]violation, error) {
	var found []violation
	for name, src := range sources {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		imports := importsOf(f)
		inAgent := strings.HasPrefix(name, "cli/") || strings.HasPrefix(name, "controller/")
		add := func(rule string, pos token.Pos, what string) {
			found = append(found, violation{rule: rule, file: name, line: fset.Position(pos).Line, what: what})
		}
		called := map[ast.Node]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				fun := ast.Unparen(c.Fun)
				called[fun] = true
				if sel, ok := fun.(*ast.SelectorExpr); ok {
					called[sel.Sel] = true
				}
			}
			return true
		})
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				called[x.Name] = true
			case *ast.Ident:
				if _, door := secretDoors[x.Name]; door && !called[x] && name != secretFile {
					add("K2v", x.Pos(), "holds "+x.Name+" as a value")
				}
				if (x.Name == "secretText" || x.Name == "holding") && name != secretFile {
					add("K4h", x.Pos(), "touches the text holder")
				}
				if (x.Name == "execCommand" || x.Name == "startProgram") && name != runnerFile {
					add("K8", x.Pos(), "runs a command outside the runner")
				}
				if (x.Name == "print" || x.Name == "println") && called[x] && inAgent {
					add("K7", x.Pos(), "writes beside the masked logger")
				}
			case *ast.SelectorExpr:
				id, ok := x.X.(*ast.Ident)
				if !ok {
					return true
				}
				pkg := imports[id.Name]
				if names, ok := valueReaders[pkg]; ok && names[x.Sel.Name] && name != runnerFile && (!called[x] || pkg == "syscall") {
					add("K3v", x.Pos(), "reads the environment outside the places for it: "+id.Name+"."+x.Sel.Name)
				}
				if pkg == "os" && (x.Sel.Name == "ExpandEnv" || x.Sel.Name == "Expand") {
					add("K3x", x.Pos(), "expands variables of the environment")
				}
				if x.Sel.Name == "v" && name != secretFile {
					add("K4h", x.Pos(), "touches the text holder")
				}
				if inAgent && name != secretFile && ((pkg == "os" && (x.Sel.Name == "Stderr" || x.Sel.Name == "Stdout")) ||
					pkg == "log" || (pkg == "fmt" && strings.HasPrefix(x.Sel.Name, "Print"))) {
					add("K7", x.Pos(), "writes beside the masked logger")
				}
			case *ast.CompositeLit:
				switch t := x.Type.(type) {
				case *ast.ArrayType:
					if secretElement(t.Elt) {
						for _, e := range x.Elts {
							if elidedSecretLiteral(e) {
								add("K4e", e.Pos(), "makes a Secret with its type left out")
							}
						}
					}
				case *ast.MapType:
					if secretElement(t.Value) {
						for _, e := range x.Elts {
							if elidedSecretLiteral(e) {
								add("K4e", e.Pos(), "makes a Secret with its type left out")
							}
						}
					}
				case *ast.Ident:
					if (t.Name == "command" || t.Name == "commandBuilder") && name != runnerFile {
						add("K8", x.Pos(), "makes a "+t.Name+" without the builder")
					}
				}
			}
			return true
		})
	}
	return found, nil
}

func moreGuardAt(t *testing.T, sources map[string][]byte) []string {
	t.Helper()
	found, err := checkMoreGuard(sources)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, v := range found {
		out = append(out, v.rule+" "+v.file)
	}
	sort.Strings(out)
	return out
}

func TestTheModuleHoldsNoDoorAsAValueNoEnvironmentValueNoElidedSecretNoSideWrite(t *testing.T) {
	// The only writer beside the logger that exists is the sink's table of
	// outputs, in secret.go, which the rule skips.
	found, err := checkMoreGuard(moduleSources(t))
	if err != nil {
		t.Fatal(err)
	}
	left := found
	if len(left) > 0 {
		t.Fatalf("%v", left)
	}
}

func TestTheMoreGuardReportsEachPlantedSource(t *testing.T) {
	cases := []struct{ file, src, want string }{
		{"cli/helm.go", "package cli\nfunc f(s Secret) { g := secretReader; g(s) }", "K2v cli/helm.go"},
		{"cli/helm.go", "package cli\nfunc f(s Secret) string { g := secretEnvEntry; return g(\"X\", s) }", "K2v cli/helm.go"},
		{"cli/cli.go", "package cli\nvar h = plainSecretManifest", "K2v cli/cli.go"},
		{"controller/aws.go", "package controller\nimport \"github.com/relizaio/rearm-cd/cli\"\nvar h = cli.AWSCredentials", "K2v controller/aws.go"},
		{"cli/helm.go", "package cli\nimport \"os\"\nfunc f() func() []string { return os.Environ }", "K3v cli/helm.go"},
		{"cli/helm.go", "package cli\nimport \"os\"\nfunc f(s string) string { return os.Expand(s, os.Getenv) }", "K3v cli/helm.go,K3x cli/helm.go"},
		{"cli/helm.go", "package cli\nimport \"os\"\nfunc f() string { return os.ExpandEnv(\"${REARM_APIKEY}\") }", "K3x cli/helm.go"},
		{"cli/helm.go", "package cli\nimport \"syscall\"\nfunc f() []string { return syscall.Environ() }", "K3v cli/helm.go"},
		{"cli/helm.go", "package cli\nimport \"syscall\"\nfunc f() func() []string { return syscall.Environ }", "K3v cli/helm.go"},
		{"cli/helm.go", "package cli\nfunc f() []Secret { return []Secret{{}} }", "K4e cli/helm.go"},
		{"cli/helm.go", "package cli\nfunc f() map[string]Secret { return map[string]Secret{\"a\": {}} }", "K4e cli/helm.go"},
		{"cli/helm.go", "package cli\nfunc f() []*Secret { return []*Secret{{}} }", "K4e cli/helm.go"},
		{"controller/aws.go", "package controller\nimport \"github.com/relizaio/rearm-cd/cli\"\nfunc f() []cli.Secret { return []cli.Secret{{}} }", "K4e controller/aws.go"},
		{"cli/helm.go", "package cli\nfunc f(s *Secret, o Secret) { s.v = o.v }", "K4h cli/helm.go,K4h cli/helm.go"},
		{"cli/helm.go", "package cli\nfunc f() *secretText { return holding(\"x\") }", "K4h cli/helm.go,K4h cli/helm.go"},
		{"cli/cli.go", "package cli\nimport \"os\"\nfunc f(s string) { os.Stderr.WriteString(s) }", "K7 cli/cli.go"},
		{"cli/cli.go", "package cli\nimport \"os\"\nfunc f() { _ = os.Stdout }", "K7 cli/cli.go"},
		{"cli/cli.go", "package cli\nimport \"fmt\"\nfunc f(s string) { fmt.Println(s) }", "K7 cli/cli.go"},
		{"cli/cli.go", "package cli\nimport (\"fmt\"; \"os\")\nfunc f(s string) { fmt.Fprintf(os.Stderr, \"%s\", s) }", "K7 cli/cli.go"},
		{"cli/cli.go", "package cli\nimport \"log\"\nfunc f(s string) { log.Print(s) }", "K7 cli/cli.go"},
		{"cli/cli.go", "package cli\nfunc f(s string) { println(s) }", "K7 cli/cli.go"},
		{"controller/controller.go", "package controller\nimport \"os\"\nfunc f(s string) { os.Stderr.WriteString(s) }", "K7 controller/controller.go"},
		{"cli/helm.go", "package cli\nfunc f() { run(command{program: HelmApp}) }", "K8 cli/helm.go"},
		{"cli/helm.go", "package cli\nfunc f() { run((&commandBuilder{program: HelmApp}).build()) }", "K8 cli/helm.go"},
		{"cli/helm.go", "package cli\nfunc f() { _, _ = execCommand(command{}) }", "K8 cli/helm.go,K8 cli/helm.go"},
		{"cli/helm.go", "package cli\nfunc f() { _, _ = startProgram(newCommand(HelmApp).build()) }", "K8 cli/helm.go"},
	}
	for _, c := range cases {
		got := strings.Join(moreGuardAt(t, plantedIn(t, c.file, c.src)), ",")
		if got != c.want {
			t.Fatalf("%s\n got: %q\nwant: %q", c.src, got, c.want)
		}
	}
	// What the rules allow: calls of the doors in their files, the sink's table
	// in secret.go, the runner's own use of its parts, a Secret literal that
	// names its type nowhere because it is the type's own file.
	for file, src := range map[string]string{
		"cli/watcher.go": "package cli\nfunc f() { plainSecretManifest(secretMeta{}, nil, nil) }",
		"cli/run.go":     "package cli\nimport \"os\"\nfunc f() []string { return os.Environ() }\nvar x = execCommand\nfunc g() command { return command{} }",
		"cli/secret.go":  "package cli\nimport \"os\"\nvar t = map[string]int{\"a\": 1}\nvar w = os.Stderr\nfunc f(s Secret) *secretText { return s.v }",
		"cli/helm.go":    "package cli\nimport \"fmt\"\nfunc f(w interface{ Write([]byte) (int, error) }) { fmt.Fprintf(w, \"x\") }",
	} {
		if got := moreGuardAt(t, plantedIn(t, file, src)); len(got) != 0 {
			t.Fatalf("%s: reported %v", file, got)
		}
	}
}

func TestTheFileOfTheTypeOpensTheTextInTheNamedFunctionsOnlyAndExportsTheNamedNames(t *testing.T) {
	src := moduleSources(t)[secretFile]
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, secretFile, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	opens := map[string]bool{}
	exported := map[string]bool{}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if fn.Name.IsExported() {
			name := fn.Name.Name
			if fn.Recv != nil {
				recv := fn.Recv.List[0].Type
				if star, ok := recv.(*ast.StarExpr); ok {
					recv = star.X
				}
				name = recv.(*ast.Ident).Name + "." + name
			}
			exported[name] = true
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "reveal" {
				opens[fn.Name.Name] = true
			}
			return true
		})
	}
	var gotOpens, gotExported []string
	for k := range opens {
		gotOpens = append(gotOpens, k)
	}
	for k := range exported {
		gotExported = append(gotExported, k)
	}
	sort.Strings(gotOpens)
	sort.Strings(gotExported)
	wantOpens := []string{"AWSCredentials", "IsEmpty", "Trimmed", "decodeClusterObject", "loginFromBase64", "plainSecretManifest", "secretEnvEntry", "secretFromBase64", "secretReader"}
	wantExported := []string{"AWSCredentials", "NewLogger", "NewSecret", "ResetPassSecrets", "Secret.Format", "Secret.GoString",
		"Secret.IsEmpty", "Secret.MarshalJSON", "Secret.MarshalText", "Secret.String", "Secret.Trimmed", "Shown", "maskedSink.Close", "maskedSink.Sync", "maskedSink.Write"}
	if !reflect.DeepEqual(gotOpens, wantOpens) {
		t.Fatalf("the functions that open a text\n got: %v\nwant: %v", gotOpens, wantOpens)
	}
	if !reflect.DeepEqual(gotExported, wantExported) {
		t.Fatalf("the exported functions\n got: %v\nwant: %v", gotExported, wantExported)
	}
}
