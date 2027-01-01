# Pulse on Kubernetes

This guide explains how to deploy the Pulse Server (Hub) and Pulse Agents on Kubernetes clusters, including immutable distributions like Talos Linux.

> **Navigation note (v6):** Kubernetes has its own page at `/kubernetes`, opening on **Kubernetes → Overview** (`/kubernetes/overview`) with tabs for **Overview** (`/kubernetes/overview`), **Nodes** (`/kubernetes/nodes`), **Workloads** (`/kubernetes/workloads`), **Services** (`/kubernetes/services`), **Storage** (`/kubernetes/storage`), **Configuration** (`/kubernetes/configuration`), and **Events** (`/kubernetes/events`). **Overview** leads with active health alerts, nodes needing attention, clusters, and workloads, while pods, Deployments, controllers, and autoscaling also appear under **Workloads**. Tabs outside **Overview** appear only when the agent reports inventory for them, so a minimal read-only RBAC role shows only the tabs it can collect.

## Prerequisites

- A Kubernetes cluster (v1.19+)
- `helm` (v3+) installed locally
- `kubectl` configured to talk to your cluster

## Proxmox backup safety

**A Kubernetes-hosted Pulse server can still send QEMU Guest Agent requests to
Proxmox VMs, including with API-only monitoring.** The Kubernetes-only collector
below is a separate component: stopping its DaemonSet does not stop the server's
Proxmox polling. Read [Backup safety](VM_DISK_MONITORING.md#backup-safety) before
changing an affected installation.

For an affected server, prepare a controller-aware pause **before a planned
freeze-enabled backup**, using your cluster's normal maintenance procedure.
This is not incident recovery or an automatic backup hook. If a backup is
already in progress, a guest is unresponsive or an operation's state is unknown,
do not restart pods or send guest-agent probes to diagnose it. Use the
guest/platform's recovery procedure and preserve the original evidence.

**Check data persistence before stopping pods.** Confirm the installed server's
effective data paths use retained persistent storage, not `emptyDir` or the
container filesystem: deleting those pods can lose configuration, history and
credentials. The chart defaults to persistence, but setting
`persistence.enabled=false` uses `emptyDir`. If persistence is unknown or state
is ephemeral, stop here and arrange preserved-state maintenance before the
backup window, and do not scale down as a diagnostic. A configuration export alone
does not cover [full-state recovery](MIGRATION.md#full-state-recovery).

1. **Identify every Pulse server and its owner.** Confirm the cluster,
   namespace, controller and existing pods for each server polling the affected
   guests, including servers outside this cluster. Record the actual desired
   replica count and whether each deployment controller, autoscaler, GitOps
   reconciler and automatic updater was active. Keep that record private.
   The chart's default is not evidence of your installed state. An unknown
   owner or another polling server prevents a confirmed pause.
2. **Prevent replacement, then stop the server through its owning controller.**
   Use the controller's supported maintenance controls, including suspending
   reconciliation or autoscaling where needed, before deliberately scaling the
   server to zero. Deleting a pod only invites its controller to replace it, and
   pausing a Deployment rollout does not stop existing pods. Confirm the
   desired count remains zero, every previous server process has terminated
   normally and no replacement is polling. A force-deleted, terminating or
   unreachable pod, a failed shutdown or missing termination evidence is not
   a confirmed stop. Do not force deletion, uninstall Helm, delete PVCs or
   recreate Secrets to satisfy this check. **Pulse monitoring and alerts are
   unavailable while stopped**, so arrange independent outage coverage.
3. **Keep the pause until independent recovery checks pass.** Stopping the
   server does not cancel a guest-agent request already issued. Let existing
   operations finish normally, and if their state is unknown, do not start the
   planned backup on the strength of zero replicas or an elapsed wait. After
   the backup ends, established checks independent of Pulse and the QEMU Guest
   Agent must confirm **thaw, fresh successful workload writes to every
   filesystem covered by the backup, and workload liveness**. An OK task, an
   absent lock, a console connection or a write to only the OS disk is not
   enough. If any check fails or is unavailable, keep the pause and use the
   guest/platform's recovery procedure, without a new backup or probe.
4. **Restore only the recorded prior state after all checks pass.** Restore
   each server's original desired count and only the reconciliation,
   autoscaling and updater controls that were active beforehand. A previously
   zero-replica server stays at zero, and an unknown prior state is not permission
   to start it. Preserve the existing image, PVCs, configuration, identities
   and credentials. Confirm the intended server is ready and monitoring is
   fresh before relying on alerts again. Do not use an install command from
   this page as a restart or recovery shortcut.

If your cluster cannot establish these conditions, do not treat a deleted pod
or a successful scale request as permission to start the planned backup. This
guidance does not establish that a native freeze/thaw defect has been fixed.

## 1. Deploying the Pulse Server

The Pulse Server is the central hub that collects metrics and manages agents.

Already running Pulse? Follow [Upgrade and recover an existing Helm release](#upgrade-and-recover-an-existing-helm-release) before changing the chart.

### Option A: Using Helm (Recommended)

1.  Add the Pulse Helm repository:
    ```bash
    helm repo add pulse https://rcourtman.github.io/Pulse
    helm repo update
    ```

2.  Install the chart:
    ```bash
    helm upgrade --install pulse pulse/pulse \
      --namespace pulse \
      --create-namespace \
      --set persistence.enabled=true \
      --set persistence.size=10Gi
    ```

    > For production, choose the right `persistence.storageClass`. With persistent storage the chart requires one server and uses `Recreate` so two servers cannot share the volume during an upgrade.

3.  Open Pulse. The chart creates a `ClusterIP` service, so forward the port:
    ```bash
    kubectl -n pulse port-forward svc/pulse 7655:7655
    ```
    Then open <http://localhost:7655> and paste the setup token this prints:
    ```bash
    kubectl -n pulse exec deploy/pulse -- /app/pulse bootstrap-token
    ```

    For permanent access, set `ingress.enabled=true` or `service.type=LoadBalancer`.

    If Pulse itself serves HTTPS, the chart's probes switch to HTTPS when `HTTPS_ENABLED`, `TLS_CERT_FILE` and `TLS_KEY_FILE` are in `server.env` or `server.extraEnv`. If you set them another way, such as `server.envFrom`, also set `server.probeScheme=HTTPS`.

### Upgrade and recover an existing Helm release

Use the **existing release and namespace** in your cluster manager. Do not
uninstall Pulse or delete its volume. A brief pause is normal while the old
server stops and the new one starts.

1. **Check what you will keep.** Record the running image and edition, saved
   values, Secret references and the name of the claim mounted at `/data`.
   While signed in as an administrator, open `/api/metrics-store/stats`
   under your Pulse address in the same browser. If `enabled` is `false`,
   recent charts can exist only in memory. Stopping that server loses
   those readings. Keep it running while you save any charts you need
   for reference. A screenshot cannot restore the readings to Pulse.
   If `enabled` is `true`, the store opened. Check for older points and
   verify the database in your backup. Never change the owner of a shared
   volume to fix a storage problem.
2. **Back up before the change.** Stop writes and take a consistent
   [full-state backup](MIGRATION.md#full-state-recovery), including the
   matching keys and any stores outside the claim. Verify the copy in
   isolation. Keep credentials out of command arguments and support posts.
3. **Save a safe return point.** If the current revision uses
   `RollingUpdate`, apply the new chart first with the **current server
   image** pinned. Keep the saved values, including any private image and
   metrics path. Review the rendered change before applying it. Check for
   one server, `Recreate` and the same claim. Verify the old version still
   works and record this revision in the release history.
4. **Change the server image.** Select the exact target for your edition in
   the same chart. Check that one server becomes ready and the existing claim
   is still attached. Sign in, check settings, earlier history and alert
   records, then confirm that agents send fresh reports with their existing
   tokens. If you see first-time setup, stop and check the claim and keys
   before making any changes.

Prefer your saved overrides with the new chart defaults. With
`--reuse-values`, Helm can also carry old defaults forward. The current
chart enforces one server and `Recreate` for persistent storage. Check any
optional agent image and command. An untagged retired Pulse agent image now
uses the unified agent. Review pinned or custom images separately.

If Helm 4 refuses the change with `spec.strategy.rollingUpdate: Forbidden`,
check the old pod and its data. Use client-side apply (`--server-side=false`)
for the first change to `Recreate`. Then resume normal upgrades.

**If the upgrade fails**, check which image is running before retrying.
Resolve storage, memory or image pull errors first. A rollback restores the
chosen revision's deployment strategy. Never roll back to a revision that
uses `RollingUpdate` on the claim. Two servers can write to it at once.

**Returning to v5 or an incompatible data format** also requires the matching
backup. Disable automatic rollback across that change. Stop the server, wait
until no pod uses the volume and preserve the failed state. Restore the
verified older data and keys to an empty, isolated destination before
starting the matching image. Changes made after the backup will be absent.
A Helm rollback alone cannot restore those files. Use only a revision with
`Recreate` and the correct data. Repeat the checks in step 4.

### Option B: Generating Static Manifests (For Talos / GitOps)

If you cannot use Helm directly on the cluster (e.g., restricted Talos environment), you can generate standard Kubernetes YAML manifests:

```bash
helm repo add pulse https://rcourtman.github.io/Pulse
helm repo update
helm template pulse pulse/pulse \
  --namespace pulse \
  --set persistence.enabled=true \
  > pulse-server.yaml
```

Most of the generated objects do not name a namespace, so create it and pass it
to `kubectl`:

```bash
kubectl create namespace pulse
kubectl apply -n pulse -f pulse-server.yaml
```

## 2. Deploying the Pulse Agent

### Helm Chart Agent Mode

The Helm chart includes an optional `agent` section that deploys the unified `pulse-agent`.
By default, this workload runs in container-monitoring mode (`--enable-docker --enable-host=false`)
and mounts `/var/run/docker.sock` from the node, so it reads containers only on
nodes that run Docker.

The chart's probes reach the agent on the pod IP, so while a probe is enabled
the chart makes the agent listen on `agent.healthPort` (`9191`) on all pod
interfaces. Anything that can reach the pod can then also read `/status` and
`/metrics` without a login. They show module states, error messages, the agent
version and destination names. Limit access with a NetworkPolicy. To choose the
address yourself, set `PULSE_HEALTH_ADDR` in `agent.extraEnv`. To keep the
agent on loopback only, turn off both `agent.livenessProbe.enabled` and
`agent.readinessProbe.enabled`.

For Kubernetes monitoring, use a custom DaemonSet as shown below.

### Prepare an agent Secret

Complete setup on the running Pulse server, then create a token in
**Settings → Security → API Access** (`/settings/security/api`) with
`kubernetes:report`. Add `agent:report` only if you also enable host metrics.
Do not reuse an administrator token. Pulse v6 does not provision API tokens from
the legacy `API_TOKENS` server environment variable.

On your kubectl workstation, save only the token in a private, regular file
outside your GitOps repository. Do not paste it into a shell assignment, a
`--from-literal` argument, a Helm value or the DaemonSet YAML. Run these Bash
steps as the credential's owner, not with `sudo`. Stop if preparation or the
editor fails; do not continue to Secret creation. Existing token contents are
preserved until you deliberately edit them. Symlinked paths and non-regular
token files are refused before opening the editor:

```bash
(
  set -eu
  umask 077
  config_dir="$HOME/.config/pulse"
  token_file="$config_dir/kubernetes-agent-token"
  if [ -L "$HOME/.config" ] || [ -L "$config_dir" ] || [ -L "$token_file" ]; then
    printf 'Refusing a symlinked credential path.\n' >&2
    exit 1
  fi
  for directory in "$HOME/.config" "$config_dir"; do
    if [ -e "$directory" ] && { [ ! -d "$directory" ] || [ ! -O "$directory" ]; }; then
      printf 'Credential directories must belong to the current user.\n' >&2
      exit 1
    fi
  done
  if [ -e "$token_file" ] && { [ ! -f "$token_file" ] || [ ! -O "$token_file" ]; }; then
    printf 'Token file must be a regular file owned by the current user.\n' >&2
    exit 1
  fi
  mkdir -p "$config_dir"
  chmod 700 "$config_dir"
  touch "$token_file"
  chmod 600 "$token_file"
  vi "$token_file"
)
```

After saving the token in the editor, create the Secret in the same namespace
as the agent. This is a provisioning operation that can change cluster state,
not a diagnostic for a missing reading. Check your current kubectl context and
intended namespace privately before proceeding. The generated Secret goes
directly to kubectl, not to your terminal or a checked-in manifest. Recheck the
credential path before either pipeline; an empty, unreadable or unsafe file
stops before contacting the cluster. The subshell stops on either pipeline's
failure; do not continue to the agent deployment if it fails:

```bash
(
  set -euo pipefail
  umask 077
  config_dir="$HOME/.config/pulse"
  token_file="$config_dir/kubernetes-agent-token"
  if [ -L "$HOME/.config" ] || [ -L "$config_dir" ] || [ -L "$token_file" ]; then
    printf 'Refusing a symlinked credential path.\n' >&2
    exit 1
  fi
  for directory in "$HOME/.config" "$config_dir"; do
    if [ ! -d "$directory" ] || [ ! -O "$directory" ]; then
      printf 'Credential directories must belong to the current user.\n' >&2
      exit 1
    fi
  done
  if [ ! -f "$token_file" ] || [ ! -O "$token_file" ] || [ ! -r "$token_file" ] || [ ! -s "$token_file" ]; then
    printf 'Token file must be owned, readable, regular and non-empty.\n' >&2
    exit 1
  fi
  chmod 700 "$config_dir"
  chmod 600 "$token_file"
  kubectl create namespace pulse --dry-run=client -o yaml | \
    kubectl apply --server-side --field-manager=pulse-agent-setup -f -
  kubectl -n pulse create secret generic pulse-agent-env \
    --from-file=PULSE_TOKEN="$token_file" \
    --dry-run=client -o yaml | \
    kubectl apply --server-side --field-manager=pulse-agent-setup -f -
)
```

Server-side apply avoids copying the token into a last-applied annotation. If
another manager owns the Secret fields, reconcile that ownership instead of
forcing the conflict. Kubernetes Secrets are base64-encoded, **not inherently
encrypted**: restrict Secret access with RBAC and configure cluster encryption
at rest. Never share Secret YAML, Helm secret values or the local token file in
diagnostics. Keep the file private or remove it after provisioning; revoke a
token in Pulse when it is no longer needed. Secret rotation requires restarting
the agent pods because these examples read it into the environment at startup.

### OpenShift profile (Helm)

The chart has an SCC-compatible OpenShift profile for the Pulse server and an
optional cluster-level Kubernetes collector:

For a new server, deploy the server first and complete its browser setup before
creating the scoped agent token:

```bash
helm upgrade --install pulse pulse/pulse \
  --namespace pulse --create-namespace \
  --set openShift.enabled=true
```

Create `pulse-agent-env` using the private-file steps above, then enable the
collector:

```bash
helm upgrade --install pulse pulse/pulse \
  --namespace pulse \
  --set openShift.enabled=true \
  --set openShift.kubernetesAgent.enabled=true \
  --set openShift.kubernetesAgent.clusterID=my-openshift-cluster \
  --set agent.secretEnv.name=pulse-agent-env \
  --set 'agent.secretEnv.keys[0]=PULSE_TOKEN'
```

Using a pre-created Secret keeps the token out of Helm release values. For an
agent reporting to an existing external Pulse server, create the token there
and set both `agent.env[0].name=PULSE_URL` and `agent.env[0].value` to that
server's reachable HTTPS address. Setting only the value drops the variable's name.
Keep certificate verification enabled.

The profile deliberately:

- lets the OpenShift SCC assign the server and agent UID, GID, and filesystem
  group instead of pinning `1000` or `0`;
- runs one non-privileged agent replica with `--enable-kubernetes` and
  `--enable-host=false`;
- does not mount `/var/run/docker.sock` (OpenShift uses CRI-O);
- creates a dedicated service account and read-only ClusterRole/Binding for
  the Kubernetes objects Pulse collects; and
- uses a stable cluster agent ID, configurable through
  `openShift.kubernetesAgent.clusterID`.

The default role intentionally does not grant Kubernetes `secrets` or
`nodes/proxy`.
Secret metadata inventory and direct kubelet-summary fallback therefore remain
unavailable under this least-privilege profile; OpenShift's metrics API supplies
the normal node and pod usage path.

Standard Kubernetes resources—including nodes, pods, Deployments, StatefulSets,
DaemonSets, Jobs, Services, Ingresses, storage, policy, RBAC summaries, events,
and metrics—are collected. OpenShift-native Routes and DeploymentConfigs are
not yet modeled; workloads managed only by those APIs may appear as pods
without their OpenShift controller.

### Unified Agent on Kubernetes (DaemonSet)

To monitor Kubernetes resources, run the unified agent as a DaemonSet and enable the Kubernetes module.

**Recommended options:**
- **Kubernetes-only monitoring**: `PULSE_ENABLE_KUBERNETES=true` and `PULSE_ENABLE_HOST=false` (no host mounts required).
- **Node and pod CPU/memory usage**: the Kubernetes module reads the cluster's
  `metrics.k8s.io` API. It does not require host mounts or privileged mode;
  the [read-only RBAC example](#rbac) includes the necessary metrics permissions.
- **Additional host-local telemetry**: a separate, deliberate host-agent
  deployment, with a distinct identity for each node. See
  [host metrics](#add-host-metrics-optional); do not enable it merely to repair
  missing API usage.

#### Minimal DaemonSet Example

This uses the main `rcourtman/pulse` image but runs the `pulse-agent` binary directly.
Create the `pulse-agent-env` Secret above and the RBAC resources below before
applying the DaemonSet. The YAML contains only the Secret reference, not the token.

```yaml
apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: pulse-agent
  namespace: pulse
spec:
  selector:
    matchLabels:
      app: pulse-agent
  template:
    metadata:
      labels:
        app: pulse-agent
    spec:
      serviceAccountName: pulse-agent
      containers:
        - name: pulse-agent
          image: rcourtman/pulse:latest
          # /usr/local/bin/pulse-agent is an arch-resolved symlink in the
          # main Pulse image, so this manifest works on both amd64 and
          # arm64 nodes without changes.
          command: ["/usr/local/bin/pulse-agent"]
          args:
            - --enable-kubernetes
          env:
            - name: PULSE_URL
              value: "http://pulse.pulse.svc.cluster.local:7655"
            - name: PULSE_TOKEN
              valueFrom:
                secretKeyRef:
                  name: pulse-agent-env
                  key: PULSE_TOKEN
            - name: PULSE_AGENT_ID
              value: "my-k8s-cluster"
            - name: PULSE_ENABLE_HOST
              value: "false"
            - name: PULSE_KUBE_INCLUDE_ALL_PODS
              value: "true"
            - name: PULSE_KUBE_INCLUDE_ALL_DEPLOYMENTS
              value: "true"
          securityContext:
            readOnlyRootFilesystem: true
            allowPrivilegeEscalation: false
          resources:
            requests:
              cpu: 50m
              memory: 128Mi
            limits:
              memory: 512Mi
      tolerations:
        - operator: Exists
```

> **Note for ARM64 clusters**: The `/usr/local/bin/pulse-agent` symlink in the
> main image resolves to the correct bundled binary for both amd64 and arm64.

If your release or namespace has another name, keep the full
`<service>.<namespace>.svc.cluster.local` form in `PULSE_URL`. The agent refuses
plain HTTP to shorter names such as `pulse.pulse` or `pulse.pulse.svc`, because
it cannot tell that they are local.

**To update this agent, update its image.** Its root filesystem is read-only, so
the agent's built-in updater cannot replace the binary. Set
`PULSE_DISABLE_AUTO_UPDATE` to `"true"` in `env` to stop it trying. With the
`latest` tag, restarting the DaemonSet pulls the current image. With a pinned
tag, change the tag and apply the manifest again.

```bash
kubectl -n pulse rollout restart daemonset/pulse-agent
```

Use a token scoped for the agent:
- `kubernetes:report` for Kubernetes reporting
- `agent:report` if you enable host metrics

#### Cluster management and API token scopes

Kubernetes reporting and cluster lifecycle actions use separate scopes and enforce organization-admin authority (an instance administrator in the default organization, the selected organization's owner or admin in a non-default organization, or a proxy user with the configured admin role):

- **Reporting (`POST /api/agents/kubernetes/report`):** Accepts an API token with `kubernetes:report` (including organization-bound tokens targeting their own organization) or organization-admin session/proxy authority. Report payloads are capped at 2 MiB encoded and 10 MiB decoded JSON.
- **Cluster lifecycle (`DELETE /api/agents/kubernetes/clusters/{id}`, `POST /api/agents/kubernetes/clusters/{id}/allow-reenroll`, `PUT .../unhide`, `PUT .../pending-uninstall`, `PUT .../display-name`):** Requires organization-admin authority and, for API tokens, the `kubernetes:manage` scope. A `kubernetes:report` agent token cannot remove, rename, unhide, or unblock a cluster.
- **Removal and re-enrolment block:** Deleting a cluster removes it and blocks future reports for that cluster ID for 24 hours, or until an administrator clears the block with **Allow re-enrol** in **Settings → Infrastructure → Agent Doctor** or via `POST /api/agents/kubernetes/clusters/{id}/allow-reenroll`. Deleting it also revokes the agent's API token, unless another agent still reports with it. To bring the cluster back, clear the block and give the agent a new token.

#### Important DaemonSet Configuration

##### PULSE_AGENT_ID (Required for DaemonSets)

When running as a DaemonSet, all pods share the same API token but need a unified identity. Without `PULSE_AGENT_ID`, each pod auto-generates a unique ID (e.g., `mac-xxxxx`), causing token conflicts:

```text
API token is already in use by agent "mac-aa5496fed726". Each Kubernetes agent must use a unique API token.
```

Set `PULSE_AGENT_ID` to a shared cluster name so all pods report as one logical agent:

```yaml
- name: PULSE_AGENT_ID
  value: "my-k8s-cluster"
```

##### Resource Visibility Flags

By default, Pulse only shows resources with problems (unhealthy pods, failing deployments). To see all resources:

| Environment Variable | Description | Default |
|---------------------|-------------|---------|
| `PULSE_KUBE_INCLUDE_ALL_PODS` | Show all non-succeeded pods, not just problematic ones | `false` |
| `PULSE_KUBE_INCLUDE_ALL_DEPLOYMENTS` | Show all deployments, not just those with issues | `false` |
| `PULSE_KUBE_MAX_PODS` | Most pods in one report. Raise it if your cluster has more, or some pods are left out, healthy ones before those with problems | `200` |

For most monitoring use cases, set both to `true`:

```yaml
- name: PULSE_KUBE_INCLUDE_ALL_PODS
  value: "true"
- name: PULSE_KUBE_INCLUDE_ALL_DEPLOYMENTS
  value: "true"
```

See [UNIFIED_AGENT.md](UNIFIED_AGENT.md) for all available configuration options.

#### Add Host Metrics (Optional)

Keep the cluster example **Kubernetes-only**. Its shared `PULSE_AGENT_ID` is
not an identity for every host: enabling host reporting under that same ID can
combine different nodes' host readings. Do not turn on `PULSE_ENABLE_HOST` or
add privileged mode and host-root mounts to obtain Kubernetes CPU/memory usage.
Use the metrics API and its read permissions instead.

Host-local disks, sensors and other host readings are a different collection
path. If you deliberately need them, plan a separate node-local deployment
through the [Unified Agent configuration](UNIFIED_AGENT.md#configuration),
with only the access those collectors need, persistent agent state and a
distinct, stable identity for each node. A Kubernetes-only `kubernetes:report`
token does not authorise host reporting; that path also needs `agent:report`.
It is not a reason to reuse an administrator token.

For an existing installation, preserve the current IDs, credentials and state;
do not rename, re-enrol or restart agents just to diagnose missing usage. Use
the [identity checks](UNIFIED_AGENT.md#duplicate-agents) before repairing a
confirmed host-identity collision. Read-only host mounts do not remove the
security exposure of a privileged pod, and neither changes Kubernetes API RBAC.

#### RBAC

The Kubernetes module uses the pod's service account to read the cluster API.
The minimal role below covers node, pod and Deployment inventory, their
CPU/memory usage from `metrics.k8s.io`, and optional recovery records. It is
not a complete role for every Kubernetes tab or resource type Pulse can collect.
Other inventory needs its own explicit read permissions: tabs such as
**Services**, **Storage**, **Configuration**, and **Events** stay hidden until
the agent reports matching objects, and a running pod or one populated tab
does not establish complete collection.

For those tabs, copy the rules you want from the read-only role the Helm chart
ships in `deploy/helm/pulse/templates/agent-rbac.yaml`. It covers the
inventory behind those tabs with read-only permissions and no access to Secrets.
The chart creates it when both `agent.enabled` and `agent.rbac.create` are `true`.

For a new deployment, create the service account, role and binding in the
intended cluster before applying the agent workload. For an existing one,
reconcile the exact denied API group/resource with its managed role through
normal review, not by replacing a working binding or adding `cluster-admin`.
The service account and binding must use the agent pod's actual namespace.

```yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: pulse-agent
  namespace: pulse
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: pulse-agent-read
rules:
  - apiGroups: [""]
    resources: ["nodes", "pods"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["apps"]
    resources: ["deployments"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["metrics.k8s.io"]
    resources: ["nodes", "pods"]
    verbs: ["get", "list"]
  # Optional (Recovery): VolumeSnapshots and Velero backups.
  # These rules are safe to include even if the APIs are not installed; the agent will
  # feature-detect and ignore 404/403 responses.
  - apiGroups: ["snapshot.storage.k8s.io"]
    resources: ["volumesnapshots"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["velero.io"]
    resources: ["backups"]
    verbs: ["get", "list", "watch"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: pulse-agent-read
subjects:
  - kind: ServiceAccount
    name: pulse-agent
    namespace: pulse
roleRef:
  kind: ClusterRole
  name: pulse-agent-read
  apiGroup: rbac.authorization.k8s.io
```

These permissions do not install a metrics provider. The cluster must already
serve `metrics.k8s.io`; inventory can remain available when usage collection
is unavailable, and missing usage is not measured zero.

This role grants no Secret reads, `nodes/proxy`, writes or workload execution.
The collector's additional kubelet-summary path uses `nodes/proxy`, so network
and ephemeral-storage usage from that path can remain unavailable under this
minimal role even when API CPU/memory works. Do not broaden access or enable
host privileges merely to fill an empty field. Follow the
[failure-specific checks](#4-troubleshooting) using existing observations.

## 3. Talos Linux Specifics

Talos Linux is immutable, so you cannot install the agent via the shell script. Use the DaemonSet approach above.

### Agent Configuration for Talos
- **Storage**: The Talos system partition is read-only and data that must survive a restart belongs under `/var`. The Kubernetes-only example above needs no persistent volume, because `PULSE_AGENT_ID` sets the agent's identity.
- **Network**: Kubernetes-only reporting sends no agent IP, so the example above needs no address setting. `PULSE_REPORT_IP` applies only to [host metrics](#add-host-metrics-optional). If you run that separate deployment, set it through the Downward API to report the Node IP instead of the Pod IP:

    Add this to the `env` section of the host-metrics workload:
    ```yaml
    - name: PULSE_REPORT_IP
      valueFrom:
        fieldRef:
          fieldPath: status.hostIP
    ```

## 4. Troubleshooting

For a Proxmox backup, freeze/thaw or unresponsive-guest incident, the
[backup safety checks](#proxmox-backup-safety) take precedence over setup or
pod restarts. A Kubernetes pod's Ready state does not prove guest thaw.

Start with the affected pod's existing status and a bounded, locally reviewed
log excerpt around the original failure. Missing usage, missing inventory and
a rejected Pulse report are different failures:

| Observation | What to check without widening access |
| --- | --- |
| Pulse rejects reporting with HTTP 401/403 | Compare the intended Pulse server, token scopes and cluster identity with the existing configuration. `kubernetes:report` authorises Kubernetes reporting; host reporting also needs `agent:report`. Use the [agent authentication checks](UNIFIED_AGENT.md#agent-lookup-returns-http-401-or-403), not an administrator token or a new installation. |
| Kubernetes API reports Forbidden | Check the pod's service account and the exact denied API resource against its Role/ClusterRole. Running a pod as root or privileged does not grant Kubernetes API permissions. Do not add `cluster-admin`, Secret reads or `nodes/proxy` merely to diagnose a missing reading. |
| Inventory appears but CPU/memory usage is absent | Check whether the cluster's `metrics.k8s.io` service and its intended read permissions are available. Pulse can continue with inventory-only reporting when usage collection fails; missing usage is not zero. Host mounts and privileged mode are a separate, deliberate node-telemetry choice, not a repair for API metrics access. |
| Connection refused or TLS validation fails | Check the existing `PULSE_URL` and network path from the agent pod, not just your browser. A refusal is not an authentication error; retain certificate verification and do not replace a token or expose Pulse to bypass it. |

An applied Secret or running pod is not proof that Pulse accepted a fresh report
or collected every resource. Keep expected inventory and usage separate when
checking the ordinary view. Do not reapply the Secret, restart pods, enable
Debug, change cluster permissions or rerun provisioning just to complete a
report. A deliberate token rotation is separate maintenance and needs the
restart described above.

Keep tokens, Secret YAML, kubeconfigs, Helm values, pod environments and full
logs private. Use the original time, status, API resource and a manually
redacted error if help is needed; use consistent aliases for cluster, namespace
and pod names. Do not publish `kubectl get secret -o yaml`, full pod descriptions
or a broad label-selected log dump. Existing observations or unknowns are
valid evidence; see [safe evidence collection](TROUBLESHOOTING.md#collect-diagnostics-safely).

On **Kubernetes → Overview**, **Nodes needing attention** shows the highest-severity
unacknowledged alert beneath the node name. A node can still report **Ready** while
its root disk has a warning. Expand the row to see all open alerts and, for metric
alerts with a current evaluation, the levels that trigger and clear them.

### A node that isn't ready

Pulse raises a warning alert when Kubernetes has called a node **NotReady** for
five minutes, which a normal reboot or update doesn't reach. By default Kubernetes
also waits that long before it moves the node's pods. The machine's own status is
then a warning too, even while a Pulse agent on it still answers.

There is no new alert for a node you cordoned, for a machine that already has an
offline alert, or while the cluster itself has stopped reporting. An alert that is
already open closes once the node is ready again or has left the cluster. Turning
off Kubernetes alerts turns this one off as well.

### Cluster health counts

In the **Clusters** table on **Kubernetes → Overview** (`/kubernetes/overview`), the
**Nodes**, **Pods**, and **Deployments** columns count only confirmed healthy children
in the `<healthy>/<total> healthy` ratio instead of treating unknown or scaled-down
items as healthy:

- **`<healthy>/<total> healthy`** counts only children with a confirmed healthy status
  and fresh Kubernetes readings (`Ready` nodes, `Running` pods with all containers
  ready or `Succeeded` pods, and Deployments meeting a positive desired replica count).
- **`<n> to check`** appears in amber when any child has a warning or danger status
  (such as `NotReady`, `Unschedulable`, `Offline`, `Pending`, `Not ready`, `Failed`,
  `CrashLoopBackOff`, under-replicated Deployments, **Stale data**, **Collection error**,
  or **Collection degraded**).
- **`<n> unknown`** (on **Nodes** and **Pods**) and **`<n> unknown or scaled down`**
  (on **Deployments**) show remaining unconfirmed items separately in muted text,
  neither healthy nor counted in `to check`. Because the Kubernetes API omits zero
  replica counts, Deployments whose desired replicas are `0` or omitted (`Scaled to 0`)
  stay separate rather than reading as healthy or as an incident.

### Unreported ResourceQuota usage and limits

On **Kubernetes → Configuration** (`/kubernetes/configuration`), **ResourceQuota**
rows in the **Policy** table separate missing observations from an observed `0` or
an absent limit:

- **Spec / limits** counts only reported hard limits (`<n> hard limit` /
  `<n> hard limits`), and reads `Limits not reported` when the report includes no
  hard limits rather than claiming no limit exists.
- **Observed state** shows `<resource> unknown/<limit>` when usage is unreported,
  `<resource> <usage>/—` when the hard limit is unreported, and `No quota values`
  when neither map has entries.
- Expanding the row opens **Quota (used of hard limit)**: reported pairs read
  `<usage> of <limit>` (including `0 of <limit>` for an observed zero), while
  missing sides read `Usage not reported · limit <limit>`,
  `<usage> used · limit not reported`, or `Usage not reported · limit not reported`.

### Stale Kubernetes readings

A merged host agent or an attached availability check can keep a node or cluster
online in Pulse even after Kubernetes reporting stops. When Kubernetes readings
go stale or hit a collection error, Pulse marks affected clusters, nodes, pods,
Deployments, controllers, and the remaining inventory tables (**Autoscaling**,
**Services**, **Networking**, **Storage**, **Configuration**, **Policy**, and
**Events**), along with **Active Alerts** on **Kubernetes → Overview**, with
**Stale data**, **Collection error**, or **Collection degraded** instead of
presenting retained healthy states as current.

- **Page-level banner across all Kubernetes tabs.** When any Kubernetes resource
  source has explicitly aged out, or reports stale Kubernetes health telemetry
  without an unrelated source explaining the staleness, an amber warning banner
  (**Some Kubernetes readings are stale**: `Readiness and alerts may reflect an
  older report. Check that the Pulse agent is still reporting Kubernetes data.`)
  appears above the active tab across **Overview**, **Nodes**, **Workloads**,
  **Services**, **Storage**, **Configuration**, and **Events** (including when
  opening a bookmarked tab directly). A collection error or degraded source
  is shown separately as **Some Kubernetes collection sources are degraded**
  (`Readiness and alerts may reflect an older report because Pulse could not
  refresh Kubernetes data. Check the Pulse agent and cluster API connection.`).
  If both problems are present, the banner shows both warnings. Each clears
  when its affected sources recover. Each warning has a detail line naming up to
  three stale or degraded clusters, longest silence first (clusters with neither
  a report time nor an age come first). The age is taken from the Kubernetes source
  rather than a linked host agent's refresh time (`Last Kubernetes reading: ...`,
  counting additional clusters as `more cluster` / `more clusters`). If no
  cluster row has that problem, the warning counts affected non-cluster resources
  (`Affected: ... resource` / `resources`). Retained incidents, tab rows and
  workload controls stay visible. A pending or unrelated (agent-only) source
  does not trigger the banner.
- **Worse states stay first.** Failure and attention states such as **Offline**,
  **NotReady**, **Unschedulable**, **Failed**, **CrashLoopBackOff** and replica
  shortfalls remain visible ahead of **Stale data**, **Collection error**, and
  **Collection degraded**. Across inventory tables, stale or collection-impaired
  online or unknown rows read as amber **Stale data**, **Collection error**, or
  **Collection degraded** while worse **Offline** and **Degraded** verdicts stay
  first. When a valid Kubernetes source timestamp is known, row status badges
  and inline cues append the silence age (`Stale data · <age>`,
  `Collection error · <age>`, or `Collection degraded · <age>`) and tick live in
  lockstep with the top banner, using the Kubernetes source's own last report
  without borrowing an unrelated host-agent or health-telemetry age. On
  **Nodes** and **Pods**, failing or degraded rows also show a compact inline
  **Stale data**, **Collection error**, or **Collection degraded** cue beneath
  the name without duplicating an existing **Stale data**, **Collection error**,
  or **Collection degraded** status label. On **Events**, rows keep their
  **Warning** and **Normal** severity dots and add an amber **Stale data**,
  **Collection error**, or **Collection degraded** cue beneath the event name
  (with the live age of the last Kubernetes report when known). On **Active
  Alerts**, rows keep their **Critical**, **Warning** and **Info** severity
  indicators. Beneath the resource name, **Stale data** means the report has
  aged out, **Collection error** means collection failed, and **Collection
  degraded** means collection reported a warning. Each cue shows the live age of
  the last Kubernetes report when Pulse knows it.
- **Filters, search and overview placement.** Stale and collection-errored
  Kubernetes resources leave **Healthy** and appear under **Attention**. Stale
  and collection-errored nodes also appear in **Nodes needing attention** on
  **Kubernetes → Overview**. Inventory table search matches the **Stale data**
  label and recorded Kubernetes source error text, as well as **Collection
  error** and **Collection degraded**.
- **Inline drawer context.** Expanding a stale or collection-errored Kubernetes
  resource, inline record drawer (ConfigMaps, Secrets, ServiceAccounts, RBAC,
  Policy and Events), or **Active Alerts** row shows an amber **Stale data**,
  **Collection error**, or **Collection degraded** notice
  (`Showing the last Kubernetes report — no fresh update received recently.`,
  `No Kubernetes report for <age> — showing the last values received.`,
  `Kubernetes collection error — showing the last report received.`, or
  `Kubernetes collection is degraded — showing the last report received.`,
  appending `Last Kubernetes report: <age> ago.` for collection errors and
  degraded collection when the Kubernetes source has a recorded report time,
  followed by `Last error:` when Pulse recorded a source error, plus `This alert
  reflects the last report received and may no longer be current.` in alert
  drawers) whose silence age ticks live while the drawer stays open, keeping the
  last reported metrics, counts and record fields visible until live reporting
  recovers.
- **Ages use the Pulse server's clock.** Banner ages, row badges and drawer
  notices do not depend on the clock of the computer you are viewing from, so a
  wrong clock there does not inflate or hide Kubernetes staleness.

Check the existing agent pod status, recent agent logs and the Pulse connection
error before changing configuration. Do not restart pods, reapply the Secret or
widen RBAC permissions just to clear a **Stale data** notice.
