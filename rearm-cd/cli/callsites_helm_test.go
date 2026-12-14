package cli

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

func TestRepositorySecretFieldsAreReadByNameBehindTheDash(t *testing.T) {
	withAgentState(t)
	answers := []string{encodeBase64([]byte("user")), encodeBase64([]byte("pass"))}
	r := record(t, func(_ command, n int) (runResult, error) {
		return runResult{Stdout: answers[n%2]}, nil
	})
	golden := func(name string) []rec {
		var out []rec
		for _, f := range []string{"username", "password"} {
			out = append(out, cmdOf(KubectlApp, "get", "secret", "--output=jsonpath={.data."+f+"}", "--namespace="+goldenAgentNs, "--", name))
		}
		return out
	}
	address := uncheckedAddress(goldenChartUri)
	pa, err := ResolveHelmAuthSecret(goldenName, CredentialsCreds, address)
	if err != nil || pa.Login != "user" || pa.Password.reveal() != "pass" || pa.Url != goldenChartUri || pa.Type != "CREDS" {
		t.Fatalf("%+v %v", pa, err)
	}
	assertCommands(t, r, golden(goldenName)...)

	// The type is the caller's, whatever the Secret holds.
	if pa, err := ResolveHelmAuthSecret(goldenName, CredentialsEcr, address); err != nil || pa.Type != "ECR" {
		t.Fatalf("%+v %v", pa, err)
	}
	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		ResolveHelmAuthSecret(s, CredentialsCreds, address)
		assertCommands(t, r, golden(s)...)
	})
}

func TestManifestApplyIsOneMutatingCommand(t *testing.T) {
	withAgentState(t)
	r := record(t, nil)
	if err := KubectlApply(goldenDir + "reposecret.yaml"); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r, cmdOf(KubectlApp, "apply", "--filename="+goldenDir+"reposecret.yaml"))
	r.reset()
	DryRun = true
	if err := KubectlApply(goldenDir + "reposecret.yaml"); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r)
}

func TestOciPullLogsInThenPulls(t *testing.T) {
	withAgentState(t)
	r := record(t, nil)
	rd := goldenDeployment()
	hri := GetHelmRepoInfoFromDeployment(rd)
	pa := &RegistryCredentials{Login: "l", Password: NewSecret("p"), Type: "CREDS"}
	login := func(host, l string) rec {
		return cmdOf(HelmApp, "registry", "login", "--username="+l, "--password-stdin", "--", host)
	}
	pull := func(ver, ref string) rec {
		return cmdOf(HelmApp, "pull", "--version="+ver, "--destination="+goldenDir, "--", ref)
	}
	// The password is whole as the input of the login, and nothing else has one.
	inputIs := func(t *testing.T, password string) {
		t.Helper()
		if r.cmds[0].SecretInput != password || r.cmds[0].InputLabel != "registry password" {
			t.Fatalf("login input %q (%s)", r.cmds[0].SecretInput, r.cmds[0].InputLabel)
		}
		for _, c := range r.cmds[1:] {
			if c.SecretInput != "" || c.Stdin != nil {
				t.Fatalf("%v has an input", c)
			}
		}
	}
	if err := pullHelmChartOci(goldenDir, rd, pa, hri); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r, login("registry.example.com", "l"), pull(goldenVersion, "oci://registry.example.com/charts/shop"))
	inputIs(t, "p")

	r.reset()
	pullHelmChartOci(goldenDir, rd, &RegistryCredentials{Type: "NOCREDS"}, hri)
	assertCommands(t, r, pull(goldenVersion, "oci://registry.example.com/charts/shop"))

	r.reset()
	r.answer = func(command, int) (runResult, error) { return failWith("", "denied") }
	if err := pullHelmChartOci(goldenDir, rd, pa, hri); err == nil {
		t.Fatal("a failed login must be returned")
	}
	assertCommands(t, r, login("registry.example.com", "l"))
	r.answer = nil

	forShapes(t, func(t *testing.T, s string) {
		h := hri
		h.RegistryHost = s
		h.OciUri = s
		rdS := *rd
		rdS.ArtVersion = uncheckedVersion(s)
		r.reset()
		pullHelmChartOci(goldenDir, &rdS, &RegistryCredentials{Login: s, Password: NewSecret(s), Type: "CREDS"}, h)
		assertCommands(t, r, login(s, s), pull(s, s))
		inputIs(t, s)
	})
}

