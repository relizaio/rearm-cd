package cli_test

// TPF-365, mutation round 5 (mutant coder): what a role that lacks one of the
// verbs of the README's roles bullet does to a pass, each claim of the bullet
// held against whole passes: which deployments fail, in which phase and class,
// and what the watcher does when it cannot read its Deployment.

import (
	"strings"
	"testing"
)

const (
	forbiddenPatch     = "Error from server (Forbidden): is forbidden: User cannot patch resource"
	forbiddenUpdate    = "Error from server (Forbidden): is forbidden: User cannot update resource"
	watcherDeploymentJ = `{"spec":{"template":{"spec":{"containers":[{"env":[{"name":"NAMESPACE","value":"ns-a"}]}]}}}}`
)

func isApplyOf(program string, args []string, file string) bool {
	return program == "tools/kubectl" && len(args) > 1 && args[0] == "apply" && strings.HasSuffix(args[1], file)
}

// isReplaceOf is the replace (an update) of a manifest file.
func isReplaceOf(program string, args []string, file string) bool {
	return program == "tools/kubectl" && len(args) > 1 && args[0] == "replace" && strings.HasSuffix(args[1], file)
}

// A role that lacks patch on Applications fails every deployment of the Argo
// CD modes, of any credential type, whose Application is to be written again,
// with HELM_INSTALL and RBAC_FORBIDDEN, on every pass until the role has it
// (TPF-366 with TPF-372: the rig's Applications are there from an earlier
// version, so the first pass applies each; a refused write keeps the install
// due, so every later pass applies it again).
func TestInArgoModeAMissingPatchOnApplicationsFailsEveryDeploymentOfAnyCredentialType(t *testing.T) {
	bullet := rolesBullet(t)
	rig := newRolesRig(t, true, false)
	for pass := 1; pass <= 3; pass++ {
		p := rig.pass(func(program string, args []string) (string, bool) {
			return forbiddenPatch, isApplyOf(program, args, "/argo-app.yaml")
		})
		for _, g := range []string{"ns-a---app1", "ns-a---app2", "ns-a---app3"} {
			got := eventsOf(p, g)
			if len(got) != 1 || got[0].Phase != "HELM_INSTALL" || got[0].FailureClass != "RBAC_FORBIDDEN" {
				t.Errorf("pass %d, %s: events %+v", pass, g, got)
				continue
			}
			// The bullet says so in the words of the event.
			if !says(bullet, []string{"Applications", "every deployment, of any credential type", "whose Application is to be written again", got[0].Phase, got[0].FailureClass, "on every pass until the role has it"}, []string{"patch"}) {
				t.Errorf("the bullet does not say that a missing patch on Applications fails every deployment with %s and %s", got[0].Phase, got[0].FailureClass)
			}
		}
	}
}

// TPF-366: a role that lacks update on the SealedSecrets fails every
// deployment, of any credential type (the SealedSecret of each is replaced as
// a whole on every pass), with SECRETS and RBAC_FORBIDDEN, on every pass after
// the one that created it.
func TestAMissingUpdateOnSealedSecretsFailsEveryDeploymentAfterTheFirstPass(t *testing.T) {
	bullet := rolesBullet(t)
	for _, argo := range []bool{false, true} {
		rig := newRolesRig(t, argo, false)
		for pass := 1; pass <= 3; pass++ {
			p := rig.pass(func(program string, args []string) (string, bool) {
				return forbiddenUpdate, isReplaceOf(program, args, "/reposecret.yaml") || isReplaceOf(program, args, "/ecrreposecret.yaml")
			})
			want := 1
			if pass == 1 {
				want = 0
			}
			for _, g := range []string{"ns-a---app1", "ns-a---app2", "ns-a---app3"} {
				got := eventsOf(p, g)
				if len(got) != want || want == 1 && (got[0].Phase != "SECRETS" || got[0].FailureClass != "RBAC_FORBIDDEN") {
					t.Errorf("argo %v, pass %d, %s: events %+v", argo, pass, g, got)
				}
				if want == 1 && len(got) == 1 && !says(bullet, []string{"every deployment, of any credential type", got[0].Phase, got[0].FailureClass, "after the one that created its SealedSecret"}, []string{"update"}) {
					t.Errorf("the bullet does not say that a missing update fails every deployment with %s and %s", got[0].Phase, got[0].FailureClass)
				}
			}
		}
	}
}

