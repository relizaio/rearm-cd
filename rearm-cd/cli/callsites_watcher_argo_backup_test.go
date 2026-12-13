package cli

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestWatcherDeploymentAndNamespacesAreRead(t *testing.T) {
	withAgentState(t)
	deployment := `{"spec":{"template":{"spec":{"containers":[{"env":[{"name":"NAMESPACE","value":"a,b"}]}]}}}}`
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.args[1] == "deployment" {
			return runResult{Stdout: deployment}, nil
		}
		return runResult{Stdout: "a b c"}, nil
	})
	if got := GetWatcherCurrentNamespaces(); got != "a,b" {
		t.Fatalf("namespaces %q", got)
	}
	got, err := listClusterNamespaces()
	if err != nil || !reflect.DeepEqual(got, map[string]bool{"a": true, "b": true, "c": true}) {
		t.Fatalf("%v %v", err, got)
	}
	assertCommands(t, r,
		cmdOf(KubectlApp, "get", "deployment", "rearm-watcher-deployment", "--namespace="+goldenAgentNs, "--output=json"),
		cmdOf(KubectlApp, "get", "namespaces", "--output=jsonpath={.items[*].metadata.name}"))
}

func TestWatcherSecretIsMadeThenAppliedFromInput(t *testing.T) {
	withAgentState(t)
	t.Setenv("REARM_APIKEYID", "id-1")
	t.Setenv("REARM_APIKEY", "key-1")
	failCreate := false
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.args[0] == "create" {
			if failCreate {
				return failWith("", "refused")
			}
			return runResult{Stdout: "kind: Secret\n"}, nil
		}
		return runResult{}, nil
	})
	create := func(id, key string) rec {
		return cmdOf(KubectlApp, "create", "secret", "generic", "rearm-watcher", "--namespace="+goldenAgentNs,
			"--from-literal=rearm-api-id="+id, "--from-literal=rearm-api-key="+key, "--dry-run=client", "--output=yaml")
	}
	apply := cmdOf(KubectlApp, "apply", "--filename=-")
	applyWatcherSecret()
	assertCommands(t, r, create("id-1", "key-1"), apply)
	if string(r.cmds[1].Stdin) != "kind: Secret\n" || r.cmds[0].Args[3] != "rearm-watcher" {
		t.Fatalf("recorded %v", r.cmds)
	}
	for _, a := range r.cmds[0].Args {
		if a == "--" {
			t.Fatal("no -- at kubectl create")
		}
	}

	r.reset()
	failCreate = true
	applyWatcherSecret()
	assertCommands(t, r, create("id-1", "key-1"))
	failCreate = false

	r.reset()
	DryRun = true
	logs := observeLog(t)
	applyWatcherSecret()
	assertCommands(t, r)
	if logs.Len() != 1 || !strings.HasPrefix(logs.All()[0].Message, "DRY_RUN: would execute: ") {
		t.Fatalf("expected one dry-run line, got %v", logs.All())
	}
	DryRun = false

	r.reset()
	t.Setenv("REARM_APIKEYID", "")
	applyWatcherSecret()
	assertCommands(t, r, create("", "key-1"), apply)

	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		t.Setenv("REARM_APIKEYID", s)
		t.Setenv("REARM_APIKEY", s)
		applyWatcherSecret()
		assertCommands(t, r, create(s, s), apply)
	})
}

func withWatcherConfig(t *testing.T, image, version, chart string) {
	t.Helper()
	origImage, origVersion, origChart := watcherImage, watcherHelmVersion, watcherHelmChart
	watcherImage, watcherHelmVersion, watcherHelmChart = image, version, chart
	t.Cleanup(func() { watcherImage, watcherHelmVersion, watcherHelmChart = origImage, origVersion, origChart })
}

// watcherUpgradeOf is the watcher's install: the settings are in the values
// file, and no argument begins with --set.
func watcherUpgradeOf(version, chart string, force bool) rec {
	args := []string{"upgrade", "--install"}
	if force {
		args = append(args, "--server-side=true", "--force-conflicts")
	}
	args = append(args, "--namespace="+goldenAgentNs, "--values=workspace/watcher/values.json",
		"--version="+version, "--", "rearm-watcher", chart)
	return cmdOf(HelmApp, args...)
}

// readWatcherValues decodes the values file the agent wrote.
func readWatcherValues(t *testing.T) map[string]interface{} {
	t.Helper()
	data, err := os.ReadFile("workspace/watcher/values.json")
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]interface{}
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("the values file is no JSON: %v", err)
	}
	return v
}

