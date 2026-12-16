package cli_test

// TPF-365, mutation round 5 (mutant coder): each claim of the README's roles
// bullet that is about requests to the cluster, held against the requests of
// whole passes and of the start (readme_roles_derive_test.go). The README lies
// outside the Docker build context, so every test skips when it is absent.

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

func rolesBullet(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Skip("README.md is outside the build context")
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.Contains(line, "roles of your own") && strings.Contains(line, "SealedSecrets") {
			return line
		}
	}
	t.Fatal("the README has no bullet on roles of your own")
	return ""
}

// says is true when one sentence of the bullet holds every word and names
// every verb in backticks.
func says(bullet string, words []string, verbs []string) bool {
	for _, s := range strings.Split(bullet, ". ") {
		ok := true
		for _, w := range words {
			ok = ok && strings.Contains(s, w)
		}
		for _, v := range verbs {
			ok = ok && strings.Contains(s, "`"+v+"`")
		}
		if ok {
			return true
		}
	}
	return false
}

// kindWords are the words of the bullet that name a kind.
var kindWords = map[string][]string{
	"Secret":       {"Secrets"},
	"SealedSecret": {"SealedSecrets"},
	"Application":  {"Application"},
	"Deployment":   {"Deployment"},
	helmStorage:    {"Helm's release storage"},
}

// applied says whether the commands hold a kubectl apply of the file.
// applied says whether a pass wrote the manifest file: created it (the
// first pass) or applied it (an own Application, every pass after).
func applied(cmds []cli.Rec, file string) bool {
	for _, c := range cmds {
		if c.Program == cli.KubectlApp && len(c.Args) > 1 && (c.Args[0] == "apply" || c.Args[0] == "create") && c.Args[1] == "--filename="+file {
			return true
		}
	}
	return false
}

func wantVerbs(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the agent sends the verbs %v, want %v", got, want)
	}
}

func TestTheBulletNamesEveryVerbTheAgentSendsForTheRegistryObjectsInTheSecretsNamespace(t *testing.T) {
	bullet := rolesBullet(t)
	for _, argo := range []bool{false, true} {
		ns := rolesSecretsNs
		if argo {
			ns = rolesArgoNs
		}
		run := runRolesScenario(t, argo, false)
		kinds := []string{"SealedSecret", "Secret"}
		if argo {
			kinds = []string{"Application", "SealedSecret", "Secret"}
		}
		// The registry objects are in the secrets namespace and in no other.
		var inSecrets []string
		for _, k := range run.facts.kindsIn(ns) {
			inSecrets = append(inSecrets, k)
		}
		wantVerbs(t, inSecrets, kinds...)
		for _, k := range kinds {
			verbs := []string{"create", "delete", "get", "list", "update"}
			if k == "Application" {
				verbs = []string{"create", "delete", "get", "list", "patch", "watch"}
			}
			wantVerbs(t, run.facts.verbsOf(ns, k), verbs...)
			for _, v := range run.facts.verbsOf(ns, k) {
				if !says(bullet, kindWords[k], []string{v}) {
					t.Errorf("argo %v: the agent sends %s on %s in the secrets namespace and the bullet does not name it", argo, v, k)
				}
			}
		}
		// No patch on the two Secret kinds and no update on Applications, as
		// the bullet says.
		if !strings.Contains(bullet, "It sends no `patch` on Secrets and SealedSecrets and no `update` on Applications.") {
			t.Error("the bullet does not say which verb is not sent")
		}
		for _, k := range kinds {
			for _, v := range run.facts.verbsOf(ns, k) {
				if v == "patch" && k != "Application" || v == "update" && k == "Application" {
					t.Errorf("the agent sends %s on %s in the secrets namespace", v, k)
				}
			}
		}
		// An Application is written in the Argo CD modes only.
		for k := range run.facts {
			if k.kind == "Application" && !argo {
				t.Errorf("standalone: %v", k)
			}
		}
	}
}

func TestTheBulletNamesEveryVerbTheAgentSendsInItsOwnNamespace(t *testing.T) {
	bullet := rolesBullet(t)
	for _, argo := range []bool{false, true} {
		run := runRolesScenario(t, argo, false)
		wantKinds := []string{"Deployment", "Secret", helmStorage}
		got := run.facts.kindsIn(rolesAgentNs)
		if !reflect.DeepEqual(got, wantKinds) {
			t.Fatalf("argo %v: the kinds in the agent's namespace are %v, want %v", argo, got, wantKinds)
		}
		wantVerbs(t, run.facts.verbsOf(rolesAgentNs, "Secret"), "create", "get", "update")
		wantVerbs(t, run.facts.verbsOf(rolesAgentNs, helmStorage), "create", "delete", "get", "list", "update")
		wantVerbs(t, run.facts.verbsOf(rolesAgentNs, "Deployment"), "get")
		if !says(bullet, []string{"`rearm-watcher`"}, []string{"get", "create", "update"}) {
			t.Error("the bullet does not name get, create and update for the Secret rearm-watcher")
		}
		if !says(bullet, kindWords[helmStorage], []string{"get", "list", "create", "update", "delete"}) {
			t.Error("the bullet does not name the five verbs of Helm's release storage")
		}
		// Nothing of the watcher is in the secrets namespace, and no registry
		// object in the agent's namespace.
		secrets := rolesSecretsNs
		if argo {
			secrets = rolesArgoNs
		}
		for k := range run.facts {
			if k.ns == secrets && (k.kind == helmStorage || k.kind == "Deployment") {
				t.Errorf("argo %v: %v is in the secrets namespace", argo, k)
			}
		}
		for _, k := range []string{"SealedSecret", "Application"} {
			if v := run.facts.verbsOf(rolesAgentNs, k); len(v) != 0 {
				t.Errorf("argo %v: %s in the agent's namespace: %v", argo, k, v)
			}
		}
	}
}