func TestClassicPullAddsUpdatesAndPulls(t *testing.T) {
	withAgentState(t)
	r := record(t, nil)
	rd := goldenDeployment()
	hri := GetHelmRepoInfoFromDeployment(rd)
	pa := &RegistryCredentials{Login: "l", Password: NewSecret("p"), Type: "CREDS"}
	repoUri := "https://registry.example.com/charts"
	golden := func(chart, uri, ver string, creds bool) []rec {
		add := []string{"repo", "add", "--force-update"}
		if creds {
			add = append(add, "--username=l", "--password-stdin")
		}
		add = append(add, "--", chart, uri)
		return []rec{
			cmdOf(HelmApp, add...),
			cmdOf(HelmApp, "repo", "update", "--", chart),
			cmdOf(HelmApp, "pull", "--version="+ver, "--destination="+goldenDir, "--", chart+"/"+chart),
		}
	}
	// With credentials the password is whole as the input of repo add, and
	// nothing else has one.
	inputIs := func(t *testing.T, password string) {
		t.Helper()
		for i, c := range r.cmds {
			want := ""
			if i == 0 {
				want = password
			}
			if c.SecretInput != want || c.Stdin != nil {
				t.Fatalf("%v has the input %q", c, c.SecretInput)
			}
		}
	}
	pullHelmChartClassic(goldenDir, rd, pa, hri)
	assertCommands(t, r, golden(goldenChart, repoUri, goldenVersion, true)...)
	inputIs(t, "p")
	r.reset()
	pullHelmChartClassic(goldenDir, rd, &RegistryCredentials{Type: "NOCREDS"}, hri)
	assertCommands(t, r, golden(goldenChart, repoUri, goldenVersion, false)...)
	inputIs(t, "")

	r.reset()
	r.answer = func(c command, _ int) (runResult, error) {
		if c.args[1] == "update" {
			return failWith("", "index unreachable")
		}
		return runResult{}, nil
	}
	if err := pullHelmChartClassic(goldenDir, rd, pa, hri); err != nil {
		t.Fatalf("a failed update must not fail the pull: %v", err)
	}
	assertCommands(t, r, golden(goldenChart, repoUri, goldenVersion, true)...)
	r.answer = nil

	forShapes(t, func(t *testing.T, s string) {
		h := hri
		h.ChartName = s
		h.RepoUri = "https://" + s
		rdS := *rd
		rdS.ArtVersion = uncheckedVersion(s)
		r.reset()
		pullHelmChartClassic(goldenDir, &rdS, &RegistryCredentials{Login: "l", Password: NewSecret(s), Type: "CREDS"}, h)
		assertCommands(t, r, golden(s, "https://"+s, s, true)...)
		inputIs(t, s)
	})
}