// The watcher reads its Deployment on every pass. A role that can read it and
// finds the watcher as wanted has no upgrade; a role that cannot read it has
// the watcher upgraded on every pass.
func TestARoleThatCannotReadTheWatchersDeploymentUpgradesTheWatcherOnEveryPass(t *testing.T) {
	upgrades := func(readable bool) []int {
		rig := newRolesRig(t, false, false)
		if readable {
			rig.deployment = watcherDeploymentJ
		}
		var out []int
		for pass := 1; pass <= 3; pass++ {
			n := 0
			for _, c := range rig.pass(nil).Full() {
				if c.Program == "tools/helm" && len(c.Args) > 0 && c.Args[0] == "upgrade" && strings.Contains(strings.Join(c.Args, " "), "-- rearm-watcher") {
					n++
				}
			}
			out = append(out, n)
		}
		return out
	}
	if got := upgrades(true); got[0] != 1 || got[1] != 0 || got[2] != 0 {
		t.Errorf("with the Deployment readable the watcher is upgraded %v times in three passes, want 1 0 0", got)
	}
	if got := upgrades(false); got[0] != 1 || got[1] != 1 || got[2] != 1 {
		t.Errorf("without the read the watcher is upgraded %v times in three passes, want 1 1 1", got)
	}
}

// Without the verbs of Helm's release storage the watcher is not installed
// and the only sign is a log line: no event is reported for it. Without the
// verbs on the watcher's Secret the step fails in WATCHER_INSTALL.
func TestAMissingVerbOfHelmsStorageLeavesNoEventAndAMissingSecretVerbLeavesOne(t *testing.T) {
	rig := newRolesRig(t, false, false)
	p := rig.pass(func(program string, args []string) (string, bool) {
		return "Error: secrets is forbidden", program == "tools/helm" && len(args) > 0 && args[0] == "upgrade" && strings.Contains(strings.Join(args, " "), "-- rearm-watcher")
	})
	if got := eventsOf(p, "rearm-watcher"); len(got) != 0 {
		t.Errorf("a failed Helm install of the watcher reports %+v", got)
	}
	rig = newRolesRig(t, false, false)
	p = rig.pass(func(program string, args []string) (string, bool) {
		return forbiddenUpdate, program == "tools/kubectl" && len(args) > 1 && args[0] == "create" && args[1] == "--filename=-"
	})
	got := eventsOf(p, "rearm-watcher")
	if len(got) < 1 || got[0].Phase != "WATCHER_INSTALL" || got[0].FailureClass != "RBAC_FORBIDDEN" {
		t.Errorf("events %+v", got)
	}
}

// A role that lacks list or delete on one of the kinds the cleanup deletes
// fails the cleanup of that deployment with HELM_UNINSTALL and RBAC_FORBIDDEN,
// and the directory is kept. The Application is deleted in the Argo CD modes
// only, so a standalone role needs nothing for it.
func TestARoleThatCannotDeleteOneKindFailsTheCleanupAndKeepsTheDirectory(t *testing.T) {
	bullet := rolesBullet(t)
	for _, argo := range []bool{false, true} {
		for _, kind := range []string{"application", "sealedsecret", "secret"} {
			if kind == "application" && !argo {
				continue
			}
			rig := newRolesRig(t, argo, false)
			deletes := 0
			p := rig.pass(func(program string, args []string) (string, bool) {
				if program == "tools/kubectl" && len(args) > 1 && args[0] == "delete" {
					deletes++
					return "Error from server (Forbidden): " + args[1] + " is forbidden: cannot delete resource", args[1] == kind
				}
				return "", false
			})
			got := eventsOf(p, "ns-a---gone")
			if len(got) != 1 || got[0].Phase != "HELM_UNINSTALL" || got[0].FailureClass != "RBAC_FORBIDDEN" {
				t.Errorf("argo %v, %s: events %+v", argo, kind, got)
				continue
			}
			if !exists(t, "workspace/ns-a---gone") {
				t.Errorf("argo %v, %s: the directory is gone", argo, kind)
			}
			if !says(bullet, []string{"Applications in that namespace", got[0].Phase, got[0].FailureClass, "the directory is kept"}, []string{"list", "delete"}) {
				t.Errorf("the bullet does not say that a missing list or delete fails every cleanup with %s and %s and keeps the directory", got[0].Phase, got[0].FailureClass)
			}
			// The first refused delete ends the cleanup: no later delete.
			want := map[bool]map[string]int{
				false: {"sealedsecret": 1, "secret": 3},
				true:  {"application": 1, "sealedsecret": 2, "secret": 4},
			}[argo][kind]
			if deletes != want {
				t.Errorf("argo %v, %s: %d deletes, want %d", argo, kind, deletes, want)
			}
		}
	}
}
