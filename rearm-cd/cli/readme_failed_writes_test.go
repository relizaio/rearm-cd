package cli

// TPF-365, mutation round 4 (mutant coder): the words of the section "Failed
// writes and where credentials go" of the README, each in the bullet that
// makes the claim. The README lies outside the Docker build context, so the
// test skips when it is absent (as readme_rbac_test.go does).

import (
	"os"
	"strings"
	"testing"
)

func readmeBullets(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Skip("README.md is outside the build context")
	}
	text := string(raw)
	start := strings.Index(text, "\n## Failed writes and where credentials go\n")
	if start < 0 {
		t.Fatal("the README has no section on failed writes")
	}
	section := text[start+1:]
	if end := strings.Index(section[3:], "\n## "); end >= 0 {
		section = section[:end+3]
	}
	bullets := map[string]string{}
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		for _, key := range []string{"writes", "wait", "type", "ecr", "roles"} {
			if _, taken := bullets[key]; taken {
				continue
			}
			if strings.HasPrefix(line, map[string]string{
				"writes": "- A write to the cluster that fails",
				"wait":   "- ReARM CD waits",
				"type":   "- The credential type",
				"ecr":    "- The chart address of a component with ECR credentials",
				"roles":  "- If you install ReARM CD with roles of your own",
			}[key]) {
				bullets[key] = line
			}
		}
	}
	if len(bullets) != 5 {
		t.Fatalf("the section holds %d of its five bullets", len(bullets))
	}
	return bullets
}

func TestTheReadmeSaysWhatAFailedWriteDoesAndHowLongTheWaitIs(t *testing.T) {
	b := readmeBullets(t)
	for key, wants := range map[string][]string{
		"writes": {
			"(a SealedSecret, the repository Secret, an Argo CD Application, the Secret `rearm-watcher`) fails the deployment at once",
			"the phase `SECRETS`, `HELM_INSTALL` or `WATCHER_INSTALL`",
			"the agent starts no further command for that deployment in that pass",
			"A kubectl message in the report passes the same output rule as every other line.",
			"An Application that was not written is not recorded as installed and is tried again on the next pass.",
		},
		"wait": {"waits at most 60 seconds per deployment for the sealed-secrets controller"},
		"type": {
			"(`CREDS`, `ECR`, `NOCREDS`) is the one ReARM answers",
			"an answer this version does not know fails the deployment before anything is written",
			"The login goes to the host of the chart address, and the `url` stored in a Secret is not read.",
		},
		"ecr": {
			"`<12 digits>.dkr.ecr.<region>.amazonaws.com` (also `dkr.ecr-fips`, also `.amazonaws.com.cn`), in any case, with or without a port; the region is taken from it.",
			"Another form is refused with the rule `ECR_ADDRESS`: the deployment is left as it runs and the instance's page shows the refusal.",
		},
	} {
		for _, want := range wants {
			if !strings.Contains(b[key], want) {
				t.Errorf("the %s bullet does not say %q:\n%s", key, want, b[key])
			}
		}
	}
}

func TestTheReadmeNamesEveryVerbAndEveryClassOfTheRolesBullet(t *testing.T) {
	bullet := readmeBullets(t)["roles"]
	for _, want := range []string{
		"It sends no `patch` on Secrets and SealedSecrets and no `update` on Applications.",
		"A role that lacks `update` fails every deployment, of any credential type, with `SECRETS` and `RBAC_FORBIDDEN` on every pass after the one that created its SealedSecret.",
		"(`kubectl delete --selector`), which needs `list` and `delete` on Secrets, SealedSecrets and Applications in that namespace;",
		"without them every cleanup fails with `HELM_UNINSTALL` and `RBAC_FORBIDDEN` and the directory is kept.",
		"Helm keeps its release records as Secrets:",
		"an install or upgrade of the watcher needs `get`, `list`, `create`, `update` and `delete` on Secrets (Helm's release storage) in that namespace,",
		"without the verbs of Helm's storage the watcher is not installed or upgraded, and the only sign is a log line.",
	} {
		if !strings.Contains(bullet, want) {
			t.Errorf("the roles bullet does not say %q:\n%s", want, bullet)
		}
	}
	// TPF-366: patch is the verb of the apply of an Application only; update
	// the verb of the replace of a SealedSecret or a Secret.
	if n := strings.Count(bullet, "`patch`"); n != 3 {
		t.Errorf("`patch` is named %d times, want 3 (the verbs on Applications, the kinds it is not sent on, the role that lacks it on Applications)", n)
	}
	if n := strings.Count(bullet, "`update`"); n != 6 {
		t.Errorf("`update` is named %d times, want 6 (the verbs on Secrets and SealedSecrets, the kind it is not sent on, the role that lacks it, the Secret rearm-watcher, Helm's storage, the cut-short upgrade)", n)
	}
}
