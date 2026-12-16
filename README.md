# ReARM CD

ReARM CD is a tool that acts as an agent on the Kubernetes side to connect the instance to [ReARM](https://rearmhq.com). The deployments to the instance may be then controlled from ReARM.

The recommended way to install is to use included Helm Chart (Will be available soon).

## Prerequisites

ReARM CD requires [Bitnami Sealed Secrets](https://github.com/bitnami-labs/sealed-secrets) to be installed in your cluster before installation.

Install Sealed Secrets using Helm:
```bash
helm install sealed-secrets -n kube-system --set-string fullnameOverride=sealed-secrets-controller oci://registry.relizahub.com/library/sealed-secrets
```

For more information, see the [Sealed Secrets Helm Chart documentation](https://github.com/bitnami-labs/sealed-secrets#helm-chart).

## Installation via Helm Chart
1. Create namespace
```
kubectl create namespace rearm-cd
```
2. Create secret
```
kubectl create secret generic rearm-cd --from-literal=REARM_APIKEYID=your-rearm-api-id --from-literal=REARM_APIKEY=your-rearm-api-key --from-literal=REARM_URI=your-rearm-uri -n rearm-cd
```
3. Install Helm Chart
```
helm install -n rearm-cd rearm-cd oci://registry.relizahub.com/library/rearm-cd
```

## Argo CD modes

The chart value `mode` (variable `MODE`) is one of three words. `STANDALONE`, the default, installs each chart with `helm upgrade --install`. `EXISTING_ARGO` writes one Argo CD Application per chart for an Argo CD that is already installed. `NEW_ARGO` does the same and first installs Argo CD when it is not there. Any other text runs as `EXISTING_ARGO`, with the warning `unknown MODE, running as EXISTING_ARGO` at start.

ReARM CD in the modes `EXISTING_ARGO` and `NEW_ARGO` finds Argo CD by its settings ConfigMap `argocd-cm`, not by texts in listings of pods and Secrets.

- The chart value `argoNamespace` (variable `ARGO_NAMESPACE`) is the namespace Argo CD runs in. Set it. When it is empty in `EXISTING_ARGO`, ReARM CD uses the one namespace of the cluster that holds a ConfigMap `argocd-cm` and logs a warning; when there is none or more than one, it does not start and its log says why. When it is empty in `NEW_ARGO`, ReARM CD uses the namespace `argocd`, where it installs Argo CD, and never a namespace it found: if `argocd` holds no Argo CD and another namespace holds a ConfigMap `argocd-cm`, it installs nothing and does not start until `argoNamespace` is set. If your `NEW_ARGO` installation uses an Argo CD outside `argocd`, set `argoNamespace` to its namespace before the upgrade.
- In `EXISTING_ARGO` with `argoNamespace` empty, ReARM CD takes the one namespace that holds a ConfigMap `argocd-cm`, whoever made it; set the value so that nothing in the cluster takes part in the choice.
- When ReARM CD does not start because another namespace holds a ConfigMap `argocd-cm`, look at what that namespace holds before you name it: a ConfigMap of that name is not an Argo CD.
- A value of `argoNamespace` that is not a namespace name stops ReARM CD at start. Every stop at start is one log line `rearm-cd cannot start` whose field `reason` says why it stops.
- `NEW_ARGO` installs Argo CD into `argoNamespace` when it is set (default `argocd`, as before).
- ReARM CD does not depend on the Secret `argocd-initial-admin-secret`. You can remove it as Argo CD's documentation advises.
- ReARM CD keeps the SealedSecrets and Secrets of the registry credentials and the Applications in Argo CD's namespace.
- `EXISTING_ARGO` works with `rbac.namespaces`: set `argoNamespace` and list that namespace. `NEW_ARGO` needs the cluster-wide form, because Argo CD's chart holds cluster-wide objects.
- If you install ReARM CD with roles of your own: it needs `get` on `configmaps` and on `applications.argoproj.io` in Argo CD's namespace, and no longer needs to list pods or Secrets in all namespaces. With `argoNamespace` empty it needs `list` on `configmaps` in all namespaces (in `NEW_ARGO`: `get` on `configmaps` in `argocd`, and the listing only at a start that finds no Argo CD there).
- ReARM CD applies an Application when the chart version or the values change, when the Application is missing, or when an install it had started did not succeed. A hand edit of an Application is therefore not reverted within seconds; it stays until the next change of the plan.
- An install that did not succeed is tried again on every pass until it succeeds, and the failure stays on the instance's page for as long as it lasts. This holds for an Application that could not be written or was refused, and in every mode for an install whose values could not be resolved, for example while ReARM could not be reached. In the mode `STANDALONE` a `helm upgrade` that itself failed is not repeated until the version or the values change.
- ReARM CD creates a missing destination namespace when it installs, not on every pass. If you delete a destination namespace by hand while nothing is to be installed, create it again and sync the Application in Argo CD; otherwise ReARM CD makes it at the next change of the plan. In the mode `STANDALONE` nothing changes.
- Changing `argoNamespace` moves nothing. The SealedSecrets and Secrets labelled `reliza.io/type=cdresource` stay in the old namespace, and those Secrets hold the registry logins: delete them by hand once ReARM CD runs with the new namespace. Do not delete an old Application as it is: it carries Argo CD's resources finalizer, and deleting it removes what it deployed. Remove the finalizer first with `kubectl patch applications.argoproj.io <name> -n <old namespace> --type=merge -p '{"metadata":{"finalizers":null}}'`, then delete it.

## October 2026 eMudhra CA compromise: upgrade to the fixed images
The private keys of eight eMudhra intermediate CAs were compromised (https://emudhra.we-have-a-problem.com/); the TLS clients inside ReARM CD and the watcher (the agent, the rearm CLI, helm) check no revocation, so every image built before the fix accepts a certificate an attacker can mint for ReARM, for a Helm chart repository or for an OCI registry the agent pulls from. The fixed images are the `rearm-cd-app` and `rearm-watcher-app` tags the charts pin from chart versions `rearm-cd` > 0.4.3 and `rearm-watcher` > 0.1.24 on (the first fixed tags are named in the release notes of those chart versions); each carries the marker file `/trust-gate-ok` (`kubectl exec <pod> -- cat /trust-gate-ok`), written only when the build's trust-store gate passed. Upgrade with `helm upgrade -n rearm-cd rearm-cd oci://registry.relizahub.com/library/rearm-cd` (the watcher is a sub-chart of rearm-cd when `enableWatcher` is true). Check inside the pod: `kubectl exec <pod> -- sh -c 'apk add --no-cache curl >/dev/null; curl -sS https://dv-g3b-emudhra.we-have-a-problem.com/; echo exit $?'` must print a certificate error and `exit 60`; any HTTP answer means the store still trusts the compromised chain. Your nodes' OS stores (kubelet image pulls, any curl on the host): Ubuntu `apt-get update && apt-get install -y --only-upgrade ca-certificates` (20260816ubuntu0.<release>.1); Debian the page's `sed` on /etc/ca-certificates.conf plus `update-ca-certificates`; Alpine `apk upgrade ca-certificates ca-certificates-bundle` (20261020-r0).

## RBAC Configuration

ReARM CD can be installed in two forms. The chart's default is the
cluster-wide form.

| | Cluster-wide (the chart's default) | Namespace-scoped (`rbac.namespaces`) |
|---|---|---|
| What ReARM CD may do | everything on every object of the cluster | everything inside the listed namespaces, their Secrets and roles included; nothing outside them, nothing cluster-wide. With `mode: EXISTING_ARGO` this limits ReARM CD's own service account, not what Argo CD applies for it (below) |
| Namespaces of deployments | created when missing | must exist and be listed before a deployment is planned; adding one is a `helm upgrade` of ReARM CD by a cluster administrator. With `mode: EXISTING_ARGO`, Argo CD deploys into any existing namespace its project allows (below) |
| Charts with cluster-wide objects (CRDs, ClusterRoles, webhooks, classes) | installed | cannot be installed by ReARM CD. With `mode: EXISTING_ARGO`, Argo CD installs them unless its project forbids cluster-scoped kinds (below) |
| `mode: EXISTING_ARGO` | works | works when `argoNamespace` is set and that namespace is listed; Argo CD applies the Applications with its own rights (below) |
| `mode: NEW_ARGO` | works | does not work |
| Sealing certificate | read directly | needs `deploy/sealed-secrets-rbac.yaml` applied once (below) |
| Watcher | watches the planned namespaces that exist | is updated only while every planned namespace exists and is listed |
| Upgrades of ReARM CD by ReARM | applied by ReARM CD itself in the mode `STANDALONE` | fail in the mode `STANDALONE`; upgrade ReARM CD by hand with `helm upgrade` (below) |

**We recommend the namespace-scoped install wherever these limits fit.** A
mistake in a plan, a chart or its values, or a misuse of ReARM CD's service
account, then reaches the listed namespaces and not the whole cluster, when
ReARM CD installs without Argo CD. With `mode: EXISTING_ARGO`, a mistake in a
plan, a chart or its values reaches only as far as Argo CD's project allows,
and a misuse of ReARM CD's service account is not bounded by the project
(below). The default stays cluster-wide so that existing installations keep
working. After `helm install` and `helm upgrade` the chart
prints which form is installed.

**The bound is only as strong as the listed namespaces.** ReARM CD holds
every right in each listed namespace, so it can run a Pod as any service
account there. Do not list a namespace whose service accounts hold rights
beyond it, such as `kube-system` or the namespace of an operator or
controller; for the sealing certificate, apply
`deploy/sealed-secrets-rbac.yaml` instead of listing `kube-system`. Argo
CD's own namespace, which `mode: EXISTING_ARGO` needs listed, is usually one
(below). Enforce Pod Security admission on each listed namespace: `baseline`,
or `restricted` where every pod there meets it. ReARM CD's own pod and the
watcher's do not meet `restricted`, so ReARM CD's own namespace takes
`baseline`. Without Pod Security admission, ReARM CD and the charts it
installs can start privileged Pods, which reach the node.

**With `mode: EXISTING_ARGO`.** ReARM CD writes one Argo CD Application per
chart, in Argo CD's project `default`, and Argo CD installs the chart with
Argo CD's own rights. The namespace-scoped form then limits ReARM CD's service
account only: Argo CD installs into any namespace and creates any cluster-scoped
object its project allows, and Argo CD's built-in project `default` allows all
of them. ReARM's own entry for ReARM CD also becomes an Application,
`rearm-cd---rearm-cd` with the destination namespace `rearm-cd`; from it Argo
CD installs a second ReARM CD with the chart's default values, which is
cluster-wide and can upgrade the release `rearm-cd` in that namespace to those
values. This holds in the cluster-wide form as well. Our advice: restrict the
project `default` of the Argo CD that ReARM CD uses. Edit its AppProject, do
not replace it, so that its other fields, `spec.sourceRepos` among them, stay.
Give `spec.destinations` one entry per namespace ReARM CD deploys into, each with
the server `https://kubernetes.default.svc`, which ReARM CD's Applications
name; leave out `rearm-cd`, the destination of ReARM's own entry wherever
ReARM CD is installed, and Argo CD's own namespace. Give
`spec.clusterResourceWhitelist` no entry, so that no cluster-scoped kind is
allowed. For deployments into `staging` and `production`:

```yaml
spec:
  destinations:
    - server: https://kubernetes.default.svc
      namespace: staging
    - server: https://kubernetes.default.svc
      namespace: production
  clusterResourceWhitelist: []
```

This changes the project for every other Application in it. ReARM CD only
writes the Application: what Argo CD then refuses is shown in Argo CD, not on
the instance's page in ReARM. The project bounds what ReARM CD deploys from
plans and charts. It does not bound a misuse of ReARM CD's service account:
Argo CD's namespace must be listed for this mode, so that account holds every
right there, Argo CD's AppProjects and settings included, and can widen the
project or name another, and so reach the whole cluster through Argo CD.

**Upgrades of ReARM CD in the namespace-scoped form.** ReARM lists ReARM CD's
own chart for the release `rearm-cd` in the namespace `rearm-cd`, with the
chart's default values. Those values ask for the cluster-wide role, so in the
namespace-scoped form the upgrade fails (`UPGRADE FAILED`, the ClusterRole is
forbidden), changes nothing, and is not tried again until ReARM names another
chart version. ReARM CD reports it as a failed deployment, and ReARM may
meanwhile show the newer chart for the namespace `rearm-cd`; `helm list -n
rearm-cd` shows the chart that runs. A cluster administrator upgrades ReARM CD
by hand, with the values of the install:
`helm upgrade -n rearm-cd rearm-cd oci://registry.relizahub.com/library/rearm-cd --version <version> -f <values file>`.
With `mode: EXISTING_ARGO` the paragraph above applies instead.

You can customize the RBAC configuration via Helm values:

### Disable RBAC Resource Creation

If you want to manage RBAC resources separately:

```yaml
rbac:
  createServiceAccount: true # set this to false if you want to "bring your own" service account
  createClusterRole: false
  createClusterRoleBinding: false
  serviceAccountName: "my-existing-service-account"
```

### Namespace-Scoped Permissions

To restrict ReARM CD to specific namespaces instead of cluster-wide access, set `rbac.namespaces`:

```yaml
rbac:
  namespaces:
    - rearm-cd      # Required: ReARM CD's own namespace
    - default
    - staging
    - production
```

When `rbac.namespaces` is set:
- Namespace-scoped **Roles** and **RoleBindings** are created in each listed namespace
- **ClusterRole** and **ClusterRoleBinding** are not created
- ReARM CD cannot access resources outside the listed namespaces
- **Important:** You must include the namespace where ReARM CD itself runs (the release namespace) for normal operations

### Sealed Secrets RBAC for Namespace-Scoped Mode

When using namespace-scoped RBAC, ReARM CD needs read-only access to the `sealed-secrets-controller` service in `kube-system` for certificate retrieval. This is provided as a standalone YAML file (`deploy/sealed-secrets-rbac.yaml`) that must be applied separately — it is not part of the Helm chart to avoid permission issues during self-upgrades.

Before applying, if using all-default values run

```bash
kubectl apply -f https://raw.githubusercontent.com/relizaio/rearm-cd/refs/heads/main/deploy/sealed-secrets-rbac.yaml
```

Otherwise, edit `deploy/sealed-secrets-rbac.yaml` to match your service account name and namespace, then apply:
```bash
kubectl apply -f deploy/sealed-secrets-rbac.yaml
```

The default service account name follows the pattern `<namespace>-<release>-rearm-cd` (e.g., `rearm-cd-rearm-cd-rearm-cd` for namespace=rearm-cd, release=rearm-cd). If you set a custom `rbac.serviceAccountName`, use that value instead.

Earlier versions of `deploy/sealed-secrets-rbac.yaml` also let ReARM CD read
the Secret `sealed-secrets-key` in `kube-system`, which is the controller's
private sealing key where it bears that name. ReARM CD never reads it. If you
applied an earlier version, apply the file again; this replaces the Role's
rules. Then check that ReARM CD's service account cannot read that Secret:
`kubectl auth can-i get secrets/sealed-secrets-key -n kube-system --as=system:serviceaccount:rearm-cd:rearm-cd-rearm-cd-rearm-cd`
must answer `no`. If it answers `yes`, remove the rule on `secrets` from the
Role `rearm-cd-sealed-secrets` in `kube-system`, for example with
`kubectl edit role rearm-cd-sealed-secrets -n kube-system`.

### Security Considerations

- Namespace-scoped RBAC keeps ReARM CD's service account from creating ClusterRoles or granting itself access to other namespaces. With `mode: EXISTING_ARGO` it does not: Argo CD's namespace is listed, so the service account may change Argo CD's AppProjects and have Argo CD create ClusterRoles for it; a restricted project bounds only what plans and charts deploy (see "With `mode: EXISTING_ARGO`" above). In every mode it holds only while no listed namespace is a way out of it (see "The bound is only as strong as the listed namespaces" above)
- Kubernetes RBAC is deny-by-default and additive only
- ReARM CD requires full permissions (`*` verbs on `*` resources) within its allowed namespaces to manage Helm charts, secrets, and deployments

### Sample Full RBAC controlled Installation for ReARM deployment
Create rearm-cd-values.yaml with the following content:

```yaml
rbac:
  createClusterRole: false
  createClusterRoleBinding: false
  namespaces:
    - rearm-cd
    - rearm
    - dtrack
```

```bash
kubectl create ns rearm-cd rearm dtrack
helm install sealed-secrets -n kube-system --set-string fullnameOverride=sealed-secrets-controller oci://registry.relizahub.com/library/sealed-secrets
kubectl create secret generic rearm-cd --from-literal=REARM_APIKEYID=your-rearm-api-id --from-literal=REARM_APIKEY=your-rearm-api-key --from-literal=REARM_URI=your-rearm-uri -n rearm-cd
helm install -n rearm-cd -f rearm-cd-values.yaml rearm-cd oci://registry.relizahub.com/library/rearm-cd
kubectl apply -f https://raw.githubusercontent.com/relizaio/rearm-cd/refs/heads/main/deploy/sealed-secrets-rbac.yaml
```

## Dry Run Mode

To enable dry run mode, set the `DRY_RUN` environment variable to `true`:

```
DRY_RUN=true
```

In this mode ReARM CD changes nothing: it writes nothing to its volume (`workspace/`), starts no command that changes the cluster, and sends nothing to ReARM. It reads the deployment data, the cluster and its own files, and it logs. Each command that would change the cluster is logged with the program and its argument list, one argument after another; an argument that holds a blank, a quote or a control character is shown in double quotes. An input or a variable that holds a credential is named on the line and never shown, and a registry user name is printed as `[REDACTED]`.

- For each deployment and pass it logs one line that begins `DRY_RUN`: `DRY_RUN: would download and install` (with the deployment name, the namespace, the recorded and the planned version) when the recorded version is not the planned one or the unpacked chart is absent; `DRY_RUN: would install, no release yet` when the chart is as recorded but no release exists; and `DRY_RUN: chart version unchanged; a change of values is not looked at under dry run`. A change of values alone is not shown, and no chart is downloaded, no Helm command line is built and no registry login is read.
- The cleanup of deployments that left the plan logs the commands it would run, and then `DRY_RUN: would remove the directory`; nothing is removed.
- Nothing reaches ReARM: no chart report, no failure or refusal report (one line `DRY_RUN: would report` gives the count), no certificate registration. The instance's page in ReARM stands still, as if the agent were stopped. A dry run does not evaluate the chart rules `CHART_NO_DIGEST` and `CHART_DIGEST`: it pulls no chart and compares none. For a chart that a pass without `DRY_RUN` would refuse it logs the same one of the three lines above as for any other chart: `DRY_RUN: would download and install` when the recorded version is not the planned one or the unpacked chart is absent, and otherwise `DRY_RUN: would install, no release yet` or the `chart version unchanged` line. No `chart refused` line appears, and `withoutDigest` and `digestMismatch` of the line `export checked` are 0 in a dry run whatever the charts are. So a dry run is no preview of these refusals. Read those refusals from a pass without `DRY_RUN`.
- In `NEW_ARGO` an Argo CD that is not there is not installed under dry run: the install is logged, Argo CD is then not found, and the agent stops at start.
- The backup, when enabled, keeps running under dry run: it reads the volume and uploads, and changes none of the three places above.
- A file `reposecret.yaml` that a version before the typed secrets wrote for a chart in ECR is removed in the first pass that is not a dry run.

A dry run is therefore a look without side effects, and it is no way to make the agent stop managing a deployment: it removes no directory, so the first pass without `DRY_RUN` uninstalls the release (with Argo CD: deletes the Application) of a deployment that left the plan and then removes its directory. Two ways keep a release running that ReARM CD should leave alone. Set its deployment to the type `NONE` on ReARM: it is then neither upgraded nor uninstalled for as long as it stays on the plan with that type. To take it off the plan as well and keep the release, set it to the type `NONE` first, then delete the file `recorded-deployed-data.json` in its directory under `workspace/` on the agent's volume, then take it off the plan; the agent then removes the directory and the registry objects it applied for that deployment, uninstalls no release and deletes no Application (with Argo CD the Application that stays no longer has the repository entry and login the agent applied for it).

**If the agent ran an earlier version with `DRY_RUN=true`**, that version downloaded charts, rewrote its files, recorded logged installs as done and removed the directories of deployments it would have uninstalled, while their releases kept running. Before you switch `DRY_RUN` off: delete the file `last_version` in every directory under `workspace/` and the file `workspace/watcher/lastKnownWatcherHelmVersion`, so that the next pass installs every deployment once; and compare `helm list --all-namespaces` with the plan for releases whose directory the earlier dry run removed.

## Debug Logging

To enable debug level logging, set the `LOG_LEVEL` environment variable to `debug`:

```
LOG_LEVEL=debug
```

This will output additional diagnostic information such as custom values resolution details and other internal state.

No log level prints a password, a key, a token or the answers of the ReARM hub; for an answer, its length is logged. A registry user name is an identifier and is not masked: it can appear where a tool prints it in its own output.

## Strict image mode

Off by default. The check works in `mode: STANDALONE`. In an Argo CD mode (`EXISTING_ARGO`,
`NEW_ARGO`) the check is not available: while `strictImages` is true the agent writes no
Application, so no deployment is installed or updated, and each one is shown as failed in
ReARM. Leave the value false in an Argo CD mode.

With `strictImages: true` in the chart values of ReARM CD (mode STANDALONE), a deployment is
installed only when every container image in the manifests Helm is about to apply

- is registered on ReARM for this instance and namespace, and
- is written with its digest (`name@sha256:...` or `name:tag@sha256:...`), and that digest is
  the registered one.

The check runs inside the install itself, as a Helm post-renderer (`rearm devops checkimages`),
so what is checked is exactly what Helm applies: templates, hooks, test hooks and sub-charts.
Files in a chart's `crds/` directory are checked before the install.

When a deployment fails the check, nothing of the chart is installed. The instance page in
ReARM shows a failed deployment that says strict image mode refused it and lists the images
with the reason for each (for example NOT_IN_OBOM, NO_DIGEST_IN_REFERENCE, DIGEST_MISMATCH).
The agent's log has the same lines (`image check refused`). The install is tried again on every
pass and goes through as soon as the images are registered or the chart is fixed. Other
deployments are not affected. A check that could not run (the hub did not answer, the chart
does not render, the agent image has no check) installs nothing either, is shown as
"could not check" and is tried again on every pass. A dry run (`DRY_RUN=true`) builds no Helm
command line, so it checks no image and shows no verdict of this mode.

Before you turn it on:

- Third-party images (databases, sidecars, operators, the images of hooks and of `helm test`)
  must be registered on ReARM like your own.
- A chart whose templates cannot write a digest into the image field is refused. Many charts
  build the image from separate repository and tag values; check that yours takes
  `tag@sha256:...` or a digest value.
- A chart that renders no object at all is refused.
- Do not turn it on in an Argo CD mode. The value is not ignored there: the agent writes no
  Application while it is true, every install and update of every deployment waits, and each
  deployment that has one waiting is shown as failed in ReARM with that reason. Applications
  written earlier keep running under Argo CD, unchecked. Installs go ahead again once the value
  is false.
- It needs an agent image that ships the Helm plug-in `rearm-checkimages` and a ReARM CLI with
  `devops checkimages` (see the release notes). On an older image every install is refused
  with "could not check".
- The agent's key must be an instance or cluster key (it is, in a standard installation).

When ReARM upgrades the agent itself:

- The values of that install come from ReARM: this chart's defaults and the `CUSTOM_VALUES`
  that ReARM holds for the agent's own deployment. Values given to helm by hand (`--set`,
  `-f`) are not carried over. This is so for every value of the chart, with the mode on or
  off.
- While the mode is on, the agent keeps `strictImages` true in its own install, whatever
  ReARM's values say, and says so in its log (`strict image mode is kept on for the own
  release`). ReARM's values can turn the mode on. Setting `strictImages` to false there does
  not turn it off: run `helm upgrade` by hand on the cluster for that, and for the mode to stay
  off the agent's values on ReARM must not say true. The chart writes every value as one quoted
  text, so no value can add a line to what that install applies. This keeps the mode from being
  lost or dropped through a value. It is not a protection against someone who may change the
  agent's settings on ReARM (see below).
- This holds for an agent installed as the release `rearm-cd`, as the commands in this README
  do. An agent installed under another release name does not keep the mode this way.
- An agent that runs in another namespace than `rearm-cd`: ReARM still installs its ReARM CD
  entry into the namespace `rearm-cd`, as an ordinary deployment. Strict image mode is not
  carried over to that second release.
- ReARM must list a ReARM CD chart that has the `strictImages` value. While it lists an older
  chart, or an older version is planned, the agent does not install it: the agent's own
  deployment is shown as failed in ReARM with that reason, the agent keeps running as it is,
  and other deployments are not affected. Until then a strict agent does not upgrade itself,
  security fixes included: upgrade it by hand with `helm upgrade`, keeping `strictImages`
  true.
- The agent's other settings are not guarded. Anyone who may change the deployment settings
  of this cluster on ReARM (the plan and the properties of the cluster's instance or of the
  agent's namespace) can set the agent's values there, and with them the chart and the image
  of the watcher, which the agent installs unchecked, and the image of the agent itself,
  among the images registered for its namespace. Strict image mode does not protect against
  that party. Give that right on ReARM only to people you would let install software on the
  cluster.
- On ReARM, set `strictImages` to `true` or `false` only. Any other text there stops the
  agent at its next own install, and it then has to be corrected with helm on the cluster.

What it does not cover: images that a workload starts at run time (an operator that creates
pods, for example); the charts the agent installs for itself (the watcher, Argo CD in
`NEW_ARGO`) and Sealed Secrets; deployments that were installed before the mode was switched
on, until their next install; image patterns in policy objects, which are counted and logged,
not judged. A pass means that the images named in the manifests were registered with these
digests when the install ran. It does not say that an image is free of defects.

During a strict install the Helm process holds the agent's ReARM key in its environment, so
that the check can read the list of registered images.

`strictImages` accepts `true` or `false`. With any other text the agent does not start and
says so in its log (`rearm-cd cannot start`, reason `STRICT_IMAGES must be true or false`).
While the mode is on, the agent logs `strict image mode is on` at start.

## Failed writes and where credentials go

- A write to the cluster that fails (a SealedSecret, the repository Secret, an Argo CD Application, the Secret `rearm-watcher`) fails the deployment at once: the failure is shown on the instance's page with the phase `SECRETS`, `HELM_INSTALL` or `WATCHER_INSTALL`, and the agent starts no further command for that deployment in that pass. A kubectl message in the report passes the same output rule as every other line. An Application that was not written is not recorded as installed and is tried again on the next pass.
- ReARM CD waits at most 60 seconds per deployment for the sealed-secrets controller to make the Secret of a SealedSecret.
- The credential type (`CREDS`, `ECR`, `NOCREDS`) is the one ReARM answers; an answer this version does not know fails the deployment before anything is written. The login goes to the host of the chart address, and the `url` stored in a Secret is not read.
- The chart address of a component with ECR credentials must have the form `<12 digits>.dkr.ecr.<region>.amazonaws.com` (also `dkr.ecr-fips`, also `.amazonaws.com.cn`), in any case, with or without a port; the region is taken from it. Another form is refused with the rule `ECR_ADDRESS`: the deployment is left as it runs and the instance's page shows the refusal.
- If you install ReARM CD with roles of your own, the role in the namespace where it keeps its secrets needs more than the writes. In standalone mode that is the namespace of the agent; with Argo CD (`NEW_ARGO` or `EXISTING_ARGO`) it is Argo CD's namespace, and the agent's own namespace is a second one, described below. The agent reads each registry object before it writes it (`kubectl get`), creates it with `kubectl create` when it is absent, replaces its own SealedSecret or Secret as a whole with `kubectl replace`, which reads the object and sends one update, and applies its own Application with `kubectl apply`, which reads it and sends a patch (see "Objects ReARM CD owns" below): `get`, `create` and `update` on Secrets and SealedSecrets, and `get`, `create` and `patch` on Applications. It sends no `patch` on Secrets and SealedSecrets and no `update` on Applications. A role that lacks `update` fails every deployment, of any credential type, with `SECRETS` and `RBAC_FORBIDDEN` on every pass after the one that created its SealedSecret. With Argo CD the agent writes the Application of a deployment only when an install is due (a new chart version or new values, a missing Application, or an install that did not succeed, which stays due on every pass until it succeeds), and on the other passes reads it by name (`get` on Applications); so there a missing `patch` on Applications fails every deployment, of any credential type, whose Application is to be written again, with `HELM_INSTALL` and `RBAC_FORBIDDEN`, on every pass until the role has it. The cleanup of a deployment that left the plan deletes those objects with a selector (`kubectl delete --selector`), which needs `list` and `delete` on Secrets, SealedSecrets and Applications in that namespace; without them every cleanup fails with `HELM_UNINSTALL` and `RBAC_FORBIDDEN` and the directory is kept. With Argo CD, `kubectl delete` of an Application also sends `watch` while it waits for Argo CD to remove it; a role without `watch` sees refused requests in the audit log, which is expected and harmless once the Application is gone. The watcher is a separate matter and lives in the agent's own namespace, which is the same as the namespace above only in standalone mode. There the agent reads and writes the Secret `rearm-watcher` (`get`, `create` and `update`), and Helm keeps its release records as Secrets: an install or upgrade of the watcher needs `get`, `list`, `create`, `update` and `delete` on Secrets (Helm's release storage) in that namespace, besides what the watcher chart itself creates. Without the Secret verbs the watcher step fails with `WATCHER_INSTALL` and `RBAC_FORBIDDEN`; without the verbs of Helm's storage the watcher is not installed or upgraded, and the only sign is a log line. Every pass the agent also reads the Deployment `rearm-watcher-deployment` (`get` on Deployments in that namespace) to see whether the watcher is current; a role without `get` there has the watcher upgraded on every pass. A watcher upgrade that was cut short by a missing `update` leaves its release in `pending-upgrade`, and later upgrades fail with "another operation is in progress" until it is repaired by hand (`helm rollback`). With Argo CD the agent looks for Argo CD only at start: when `argoNamespace` is set it reads the ConfigMap `argocd-cm` there by name (`get` on ConfigMaps there); when `argoNamespace` is empty, in `EXISTING_ARGO` it reads nothing by name and only lists ConfigMaps in all namespaces, and in `NEW_ARGO` it reads `argocd-cm` by name in the namespace `argocd` (`get` on ConfigMaps there) and lists ConfigMaps in all namespaces only when `argocd` holds no `argocd-cm`; so a role of your own then needs a cluster-wide `list` on ConfigMaps for the start; without it the agent does not start and its log says to set `argoNamespace`.

## Objects ReARM CD owns

ReARM CD writes three kinds of objects in the namespace where it keeps its secrets (its own namespace in standalone mode, Argo CD's namespace with Argo CD): a SealedSecret for each deployment (named like the deployment, and `ecr-<name>` for the key pair of a chart in ECR), the plain repository Secret of a chart in ECR, and, with Argo CD, the Application of each deployment. In its own namespace it writes the Secret `rearm-watcher`.

**The record.** For every such object it creates or takes over, ReARM CD keeps the object's cluster id (its uid) in a file `objects.json`: in the deployment's directory of the workspace (`/app/workspace/<name>/objects.json` in the pod) for the objects of that deployment, the `ecr-<name>` SealedSecret included, and in `/app/workspace/watcher/objects.json` for the Secret `rearm-watcher`. The file holds no secret and is read anew on every pass. An object is ReARM CD's own when its uid is the recorded one: it then replaces a SealedSecret or a Secret as a whole and applies an Application with that uid. An object of a needed name that is not there is created. Every object it writes carries the annotation `reliza.io/agent-namespace` with the namespace of the agent that wrote it, besides the labels `reliza.io/type: cdresource` and `reliza.io/name`.

**The rules.** A deployment that meets an object it does not own is refused: it is left running, it gets no upgrade, and the instance's page shows the rule. The log has one line `object refused` with the rule, the kind and, for `OBJECT_NOT_OWN`, the field `record`: `DIFFERS` when a record names another uid, `NONE` when there is no record.

- `OBJECT_NOT_OWN`: a SealedSecret, Secret or Application of the name the deployment needs is there and is not ReARM CD's own. It was not read and not changed. Look at it first (the listing under "After a restore"). For a SealedSecret or a Secret that is not yours to keep, delete it: ReARM CD makes its own on the next pass. To have ReARM CD take over an object that is its own after all, see "After a restore". Do not delete an Argo CD Application to clear a refusal: an Application with Argo CD's resources finalizer, as every Application of ReARM CD has, removes what it deployed with it.
- `SECRET_NOT_OWN`: the Secret of a deployment's name was not made by the sealed-secrets controller from ReARM CD's own SealedSecret; its content is not used and no credentials are sent anywhere. Remove that Secret and the controller makes the right one. When the SealedSecret did not change since the controller last looked at it (a chart without credentials, or the deployment of ReARM CD itself), the controller does not notice that a Secret it did not make was removed; ReARM CD then writes its SealedSecret once more during its wait, 5 seconds into it, or at once when the controller reports that it failed, and the controller makes the Secret in the same pass. Before upgrading you can check a deployment with `kubectl get secret <name> -n <namespace> -o jsonpath='{.metadata.ownerReferences}'`: it should name a SealedSecret.
- A SealedSecret that the controller cannot open, and a controller that needs more than 60 seconds, fail the deployment in the phase `SECRETS` (the controller's message, or `TIMEOUT`), on every pass until the cause is gone.
- After the credential type of a component changed from `ECR` to a sealed type, the plain Secret that ReARM CD wrote for the ECR registry stands where the controller wants to make its Secret: the deployment fails with "a Secret that rearm-cd wrote for an ECR registry stands in the way, delete it once". Delete that Secret once (`kubectl delete secret <name> -n <namespace>`).

**When the status stays behind.** ReARM CD reads the status the controller writes on a SealedSecret to know that the Secret was made from what ReARM CD wrote last. A controller that writes no status is accepted: ReARM CD then goes by the Secret's owner reference alone and logs `sealed-secrets controller writes no status` once. When the status stays behind what ReARM CD wrote for the whole wait, the deployment fails with `TIMEOUT` and the log has the warning `sealed-secrets controller status stayed behind`. First look at the controller (by default the Deployment `sealed-secrets-controller` in `kube-system`: its ready replicas and its arguments). If it is down, crash-looping or slow, bring it back and delete nothing: the Secrets that exist keep working, and a deleted one would not be made again while the controller is down. Only if it runs and was restarted with status updates turned off (`--update-status=false`) after it had written status, its last status stays on every SealedSecret it had, and every deployment whose SealedSecret changes on every pass (credential types `CREDS` and `ECR`) fails on every pass. Then delete those SealedSecrets once (`kubectl delete sealedsecrets.bitnami.com <name> -n <namespace>`); the Secret each controls goes with it (in an Argo CD mode, Argo CD's repository Secret for that chart), and on the next pass ReARM CD makes the SealedSecret again, without a status, and the controller the Secret. For the pass in which one is deleted, the instance's page may show `OBJECT_NOT_OWN` for that deployment.

**Objects of earlier versions: `adoptObjects`.** An object that is there without a record is taken over (one line `object adopted`) when it carries the two labels with its own name as `reliza.io/name`, names no other agent in `reliza.io/agent-namespace`, and, with the default `KNOWN`, belongs to a deployment whose chart this workspace downloaded before (`last_version` in its directory; for the Secret `rearm-watcher`, which carries no labels, the watcher's version file). That is every object a healthy install of an earlier version holds, so the first pass after an upgrade refuses none of them; one line `objects checked` gives the counts. The chart value `adoptObjects` (variable `ADOPT_OBJECTS`) can be set to `LABELLED`: the labels and the annotation are then enough. Set it for one start after a lost or new volume, check the lines `object adopted`, and set it back to `KNOWN`. Under `DRY_RUN` nothing is recorded: a dry pass does not look at the objects of a deployment, and the Secret `rearm-watcher` is taken over for that pass only.

**After a restore.** The record names objects by their cluster ids, and an object that was deleted and made again has a new id. If the workspace was kept or copied back while the SealedSecrets, Secrets or Applications in the cluster were made again (a restore of the cluster's objects, a tool, by hand), every such deployment is refused with `OBJECT_NOT_OWN` and `record` `DIFFERS`, and `adoptObjects: LABELLED` does not change that. When no recorded object matches and at least two differ, the log has one warning `no recorded object matches the cluster`. The way out:

1. Look first: `kubectl get sealedsecrets.bitnami.com,secrets,applications.argoproj.io --namespace <secrets namespace> --selector reliza.io/type=cdresource`, and for the watcher `kubectl get secret rearm-watcher --namespace <agent namespace>`. They should be the objects of this installation and nobody else's: once the record is gone, ReARM CD takes over what carries its labels under those names.
2. Remove the record: `workspace/<name>/objects.json` for one deployment, `workspace/watcher/objects.json` for the watcher, or all at once with `kubectl exec <pod> -n <namespace> -- sh -c 'rm -f /app/workspace/*/objects.json'`. Nothing else is removed, and ReARM CD need not be stopped.
3. On the next pass ReARM CD applies the rule above again and writes a new record. With an empty deployment directory (no `last_version`) set `adoptObjects: LABELLED` for that start.

An empty workspace is still the supported restore (see "Restoring" under "Workspace Backup to S3"): it has no record, so `adoptObjects: LABELLED` for one start is all it needs.

**The watcher's Secret after a switch-off.** If the watcher was switched off (`enableWatcher: false`) when this version was first started and is switched on later, the Secret `rearm-watcher` from before has no record and no version file, and the watcher's install is refused (`OBJECT_NOT_OWN`, phase `WATCHER_INSTALL`). Delete that Secret (`kubectl delete secret rearm-watcher -n <namespace>`; nothing reads it while no watcher runs there) or set `adoptObjects: LABELLED` for one start.

## Names and values the agent accepts

ReARM CD checks every value of a deployment before it uses it. A value that does not pass its rule refuses the deployment (see the next section). The rules below are the ones an operator can influence; each expression is a Go regular expression matched against the whole value. In the expressions, `L` stands for `[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?`, `S` for `[A-Za-z0-9._-]+` and `SUB` for `[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*`.

| Rule | The value | The rule |
|---|---|---|
| `GROUP` | the group of a Helm component of the instance's export: `<namespace>---<product name>` | cut once at the first `---`; both pieces non-empty |
| `NAMESPACE` | the namespace of a product on the instance's plan, or of the instance | `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`, 1 to 63 characters (a Kubernetes namespace name) |
| `PRODUCT` | the product name | `^[A-Za-z0-9 .-]+$`: ASCII letters, digits, the blank, `.` and `-` |
| `NAME` | the name the agent derives: the namespace, `---` and the product name in lower case with each blank as `-` | `^SUB$`, at most 63 characters. For a chart whose registry credentials are of the ECR kind, `ecr-` and the name must also fit in 63 |
| `CHART_ADDRESS` | the chart's address: the name of the Helm component | `^((oci\|https\|http)://)?L(\.L)*(:[0-9]{1,5})?(/S)+$`, no path part equal to `.` or `..`, at most 512 characters |
| `CHART_PART` | the last part of the chart address, which is the chart's name | `^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`, at most 53 characters, not ending in `.tgz` and not one of the file names the agent keeps in a deployment's directory. Without Argo CD it is the Helm release name and must also be `^SUB$` |
| `VERSION` | the chart's version | `^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$` |
| `DIGEST` | the first hash of the Helm component | algorithm `md5`, `sha1`, `sha256`, `sha384` or `sha512` (written in any case, with or without a dash); value `^[A-Fa-f0-9]{1,128}$`. No hash means no digest. Further hashes of the component that pass this rule are kept too, in their order, at most 16; the first is the one the agent asks ReARM for credentials with |
| `VALUES_FILE` | the values file setting (`CONFIGURATION`) of a product on the plan; empty or `default` means `values.yaml` | 1 to 8 paths joined by `,`; each `^(\./)?S(/S)*$`, relative to the chart, no part equal to `.` or `..`, at most 255 characters; the whole setting at most 512 |
| `APP_VERSION` | the `HELM_APP_VERSION` property, else the version of the application component | printable ASCII, at most 128 characters, no blank at either end |
| `CHART_ARCHIVE` | the file a chart download leaves, and the entries of the chart archive | the download leaves exactly one regular file whose name ends in `.tgz`, at most 32 MiB, and nothing else. In the archive: directories and regular files only; every entry under `<chart>/`; no absolute path and no `..`; at most 10,000 entries; at most 100 MiB unpacked (512 bytes are counted for every entry). See "How a chart is downloaded" |
| `CHART_DIGEST` | the chart archive, the `.tgz` file the agent pulled | its SHA-256, SHA-384 or SHA-512 equals at least one usable digest ReARM names for the chart. See "How the agent verifies a chart" |
| `CHART_NO_DIGEST` | the digests ReARM names for the chart | at least one is usable: `sha256` with 64, `sha384` with 96 or `sha512` with 128 hexadecimal characters. `md5` and `sha1` are not usable. See "A chart without a digest is refused" |
| `CREDENTIAL_HOST` | the registry host ReARM names for a chart's credentials | the host and port of the chart address, as whole texts in lower case. See "Registry credentials go only to the host ReARM names" |

The agent also checks what it reads back from its own volume: the names of the directories under `workspace/` (`DIRECTORY_NAME`: the name passes `NAME` and its text up to the first `---` passes `NAMESPACE`), the record `recorded-deployed-data.json` of a deployment (`RECORD`: at most 64 KiB, its name and namespace those of its directory, its chart part passing `CHART_PART`) and `last_version` (`LAST_VERSION`: at most 256 bytes passing `VERSION`; anything else reads as no version, and the chart is downloaded again). The agent's own namespace (`MY_NAMESPACE`) must pass `NAMESPACE`; if it does not, the agent stops at its start with a message that names the variable.

### Registry credentials go only to the host ReARM names

When ReARM answers a chart's registry credentials (the types `CREDS` and `ECR`) and names the registry host they belong to, the agent compares that host with the host of the chart address of the entry as whole texts, host and port, in lower case. A scheme and the path are not part of it. The default port is neither added nor removed: `registry.example.com` and `registry.example.com:443` differ, so register the chart address with the host spelled as ReARM names it.

A named host is of the form when it is a host name in lower case, with a port when there is one, and nothing else: no scheme, no path, no blank. The empty text is not of the form. A different or malformed host, or an empty one, refuses the chart with the rule `CREDENTIAL_HOST`: no Secret is written, no login or pull is made and no AWS key is used. The running deployment is left as it runs and is not cleaned up; the refusal is not an error of the pass and shows on the instance's page. It clears by itself after the chart address is corrected. The agent logs one line `chart refused` with the name, the namespace and the rule.

When ReARM answers registry credentials for a chart and names no registry host for them, the agent refuses the chart with the rule `CREDENTIAL_NO_HOST`: no credentials are sent anywhere, and the chart keeps running without upgrades until the deliverable that ReARM finds for the chart's digest has an identifier that starts with its registry host, as in `registry.example.com/charts/name`.

Only an answer without the key `registryHost`, which is what an older ReARM or an older ReARM CLI in the agent's image gives, is used as before. The agent counts these answers in the field `credentialsWithoutNamedHost` of the line `export checked`. While that count is not 0, the host rule is not in force for those charts; upgrade ReARM and use an agent image with a current ReARM CLI. An answer without credentials (type `NOCREDS`) is not compared.

## What the agent does with a value it refuses

- The agent does nothing for the deployment: no program is started, no directory is made, no file is written. The rest of the export is processed as usual.
- A refused deployment that is installed keeps running as it is. It is neither upgraded nor uninstalled, and its directory is kept, until the value is corrected on ReARM. Correcting it needs nothing on the cluster.
- Its namespace stays watched by the watcher when the namespace itself passes.
- On every pass the agent logs one line `deployment refused` with the deployment's name, its namespace and the names of the rules it broke, and reports the same to ReARM, where it is listed on the instance's page.
- On the first pass after a start, and whenever one of its numbers changes, the agent logs one line `export checked` with the counts `entries`, `accepted`, `skipped`, `refused`, `unknownDirectories`, `credentialsWithoutNamedHost`, `withoutDigest` (charts refused with `CHART_NO_DIGEST`) and `digestMismatch` (charts refused with `CHART_DIGEST`). The line is written after the deployments of the pass have been processed. After an upgrade of the agent, `refused 0` and `unknownDirectories 0` mean there is nothing to do.

## When the agent removes a deployment

- The agent removes a deployment only in a pass in which no deployment failed: a deployment that is taken off the plan, or whose entry has the type `UNINSTALL`, is uninstalled and its directory removed at the end of the first such pass. A refused entry is not a failure and holds nothing back. An export with no entry that passed removes nothing.
- While a deployment fails, nothing is removed, and each waiting deployment is reported to ReARM on every pass with the message that begins "held back by rearm-cd", next to the failure that causes the wait. The agent also logs one warning with the names of the failed deployments and the waiting ones.
- There are three ways out: repair the failing deployment on ReARM, give it the type `NONE` (a held deployment is not processed and does not fail), or take it off the plan.
- The agent never removes its own release: the directory `rearm-cd---rearm-cd` is kept even when the export does not list the agent. To uninstall rearm-cd, run helm uninstall.
- For each directory it removes, the agent first uninstalls the Helm release (with Argo CD: deletes the Application), then deletes the registry objects it applied for that deployment, then removes the directory. The objects are the SealedSecrets and the Secret in the secrets namespace that carry both labels `reliza.io/type=cdresource` and `reliza.io/name=<directory name>` (the SealedSecret `ecr-<name>` is one of them). An object that merely has the same name, without the labels, is never touched.
- A directory without a record of an install (`recorded-deployed-data.json`) loses its registry objects and its directory, but no release is uninstalled and no Application is deleted: the agent logs one warning saying so. Removing the record by hand is therefore a way to keep a release running, in the order that "Dry Run Mode" gives (the type `NONE` first). A dry run removes no directory and is not a way to keep one.
- Without Argo CD the agent does not uninstall a release that another deployment of the plan runs: a product that was renamed, or two deployments of one namespace whose chart addresses end in the same name, share one release. The directory and its registry objects are removed, the release is kept, and one line `release kept, another deployment runs it` names the directory, the other deployment, the namespace and the chart. A deployment held with the type `NONE` or refused counts as running the release when the agent has a record of installing it. The release `rearm-cd` and the watcher's are never uninstalled by this cleanup.
- Under `DRY_RUN` nothing in this section is carried out: the commands and `DRY_RUN: would remove the directory` are logged, and every directory stays (see "Dry Run Mode").
- If an uninstall or a delete fails, the directory and its record are kept, the failure is reported to ReARM with the phase `HELM_UNINSTALL`, the other directories are still cleaned, and the next pass tries again from the first step. To finish by hand, first run the check of "Before you uninstall anything by hand", then remove the release and the labelled objects, then the directory.

## What the agent no longer removes, and how to remove it

Everything not listed here is removed by the agent as before. Earlier versions left the labelled registry objects of a directory without a record behind, and of directories that are gone; list them with `kubectl get sealedsecret,secret --namespace <secrets namespace> --selector reliza.io/type=cdresource` and compare the label `reliza.io/name` with the directories under `workspace/`. A deployment refused for its chart address, version, digest, values file setting or app version is still uninstalled when it is set to uninstall or taken off the plan.

**Before you uninstall anything by hand**, list the Helm releases of the namespace (`helm list --namespace <namespace>`) and compare them with the plan. The steps below name a release by the chart's name and the namespace only, and the same release can belong to another product: after a rename the renamed product owns the release of the same name, and two products of one namespace whose chart addresses end in the same name share one release. Where another product on the plan owns the release, delete the directory and uninstall nothing.

1. **A deployment whose name Kubernetes does not accept** (rule `NAME` or `PRODUCT`). A chart without registry credentials and without Argo CD could be installed under such a name. It keeps running, and the agent neither upgrades nor uninstalls it, not when it is set to uninstall and not when the product is taken off the plan. While it is on the plan it is reported on every pass; once it is off the plan its directory is counted under `unknownDirectories`.
   - *Rename the product* on ReARM so that the name passes. The next pass takes the running release over under the new name and upgrades it in place; from then on it is upgraded and uninstalled as usual. The old directory under `workspace/` stays and is deleted by hand; nothing is uninstalled for it, because the renamed product now owns its release.
   - *Or remove it by hand*: uninstall the Helm release whose name is the last part of the chart address, in the deployment's namespace, and delete the directory `workspace/<name>/` on the agent's volume.
   - For a product name with a `/`, the agent removes the top directory itself once the product is off the plan, as before; the release has to be uninstalled by hand.
2. **Any other directory under `workspace/` whose name does not pass** (`DIRECTORY_NAME`): one restored from a backup or made by hand, or the old directory of a renamed product. It is left alone and counted under `unknownDirectories`, with up to ten names in the `export checked` line. Delete it by hand. If a record lies in it and its release should go, uninstall the release that the record names (the chart's name, in the record's namespace) first, unless a renamed product now owns the release.
3. **A directory whose record the agent does not trust** (`RECORD`): the record's name is not the directory's, its namespace is not a valid name or not the one the directory's name begins with, its chart's name does not pass, or it cannot be read. The directory is kept and nothing is uninstalled; every pass logs one line `record refused` and reports it. Look at the record, then remove by hand: without Argo CD the Helm release named after the chart, in the namespace the directory's name begins with (the text before its first `---`); with Argo CD the Application named like the directory, in the secrets namespace; the SealedSecret and the Secret named like the directory and the SealedSecret `ecr-` plus that name, in the secrets namespace (all carry the label `reliza.io/name` with that name); then the directory. The report stops when the directory is gone.

## How a chart is downloaded

- The chart is pulled into a scratch directory of its own, `workspace/<name>/.pull/` (the destination is two levels below it, `.pull/pad/out`). It is made empty before every pull and removed after it, and it is removed with the deployment directory. The name of the file the repository offers is never used as a name in the deployment directory.
- After a successful pull the agent checks that exactly one regular file ending in `.tgz` was left, of at most 32 MiB, and nothing else. Anything else is a failed download with the rule `CHART_ARCHIVE`; nothing of the deployment directory has changed at that point.
- The file is read once into memory and compared with the digests ReARM names (see "How the agent verifies a chart"). An archive that matches none is refused with the rule `CHART_DIGEST`.
- The agent then unpacks those same bytes itself, without starting `tar`, beside the chart directory into `workspace/<name>/.unpack/<chart>/`. The unpacking accepts directories and regular files only, all under `<chart>/`, at most 10,000 entries and at most 100 MiB unpacked (a pax global header entry is passed over and counts as no file). Files are written with mode 0600 and directories with 0700. A link, a device, an absolute path, a `..` or any other entry refuses the whole archive with the rule `CHART_ARCHIVE` and the deployment fails for the pass.
- Only then is the file stored as `<chart>.tgz` in the deployment directory (mode 0600, replacing the earlier archive; other `.tgz` files there are removed), the unpacked chart takes the place of the chart directory and `last_version` is written. `.pull/` and `.unpack/` are removed on every way out.
- So a failed pull, a file that fails the check, an archive that matches no named digest and an archive that the unpacking refuses each leave the stored archive, the chart directory and `last_version` as they were. A release that is already installed keeps running. A pulled archive that was refused, by its digest or by the unpacking, is pulled again only after ten minutes, or sooner when the digests ReARM names or the version change; the refusal is reported on every pass.
- A chart larger than these limits does not install; the limits are fixed.

## How the agent verifies a chart

- **Which digest.** ReARM names one or more digests for each chart release. The agent compares the chart archive, the whole `.tgz` file, with them. A digest is usable when it is the SHA-256 (64 hexadecimal characters), SHA-384 (96) or SHA-512 (128) of the file; `md5` and `sha1` are never used. The archive matches when at least one usable digest equals the digest of the file in its algorithm; letters are compared without regard to case.
- **How to compute it.** It is what `sha256sum` prints for the `.tgz` file that `helm package` makes. It is **not** the digest `helm push` prints, which belongs to the registry's manifest. Register each chart release with `--odeldigests sha256:<what sha256sum prints for the .tgz>`; the official helm action does this by itself.
- **When.** The stored archive of a deployment is compared on every pass in which the recorded version is the planned one, before anything else of the chart is used; when the planned version differs, the pulled archive is compared instead and the old stored archive is not, and the pulled archive is compared before anything of the deployment directory changes. The chart directory is only ever what the running agent unpacked from compared bytes: a new agent process unpacks every chart afresh from its stored archive, and a chart directory that was changed is unpacked again. None of this installs anything by itself: an install is due when the version changed, when other bytes replaced the stored archive, when the values changed or when the first install is not done.
- **A refusal.** A chart whose pulled archive matches no named digest is refused with the rule `CHART_DIGEST`. It keeps running and is not uninstalled; it is not upgraded and takes no values change; it is not cleaned up; it shows as a failed deployment on the instance's page with the first eight and the last eight characters of both digests (when the two agree in those, the row says that the named digest differs between these ends). The agent logs one line `chart refused` with the name, the namespace, the rule and both digests in full. The refusal is not an error of the pass.
- **To check one chart by hand**, pull it at the planned version as the agent does. An address that starts with `http://` or `https://`, or that holds `/chartrepo/`, is a classic repository: `helm repo add <name> <the address without its last part>` (with `https://` in front if it has no scheme), then `helm pull <name>/<chart> --version <version>`. Any other address without a scheme gets `oci://` in front: `helm pull oci://<chart address> --version <version>`; an address that starts with `oci://` is used as it is. Log in first where the registry needs it (`helm registry login <host>`; a classic repository takes `--username` with `helm repo add`). When the pull fails in one form the agent tries the other, and so can you. Then run `sha256sum`, `sha384sum` or `sha512sum` on the `.tgz`, the one of an algorithm the release is registered with on ReARM, and compare the output with that digest without regard to letter case. One usable digest that is equal is enough: the agent accepts the chart, and it refuses the chart only when none of them is equal.
- **With Argo CD** (the modes `EXISTING_ARGO` and `NEW_ARGO`) the agent applies these rules to its own copy of the chart, which it pulls for the values, and it does not create or change the Application of a refused chart. Argo CD then pulls the chart itself, by version; the agent does not compare that pull with the digest.

## A chart without a digest is refused

- A chart for which ReARM names no usable digest (none at all, only `md5` or `sha1`, or a value of the wrong length) is refused with the rule `CHART_NO_DIGEST`, before anything else is done for it: ReARM is not asked for credentials, no directory is made, no file is written, no program is started and nothing is pulled. There is no setting and no exception, also not for public charts.
- The deployment keeps running as it runs. It is not upgraded, no values change reaches it, it is not cleaned up, and it shows as a failed deployment on the instance's page on every pass. A chart that was never installed is not installed. The agent logs one line `chart refused` with the name, the namespace, the rule and the reason: `none named`, `only md5 or sha1` or `wrong length`.
- It is still uninstalled by the agent, both ways, as before: when its entry is given the integration type `UNINSTALL`, and when its product is taken off the plan. An uninstall reads no chart.
- It is upgraded again once a release of the chart that was registered with the digest of its `.tgz` file is on the plan. A release that exists cannot be given a digest afterwards, so this means the chart's next version.
- The agent's own chart always names a digest, and the watcher's chart is no entry of the plan; neither is refused by this rule.

## Integration types

A plan entry on ReARM can set the integration type of a deployment: `NONE` holds it and `UNINSTALL` uninstalls it. ReARM CD names a deployment by its namespace and product (in lower case, with a blank as a dash), and it decides the type of that name from every entry that names it, wherever those entries stand in the deployment data:

| The entries for one namespace and product | What ReARM CD does |
|---|---|
| none with `NONE` or `UNINSTALL` | installs or upgrades the deployment |
| `NONE` only (one or more) | holds it: leaves it as it runs, upgrades nothing |
| `UNINSTALL` only (one or more) | uninstalls it |
| both `NONE` and `UNINSTALL` | does neither: leaves the deployment as it runs, keeps its directory, and refuses the entry with the rule `TYPE_CONFLICT` |

A refusal with `TYPE_CONFLICT` is reported like any other refusal (see above): one line `deployment refused` per pass and one row on the instance's page on ReARM. It ends when the plan entries of all instances for that namespace and product carry only one of the two types; nothing is to be done on the cluster. Any other type word (`TARGET`, for example) does not change what the agent does.

The Helm release rearm-cd in the namespace rearm-cd, which is rearm-cd itself when it is installed as this README describes, is always managed: a NONE or UNINSTALL type set for it in the deployment data is not applied and is reported to ReARM with the rule OWN_CHART_TYPE. A rearm-cd installed under another namespace or release name is not covered: a plan entry that names its release is applied as for any other deployment. To uninstall rearm-cd, run helm uninstall.

## Deployments that share a name or a release

ReARM CD names a deployment by its namespace and product name (in lower case, with a blank as a dash), and everything it keeps for the deployment is named after that: its directory under `workspace/`, the repository credential objects and, with Argo CD, the Argo CD Application. Without Argo CD the Helm release is named after the last part of the chart address. Two entries that derive the same name, or the same release, would overwrite each other, so the agent checks the whole export for them before it does anything and refuses the entries concerned.

| Rule | When | Which entries |
|---|---|---|
| `SHARED_NAME` | with and without Argo CD | the entries of one namespace and product name (letter case and a blank against a dash do not make another name) whose Helm charts are not all equal in address, version and digest. Entries that are equal in all three stay accepted |
| `SHARED_RELEASE` | without Argo CD only | the entries of two names in one namespace whose chart addresses end in the same name, from any registry; and an entry in the namespace of rearm-cd itself whose chart address ends in `rearm-cd` or `rearm-watcher` and that is not the chart of rearm-cd itself |

A rule is decided for a name: every entry of a name that breaks a rule is refused, the one that was there first included. An entry that has a value refused by the rules above takes no part, and neither does a name of the type `NONE` or `UNINSTALL`. The agent does nothing for a refused entry, on every pass: no upgrade, no change of values, no uninstall, no file written, and its directory is kept (see "What the agent does with a value it refuses"; the line `deployment refused` names the rule, and the instance's page on ReARM lists the entry with a message that begins "refused by rearm-cd before any command"). Nothing is uninstalled, renamed or removed by the refusal, and what runs keeps running. One case is different: a product that is renamed into a name that another product of the same namespace holds, or moved into a namespace where it is refused, is removed under its old name and namespace like any product that left them, and is not installed under the new ones while it is refused. It does not run until the plan is repaired, so do not rename or move a product into a refusal. Nothing is remembered between passes: when the plan on ReARM is repaired, the next pass accepts the entries that remain.

**How to end each**

- Two products on one name: rename one of them, move one to another namespace, or take one off the plan. Without Argo CD a rename is not enough where the charts of the two products have the same name: the two then share a release (see "A shared release" below).
- One product placed twice in a namespace: keep one of the two entries, or have both deploy the same release of the product. A rename changes nothing.
- One product whose release brings two Helm charts: have the plan deploy a release of the product that brings one, that is, one component of kind Helm among its components and one chart among the deliverables of that component's release. Where the feature set of the product holds two Helm components, take one out and deploy a release of the product that was built after that. A rename or a move changes nothing. The plan does not show such a product; to look, open on ReARM the release that the plan deploys for the product and read its components, and the components of any component that is itself a product: more than one component of kind Helm, or a Helm component whose release has more than one chart among its deliverables, is refused unless the charts are the same in address, version and digest.
- Two instances of one cluster that hold the same namespace: read their plans as one plan.
- A shared release: keep one of the two products in the namespace, by moving the other to another namespace or taking it off the plan. A rename changes nothing, because the release is named after the chart.
- A product in the namespace of rearm-cd on the chart name of rearm-cd or of its watcher: move it to another namespace or take it off the plan.

A release of a product or of a chart that left a shared name is not removed by the agent. Uninstall it by hand if it should go (`helm list --namespace <namespace>` shows what runs).

**Taking a product out of a shared release.** The agent removes the directory and the registry credential objects of a product that is off the plan or set to `UNINSTALL`, and it does not uninstall a Helm release that another product on the plan runs: it keeps the release for the product that stays and logs `release kept, another deployment runs it` (see "When the agent removes a deployment"). The releases of rearm-cd itself and of its watcher are kept in every case. So one step ends a shared release: move one of the two products to another namespace or take it off the plan.

The agent keeps the release as it runs. It does not compare it with the plan, and the two products replaced each other in that release before they were refused, so it may still be the chart, the version and the values of the product that left. Look after the change: `helm list --namespace <namespace>` shows the chart and its version, `helm history <release> --namespace <namespace>` its installs, and `helm get values <release> --namespace <namespace>` its values (where both products use one chart at one version, the APP VERSION column may still differ; if it does not, only the values tell them apart). If the release is not the product that stays, the agent installs that product over it, as an upgrade of the running release, the next time its chart version or its values change on ReARM, and not before. To set it right at once, or if that upgrade fails, run `helm uninstall <release> --namespace <namespace>`: the next pass installs the product that stays from its own chart and values, and it is down until then.

In the namespace of rearm-cd the release `rearm-watcher` may in the same way still run the chart of the product that left. With the watcher switched on, the agent installs its own watcher over it on the next pass, unless what runs is a watcher for exactly the namespaces of the plan; in that case run `helm uninstall rearm-watcher --namespace <namespace of rearm-cd>`, and the next pass installs the watcher of rearm-cd. With the watcher switched off, uninstall the release in the same way and nothing more is needed (see "Removing it by hand"). The release `rearm-cd` is that of rearm-cd itself after an upgrade of rearm-cd; if `helm list` shows another chart there, install rearm-cd again as described under "Installation via Helm Chart".

**Looking before the upgrade.** Read the plan of the instance on ReARM, namespace by namespace; where two instances of one cluster hold the same namespace, read their plans as one. A product name that occurs twice in one namespace, read as above, is refused when the two bring different charts or chart versions. Without Argo CD, two products of one namespace whose chart addresses end in the same name are refused, and `helm list --namespace <namespace>` shows one release where the plan has two such products. A product planned into the namespace of rearm-cd with a chart named `rearm-cd` or `rearm-watcher` is refused. A product that brings two Helm charts by itself is looked for as described above. Under `DRY_RUN` the refusals of shared names and releases are decided and logged as in every pass (the line `deployment refused` names the rule), and nothing is written and nothing is reported to ReARM (see "Dry Run Mode").

**The chart of rearm-cd itself.** ReARM adds the chart of rearm-cd to the deployment data by itself, so it need not be on the plan. A plan that does hold it should hold it exactly as ReARM names it: the product `ReARM CD` in the namespace `rearm-cd` with the chart address `registry.relizahub.com/library/rearm-cd`; ReARM then adds none of its own. With another spelling of the product name or another address that ends in `rearm-cd`, the deployment data holds the chart of rearm-cd twice, and the agent refuses neither entry: when the two versions differ it installs both in turn on every pass, and at one version from two addresses it installs once and from then on only rewrites the registry credential object of the name on every pass. An earlier version of rearm-cd does not know these rules: after a step back to it, the entries of such a set overwrite each other again as before.

## The watcher

The watcher (image `rearm-watcher-app`, chart `rearm-watcher`) runs beside ReARM CD and reports to ReARM which images run in the namespaces it watches. On every pass, every 30 seconds plus 5 seconds per namespace, it lists the pods of each namespace and, when they changed since its last pass, sends that namespace's pod list with the rearm CLI under the sender id `<SENDER_ID><namespace>` (by default `default<namespace>`). A pod that has no container statuses yet, one that is not scheduled for example, is left out of the list and is reported once its containers have a status. A new pod sends every namespace once, because it starts with nothing to compare with.

### How ReARM CD installs the watcher

ReARM CD installs the watcher's chart as the Helm release `rearm-watcher` in its own namespace, for the namespaces of the instance's plan. Before it does, it checks every namespace as a Kubernetes namespace name (the rule `NAMESPACE` above). An entry that is not one is left out, and so is a namespace named `allnamespaces`, because the watcher's chart reads that word as every namespace of the cluster: such a namespace is not watched through ReARM CD. Where ReARM CD may list the cluster's namespaces, a namespace that does not exist yet is left out until it exists. The others are watched. On the first pass after a start, and whenever one of its numbers changes, ReARM CD logs one line `watcher namespaces checked` with the counts `given`, `watched`, `refused` and `notExisting`, as a warning when an entry was refused. The line never holds an entry.

The settings reach Helm in a values file, `workspace/watcher/values.json` on ReARM CD's volume, never as `--set` options: `namespace` (the namespaces joined by commas), `rearmUri`, and `image.repository` when the chart value `watcherImage` is set. The file is written again before every install of the watcher and is kept as the copy of what ReARM CD last handed to Helm. It holds no secret.

### The watcher's chart is verified: `watcherHelmDigest`

Before every install of the watcher, ReARM CD pulls the chart `watcherHelmChart` at `watcherHelmVersion` with `helm pull` and no registry login into `workspace/watcher/.pull/`, which it removes again, and compares the archive with `watcherHelmDigest`: `sha256:` and what `sha256sum` prints for that version's `.tgz` (`sha384:` and `sha512:` with their full lengths are compared too). Only an archive that matches is stored, as `workspace/watcher/<chart>.tgz` after the last part of the chart address, and the watcher is installed from that file, with no `--version`. ReARM CD's chart sets `watcherHelmDigest` together with `watcherHelmVersion`, and the image holds a default for both; a mirror as `watcherHelmChart` needs nothing more while it holds the same file.

**If you set `watcherHelmVersion` yourself, set `watcherHelmDigest` as well.** Otherwise the archive matches no digest and the watcher is not installed: the watcher that runs keeps running with the namespaces it has, it is not upgraded, a changed list of namespaces does not reach it, and the record `lastKnownWatcherHelmVersion` is not written. The same holds for a `watcherHelmDigest` that cannot be compared (`md5` or `sha1`, a value of the wrong length, or a text without an algorithm and a colon in front), which is not pulled at all. ReARM CD logs one warning `chart refused` with the key `watcher` and the rule `CHART_DIGEST` on every pass on which an install of the watcher is due: with the computed and the named digest in full, or with the reason `not a digest`, `only md5 or sha1` or `wrong length`. It reports nothing of this to ReARM. A pulled archive that matched no digest is not pulled again for ten minutes while the chart, the version and the digest stay the same. `watcherHelmChart` must be the address of the chart in an OCI registry, `oci://<registry>/<path>/<chart>`, whose last part is the chart's name, such as the default `oci://registry.relizahub.com/library/rearm-watcher`: the last part names the stored file. An address that breaks the rule `CHART_ADDRESS`, or whose last part breaks the rule `CHART_PART`, is not pulled and logs one error line on every pass on which an install of the watcher is due, and the watcher is neither installed nor upgraded while the address stays. This includes the URL of a chart archive, whose last part ends in `.tgz` (rule `CHART_PART`): Helm installs such a URL, and ReARM CD did before it compared the watcher's chart, but it now refuses it. An HTTP(S) chart repository (an `index.yaml` beside the archives) cannot serve the watcher's chart: its archive URL is refused as above, and its URL with the chart's name as the last part passes both rules but is pulled as the URL of a file, with no `--repo`, so the pull fails and logs `the watcher's chart could not be pulled` on every such pass. Push the chart to an OCI registry and point `watcherHelmChart` at it instead. Under `DRY_RUN` the chart is neither pulled nor compared, and the install is logged with the file `workspace/watcher/<chart>.tgz`.

### Switching the watcher off: `enableWatcher`

With `enableWatcher: false` in ReARM CD's chart, ReARM CD installs no watcher: it does not apply the Secret `rearm-watcher`, writes no values file and starts no Helm command to install or upgrade the watcher. What happens to a watcher that is already there depends on ReARM CD's record of it, the file `workspace/watcher/lastKnownWatcherHelmVersion` on its volume, which it writes after every install of the watcher it tries:

| Case | What ReARM CD does |
|---|---|
| The record is there | It uninstalls its watcher once, on its first pass with the switch off: `helm uninstall --namespace=<namespace> --ignore-not-found -- rearm-watcher`, in its own namespace only. Then it removes the values file and the record, and nothing else. It logs `watcher is switched off: removing the watcher release this agent installed` and one line with the result. If the uninstall fails, the record stays and the next pass tries again. Under `DRY_RUN` the command is only logged, on every pass, and the record is kept. |
| No record, and the Deployment `rearm-watcher-deployment` is in ReARM CD's namespace | It removes nothing. Once per start it writes the warning `watcher is switched off: a watcher is present that this agent has no record of installing; it is left as it is (README, The watcher: removing it by hand)`. The watcher keeps running, on the chart and the image it had, until it is removed by hand (next section). |
| No record, and no such Deployment | Once per start it writes the line `watcher is switched off: no watcher is recorded and none is present`. |

To tell the cases apart without a record, ReARM CD reads once per start whether the Deployment is there (`kubectl get deployment rearm-watcher-deployment --namespace=<namespace> --ignore-not-found`); it also does so under `DRY_RUN`. If the cluster cannot be asked, the warning says so: `watcher is switched off: no watcher is recorded; the cluster could not be asked whether one is present (README, The watcher: removing it by hand)`.

The record lives on ReARM CD's volume, so a restart, a move to another node and an upgrade keep it. It is missing when the volume claim was deleted, replaced or lost, when ReARM CD was installed again under another release name, when the workspace was restored empty, when the watcher was installed by a ReARM CD older than March 2026, or when the record could not be written. ReARM CD then removes nothing, because it cannot tell its own watcher from one a person installed under the same name.

After the switch-off, the instance's images on ReARM are no longer updated from this cluster. The Secret `rearm-watcher` is left in place in every case: remove it with `kubectl delete secret rearm-watcher --namespace <namespace>` if nothing else uses it. If you run a watcher of your own under the release name `rearm-watcher` in ReARM CD's namespace, switch ReARM CD's watcher off first, wait until ReARM CD has removed its release, then install yours.

Switched on again, ReARM CD has no record, so its next pass installs the watcher; over a watcher that is still there this is an upgrade of the same release.

### Removing it by hand

`<namespace>` is ReARM CD's namespace.

1. `helm list --namespace <namespace>`: ReARM CD's watcher is the release named `rearm-watcher`, with a chart `rearm-watcher-<version>`. `helm get values rearm-watcher --namespace <namespace>` shows what it was installed with; ReARM CD sets `namespace` (the namespaces of the instance's plan) and `rearmUri`. Helm does not record who installed a release: if someone installed a watcher of their own under that name, this is that release, and it is theirs to keep or remove.
2. `helm uninstall rearm-watcher --namespace <namespace>`. It removes the watcher's Deployment, its ServiceAccount and its Roles and RoleBindings in the watched namespaces.
3. What is left, by design: the Secret `rearm-watcher`. `kubectl delete secret rearm-watcher --namespace <namespace>` removes it if nothing else uses it.

After step 2 the next start of ReARM CD writes the line `watcher is switched off: no watcher is recorded and none is present`. A watcher in a namespace ReARM CD no longer runs in is not looked for; remove it the same way, in that namespace.

### The watcher's script

The script (`rearm-watcher/entrypoint.sh`) reads its settings from the container's environment, which the chart fills:

| Variable | Rule |
|---|---|
| `NAMESPACE` | The namespaces to watch, joined by commas with no blanks. Each one must be a Kubernetes namespace name (an RFC 1123 label: lower-case letters, digits and dashes, at most 63 characters, starting and ending with a letter or a digit). The whole value `allnamespaces` means every namespace of the cluster. An empty entry is passed over, and an empty value watches nothing. |
| `SENDER_ID` | Put before the namespace to make the sender id. At most 193 bytes and no control character; it may be empty. |
| `REARM_URI`, `REARM_API_ID`, `REARM_API_KEY` | Must not be empty. The rearm CLI reads them from the environment; the key is never put on a command line. |

What it does when a value or a command does not fit:

- An entry of `NAMESPACE` that is not a namespace name (for example one with a capital letter, a dot, a blank after a comma or a leading dash) is skipped, and no command runs with it. The other namespaces are still watched. After each pass with such an entry the script writes one line, for example `namespace list: 1 elements refused (positions 2): not an RFC 1123 label; the others are watched`. The line gives positions in the list and never the entry itself.
- A `SENDER_ID` that breaks its rule, or an empty `REARM_URI`, `REARM_API_ID` or `REARM_API_KEY`, stops the container at start with a line that names the variable or the rule.
- If the pods of a namespace cannot be read, the script logs `could not read the pods of namespace <namespace>; nothing is sent for it in this pass`. Nothing is sent for that namespace in that pass, and its last good state is kept for the next comparison.
- If ReARM does not accept a report, the script logs `the report for namespace <namespace> was not accepted (status <n>)`. The report is sent again only when the namespace's pods change.
- With `allnamespaces`, if the namespaces of the cluster cannot be listed, the script logs `could not list namespaces; nothing is watched in this pass`.

The image build runs the script's tests (`rearm-watcher/tests/run.sh`) in the image itself, with stand-ins for kubectl and the rearm CLI. Each image that passed carries the marker file `/script-test-ok`.

### The watcher's chart

The chart `rearm-watcher` (`deploy/rearm-watcher-helm`) installs the watcher's Deployment, its ServiceAccount and the rights to read pods. ReARM CD installs it as the release `rearm-watcher` in its own namespace and sets `namespace` and `rearmUri` (and `image.repository` when its `watcherImage` value is set); it can also be installed on its own. The values that shape what the watcher does:

| Value | Default | Rule |
|---|---|---|
| `namespace` | `allnamespaces` | The namespaces to watch: Kubernetes namespace names (RFC 1123 labels: lower-case letters, digits and dashes, at most 63 characters, starting and ending with a letter or a digit) joined by commas with no blanks. The whole value `allnamespaces` gives the watcher a ClusterRole and watches every namespace; otherwise the chart writes one Role and one RoleBinding into each namespace of the list. An empty entry is passed over, and an empty value writes no Role and watches nothing. |
| `sender` | `default` | Put before the namespace to make the sender id. At most 193 characters and no control character; it may be empty. |
| `rearmUri` | none | The address of ReARM. Must be set. |
| `image.repository` | the pinned image | The watcher's image, by tag and digest. |
| `enabled` | `true` | `false` renders no object. |

The chart ships a values schema (`values.schema.json`) for `namespace` and `sender`. Helm checks it on every `helm install`, `helm upgrade` and `helm template`, before anything is sent to the cluster: a value that breaks the rule above (for example `ns-a, ns-b` with a blank, a capital letter, or a sender with a line break) is refused with a message that names the value, and a running release is left as it is. The other values are not constrained by the schema.

Every value the chart writes into a manifest is quoted, so it stays one text whatever it holds: a namespace named `123`, `true` or `null` is watched like any other.

The chart's tests (`deploy/rearm-watcher-helm/tests/run.sh`) render the chart with `helm template` for each case and check the output; run them with `bash deploy/rearm-watcher-helm/tests/run.sh` (set `HELM` to choose the helm binary). They are not packaged with the chart.

## The sealing certificate

ReARM seals secrets for this cluster with the certificate of the cluster's Sealed Secrets controller. ReARM CD reads that certificate from the controller when it starts and every ten minutes, and sends it to ReARM.

- ReARM stores the first certificate it is sent, and answers yes when it is sent the one it holds.
- ReARM refuses a different certificate sent by ReARM CD. This is on purpose: the cluster's key alone cannot change the certificate that secrets are sealed for. ReARM CD then logs `sealing certificate not confirmed by the hub` once and keeps working.
- This happens on every cluster after a while. By default the controller makes itself a new key every 30 days and keeps the old ones. ReARM goes on sealing for the certificate it holds, and the controller opens that as long as it keeps the older key. Nothing needs to be done.
- To move ReARM to the controller's newest certificate, or after the controller's keys were lost or replaced (deployments with secrets then fail in the phase SECRETS): a user who may change the cluster in ReARM opens its page, edits the property `SEALED_SECRETS_CERT` and pastes what `kubeseal --fetch-cert` prints. ReARM checks that the text is a certificate. Within ten minutes ReARM CD logs `sealing certificate confirmed by the hub`.
- Deleting the property works too: ReARM CD registers the controller's certificate at its next check. Until then ReARM cannot hand out secrets for the cluster, and it stores the first certificate that arrives with the cluster's key. Prefer the edit.
- `workspace/sealedCert.pem` holds the last certificate ReARM confirmed to this agent.

Under `DRY_RUN=true` the check reads the controller's certificate but sends nothing to ReARM and writes no `sealedCert.pem`; it logs one `DRY_RUN: would execute` line for the registration.

An earlier version may have recorded a certificate that ReARM had refused. This version asks ReARM at every check, so you may see the line `sealing certificate not confirmed by the hub` once after the upgrade. It needs no action unless deployments with secrets fail.

## Workspace Backup to S3

ReARM CD can periodically back up the workspace directory to an S3 bucket. Backups are encrypted with AES-256-CBC before upload.

To enable, set the following environment variables:

| Variable | Required | Description |
|---|---|---|
| `BACKUP_ENABLED` | Yes | Set to `true` to enable backups |
| `BACKUP_SCHEDULE` | Yes | Cron schedule expression (e.g. `0 2 * * *` for daily at 2 AM) |
| `AWS_REGION` | Yes | AWS region of the S3 bucket |
| `AWS_BUCKET` | Yes | S3 bucket name |
| `ENCRYPTION_PASSWORD` | Yes | Password used for AES-256-CBC encryption |
| `AWS_ACCESS_KEY_ID` | No | AWS access key (falls back to default AWS credential chain) |
| `AWS_SECRET_ACCESS_KEY` | No | AWS secret key (falls back to default AWS credential chain) |
| `BACKUP_PREFIX` | No | Prefix for backup file names in S3 |

The backup process:
1. Creates a tar.gz archive of the workspace directory
2. Encrypts it using `openssl enc -aes-256-cbc -a -pbkdf2 -iter 600000 -salt`
3. Uploads the encrypted file to the specified S3 bucket

The password is handed to `openssl` exactly as `ENCRYPTION_PASSWORD` holds it. Versions of ReARM CD that ran `openssl` through a shell let the shell read a `$`, a backquote, a backslash or a double quote in the password first, so an archive made by such a version with such a password opens with what the shell made of it, not with the password as written.

### Restoring

ReARM CD uploads backups and never downloads one. A restore is done by hand,
and in almost every case the right restore is an **empty workspace**.

**What the workspace is.** ReARM CD's working memory: the charts it
downloaded, the values it merged, and small records of what it installed last.
All of it is rebuilt from ReARM and from the cluster. The backup lets you look
up what ReARM CD had installed and with which values. ReARM CD does not need
it to start again.

**After a lost or damaged volume**

1. Stop ReARM CD:
   `kubectl scale statefulset <release>-rearm-cd -n <namespace> --replicas=0`
2. Give it an empty volume: delete the PersistentVolumeClaim
   `rearm-cd-workspace-<release>-rearm-cd-0`, or empty the volume.
3. Start it: `kubectl scale statefulset <release>-rearm-cd -n <namespace> --replicas=1`
4. On its first pass ReARM CD downloads every chart of the instance's plan and
   runs one `helm upgrade --install` per deployment (with Argo CD: applies each
   Application once). This is an ordinary upgrade to the version and values of
   the plan. If the watcher is switched off (`enableWatcher: false`), ReARM CD
   has no record of a watcher after this: it leaves a watcher that is still
   installed running and names it in a warning at each start (see "The
   watcher: removing it by hand").
5. Look for leftovers. ReARM CD only uninstalls what it has a record for. A
   deployment that was removed from the plan while the records were lost stays
   installed. Compare `helm list -A` (with Argo CD:
   `kubectl get applications -A -l reliza.io/type=cdresource`) with the
   instance's plan and remove by hand what is no longer planned. Deleting an
   Application of ReARM CD also removes what it deployed (Argo CD's resources
   finalizer): delete one only for a deployment that is no longer planned.

**Looking into an archive**

```bash
aws s3 cp s3://<bucket>/<archive>.tar.gz.enc .   # or any other S3 client
# Fill the variable with every byte of the configured ENCRYPTION_PASSWORD, a line break at its end included.
# Taken from the Secret that holds ENCRYPTION_PASSWORD (the trailing x keeps a final line break; it is cut off again):
BACKUP_PASSWORD=$(kubectl get secret <secret> -n <namespace> -o jsonpath='{.data.ENCRYPTION_PASSWORD}' | base64 -d; printf x)
BACKUP_PASSWORD=${BACKUP_PASSWORD%x}; export BACKUP_PASSWORD
openssl enc -d -aes-256-cbc -a -pbkdf2 -iter 600000 -pass env:BACKUP_PASSWORD \
  -in <archive>.tar.gz.enc -out workspace.tar.gz
mkdir restored && tar -xzf workspace.tar.gz -C restored
```

Give the password with `-pass env:<NAME>`, from a variable that holds exactly the configured value (the command above keeps every byte; a plain `read -r` or a bare `$(...)` stops at or drops a final line break, and the archive then does not open; if the password comes from another source than the Secret, such as a password manager's command, use the same `$(...; printf x)` form and cut the `x` off, and do not type the password into a shell prompt, where it would also reach the shell's history): ReARM CD gives it to `openssl` the same way, through the environment of that one process, and never trims it. A line break at the end of the configured value is part of the password, and `-pass file:` or `-pass stdin` would drop it (they read the first line only, and at most 1023 bytes), so the archive would not open. An archive made by a version that still started a shell, with a `$`, a backquote, a backslash or a double quote in the password, opens with what the shell made of the password at that time; the simplest cure is a password without these characters and a new backup. Each backup is staged in a directory of its own (mode 0700) that is removed when the backup ends.

Do this on a machine of your own, not in the ReARM CD pod. The archive holds
one directory per deployment, named `<namespace>---<product>` in lower case.
The files `install-values.yaml`, `argo-app.yaml` and `rearm-custom-values.yaml`
can hold secrets in plain text: treat the unpacked archive as a secret and
delete it when you are done. Opening an archive does not prove that it is the
one ReARM CD uploaded; restrict who may write to the bucket.

**Copying an archive back into the workspace**

Do it only when nothing was installed, upgraded, uninstalled or taken out of
the plan since the archive was made, with ReARM CD stopped the whole time. In
every other case a restore must not bring back:

| File or directory | Why not |
|---|---|
| the directory of a deployment that is no longer in the plan | from the record in it, ReARM CD uninstalls the Helm release (or deletes the Application) of that name on its first pass, also when someone else has installed it since |
| `last_version`, `values-diff.yaml`, `values-diff-prev.yaml` | they say what was installed last. When they match the plan, ReARM CD installs nothing, although the cluster may run something else |
| the unpacked chart and its `.tgz` | with a matching `last_version` the stored chart is used for the next install |
| `objects.json` | it names the objects ReARM CD made by their ids. For an object that was made anew since, ReARM CD refuses the deployment until the file is removed |
| `install-values.yaml`, `argo-app.yaml`, `rearm-custom-values.yaml`, `reposecret.yaml` | they are written again before use. An old copy only puts old secrets back on the volume |
| `sealedCert.pem`, the directory `watcher/` | hold the last sealing certificate ReARM confirmed and which watcher was installed. A restored copy of the certificate changes one log field until the next check; ReARM CD asks ReARM at every check in any case, and installs the watcher once more |

That leaves nothing worth copying, which is why the empty workspace is the
supported way.
