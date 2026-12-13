package cli

// The secret guard: it reads every Go source file of the module that is not a
// test file and reports where a secret could be opened, read from the
// environment, made, written into a command or logged around the masked
// logger. The marker table (markers_test.go) says where the secrets arrived.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
)

// secretFile is the file of the type and its rules.
const secretFile = "cli/secret.go"

// secretDoors are the functions that hand a secret's text on, and the files
// that may call each. The file of the type may call any of them.
var secretDoors = map[string][]string{
	"secretReader":        {runnerFile},
	"secretEnvEntry":      {runnerFile},
	"AWSCredentials":      {"cli/backup.go", "controller/aws.go"},
	"plainSecretManifest": {"cli/watcher.go", "cli/cli.go"},
}

// secretVariableNames are read through secretFromEnv only.
var secretVariableNames = map[string]bool{
	"REARM_APIKEYID":        true,
	"REARM_APIKEY":          true,
	"REARM_API_ID":          true,
	"REARM_API_KEY":         true,
	"ENCRYPTION_PASSWORD":   true,
	"AWS_SECRET_ACCESS_KEY": true,
	"AWS_SESSION_TOKEN":     true,
}

// forbiddenTextPrefixes are the starts of a text written in the code that
// would put a secret on an argument list.
var forbiddenTextPrefixes = []string{"--password", "--from-literal", "pass:"}

// allowedPasswordText is the one text beginning with --password that is
// allowed: the secret comes by the standard input.
const allowedPasswordText = "--password-stdin"

// zapLoggerMakers are zap's constructors of a logger.
var zapLoggerMakers = map[string]bool{"New": true, "NewProduction": true, "NewDevelopment": true, "NewExample": true}

// markerTableRule is the rule of the marker table: a statement that builds a
// command and has no row.
const markerTableRule = "marker table"

// guardFinding is a violation with the function it stands in, which a staged
// exemption names.
type guardFinding struct {
	violation
	function string
}

// stagedExemption excuses what a rule reports in one function of one file,
// in exactly the given number of places.
type stagedExemption struct {
	rule     string
	file     string
	function string
	what     string
	places   int
}

// stagedExemptions are what the guard and the marker table excuse in the
// backup until its own change, which removes every entry with the code it
// excuses.
var stagedExemptions = []stagedExemption{
	{rule: "K3b", file: "cli/backup.go", function: "initBackupConfig", what: "reads ENCRYPTION_PASSWORD", places: 1},
	{rule: "K3b", file: "cli/backup.go", function: "initBackupConfig", what: "reads AWS_SECRET_ACCESS_KEY", places: 1},
	{rule: "K5", file: "cli/backup.go", function: "runBackup", what: "a text that begins with pass:", places: 1},
	{rule: markerTableRule, file: "cli/backup.go", function: "runBackup", what: "a statement that builds a command and has no row", places: 2},
}

// applyExemptions drops the findings an entry of the list excuses, and
// reports each entry of the given rules that matched another number of
// places than it says.
func applyExemptions(found []guardFinding, list []stagedExemption, rules func(string) bool) []violation {
	matched := make([]int, len(list))
	var out []violation
	for _, f := range found {
		excused := false
		for i, e := range list {
			if e.rule == f.rule && e.file == f.file && e.function == f.function && e.what == f.what {
				matched[i]++
				excused = true
				break
			}
		}
		if !excused {
			out = append(out, f.violation)
		}
	}
	for i, e := range list {
		if rules(e.rule) && matched[i] != e.places {
			out = append(out, violation{rule: "exemption", file: e.file, what: fmt.Sprintf("the entry %s %s %q matches %d places, not %d", e.rule, e.function, e.what, matched[i], e.places)})
		}
	}
	return out
}

func isGuardRule(rule string) bool { return rule != markerTableRule }

// eachTopLevel visits each top-level declaration with the name a finding in
// it carries: the function's, or the variable's (a variable may hold a
// function).
func eachTopLevel(f *ast.File, visit func(name string, n ast.Node)) {
	for _, d := range f.Decls {
		switch x := d.(type) {
		case *ast.FuncDecl:
			visit(x.Name.Name, x)
		case *ast.GenDecl:
			for _, spec := range x.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					visit("", spec)
					continue
				}
				name := ""
				if len(vs.Names) == 1 {
					name = vs.Names[0].Name
				}
				visit(name, vs)
			}
		}
	}
}