func TestTheBulletSaysWhichNamespaceIsWhichAndTheAgentUsesThemSo(t *testing.T) {
	bullet := rolesBullet(t)
	for _, want := range []string{
		"In standalone mode that is the namespace of the agent; with Argo CD (`NEW_ARGO` or `EXISTING_ARGO`) it is Argo CD's namespace, and the agent's own namespace is a second one",
		"which is the same as the namespace above only in standalone mode",
	} {
		if !strings.Contains(bullet, want) {
			t.Errorf("the bullet does not say %q", want)
		}
	}
	// In the Argo CD modes the two are two names; the secrets namespace is the
	// one Argo CD was found in (the agent's namespace never is it).
	run := runRolesScenario(t, true, false)
	if len(run.facts.kindsIn(rolesSecretsNs)) != 0 {
		t.Errorf("a request in %s, the namespace the agent had before it found Argo CD", rolesSecretsNs)
	}
}

// TPF-372: the first pass, whose values are new, applies the Application of
// every deployment of any type; the second, with nothing due, applies none and
// reads each by name.
func TestInArgoModeAnApplicationIsAppliedOnlyWhenAnInstallIsDue(t *testing.T) {
	argo := runRolesScenario(t, true, false)
	for pass, cmds := range argo.cmds {
		for _, group := range []string{"ns-a---app1", "ns-a---app2", "ns-a---app3"} {
			if got := applied(cmds, "workspace/"+group+"/argo-app.yaml"); got != (pass == 0) {
				t.Errorf("pass %d: an apply of the Application of %s is %v", pass+1, group, got)
			}
		}
	}
	if got := argo.facts.verbsOf(rolesArgoNs, "Application"); !strings.Contains(strings.Join(got, ","), "get") {
		t.Errorf("the Application verbs %v", got)
	}
	for pass, cmds := range runRolesScenario(t, false, false).cmds {
		for _, c := range cmds {
			if strings.Contains(strings.Join(c.Args, " "), "argo-app.yaml") {
				t.Errorf("standalone pass %d: %v", pass+1, c)
			}
		}
	}
}

// A dry pass sends reads only. In the secrets namespace it sends nothing but,
// with Argo CD, the read of the Application by name (TPF-372: the read runs
// under dry run).
func TestADryPassSendsReadsOnlyAndNoneInTheSecretsNamespace(t *testing.T) {
	for _, argo := range []bool{false, true} {
		run := runRolesScenario(t, argo, true)
		for k := range run.facts {
			if k.verb != "get" && k.verb != "list" {
				t.Errorf("argo %v: a dry pass sends %v", argo, k)
			}
			if argo && k.ns == rolesArgoNs && k.kind == "Application" && k.verb == "get" {
				continue
			}
			if k.ns == rolesSecretsNs || k.ns == rolesArgoNs {
				t.Errorf("argo %v: a dry pass sends %v in the secrets namespace", argo, k)
			}
		}
	}
}

// TPF-372: the start finds Argo CD by its ConfigMap argocd-cm. With
// argoNamespace set it reads that one object in that namespace; without it, in
// EXISTING_ARGO, it lists the ConfigMaps of that name in every namespace. A
// role that cannot list them stops the start (three tries); no pod and no
// Secret is listed.
func TestTheStartNeedsAClusterWideListOfConfigMapsWithoutAValue(t *testing.T) {
	for _, row := range []struct {
		name     string
		value    string
		refuse   bool
		stop     string
		wantNs   string
		listings int
		facts    []string
	}{
		{"no value, the list allowed", "", false, "", "argo-ns", 1, []string{"list ConfigMap in *"}},
		{"no value, no list: the start stops, three tries", "", true, "ARGO_NAMESPACE is not set and rearm-cd may not list ConfigMaps in all namespaces. Set the chart value argoNamespace.", "", 3, []string{"list ConfigMap in *"}},
		{"a value: one read in that namespace", "argo-ns", true, "", "argo-ns", 0, []string{"get ConfigMap in argo-ns"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Setenv("ARGO_NAMESPACE", row.value)
			p := cli.RecordPassErr(t, func(program string, args []string) (string, string, bool) {
				switch {
				case len(args) > 1 && args[1] == "configmaps" && row.refuse:
					return "", "Error from server (Forbidden): configmaps is forbidden", true
				case len(args) > 1 && args[1] == "configmaps":
					return "argo-ns", "", false
				case len(args) > 1 && args[1] == "configmap":
					return "11111111-1111-4111-8111-111111111111", "", false
				}
				return "", "", false
			})
			info, stop := cli.StartArgoAtStart(t, string(cli.ExistingArgoMode))
			if stop != row.stop || info.ArgoNamespace != row.wantNs {
				t.Errorf("stop %q, namespace %q", stop, info.ArgoNamespace)
			}
			seen := roleFacts{}
			listings := 0
			for _, c := range p.Full() {
				if len(c.Args) > 1 && c.Args[1] == "configmaps" {
					listings++
				}
				factsOf(c, nil, seen)
			}
			if listings != row.listings {
				t.Errorf("%d listings, want %d", listings, row.listings)
			}
			if got := seen.sorted(); !reflect.DeepEqual(got, row.facts) {
				t.Errorf("the start's requests: %v", got)
			}
		})
	}
}