// The adapted T-3638: nothing is removed before the pull, the destination is
// the one below the download directory, the store step follows, and there is
// no tar command.
func TestDownloadPullsIntoItsOwnDirectoryTriesBothTransportsAndUnpacksInGo(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	rd := goldenDeployment()
	destination := goldenDir + ".pull/pad/out"
	leftover := false
	failOci := false
	leaveArchive := true
	r := record(t, func(c command, n int) (runResult, error) {
		if n == 0 && !(exists(goldenDir+"shop/Chart.yaml") && exists(goldenDir+"shop-0.9.0.tgz")) {
			leftover = true
		}
		if c.program == HelmApp && c.args[0] == "pull" {
			if failOci && strings.HasPrefix(c.args[len(c.args)-1], "oci://") {
				return failWith("", "not an oci registry")
			}
			if leaveArchive {
				writeFile(t, destination+"/shop-1.2.3.tgz", string(goodArchive(t, "shop")))
			}
		}
		return runResult{}, nil
	})
	prepare := func() {
		os.RemoveAll("workspace")
		writeFile(t, goldenDir+"shop/Chart.yaml", "name: shop\n")
		writeFile(t, goldenDir+"shop-0.9.0.tgz", "x")
		r.reset()
		leftover = false
	}
	ociPull := cmdOf(HelmApp, "pull", "--version=1.2.3", "--destination="+destination, "--", "oci://registry.example.com/charts/shop")
	classic := []rec{
		cmdOf(HelmApp, "repo", "add", "--force-update", "--", "shop", "https://registry.example.com/charts"),
		cmdOf(HelmApp, "repo", "update", "--", "shop"),
		cmdOf(HelmApp, "pull", "--version=1.2.3", "--destination="+destination, "--", "shop/shop"),
	}
	nocreds := &RegistryCredentials{Type: "NOCREDS"}
	afterwards := func() {
		t.Helper()
		if !exists(goldenDir+"shop.tgz") || exists(goldenDir+"shop-0.9.0.tgz") || exists(goldenDir+".pull") {
			t.Fatal("the archive was not stored under the chart's name, or a file was left")
		}
		if !exists(goldenDir+"shop/templates/a.yaml") || !strings.Contains(readFile(t, goldenDir+"shop/Chart.yaml"), "version: 1.2.3") {
			t.Fatal("the new chart was not unpacked")
		}
	}

	prepare()
	if err := DownloadHelmChart(goldenDir, rd, nocreds, GetHelmRepoInfoFromDeployment(rd)); err != nil {
		t.Fatal(err)
	}
	if leftover {
		t.Fatal("the old chart files were removed before the first command")
	}
	assertCommands(t, r, ociPull)
	afterwards()

	prepare()
	rdClassic := *rd
	rdClassic.ArtUri = uncheckedAddress("https://registry.example.com/charts/shop")
	if err := DownloadHelmChart(goldenDir, &rdClassic, nocreds, GetHelmRepoInfoFromDeployment(&rdClassic)); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r, classic...)
	afterwards()

	prepare()
	failOci = true
	if err := DownloadHelmChart(goldenDir, rd, nocreds, GetHelmRepoInfoFromDeployment(rd)); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r, append([]rec{ociPull}, classic...)...)
	afterwards()
	failOci = false

	prepare()
	leaveArchive = false
	if err := DownloadHelmChart(goldenDir, rd, nocreds, GetHelmRepoInfoFromDeployment(rd)); err == nil {
		t.Fatal("no archive must be an error")
	}
	assertCommands(t, r, ociPull)
	if !exists(goldenDir+"shop/Chart.yaml") || !exists(goldenDir+"shop-0.9.0.tgz") || exists(goldenDir+".pull") {
		t.Fatal("a refused download changed the deployment directory")
	}
}

func TestCustomValuesAreAskedForWithTheProductAsOneArgument(t *testing.T) {
	withAgentState(t)
	dir := t.TempDir() + "/"
	os.MkdirAll(dir+goldenChart, 0755)
	answer := `{"properties":[{"key":"CUSTOM_VALUES","value":"a: 1"}]}`
	r := record(t, func(command, int) (runResult, error) { return runResult{Stdout: answer}, nil })
	golden := func(ns, product string) rec {
		return cmdOf(RearmCliApp, "devops", "instprops", "--property=CUSTOM_VALUES", "--usenamespaceproduct=true", "--namespace="+ns, "--product="+product)
	}
	writeFile(t, dir+goldenChart+"/"+CustomValuesFile, "old: 1")
	rd := goldenDeployment()
	present, err := resolveCustomValuesFromHub(dir, rd)
	if err != nil || !present || readFile(t, dir+goldenChart+"/"+CustomValuesFile) != "a: 1" {
		t.Fatalf("%v %v", err, present)
	}
	assertCommands(t, r, golden(goldenNs, goldenProduct))

	answer = `{"properties":[]}`
	if present, err := resolveCustomValuesFromHub(dir, rd); err != nil || present {
		t.Fatalf("%v %v", err, present)
	}
	for _, product := range []string{"my shop", ""} {
		r.reset()
		rd.Product = uncheckedProduct(product)
		resolveCustomValuesFromHub(dir, rd)
		assertCommands(t, r, golden(goldenNs, product))
	}
	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		resolveCustomValuesFromHub(dir, &RearmDeployment{Namespace: uncheckedNamespace(s), Product: uncheckedProduct(goldenProduct), ArtUri: uncheckedAddress(goldenChartUri)})
		resolveCustomValuesFromHub(dir, &RearmDeployment{Namespace: uncheckedNamespace(goldenNs), Product: uncheckedProduct(s), ArtUri: uncheckedAddress(goldenChartUri)})
		assertCommands(t, r, golden(s, goldenProduct), golden(goldenNs, s))
	})
}