// isSecretType is the type Secret, named alone or through a package.
func isSecretType(e ast.Expr) bool {
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		return x.Name == "Secret"
	case *ast.SelectorExpr:
		return x.Sel.Name == "Secret"
	}
	return false
}

// checkSecretGuard reports every finding of the rules K1 to K6 in the given
// sources, keyed by their path relative to the module root.
func checkSecretGuard(sources map[string][]byte) ([]guardFinding, error) {
	var found []guardFinding
	for name, src := range sources {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		imports := map[string]string{}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			local := path.Base(p)
			if imp.Name != nil {
				local = imp.Name.Name
			}
			imports[local] = p
		}
		inAgent := strings.HasPrefix(name, "cli/") || strings.HasPrefix(name, "controller/")
		importsZap := false
		for _, p := range imports {
			if p == "go.uber.org/zap" {
				importsZap = true
			}
		}
		eachTopLevel(f, func(function string, top ast.Node) {
			add := func(rule string, pos token.Pos, what string) {
				found = append(found, guardFinding{
					violation: violation{rule: rule, file: name, line: fset.Position(pos).Line, what: what},
					function:  function,
				})
			}
			ast.Inspect(top, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.SelectorExpr:
					if x.Sel.Name == "reveal" && name != secretFile {
						add("K1", x.Pos(), "uses reveal")
					}
				case *ast.CompositeLit:
					if x.Type != nil && isSecretType(x.Type) && name != secretFile {
						add("K4", x.Pos(), "makes a Secret as a literal")
					}
				case *ast.BasicLit:
					if x.Kind != token.STRING {
						return true
					}
					v, err := strconv.Unquote(x.Value)
					if err != nil || v == allowedPasswordText {
						return true
					}
					for _, prefix := range forbiddenTextPrefixes {
						if strings.HasPrefix(v, prefix) {
							add("K5", x.Pos(), "a text that begins with "+prefix)
						}
					}
				case *ast.CallExpr:
					fun := ast.Unparen(x.Fun)
					if isSecretType(fun) && len(x.Args) == 1 && name != secretFile {
						add("K4", x.Pos(), "makes a Secret by a conversion")
					}
					var called string
					var pkg string
					switch fn := fun.(type) {
					case *ast.Ident:
						called = fn.Name
					case *ast.SelectorExpr:
						called = fn.Sel.Name
						if id, ok := fn.X.(*ast.Ident); ok {
							pkg = imports[id.Name]
						}
						if called == "Build" && importsZap && inAgent && name != secretFile {
							add("K6", x.Pos(), "builds a logger with zap")
						}
					}
					if files, ok := secretDoors[called]; ok && name != secretFile {
						allowed := false
						for _, file := range files {
							allowed = allowed || file == name
						}
						if !allowed {
							add("K2", x.Pos(), "calls "+called)
						}
					}
					switch {
					case pkg == "go.uber.org/zap" && zapLoggerMakers[called] && inAgent && name != secretFile:
						add("K6", x.Pos(), "builds a logger with zap")
					case pkg == "os" && (called == "Getenv" || called == "LookupEnv") && len(x.Args) == 1:
						lit, ok := ast.Unparen(x.Args[0]).(*ast.BasicLit)
						if !ok || lit.Kind != token.STRING {
							if name != secretFile || function != "secretFromEnv" {
								add("K3a", x.Pos(), "reads a variable whose name is not written in the code")
							}
							return true
						}
						if v, _ := strconv.Unquote(lit.Value); secretVariableNames[v] {
							add("K3b", x.Pos(), "reads "+v)
						}
					case pkg == "os" && called == "Environ" && name != runnerFile:
						add("K3c", x.Pos(), "reads the whole environment")
					case pkg == "os" && (called == "Setenv" || called == "Unsetenv" || called == "Clearenv"):
						add("K3d", x.Pos(), "changes the environment")
					}
				}
				return true
			})
		})
	}
	return found, nil
}

func secretGuardViolations(t *testing.T, sources map[string][]byte, list []stagedExemption) []violation {
	t.Helper()
	found, err := checkSecretGuard(sources)
	if err != nil {
		t.Fatal(err)
	}
	return applyExemptions(found, list, isGuardRule)
}

func TestNoSecretIsOpenedReadOrLoggedOutsideItsPlaces(t *testing.T) {
	if found := secretGuardViolations(t, moduleSources(t), stagedExemptions); len(found) > 0 {
		t.Fatalf("a secret is opened, read, made or logged outside its places:\n%v", found)
	}
}