// A role built from the bullet has to be able to start the agent: the
// sentence that says what the start needs names the list of ConfigMaps, and
// no list of pods or Secrets.
func TestTheBulletNamesEveryClusterWideListOfTheStart(t *testing.T) {
	bullet := rolesBullet(t)
	var need string
	for _, s := range strings.Split(bullet, ". ") {
		if i := strings.Index(s, "needs a cluster-wide"); i >= 0 {
			need = s[i:]
		}
	}
	if need == "" {
		t.Fatal("the bullet does not say what the start needs across the cluster")
	}
	if !strings.Contains(need, "`list` on ConfigMaps") {
		t.Errorf("the agent lists ConfigMaps in every namespace at a start without argoNamespace and the bullet's need is %q", need)
	}
	for _, kind := range []string{"pods", "Secrets"} {
		if strings.Contains(need, kind) {
			t.Errorf("the start lists no %s and the bullet's need is %q", kind, need)
		}
	}
}

// The watcher's Deployment is read on every pass; a role that cannot read it
// has the watcher upgraded on every pass.
func TestTheBulletNamesTheReadOfTheWatchersDeployment(t *testing.T) {
	bullet := rolesBullet(t)
	if !says(bullet, kindWords["Deployment"], []string{"get"}) {
		t.Error("the agent reads the Deployment rearm-watcher-deployment in its own namespace on every pass and the bullet does not name the read")
	}
}

// The two namespaces differ in the modes in which Argo CD is used, and the
// bullet names those modes by the words the agent reads from MODE.
func TestTheBulletNamesTheModesInWhichTheSecretsNamespaceIsArgoCDs(t *testing.T) {
	bullet := rolesBullet(t)
	for _, mode := range []string{string(cli.StandaloneMode), string(cli.ExistingArgoMode), string(cli.NewArgoMode)} {
		argo := cli.IsArgoMode(mode)
		if argo != (mode != string(cli.StandaloneMode)) {
			t.Errorf("mode %s: Argo CD enabled is %v", mode, argo)
		}
		if named := strings.Contains(bullet, "`"+mode+"`"); named != argo {
			t.Errorf("mode %s: Argo CD enabled is %v and the bullet names it is %v", mode, argo, named)
		}
	}
}

// The bullet speaks of kubectl get, create, replace (an update) and apply (a
// patch, Applications only) and of kubectl delete with a selector. A pass
// starts no other kubectl command on the objects: nothing edits, labels or
// annotates them; every delete carries the selector of the agent's two labels
// and the namespace and does not turn the wait off (the premise of the watch).
func TestTheBulletDescribesTheKubectlCommandsThePassesStart(t *testing.T) {
	bullet := rolesBullet(t)
	subs := map[string]int{}
	for _, argo := range []bool{false, true} {
		for _, cmds := range runRolesScenario(t, argo, false).cmds {
			for _, c := range cmds {
				if c.Program != cli.KubectlApp {
					continue
				}
				subs[c.Args[0]]++
				if c.Args[0] != "delete" {
					continue
				}
				joined := strings.Join(c.Args, " ")
				if !strings.Contains(joined, " --selector=reliza.io/type=cdresource,reliza.io/name=") || !strings.Contains(joined, " --namespace=") || strings.Contains(joined, "--wait") {
					t.Errorf("a delete that is not a selector delete in a namespace with the wait on: %v", c.Args)
				}
			}
		}
	}
	for sub := range subs {
		if sub != "apply" && sub != "get" && sub != "delete" && sub != "create" && sub != "replace" {
			t.Errorf("the passes start `kubectl %s`", sub)
		}
	}
	for _, sub := range []string{"apply", "get", "delete", "create", "replace"} {
		if subs[sub] == 0 {
			t.Errorf("the passes start no `kubectl %s`", sub)
		}
	}
	for _, phrase := range []string{
		"creates it with `kubectl create` when it is absent, replaces its own SealedSecret or Secret as a whole with `kubectl replace`, which reads the object and sends one update, and applies its own Application with `kubectl apply`, which reads it and sends a patch",
		"(`kubectl delete --selector`)",
	} {
		if !strings.Contains(bullet, phrase) {
			t.Errorf("the bullet does not say %q", phrase)
		}
	}
}