func TestValuesMergeTakesEachValuesFileAsOneArgument(t *testing.T) {
	withAgentState(t)
	dir := goldenDir
	t.Chdir(t.TempDir())
	os.MkdirAll(dir+goldenChart, 0755)
	custom := `{"properties":[{"key":"CUSTOM_VALUES","value":"a: 1"}]}`
	var mergeAnswer func() (runResult, error)
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.args[1] == "instprops" {
			return runResult{Stdout: custom}, nil
		}
		if mergeAnswer != nil {
			return mergeAnswer()
		}
		return runResult{}, nil
	})
	merge := func(values ...string) rec {
		args := []string{"devops", "helmvalues"}
		for _, v := range values {
			args = append(args, "--values="+v)
		}
		args = append(args, "--outfile="+dir+WorkValues, "--", dir+goldenChart)
		return cmdOf(RearmCliApp, args...)
	}
	rd := goldenDeployment()
	if err := MergeHelmValues(dir, rd); err != nil {
		t.Fatal(err)
	}
	if got := r.lists()[1]; !reflect.DeepEqual(got, merge(goldenValues, CustomValuesFile)) {
		t.Fatalf("merge %v", got)
	}
	custom = `{"properties":[]}`
	r.reset()
	MergeHelmValues(dir, rd)
	if got := r.lists()[1]; !reflect.DeepEqual(got, merge(goldenValues)) {
		t.Fatalf("merge %v", got)
	}

	r.reset()
	mergeAnswer = func() (runResult, error) { return failWith("merge-out", "merge-err") }
	err := MergeHelmValues(dir, rd)
	var pe *PhaseError
	if !errors.As(err, &pe) || pe.Phase != PhaseValuesMerge || pe.Detail != "merge-err" || strings.Contains(pe.Detail, goldenValues) {
		t.Fatalf("unexpected error %#v", err)
	}
	mergeAnswer = nil

	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		rdS := *rd
		rdS.ConfigFile = uncheckedValues(s)
		MergeHelmValues(dir, &rdS)
		if got := r.lists()[1]; !reflect.DeepEqual(got, merge(s)) {
			t.Fatalf("merge %v", got)
		}
	})
}

func TestTagReplacementForDiffAndForInstall(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(goldenDir, 0700); err != nil {
		t.Fatal(err)
	}
	r := record(t, nil)
	golden := func(ns string) []rec {
		return []rec{
			cmdOf(RearmCliApp, "devops", "replacetags", "--infile="+goldenDir+WorkValues, "--outfile="+goldenDir+ValuesDiff, "--fordiff=true", "--resolveprops=true", "--namespace="+ns),
			cmdOf(RearmCliApp, "devops", "replacetags", "--infile="+goldenDir+WorkValues, "--outfile="+goldenDir+InstallValues, "--resolveprops=true", "--namespace="+ns),
		}
	}
	ReplaceTagsForDiff(goldenDir, goldenNs)
	ReplaceTagsForInstall(goldenDir, goldenNs)
	assertCommands(t, r, golden(goldenNs)...)
	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		ReplaceTagsForDiff(goldenDir, s)
		ReplaceTagsForInstall(goldenDir, s)
		assertCommands(t, r, golden(s)...)
	})
}