// plantedIn is the module's sources with one file replaced; a file that is
// not there is added.
func plantedIn(t *testing.T, file, src string) map[string][]byte {
	t.Helper()
	sources := map[string][]byte{}
	for k, v := range moduleSources(t) {
		sources[k] = v
	}
	sources[file] = []byte(src)
	return sources
}

func guardRulesAt(found []violation) []string {
	var out []string
	for _, v := range found {
		out = append(out, v.rule+" "+v.file)
	}
	return out
}

func TestTheSecretGuardReportsEachPlantedSource(t *testing.T) {
	cases := []struct {
		file, src, want string
	}{
		{"cli/helm.go", `package cli
import "fmt"
func f(s Secret) string { return fmt.Sprint(s.reveal()) }`, "K1 cli/helm.go"},
		{"cli/argo.go", `package cli
func f() { plainSecretManifest(secretMeta{}, nil, nil) }`, "K2 cli/argo.go"},
		{"cli/helm.go", `package cli
func f(s Secret) { secretReader(s) }`, "K2 cli/helm.go"},
		{"cli/helm.go", `package cli
import "os"
func f(name string) string { return os.Getenv(name) }`, "K3a cli/helm.go"},
		{"cli/watcher.go", `package cli
import "os"
func f() string { return os.Getenv("REARM_APIKEY") }`, "K3b cli/watcher.go"},
		{"cli/helm.go", `package cli
import "os"
func f() string { return os.Getenv("ENCRYPTION_PASSWORD") }`, "K3b cli/helm.go"},
		{"cli/helm.go", `package cli
import "os"
func f() { _, _ = os.LookupEnv("AWS_SESSION_TOKEN") }`, "K3b cli/helm.go"},
		{"cli/helm.go", `package cli
import "os"
func f() []string { return os.Environ() }`, "K3c cli/helm.go"},
		{"cli/helm.go", `package cli
import "os"
func f() { os.Setenv("X", "y") }`, "K3d cli/helm.go"},
		{"cli/helm.go", `package cli
func f() Secret { return Secret{} }`, "K4 cli/helm.go"},
		{"controller/aws.go", `package controller
import "github.com/relizaio/rearm-cd/cli"
func f() cli.Secret { return cli.Secret{} }`, "K4 controller/aws.go"},
		{"cli/helm.go", `package cli
type other struct{ v *secretText }
func f(o other) Secret { return Secret(o) }`, "K4 cli/helm.go"},
		{"cli/watcher.go", `package cli
func f() { newCommand(KubectlApp, "create", "secret", "--from-literal") }`, "K5 cli/watcher.go"},
		{"cli/helm.go", `package cli
func f(v string) { newCommand(OpensslApp, "enc").plain("pass:" + v) }`, "K5 cli/helm.go"},
		{"cli/helm.go", `package cli
func f(v string) { newCommand(HelmApp, "registry", "login").opt("--password", v) }`, "K5 cli/helm.go"},
		{"controller/controller.go", `package controller
import "go.uber.org/zap"
func f() { zap.NewProductionConfig().Build() }`, "K6 controller/controller.go"},
		{"cli/helm.go", `package cli
import "go.uber.org/zap"
func f() { zap.New(nil) }`, "K6 cli/helm.go"},
	}
	for _, c := range cases {
		got := guardRulesAt(secretGuardViolations(t, plantedIn(t, c.file, c.src), stagedExemptions))
		if !reflect.DeepEqual(got, []string{c.want}) {
			t.Fatalf("%s\n got: %v\nwant: %s", c.src, got, c.want)
		}
	}
	allowed := plantedIn(t, "cli/helm.go", `package cli
func f(s Secret) { newCommand(HelmApp, "registry", "login").words("--password-stdin").secretInput(s, "x") }`)
	if got := secretGuardViolations(t, allowed, stagedExemptions); len(got) > 0 {
		t.Fatalf("--password-stdin was reported: %v", got)
	}
	if found, _ := checkSecretGuard(map[string][]byte{secretFile: moduleSources(t)[secretFile]}); len(found) > 0 {
		t.Fatalf("the type's own file was reported: %v", found)
	}
}