func helmOnly(r *recorder) []rec {
	var out []rec
	for _, c := range r.lists() {
		if c.Program == HelmApp {
			out = append(out, c)
		}
	}
	return out
}

// T-3649 (adapted): the watcher's settings reach Helm in the values file;
// the command carries the file, the version and, after the dash, the release
// and the chart, each in one argument.
func TestWatcherUpgradeCarriesEachSettingInOneArgument(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	uri := "https://hub.example.com"
	chart := "oci://registry.example.com/library/rearm-watcher"
	t.Setenv("REARM_URI", uri)
	withWatcherConfig(t, "", "0.1.25", chart)
	failures := 0
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.program == HelmApp && failures > 0 {
			failures--
			return failWith("", "conflict")
		}
		return runResult{}, nil
	})
	check := func(t *testing.T, want ...rec) {
		t.Helper()
		if got := helmOnly(r); !reflect.DeepEqual(got, want) {
			t.Fatalf("\n got: %v\nwant: %v", got, want)
		}
		for _, c := range helmOnly(r) {
			for _, a := range c.Args {
				if strings.HasPrefix(a, "--set") {
					t.Fatalf("an argument begins with --set: %q", c.Args)
				}
			}
		}
	}
	values := func(t *testing.T, list, uri, image string) {
		t.Helper()
		want := map[string]interface{}{"namespace": list, "rearmUri": uri}
		if image != "" {
			want["image"] = map[string]interface{}{"repository": image}
		}
		if got := readWatcherValues(t); !reflect.DeepEqual(got, want) {
			t.Fatalf("values file %v, want %v", got, want)
		}
	}
	installWatcherRoutine("ns-a,ns-b")
	check(t, watcherUpgradeOf("0.1.25", chart, false))
	values(t, "ns-a,ns-b", uri, "")

	r.reset()
	installWatcherRoutine("")
	check(t, watcherUpgradeOf("0.1.25", chart, false))
	values(t, "", uri, "")

	r.reset()
	watcherImage = "registry.example.com/watcher"
	ForceConflicts = true
	installWatcherRoutine("a")
	check(t, watcherUpgradeOf("0.1.25", chart, true))
	values(t, "a", uri, "registry.example.com/watcher")
	ForceConflicts = false
	watcherImage = ""

	r.reset()
	failures = 2
	installWatcherRoutine("a")
	w := watcherUpgradeOf("0.1.25", chart, false)
	check(t, w, w, w)

	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		t.Setenv("REARM_URI", s)
		withWatcherConfig(t, s, s, s)
		installWatcherRoutine("a")
		check(t, watcherUpgradeOf(s, s, false))
		values(t, "a", s, s)
	})
}

func withArgoMode(t *testing.T) {
	t.Helper()
	orig := EnvMode
	EnvMode = ExistingArgoMode
	t.Cleanup(func() { EnvMode = orig })
}

func TestArgoIsDetectedFromTheListings(t *testing.T) {
	withAgentState(t)
	withArgoMode(t)
	pods, secrets := "", ""
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.args[1] == "pods" {
			return runResult{Stdout: pods}, nil
		}
		return runResult{Stdout: secrets}, nil
	})
	getPods := cmdOf(KubectlApp, "get", "pods", "-A")
	getSecrets := cmdOf(KubectlApp, "get", "secrets", "-A")

	info := detectArgo()
	if info.IsArgoDetected || info.ArgoNamespace != "" {
		t.Fatalf("%+v", info)
	}
	assertCommands(t, r, getPods, getPods, getPods, getSecrets)

	r.reset()
	pods = "NAMESPACE NAME\nargocd argocd-server-1\n"
	secrets = "NAMESPACE NAME\nargocd argocd-initial-admin-secret\n"
	info = detectArgo()
	if !info.IsArgoDetected || info.ArgoNamespace != "argocd" {
		t.Fatalf("%+v", info)
	}
	assertCommands(t, r, getPods, getSecrets)

	// Two matching lines: their first fields joined, kept as it is.
	secrets = "NAMESPACE NAME\nargo1 argocd-initial-admin-secret\nargo2 argocd-initial-admin-secret\n"
	if info = detectArgo(); info.ArgoNamespace != "argo1argo2" {
		t.Fatalf("%+v", info)
	}
}