func TestFirstHelmInstallIsCountedFromTheListing(t *testing.T) {
	withAgentState(t)
	listing := ""
	r := record(t, func(command, int) (runResult, error) { return runResult{Stdout: listing}, nil })
	rd := goldenDeployment()
	for _, c := range []struct {
		listing string
		want    bool
	}{{"", false}, {"NAME\n", false}, {"NAME\nshop\n", true}} {
		listing = c.listing
		if got := IsFirstHelmInstallDone(rd); got != c.want {
			t.Fatalf("%q: %v", c.listing, got)
		}
	}
	golden := func(chart, ns string) rec {
		// The chart part is quoted for the pattern: a dot or a dollar sign
		// matches itself only.
		return cmdOf(HelmApp, "list", "--filter=^"+regexp.QuoteMeta(chart)+"$", "--namespace="+ns)
	}
	r.reset()
	IsFirstHelmInstallDone(rd)
	assertCommands(t, r, golden(goldenChart, goldenNs))
	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		IsFirstHelmInstallDone(&RearmDeployment{ArtUri: uncheckedAddress("registry.example.com/charts/" + s), Namespace: uncheckedNamespace(goldenNs)})
		IsFirstHelmInstallDone(&RearmDeployment{ArtUri: uncheckedAddress(goldenChartUri), Namespace: uncheckedNamespace(s)})
		assertCommands(t, r, golden(s, goldenNs), golden(goldenChart, s))
	})
}

func upgradeOf(ns, chart string, force bool) rec {
	args := []string{"upgrade", "--install"}
	if force {
		args = append(args, "--server-side=true", "--force-conflicts")
	}
	args = append(args, "--namespace="+ns, "--values="+goldenDir+InstallValues, "--", chart, goldenDir+chart)
	return cmdOf(HelmApp, args...)
}

func TestHelmInstallCreatesTheNamespaceWithoutADashThenUpgrades(t *testing.T) {
	withAgentState(t)
	listing := ""
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.program == KubectlApp && c.args[0] == "get" {
			return runResult{Stdout: listing}, nil
		}
		return runResult{}, nil
	})
	getNs := func(ns string) rec { return cmdOf(KubectlApp, "get", "ns", "--", ns) }
	createNs := func(ns string) rec { return cmdOf(KubectlApp, "create", "ns", ns) }
	rd := goldenDeployment()
	for _, force := range []bool{false, true} {
		ForceConflicts = force
		r.reset()
		InstallHelmChart(goldenDir, rd)
		assertCommands(t, r, getNs(goldenNs), createNs(goldenNs), upgradeOf(goldenNs, goldenChart, force))
	}
	ForceConflicts = false
	for _, c := range r.cmds {
		if c.Args[0] == "create" && len(c.Args) != 3 {
			t.Fatalf("create ns must have exactly three arguments: %v", c)
		}
	}

	listing = "NAME STATUS AGE\nns-a Active 1d\n"
	r.reset()
	InstallHelmChart(goldenDir, rd)
	assertCommands(t, r, getNs(goldenNs), upgradeOf(goldenNs, goldenChart, false))

	listing = ""
	DryRun = true
	r.reset()
	InstallHelmChart(goldenDir, rd)
	assertCommands(t, r, getNs(goldenNs))
	DryRun = false

	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		rdS := *rd
		rdS.Namespace = uncheckedNamespace(s)
		logs := observeLog(t)
		InstallHelmChart(goldenDir, &rdS)
		if s == "-x" {
			assertCommands(t, r, getNs(s), upgradeOf(s, goldenChart, false))
			refused := logHolding(logs, "command refused")
			if len(refused) != 1 || refused[0].Level != zapcore.ErrorLevel || !strings.Contains(refused[0].Message, "tools/kubectl") || strings.Contains(refused[0].Message, "-x") {
				t.Fatalf("expected one refusal without the value, got %v", logs.All())
			}
			return
		}
		assertCommands(t, r, getNs(s), createNs(s), upgradeOf(s, goldenChart, false))
		r.reset()
		rdS = *rd
		rdS.ArtUri = uncheckedAddress("registry.example.com/charts/" + s)
		InstallHelmChart(goldenDir, &rdS)
		assertCommands(t, r, getNs(goldenNs), createNs(goldenNs), upgradeOf(goldenNs, s, false))
	})
}

