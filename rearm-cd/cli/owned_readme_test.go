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

// The README section "Objects ReARM CD owns" tells the operator what the agent
// owns, what each refusal means and what to type to get out of one. It is
// pinned line by line, with the names, numbers and messages taken from the
// code, so that a sentence cannot change, go or come without a test failing.

import (
	"fmt"
	"testing"
)

func TestTheReadmeSectionOnTheObjectsTheAgentOwnsSaysOnlyThis(t *testing.T) {
	holdsSection(t, "Objects ReARM CD owns", []string{
		"ReARM CD writes three kinds of objects in the namespace where it keeps its secrets (its own namespace in standalone mode, Argo CD's namespace with Argo CD): a SealedSecret for each deployment (named like the deployment, and `ecr-<name>` for the key pair of a chart in ECR), the plain repository Secret of a chart in ECR, and, with Argo CD, the Application of each deployment. " +
			"In its own namespace it writes the Secret `" + watcherSecretName + "`.",
		"**The record.** For every such object it creates or takes over, ReARM CD keeps the object's cluster id (its uid) in a file `" + objectsFile + "`: in the deployment's directory of the workspace (`/app/workspace/<name>/" + objectsFile + "` in the pod) for the objects of that deployment, the `ecr-<name>` SealedSecret included, and in `/app/" + watcherPath + objectsFile + "` for the Secret `" + watcherSecretName + "`. " +
			"The file holds no secret and is read anew on every pass. " +
			"An object is ReARM CD's own when its uid is the recorded one: it then replaces a SealedSecret or a Secret as a whole and applies an Application with that uid. " +
			"An object of a needed name that is not there is created. " +
			"Every object it writes carries the annotation `" + agentNamespaceAnnotation + "` with the namespace of the agent that wrote it, besides the labels `reliza.io/type: cdresource` and `reliza.io/name`.",
		"**The rules.** A deployment that meets an object it does not own is refused: it is left running, it gets no upgrade, and the instance's page shows the rule. " +
			"The log has one line `object refused` with the rule, the kind and, for `" + string(RuleObjectNotOwn) + "`, the field `record`: `" + string(recordDiffers) + "` when a record names another uid, `" + string(recordNone) + "` when there is no record.",
		"- `" + string(RuleObjectNotOwn) + "`: a SealedSecret, Secret or Application of the name the deployment needs is there and is not ReARM CD's own. " +
			"It was not read and not changed. " +
			"Look at it first (the listing under \"After a restore\"). " +
			"For a SealedSecret or a Secret that is not yours to keep, delete it: ReARM CD makes its own on the next pass. " +
			"To have ReARM CD take over an object that is its own after all, see \"After a restore\". " +
			"Do not delete an Argo CD Application to clear a refusal: an Application with Argo CD's resources finalizer, as every Application of ReARM CD has, removes what it deployed with it.",
		"- `" + string(RuleSecretNotOwn) + "`: the Secret of a deployment's name was not made by the sealed-secrets controller from ReARM CD's own SealedSecret; its content is not used and no credentials are sent anywhere. " +
			"Remove that Secret and the controller makes the right one. " +
			"When the SealedSecret did not change since the controller last looked at it (a chart without credentials, or the deployment of ReARM CD itself), the controller does not notice that a Secret it did not make was removed; " +
			"ReARM CD then writes its SealedSecret once more during its wait, " + fmt.Sprintf("%d seconds", int(unsealAskAgainAfter.Seconds())) + " into it, or at once when the controller reports that it failed, and the controller makes the Secret in the same pass. " +
			"Before upgrading you can check a deployment with `kubectl get secret <name> -n <namespace> -o jsonpath='{.metadata.ownerReferences}'`: it should name a SealedSecret.",
		"- A SealedSecret that the controller cannot open, and a controller that needs more than " + fmt.Sprintf("%d seconds", int(unsealWaitLimit.Seconds())) + ", fail the deployment in the phase `" + PhaseSecrets + "` (the controller's message, or `" + ClassTimeout + "`), on every pass until the cause is gone.",
		"- After the credential type of a component changed from `ECR` to a sealed type, the plain Secret that ReARM CD wrote for the ECR registry stands where the controller wants to make its Secret: the deployment fails with \"" + errEcrSecretInTheWay.Error() + "\". " +
			"Delete that Secret once (`kubectl delete secret <name> -n <namespace>`).",
		"**When the status stays behind.** ReARM CD reads the status the controller writes on a SealedSecret to know that the Secret was made from what ReARM CD wrote last. " +
			"A controller that writes no status is accepted: ReARM CD then goes by the Secret's owner reference alone and logs `" + noStatusMessage + "` once. " +
			"When the status stays behind what ReARM CD wrote for the whole wait, the deployment fails with `" + ClassTimeout + "` and the log has the warning `" + statusBehindMessage + "`. " +
			"First look at the controller (by default the Deployment `sealed-secrets-controller` in `kube-system`: its ready replicas and its arguments). " +
			"If it is down, crash-looping or slow, bring it back and delete nothing: the Secrets that exist keep working, and a deleted one would not be made again while the controller is down. " +
			"Only if it runs and was restarted with status updates turned off (`--update-status=false`) after it had written status, its last status stays on every SealedSecret it had, and every deployment whose SealedSecret changes on every pass (credential types `CREDS` and `ECR`) fails on every pass. " +
			"Then delete those SealedSecrets once (`kubectl delete sealedsecrets.bitnami.com <name> -n <namespace>`); the Secret each controls goes with it (in an Argo CD mode, Argo CD's repository Secret for that chart), and on the next pass ReARM CD makes the SealedSecret again, without a status, and the controller the Secret. " +
			"For the pass in which one is deleted, the instance's page may show `" + string(RuleObjectNotOwn) + "` for that deployment.",
		"**Objects of earlier versions: `adoptObjects`.** An object that is there without a record is taken over (one line `object adopted`) when it carries the two labels with its own name as `reliza.io/name`, names no other agent in `" + agentNamespaceAnnotation + "`, and, with the default `" + string(AdoptKnown) + "`, belongs to a deployment whose chart this workspace downloaded before (`" + LastVersionFile + "` in its directory; for the Secret `" + watcherSecretName + "`, which carries no labels, the watcher's version file). " +
			"That is every object a healthy install of an earlier version holds, so the first pass after an upgrade refuses none of them; one line `objects checked` gives the counts. " +
			"The chart value `adoptObjects` (variable `ADOPT_OBJECTS`) can be set to `" + string(AdoptLabelled) + "`: the labels and the annotation are then enough. " +
			"Set it for one start after a lost or new volume, check the lines `object adopted`, and set it back to `" + string(AdoptKnown) + "`. " +
			"Under `DRY_RUN` nothing is recorded: a dry pass does not look at the objects of a deployment, and the Secret `" + watcherSecretName + "` is taken over for that pass only.",
		"**After a restore.** The record names objects by their cluster ids, and an object that was deleted and made again has a new id. " +
			"If the workspace was kept or copied back while the SealedSecrets, Secrets or Applications in the cluster were made again (a restore of the cluster's objects, a tool, by hand), every such deployment is refused with `" + string(RuleObjectNotOwn) + "` and `record` `" + string(recordDiffers) + "`, and `adoptObjects: " + string(AdoptLabelled) + "` does not change that. " +
			"When no recorded object matches and at least two differ, the log has one warning `" + noRecordMatchesMessage + "`. " +
			"The way out:",
		"1. Look first: `kubectl get sealedsecrets.bitnami.com,secrets,applications.argoproj.io --namespace <secrets namespace> --selector reliza.io/type=cdresource`, and for the watcher `kubectl get secret rearm-watcher --namespace <agent namespace>`. " +
			"They should be the objects of this installation and nobody else's: once the record is gone, ReARM CD takes over what carries its labels under those names.",
		"2. Remove the record: `workspace/<name>/" + objectsFile + "` for one deployment, `" + watcherPath + objectsFile + "` for the watcher, or all at once with `kubectl exec <pod> -n <namespace> -- sh -c 'rm -f /app/workspace/*/" + objectsFile + "'`. " +
			"Nothing else is removed, and ReARM CD need not be stopped.",
		"3. On the next pass ReARM CD applies the rule above again and writes a new record. " +
			"With an empty deployment directory (no `" + LastVersionFile + "`) set `adoptObjects: " + string(AdoptLabelled) + "` for that start.",
		"An empty workspace is still the supported restore (see \"Restoring\" under \"Workspace Backup to S3\"): it has no record, so `adoptObjects: " + string(AdoptLabelled) + "` for one start is all it needs.",
		"**The watcher's Secret after a switch-off.** If the watcher was switched off (`enableWatcher: false`) when this version was first started and is switched on later, the Secret `" + watcherSecretName + "` from before has no record and no version file, and the watcher's install is refused (`" + string(RuleObjectNotOwn) + "`, phase `" + PhaseWatcherInstall + "`). " +
			"Delete that Secret (`kubectl delete secret rearm-watcher -n <namespace>`; nothing reads it while no watcher runs there) or set `adoptObjects: " + string(AdoptLabelled) + "` for one start.",
	})
}