// The credentials type holds its password as a Secret, and the AWS door
// gives back exactly the pair.
func TestTheCredentialTypesHoldSecrets(t *testing.T) {
	field, ok := reflect.TypeOf(RegistryCredentials{}).FieldByName("Password")
	if !ok || field.Type != reflect.TypeOf(Secret{}) {
		t.Fatalf("the password has the type %v", field.Type)
	}
	provider := AWSCredentials("MARKER-05", NewSecret("MARKER-06"))
	var _ aws.CredentialsProvider = provider
	creds, err := provider.Retrieve(t.Context())
	if err != nil || creds.AccessKeyID != "MARKER-05" || creds.SecretAccessKey != "MARKER-06" || creds.SessionToken != "" {
		t.Fatalf("%v %v", err, creds.AccessKeyID)
	}
}

func TestTheStagedExemptionsExcuseOnlyWhatTheyName(t *testing.T) {
	want := []stagedExemption{
		{rule: "K3b", file: "cli/backup.go", function: "initBackupConfig", what: "reads ENCRYPTION_PASSWORD", places: 1},
		{rule: "K3b", file: "cli/backup.go", function: "initBackupConfig", what: "reads AWS_SECRET_ACCESS_KEY", places: 1},
		{rule: "K5", file: "cli/backup.go", function: "runBackup", what: "a text that begins with pass:", places: 1},
		{rule: markerTableRule, file: "cli/backup.go", function: "runBackup", what: "a statement that builds a command and has no row", places: 2},
	}
	if !reflect.DeepEqual(stagedExemptions, want) {
		t.Fatalf("the list changed: %v", stagedExemptions)
	}

	backup := string(moduleSources(t)["cli/backup.go"])
	edit := func(t *testing.T, old, new string) map[string][]byte {
		t.Helper()
		if strings.Count(backup, old) != 1 {
			t.Fatalf("the text %q is not in cli/backup.go once", old)
		}
		return plantedIn(t, "cli/backup.go", strings.Replace(backup, old, new, 1))
	}
	const passText = `plain("pass:" + backupConfig.EncryptionPassword)`
	const cleanupStart = "func cleanup(files ...string) {"
	cases := []struct {
		name    string
		sources map[string][]byte
		want    []string
	}{
		{"pass: in another function", edit(t, cleanupStart, cleanupStart+"\n\t_ = \"pass:x\""), []string{"K5 cli/backup.go"}},
		{"a second pass: in runBackup", edit(t, passText, passText+`.plain("pass:" + backupConfig.EncryptionPassword)`), []string{"exemption cli/backup.go"}},
		{"runBackup without pass:", edit(t, passText, `plain(backupConfig.EncryptionPassword)`), []string{"exemption cli/backup.go"}},
		{"the password read in runBackup", edit(t, "func runBackup() {", "func runBackup() {\n\t_ = os.Getenv(\"ENCRYPTION_PASSWORD\")"), []string{"K3b cli/backup.go"}},
	}
	for _, c := range cases {
		if got := guardRulesAt(secretGuardViolations(t, c.sources, stagedExemptions)); !reflect.DeepEqual(got, c.want) {
			t.Fatalf("%s\n got: %v\nwant: %v", c.name, got, c.want)
		}
	}

	third := edit(t, "func runBackup() {", "func runBackup() {\n\trun(newCommand(TarApp, \"--version\").build())")
	if got := guardRulesAt(markerTableViolations(t, third, stagedExemptions)); !reflect.DeepEqual(got, []string{"exemption cli/backup.go"}) {
		t.Fatalf("a third statement in runBackup: %v", got)
	}

	helmEntry := []stagedExemption{{rule: "K3b", file: "cli/helm.go", function: "f", what: "reads REARM_APIKEY", places: 1}}
	planted := plantedIn(t, "cli/helm.go", `package cli
import "os"
func f() string { return os.Getenv("REARM_APIKEY") }
func g() string { return os.Getenv("REARM_APIKEY") }
func h() string { return os.Getenv("REARM_API_KEY") }`)
	found, err := checkSecretGuard(planted)
	if err != nil {
		t.Fatal(err)
	}
	var helmOnly []guardFinding
	for _, f := range found {
		if f.file == "cli/helm.go" {
			helmOnly = append(helmOnly, f)
		}
	}
	got := applyExemptions(helmOnly, helmEntry, isGuardRule)
	if len(got) != 2 || got[0].what != "reads REARM_APIKEY" || got[1].what != "reads REARM_API_KEY" {
		t.Fatalf("the planted entry excused more or less than it names: %v", got)
	}
}
