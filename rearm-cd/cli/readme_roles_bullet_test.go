/*
The MIT License (MIT)

Copyright (c) 2022-2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package cli

// The README bullet on roles of your own is the text the operator writes a
// Role from and reads the audit log against. Its claims about requests are
// tied to the passes by the roles tests; this test holds the whole bullet,
// sentence by sentence, so that a sentence cannot change, go or come without a
// test failing. Names the code has are taken from the code.

import (
	"strings"
	"testing"
)

func TestTheReadmeBulletOnRolesOfYourOwnSaysOnlyThis(t *testing.T) {
	want := []string{
		"- If you install ReARM CD with roles of your own, the role in the namespace where it keeps its secrets needs more than the writes",
		"In standalone mode that is the namespace of the agent; with Argo CD (`" + string(NewArgoMode) + "` or `" + string(ExistingArgoMode) + "`) it is Argo CD's namespace, and the agent's own namespace is a second one, described below",
		"The agent reads each registry object before it writes it (`kubectl get`), creates it with `kubectl create` when it is absent, replaces its own SealedSecret or Secret as a whole with `kubectl replace`, which reads the object and sends one update, and applies its own Application with `kubectl apply`, which reads it and sends a patch (see \"Objects ReARM CD owns\" below): `get`, `create` and `update` on Secrets and SealedSecrets, and `get`, `create` and `patch` on Applications",
		"It sends no `patch` on Secrets and SealedSecrets and no `update` on Applications",
		"A role that lacks `update` fails every deployment, of any credential type, with `" + PhaseSecrets + "` and `" + ClassRbacForbidden + "` on every pass after the one that created its SealedSecret",
		"With Argo CD the agent writes the Application of a deployment only when an install is due (a new chart version or new values, a missing Application, or an install that did not succeed, which stays due on every pass until it succeeds), and on the other passes reads it by name (`get` on Applications); so there a missing `patch` on Applications fails every deployment, of any credential type, whose Application is to be written again, with `" + PhaseHelmInstall + "` and `" + ClassRbacForbidden + "`, on every pass until the role has it",
		"The cleanup of a deployment that left the plan deletes those objects with a selector (`kubectl delete --selector`), which needs `list` and `delete` on Secrets, SealedSecrets and Applications in that namespace; without them every cleanup fails with `" + PhaseHelmUninstall + "` and `" + ClassRbacForbidden + "` and the directory is kept",
		"With Argo CD, `kubectl delete` of an Application also sends `watch` while it waits for Argo CD to remove it; a role without `watch` sees refused requests in the audit log, which is expected and harmless once the Application is gone",
		"The watcher is a separate matter and lives in the agent's own namespace, which is the same as the namespace above only in standalone mode",
		"There the agent reads and writes the Secret `" + watcherSecretName + "` (`get`, `create` and `update`), and Helm keeps its release records as Secrets: an install or upgrade of the watcher needs `get`, `list`, `create`, `update` and `delete` on Secrets (Helm's release storage) in that namespace, besides what the watcher chart itself creates",
		"Without the Secret verbs the watcher step fails with `" + PhaseWatcherInstall + "` and `" + ClassRbacForbidden + "`; without the verbs of Helm's storage the watcher is not installed or upgraded, and the only sign is a log line",
		"Every pass the agent also reads the Deployment `" + watcherDeploymentName + "` (`get` on Deployments in that namespace) to see whether the watcher is current; a role without `get` there has the watcher upgraded on every pass",
		"A watcher upgrade that was cut short by a missing `update` leaves its release in `pending-upgrade`, and later upgrades fail with \"another operation is in progress\" until it is repaired by hand (`helm rollback`)",
		"With Argo CD the agent looks for Argo CD only at start: when `argoNamespace` is set it reads the ConfigMap `" + argoSettingsName + "` there by name (`get` on ConfigMaps there); when `argoNamespace` is empty, in `" + string(ExistingArgoMode) + "` it reads nothing by name and only lists ConfigMaps in all namespaces, and in `" + string(NewArgoMode) + "` it reads `" + argoSettingsName + "` by name in the namespace `argocd` (`get` on ConfigMaps there) and lists ConfigMaps in all namespaces only when `argocd` holds no `" + argoSettingsName + "`; so a role of your own then needs a cluster-wide `list` on ConfigMaps for the start; without it the agent does not start and its log says to set `argoNamespace`.",
	}
	got := strings.Split(readmeBullets(t)["roles"], ". ")
	for i := 0; i < len(got) || i < len(want); i++ {
		g, w := "", ""
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("the roles bullet, sentence %d is\n%q\nwant\n%q", i+1, g, w)
		}
	}
}
