package cli_test

// TPF-365, mutation round 5 (mutant coder): the sentences of the roles bullet
// that say how often, in what scope and with what outcome, held against the
// behaviour of whole passes. A token of a sentence is built from what the
// agent does (the verbs, kinds, phases and classes it was seen to use) where
// the behaviour shows it; the rest are the words of a claim the behaviour
// shows in the same test (how often a request is sent, in which namespaces it
// is sent, that the agent never repairs a release), and a claim that only a
// live Helm shows (pending-upgrade) says so.

import (
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

// sentenceOf is the sentence of the bullet that holds the anchor.
func sentenceOf(t *testing.T, bullet, anchor string) string {
	t.Helper()
	for _, s := range strings.Split(bullet, ". ") {
		if strings.Contains(s, anchor) {
			return s
		}
	}
	t.Fatalf("no sentence of the bullet holds %q", anchor)
	return ""
}

func mustHold(t *testing.T, sentence string, tokens ...string) {
	t.Helper()
	for _, tok := range tokens {
		if !strings.Contains(sentence, tok) {
			t.Errorf("the sentence %q does not hold %q", sentence, tok)
		}
	}
}

func backticked(verbs ...string) []string {
	var out []string
	for _, v := range verbs {
		out = append(out, "`"+v+"`")
	}
	return out
}

// The role of the namespace of the registry objects needs reads as well as
// writes: the agent sends get and list there, and the bullet says it needs
// more than the writes.
func TestTheBulletSaysTheRoleOfTheSecretsNamespaceNeedsMoreThanTheWrites(t *testing.T) {
	bullet := rolesBullet(t)
	run := runRolesScenario(t, false, false)
	reads := 0
	for k := range run.facts {
		if k.ns == rolesSecretsNs && (k.verb == "get" || k.verb == "list") {
			reads++
		}
	}
	if reads == 0 {
		t.Fatal("the agent sends no read in the secrets namespace")
	}
	mustHold(t, sentenceOf(t, bullet, "roles of your own"), "the role in the namespace where it keeps its secrets needs more than the writes")
}

// Argo CD modes (TPF-372): the Application is applied when an install is due
// (the first pass of the rig, whose values are new), of any type, and read by
// name on a pass with nothing due (the second); the sentence says so and what
// the missing patch does with the phase and the class of the event.
func TestTheBulletSaysTheApplicationIsAppliedWhenAnInstallIsDueAndReadOtherwise(t *testing.T) {
	bullet := rolesBullet(t)
	argo := runRolesScenario(t, true, false)
	for pass, cmds := range argo.cmds {
		reads := 0
		for _, c := range cmds {
			if c.Program == cli.KubectlApp && len(c.Args) > 1 && c.Args[0] == "get" && c.Args[1] == "applications.argoproj.io" {
				reads++
			}
		}
		for _, group := range []string{"ns-a---app1", "ns-a---app2", "ns-a---app3"} {
			if got := applied(cmds, "workspace/"+group+"/argo-app.yaml"); got != (pass == 0) {
				t.Errorf("pass %d: an apply of the Application of %s is %v", pass+1, group, got)
			}
		}
		// Pass 1 reads each Application once before it writes it (TPF-366,
		// the checked read); pass 2 reads each by name and writes none.
		if want := map[int]int{0: 3, 1: 3}[pass]; reads != want {
			t.Errorf("pass %d: %d reads of an Application, want %d", pass+1, reads, want)
		}
	}
	s := sentenceOf(t, bullet, "writes the Application")
	mustHold(t, s, "With Argo CD the agent writes the "+strings.Join(kindWords["Application"], "")+" of a deployment only when an install is due (a new chart version or new values, a missing Application, or an install that did not succeed, which stays due on every pass until it succeeds), and on the other passes reads it by name (`get` on Applications); so there a missing `patch` on Applications fails every deployment, of any credential type, whose Application is to be written again, with `HELM_INSTALL` and `RBAC_FORBIDDEN`, on every pass until the role has it")
}

// The cleanup deletes with a selector, in the namespace of the registry
// objects, kind by kind: list and delete of each.
func TestTheBulletSaysTheCleanupDeletesWithASelector(t *testing.T) {
	bullet := rolesBullet(t)
	n := 0
	for _, cmds := range runRolesScenario(t, true, false).cmds {
		for _, c := range cmds {
			if c.Program == cli.KubectlApp && len(c.Args) > 2 && c.Args[0] == "delete" {
				n++
				if !strings.HasPrefix(optionOf(c.Args, "--selector="), "reliza.io/type=cdresource,") {
					t.Errorf("a delete without the selector: %v", c.Args)
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no delete in the passes")
	}
	mustHold(t, sentenceOf(t, bullet, "The cleanup of a deployment"), "deletes those objects with a selector (`kubectl delete --selector`), which needs `list` and `delete` on Secrets, SealedSecrets and Applications in that namespace")
}

// The delete of an Application waits for it to go, and the wait is a watch,
// sent only by that delete: the verb the sentence names twice is the verb the
// agent's Application delete sends besides list and delete.
func TestTheBulletNamesTheWatchOfTheDeleteOfAnApplicationTwiceAndNoOtherVerb(t *testing.T) {
	bullet := rolesBullet(t)
	run := runRolesScenario(t, true, false)
	if got := run.facts.verbsOf(rolesArgoNs, "Application"); strings.Join(got, ",") != "create,delete,get,list,patch,watch" {
		t.Fatalf("the verbs on Applications: %v", got)
	}
	for _, kind := range []string{"Secret", "SealedSecret"} {
		for _, v := range run.facts.verbsOf(rolesArgoNs, kind) {
			if v == "watch" {
				t.Errorf("a watch on %s", kind)
			}
		}
	}
	s := sentenceOf(t, bullet, "`kubectl delete` of an Application")
	if n := strings.Count(s, "`watch`"); n != 2 {
		t.Errorf("the sentence names watch %d times, want 2 (what is sent, what a role lacks)", n)
	}
	for _, v := range []string{"get", "list", "delete", "create", "patch", "update"} {
		if strings.Contains(s, "`"+v+"`") {
			t.Errorf("the sentence names %s", v)
		}
	}
	mustHold(t, s,
		"With Argo CD, `kubectl delete` of an Application also sends `watch` while it waits for Argo CD to remove it",
		"a role without `watch` sees refused requests in the audit log, which is expected and harmless once the Application is gone")
}

// The watcher lives in the agent's own namespace: its Secret and Helm's
// storage are there, and the sentence says the agent reads and writes the
// Secret and that the chart creates more than the Secret verbs.
func TestTheBulletSaysWhereTheWatcherLivesAndWhatItsStepNeeds(t *testing.T) {
	bullet := rolesBullet(t)
	run := runRolesScenario(t, true, false)
	for _, k := range []string{"Secret", helmStorage, "Deployment"} {
		if len(run.facts.verbsOf(rolesAgentNs, k)) == 0 {
			t.Errorf("no %s request in the agent's namespace", k)
		}
	}
	mustHold(t, sentenceOf(t, bullet, "The watcher is a separate matter"), "The watcher is a separate matter and lives in the agent's own namespace, which is the same as the namespace above only in standalone mode")
	mustHold(t, sentenceOf(t, bullet, "`rearm-watcher`"), "the agent reads and writes the Secret `rearm-watcher` (`get`, `create` and `update`)", "(Helm's release storage) in that namespace, besides what the watcher chart itself creates")
}

// What a missing verb of the watcher's Secret does is the event of the pass;
// what a missing verb of Helm's storage does is no event.
func TestTheBulletSaysWhatAMissingVerbOfTheWatchersStepDoes(t *testing.T) {
	bullet := rolesBullet(t)
	rig := newRolesRig(t, false, false)
	p := rig.pass(func(program string, args []string) (string, bool) {
		return forbiddenUpdate, program == "tools/kubectl" && len(args) > 1 && args[0] == "create" && args[1] == "--filename=-"
	})
	got := eventsOf(p, "rearm-watcher")
	if len(got) < 1 {
		t.Fatalf("no event for the watcher")
	}
	run := runRolesScenario(t, false, false)
	secretVerbs := run.facts.verbsOf(rolesAgentNs, "Secret")
	if len(secretVerbs) == 0 {
		t.Fatal("no Secret verb in the agent's namespace")
	}
	s := sentenceOf(t, bullet, "Without the Secret verbs")
	mustHold(t, s, "Without the Secret verbs the watcher step fails with `"+got[0].Phase+"` and `"+got[0].FailureClass+"`; without the verbs of Helm's storage the watcher is not installed or upgraded, and the only sign is a log line")
}

// The agent never repairs a release of the watcher: it upgrades again on the
// next pass, and no pass runs a rollback. That a cut-short upgrade leaves the
// release in pending-upgrade, and Helm's text for it, is Helm's own and shows
// only with a live Helm: the sentence is pinned as the words the claim is
// written in.
func TestTheBulletSaysTheReleaseOfTheWatcherIsRepairedByHandAndTheAgentNeverRepairsIt(t *testing.T) {
	bullet := rolesBullet(t)
	rig := newRolesRig(t, false, false)
	for pass := 0; pass < 3; pass++ {
		upgrades := 0
		p := rig.pass(func(program string, args []string) (string, bool) {
			return "Error: UPGRADE FAILED: secrets is forbidden", program == "tools/helm" && len(args) > 0 && args[0] == "upgrade" && strings.Contains(strings.Join(args, " "), "-- rearm-watcher")
		})
		for _, c := range p.Full() {
			if c.Program == cli.HelmApp && len(c.Args) > 0 {
				switch c.Args[0] {
				case "rollback":
					t.Errorf("pass %d: the agent runs %v", pass+1, c.Args)
				case "upgrade":
					if strings.Contains(strings.Join(c.Args, " "), "-- rearm-watcher") {
						upgrades++
					}
				}
			}
		}
		if upgrades == 0 {
			t.Errorf("pass %d: no upgrade of the watcher after the failed one", pass+1)
		}
	}
	run := runRolesScenario(t, false, false)
	hasUpdate := false
	for _, v := range run.facts.verbsOf(rolesAgentNs, helmStorage) {
		hasUpdate = hasUpdate || v == "update"
	}
	if !hasUpdate {
		t.Fatal("the agent's Helm storage verbs hold no update")
	}
	s := sentenceOf(t, bullet, "`pending-upgrade`")
	mustHold(t, s, "A watcher upgrade that was cut short by a missing `update` leaves its release in `pending-upgrade`, and later upgrades fail with \"another operation is in progress\" until it is repaired by hand (`helm rollback`)")
}

// The start (TPF-372): Argo CD is looked for only at the start (never in a
// pass): by the read of its ConfigMap by name with argoNamespace set or in
// NEW_ARGO, by the listing in all namespaces alone in EXISTING_ARGO without
// argoNamespace; no pass lists anything in all namespaces.
func TestTheBulletSaysTheStartReadsTheConfigMapOnceAndListsOnlyWithoutAValue(t *testing.T) {
	bullet := rolesBullet(t)
	for _, argo := range []bool{false, true} {
		for pass, cmds := range runRolesScenario(t, argo, false).cmds {
			for _, c := range cmds {
				joined := strings.Join(c.Args, " ")
				if c.Program == cli.KubectlApp && (strings.Contains(joined, "--all-namespaces") || strings.Contains(joined, "-A") || strings.Contains(joined, "configmap")) {
					t.Errorf("argo %v, pass %d: a pass sends %v", argo, pass+1, c.Args)
				}
			}
		}
	}
	// Each way of starting, the requests it sends and the words of the
	// sentence that say so (TPF-372 F-1: in EXISTING_ARGO without a value
	// nothing is read by name, the listing is the whole start).
	s := sentenceOf(t, bullet, "`argocd-cm`")
	for _, c := range []struct{ mode, value, want, says string }{
		{"NEW_ARGO", "", "get ConfigMap in argocd", "in `NEW_ARGO` it reads `argocd-cm` by name in the namespace `argocd` (`get` on ConfigMaps there) and lists ConfigMaps in all namespaces only when `argocd` holds no `argocd-cm`"},
		{"NEW_ARGO", "argo-ns", "get ConfigMap in argo-ns", "when `argoNamespace` is set it reads the ConfigMap `argocd-cm` there by name (`get` on ConfigMaps there)"},
		{"EXISTING_ARGO", "argo-ns", "get ConfigMap in argo-ns", "when `argoNamespace` is set it reads the ConfigMap `argocd-cm` there by name (`get` on ConfigMaps there)"},
		{"EXISTING_ARGO", "", "list ConfigMap in *", "when `argoNamespace` is empty, in `EXISTING_ARGO` it reads nothing by name and only lists ConfigMaps in all namespaces"},
	} {
		t.Setenv("ARGO_NAMESPACE", c.value)
		seen := roleFacts{}
		p := cli.RecordPassErr(t, func(program string, args []string) (string, string, bool) {
			if len(args) > 1 && args[1] == "configmaps" {
				return "argo-ns", "", false
			}
			return "11111111-1111-4111-8111-111111111111", "", false
		})
		if _, stop := cli.StartArgoAtStart(t, c.mode); stop != "" {
			t.Fatalf("%s %q: the start stops: %s", c.mode, c.value, stop)
		}
		for _, cmd := range p.Full() {
			factsOf(cmd, nil, seen)
		}
		if got := strings.Join(seen.sorted(), ","); got != c.want {
			t.Errorf("%s %q: the start's requests: %v", c.mode, c.value, got)
		}
		mustHold(t, s, c.says)
	}
	mustHold(t, s, "With Argo CD the agent looks for Argo CD only at start")
	// The two ways of an empty value are one list of two: EXISTING_ARGO
	// first, then NEW_ARGO, joined by "and in".
	mustHold(t, s, "lists ConfigMaps in all namespaces, and in `NEW_ARGO` it reads")
	if strings.Contains(s, "also lists") {
		t.Errorf("in EXISTING_ARGO without argoNamespace the listing is the whole start and the sentence is %q", s)
	}
}
