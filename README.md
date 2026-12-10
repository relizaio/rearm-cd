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

In this mode, ReARM CD will log all mutating helm and kubectl commands (install, upgrade, uninstall, delete, create namespace) but will not execute them. Read-only operations such as chart downloads, value merging, and metadata streaming will continue to run normally. Each logged line shows the program and its argument list, one argument after another; an argument that holds a blank, a quote or a control character is shown in double quotes.

## Debug Logging

To enable debug level logging, set the `LOG_LEVEL` environment variable to `debug`:

```
LOG_LEVEL=debug
```

This will output additional diagnostic information such as custom values resolution details and other internal state.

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
