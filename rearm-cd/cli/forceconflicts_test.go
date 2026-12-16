package cli

import (
	"reflect"
	"testing"
)

// The flag is an operator escape hatch for a wedged deployment, so the default
// must stay off: forcing conflicts makes ReARM CD silently overwrite fields
// another manager owns.
func TestHelmForceConflictsFlagDefaultsOff(t *testing.T) {
	orig := ForceConflicts
	defer func() { ForceConflicts = orig }()

	ForceConflicts = false
	if got := helmForceConflictsArgs(); len(got) != 0 {
		t.Fatalf("expected no flags when disabled, got %q", got)
	}
}

func TestHelmForceConflictsFlagWhenEnabled(t *testing.T) {
	orig := ForceConflicts
	defer func() { ForceConflicts = orig }()

	ForceConflicts = true
	if got := helmForceConflictsArgs(); !reflect.DeepEqual(got, []word{"--server-side=true", "--force-conflicts"}) {
		t.Fatalf("unexpected flags %q", got)
	}
}

// Guards both upgrade sites: the two flags stand right after --install when
// enabled, are absent when not, and the release name stays an argument of its
// own after the "--".
func TestHelmForceConflictsComposesIntoValidCommand(t *testing.T) {
	withAgentState(t)
	// The watcher's install writes its values file under workspace/.
	t.Chdir(t.TempDir())
	t.Setenv("REARM_URI", "https://hub.example.com")
	withWatcherConfig(t, "", "0.1.25", "oci://registry.example.com/library/rearm-watcher")
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.program == KubectlApp && c.args[0] == "get" && !holdsExactArg(c.args, "--ignore-not-found") {
			return runResult{Stdout: "NAME\nns-a\n"}, nil
		}
		return runResult{}, nil
	})
	for _, enabled := range []bool{true, false} {
		ForceConflicts = enabled
		r.reset()
		InstallHelmChart(goldenDir, goldenDeployment())
		installWatcherRoutine("a")
		var upgrades []rec
		for _, c := range helmOnly(r) {
			// The pull of the watcher's chart (TPF-371) is no upgrade.
			if c.Args[0] == "upgrade" {
				upgrades = append(upgrades, c)
			}
		}
		if len(upgrades) != 2 {
			t.Fatalf("expected two upgrades, got %v", upgrades)
		}
		for i, release := range []string{goldenChart, "rearm-watcher"} {
			args := upgrades[i].Args
			hasForce := len(args) > 3 && args[2] == "--server-side=true" && args[3] == "--force-conflicts"
			if hasForce != enabled {
				t.Fatalf("enabled=%v: %q", enabled, args)
			}
			if !enabled {
				for _, a := range args {
					if a == "--force-conflicts" || a == "--server-side=true" {
						t.Fatalf("flag leaked while disabled: %q", args)
					}
				}
			}
			if args[len(args)-2] != release || args[len(args)-3] != "--" {
				t.Fatalf("release name not intact: %q", args)
			}
		}
	}
}

// helm 4 rejects --force-conflicts unless the upgrade is server-side, and its
// --server-side default ("auto") follows the previous release, so a release
// last written client-side fails with "forceConflicts enabled when
// serverSideApply disabled". The flags must always carry --server-side=true.
func TestHelmForceConflictsForcesServerSideApply(t *testing.T) {
	orig := ForceConflicts
	defer func() { ForceConflicts = orig }()

	ForceConflicts = true
	got := helmForceConflictsArgs()
	hasForce, hasServerSide := false, false
	for _, w := range got {
		hasForce = hasForce || w == "--force-conflicts"
		hasServerSide = hasServerSide || w == "--server-side=true"
	}
	if hasForce && !hasServerSide {
		t.Fatalf("--force-conflicts without --server-side=true: %q", got)
	}
}