func TestArgoApplicationListingKeepsItsDoubledWordAndMatchesPlainText(t *testing.T) {
	withAgentState(t)
	listing := ""
	r := record(t, func(command, int) (runResult, error) { return runResult{Stdout: listing}, nil })
	if IsFirstArgoInstallDone(goldenDeployment()) {
		t.Fatal("an empty listing must not count")
	}
	assertCommands(t, r, cmdOf(KubectlApp, "kubectl", "get", "applications", "-A"))
	listing = "NAMESPACE NAME\nargocd ns-a---shop\n"
	if !IsFirstArgoInstallDone(goldenDeployment()) {
		t.Fatal("a line holding the name must count")
	}
	listing = "NAMESPACE NAME\nargocd axb\n"
	if IsFirstArgoInstallDone(&RearmDeployment{Name: uncheckedName("a.b")}) {
		t.Fatal("a.b must not match axb")
	}
}

func TestArgoInstallAddsUpgradesAndWaitsForItsSecret(t *testing.T) {
	withAgentState(t)
	t.Setenv("ARGO_HELM_VERSION", "7.0.0")
	upgradeFailures, listingTries := 1, 0
	r := record(t, func(c command, _ int) (runResult, error) {
		switch {
		case c.program == HelmApp && c.args[0] == "upgrade" && upgradeFailures > 0:
			upgradeFailures--
			return failWith("", "busy")
		case c.program == KubectlApp && c.args[1] == "secrets":
			listingTries++
			if listingTries < 3 {
				return runResult{Stdout: "NAMESPACE NAME\n"}, nil
			}
			return runResult{Stdout: "NAMESPACE NAME\nargocd argocd-initial-admin-secret\n"}, nil
		}
		return runResult{}, nil
	})
	nsCheck := []rec{cmdOf(KubectlApp, "get", "ns", "--", "argocd"), cmdOf(KubectlApp, "create", "ns", "argocd")}
	upgrade := func(v string) rec {
		return cmdOf(HelmApp, "upgrade", "--install", "--set=dex.enabled=false", "--set=notifications.enabled=false",
			"--set=applicationSet.enabled=false", "--set=configs.params.server.insecure=true",
			"--namespace=argocd", "argocd", "argo/argo-cd", "--version="+v)
	}
	listing := cmdOf(KubectlApp, "get", "secrets", "-A")
	rest := func(v string, upgrades int, listings int) []rec {
		out := append([]rec{}, nsCheck...)
		out = append(out, cmdOf(HelmApp, "repo", "add", "argo", "https://argoproj.github.io/argo-helm"), cmdOf(HelmApp, "repo", "update"))
		for i := 0; i < upgrades; i++ {
			out = append(out, upgrade(v))
		}
		for i := 0; i < listings; i++ {
			out = append(out, listing)
		}
		return out
	}
	installArgoCD()
	assertCommands(t, r, rest("7.0.0", 2, 3)...)

	r.reset()
	DryRun = true
	installArgoCD()
	assertCommands(t, r, cmdOf(KubectlApp, "get", "ns", "--", "argocd"))
	DryRun = false

	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		listingTries = 3
		t.Setenv("ARGO_HELM_VERSION", s)
		installArgoCD()
		assertCommands(t, r, rest(s, 1, 1)...)
	})
}

func withBackupPassword(t *testing.T, password string) {
	t.Helper()
	orig := backupConfig
	backupConfig = BackupConfig{EncryptionPassword: password, AwsBucket: "bucket", AwsRegion: "eu-west-1"}
	t.Cleanup(func() { backupConfig = orig })
}

func TestBackupPacksThenEncryptsWithThePasswordInOneArgument(t *testing.T) {
	failTar := false
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.program == TarApp && failTar {
			return failWith("", "tar failed")
		}
		return runResult{}, nil
	})
	check := func(t *testing.T, password string) {
		t.Helper()
		cmds := r.lists()
		if len(cmds) != 2 {
			t.Fatalf("recorded %v", cmds)
		}
		tarFile := cmds[0].Args[1]
		if !strings.HasPrefix(tarFile, "/tmp/workspace-backup-") || !strings.HasSuffix(tarFile, ".tar.gz") {
			t.Fatalf("archive name %q", tarFile)
		}
		assertCommands(t, r,
			cmdOf(TarApp, "-czf", tarFile, "-C", "/app", "workspace"),
			cmdOf(OpensslApp, "enc", "-aes-256-cbc", "-a", "-pbkdf2", "-iter", "600000", "-salt", "-pass", "pass:"+password, "-in", tarFile, "-out", tarFile+".enc"))
	}
	withBackupPassword(t, "secret-1")
	runBackup()
	check(t, "secret-1")
	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		withBackupPassword(t, s)
		runBackup()
		check(t, s)
	})
	r.reset()
	failTar = true
	runBackup()
	if len(r.cmds) != 1 || r.cmds[0].Program != TarApp {
		t.Fatalf("recorded %v", r.cmds)
	}
}
