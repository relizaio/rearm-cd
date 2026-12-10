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

## October 2026 eMudhra CA compromise: upgrade to the fixed images
The private keys of eight eMudhra intermediate CAs were compromised (https://emudhra.we-have-a-problem.com/); the TLS clients inside ReARM CD and the watcher (the agent, the rearm CLI, helm) check no revocation, so every image built before the fix accepts a certificate an attacker can mint for ReARM, for a Helm chart repository or for an OCI registry the agent pulls from. The fixed images are the `rearm-cd-app` and `rearm-watcher-app` tags the charts pin from chart versions `rearm-cd` > 0.4.3 and `rearm-watcher` > 0.1.24 on (the first fixed tags are named in the release notes of those chart versions); each carries the marker file `/trust-gate-ok` (`kubectl exec <pod> -- cat /trust-gate-ok`), written only when the build's trust-store gate passed. Upgrade with `helm upgrade -n rearm-cd rearm-cd oci://registry.relizahub.com/library/rearm-cd` (the watcher is a sub-chart of rearm-cd when `enableWatcher` is true). Check inside the pod: `kubectl exec <pod> -- sh -c 'apk add --no-cache curl >/dev/null; curl -sS https://dv-g3b-emudhra.we-have-a-problem.com/; echo exit $?'` must print a certificate error and `exit 60`; any HTTP answer means the store still trusts the compromised chain. Your nodes' OS stores (kubelet image pulls, any curl on the host): Ubuntu `apt-get update && apt-get install -y --only-upgrade ca-certificates` (20260816ubuntu0.<release>.1); Debian the page's `sed` on /etc/ca-certificates.conf plus `update-ca-certificates`; Alpine `apk upgrade ca-certificates ca-certificates-bundle` (20261020-r0).

## RBAC Configuration

By default, ReARM CD is installed with cluster-wide permissions (ClusterRole and ClusterRoleBinding). You can customize the RBAC configuration via Helm values:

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

### Security Considerations

- Namespace-scoped RBAC prevents privilege escalation — ReARM CD cannot create ClusterRoles or grant itself access to other namespaces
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

In this mode, ReARM CD will log all mutating helm and kubectl commands (install, upgrade, uninstall, delete, create namespace) but will not execute them. Read-only operations such as chart downloads, value merging, and metadata streaming will continue to run normally.

## Debug Logging

To enable debug level logging, set the `LOG_LEVEL` environment variable to `debug`:

```
LOG_LEVEL=debug
```

This will output additional diagnostic information such as custom values resolution details and other internal state.

## The watcher

The watcher (image `rearm-watcher-app`, chart `rearm-watcher`) runs beside ReARM CD and reports to ReARM which images run in the namespaces it watches. On every pass, every 30 seconds plus 5 seconds per namespace, it lists the pods of each namespace and, when they changed since its last pass, sends that namespace's pod list with the rearm CLI under the sender id `<SENDER_ID><namespace>` (by default `default<namespace>`). A new pod sends every namespace once, because it starts with nothing to compare with.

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