func TestChartMetadataStreamsEveryDigestInOneArgument(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	writeFile(t, "workspace/ns-a---b/b.tgz", "bbb")
	writeFile(t, "workspace/ns-a---a/a.tgz", "aaa")
	r := record(t, nil)
	digestA, _ := fileSha256("workspace/ns-a---a/a.tgz")
	digestB, _ := fileSha256("workspace/ns-a---b/b.tgz")
	golden := func(images, ns string) rec {
		return cmdOf(RearmCliApp, "devops", "instdata", "--images="+images, "--namespace="+ns, "--sender=helmsender"+ns)
	}
	StreamHelmChartMetadataToHub(&PathsPerNamespace{Namespace: goldenNs, Paths: []string{"workspace/ns-a---b/", "workspace/ns-a---a/"}})
	assertCommands(t, r, golden(" sha256:"+digestA+" sha256:"+digestB, goldenNs))
	r.reset()
	StreamHelmChartMetadataToHub(&PathsPerNamespace{Namespace: "ns-b"})
	assertCommands(t, r, golden(" ", "ns-b"))
	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		StreamHelmChartMetadataToHub(&PathsPerNamespace{Namespace: s})
		assertCommands(t, r, golden(" ", s))
	})
}

func TestArgoNamespaceIsCreatedWithoutADash(t *testing.T) {
	withAgentState(t)
	r := record(t, nil)
	CreateNamespaceIfMissing("argocd")
	assertCommands(t, r, cmdOf(KubectlApp, "get", "ns", "--", "argocd"), cmdOf(KubectlApp, "create", "ns", "argocd"))
}

func TestObsoleteDeploymentIsUninstalledAndItsObjectsDeleted(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	r := record(t, nil)
	deletes := func(name string) []rec {
		var out []rec
		for _, d := range []struct{ kind, name string }{{"sealedsecret", name}, {"sealedsecret", "ecr-" + name}, {"secret", name}} {
			out = append(out, cmdOf(KubectlApp, "delete", d.kind, "--selector=reliza.io/type=cdresource,reliza.io/name="+d.name, "--namespace="+goldenAgentNs))
		}
		return out
	}
	uninstall := func(ns, chart string) rec {
		return cmdOf(HelmApp, "uninstall", "--namespace="+ns, "--ignore-not-found", "--", chart)
	}
	app := func(name string) rec {
		return cmdOf(KubectlApp, "delete", "application", "--selector=reliza.io/type=cdresource,reliza.io/name="+name, "--namespace="+goldenAgentNs)
	}
	name := uncheckedName(goldenName)
	withRecord := func(t *testing.T, rec deployedRecord) DeploymentName {
		t.Helper()
		data, _ := json.Marshal(rec)
		writeFile(t, goldenDir+RecordedDeloyedData, string(data))
		return name
	}
	rd := recordOf(goldenDeployment())

	DeleteObsoleteDeployment(withRecord(t, rd), ReleaseOwners{})
	assertCommands(t, r, append([]rec{uninstall(goldenNs, goldenChart)}, deletes(goldenName)...)...)
	if exists(goldenDir) {
		t.Fatal("the directory is still there")
	}

	argoInfo.IsArgoEnabled = true
	r.reset()
	DeleteObsoleteDeployment(withRecord(t, rd), ReleaseOwners{})
	assertCommands(t, r, append([]rec{app(goldenName)}, deletes(goldenName)...)...)
	argoInfo.IsArgoEnabled = false

	r.reset()
	os.MkdirAll(goldenDir, 0755)
	DeleteObsoleteDeployment(name, ReleaseOwners{})
	assertCommands(t, r, deletes(goldenName)...)
	if exists(goldenDir) {
		t.Fatal("the directory without a record is still there")
	}

	// A record whose name is not the directory's, or whose values have the
	// shapes, is refused (rule RECORD): nothing runs and the directory stays.
	r.reset()
	noName := rd
	noName.Name = ""
	DeleteObsoleteDeployment(withRecord(t, noName), ReleaseOwners{})
	assertCommands(t, r)
	if !exists(goldenDir) {
		t.Fatal("the directory of a refused record was removed")
	}

	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		v := rd
		v.ArtUri = "registry.example.com/charts/" + s
		v.Namespace = s
		v.Name = s
		DeleteObsoleteDeployment(withRecord(t, v), ReleaseOwners{})
		assertCommands(t, r)
	})
}
