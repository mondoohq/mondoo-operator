# User manual

This user manual describes how to install and use the Mondoo Operator.

- [User manual](#user-manual)
  - [Configuring the Operator](#configuring-the-operator)
  - [Mondoo Operator Installation](#mondoo-operator-installation)
    - [Installing with kubectl](#installing-with-kubectl)
    - [Installing with Helm](#installing-with-helm)
      - [Customization](#customization)
    - [Installing with Operator Lifecycle Manager (OLM)](#installing-with-operator-lifecycle-manager-olm)
  - [Configuring the Mondoo Secret](#configuring-the-mondoo-secret)
  - [Creating a MondooAuditConfig](#creating-a-mondooauditconfig)
    - [Filter Kubernetes objects based on namespace](#filter-kubernetes-objects-based-on-namespace)
      - [Wildcards](#wildcards)
    - [Filter Kubernetes objects based on labels](#filter-kubernetes-objects-based-on-labels)
    - [Inherit namespace labels onto workloads and container images](#inherit-namespace-labels-onto-workloads-and-container-images)
    - [Tune the network inventory](#tune-the-network-inventory)
  - [Scanning External Clusters](#scanning-external-clusters)
    - [Creating a kubeconfig Secret](#creating-a-kubeconfig-secret)
    - [Configuring external cluster scanning](#configuring-external-cluster-scanning)
    - [Per-cluster configuration](#per-cluster-configuration)
    - [Authentication methods](#authentication-methods)
  - [Container Image Scanning](#container-image-scanning)
    - [Creating a secret for private image scanning](#creating-a-secret-for-private-image-scanning)
    - [Private image scanning with Workload Identity Federation](#private-image-scanning-with-workload-identity-federation)
  - [Installing Mondoo into multiple namespaces](#installing-mondoo-into-multiple-namespaces)
  - [Adjust the scan interval](#adjust-the-scan-interval)
  - [Customize the generated scan Jobs](#customize-the-generated-scan-jobs)
  - [Set the image pull policy](#set-the-image-pull-policy)
  - [Real-time Resource Watcher (Opt-in)](#real-time-resource-watcher-opt-in)
  - [Configure resources for the operator and its components](#configure-resources-for-the-operator-and-its-components)
    - [Configure resources for the operator-controller](#configure-resources-for-the-operator-controller)
    - [Configure resources for the different scanning components](#configure-resources-for-the-different-scanning-components)
  - [Uninstalling the Mondoo operator](#uninstalling-the-mondoo-operator)
    - [Uninstalling the operator with kubectl](#uninstalling-the-operator-with-kubectl)
    - [Uninstalling the operator with Helm](#uninstalling-the-operator-with-helm)
    - [Uninstalling the operator with Operator Lifecycle Manager (OLM)](#uninstalling-the-operator-with-operator-lifecycle-manager-olm)
    - [Cleanup failed uninstalls](#cleanup-failed-uninstalls)
  - [FAQ](#faq)
    - [I do not see the service running, only the operator. What should I do?](#i-do-not-see-the-service-running-only-the-operator-what-should-i-do)
    - [How do I edit an existing operator configuration?](#how-do-i-edit-an-existing-operator-configuration)
    - [Why is there a deployment marked as unschedulable?](#why-is-there-a-deployment-marked-as-unschedulable)
    - [Why are (some of) my nodes unscored?](#why-are-some-of-my-nodes-unscored)
    - [How can I trigger a new scan?](#how-can-i-trigger-a-new-scan)

## Upgrading from Previous Versions

When upgrading from operator versions prior to v12.x, the following changes apply:

**Automatic Cleanup**: The operator automatically cleans up resources from previous versions:
- **ScanAPI resources**: The ScanAPI Deployment, Service, and token Secret are automatically removed. The new architecture uses direct CronJob-based scanning with `cnspec`.
- **Admission webhook resources**: If you had admission webhooks configured, the ValidatingWebhookConfiguration, webhook Deployment, Service, and TLS Secret are automatically removed. See [admission-migration-guide.md](admission-migration-guide.md) for details.

**No action required**: Existing `MondooAuditConfig` resources continue to work. The operator will transition your scanning workloads to the new CronJob-based architecture automatically.

**Resource Watcher Changes**: If you have `resourceWatcher.enable: true`:
- **New rate limiting**: A minimum scan interval of 2 minutes is now enforced by default to prevent excessive scanning.
- **High-priority resources by default**: The watcher now only monitors Deployments, DaemonSets, StatefulSets, and ReplicaSets by default (previously watched all resources including Pods and Jobs). To restore the previous behavior, set `watchAllResources: true` in your configuration.


## Configuring the Operator

For cluster-wide settings like proxies, registry mirrors, and metrics, see the
[MondooOperatorConfig Guide](operator-config.md).

## Mondoo Operator Installation

Install the Mondoo Operator using kubectl, Helm, or Operator Lifecycle Manager.

### Installing with kubectl

Follow this step to set up the Mondoo Operator using kubectl and a manifest file.

Precondition: kubectl with cluster admin access

To install with kubectl, apply the operator manifests:

```bash
kubectl apply -f https://github.com/mondoohq/mondoo-operator/releases/latest/download/mondoo-operator-manifests.yaml
```

or

```bash
curl -sSL https://github.com/mondoohq/mondoo-operator/releases/latest/download/mondoo-operator-manifests.yaml > mondoo-operator-manifests.yaml
kubectl apply -f mondoo-operator-manifests.yaml
```

### Installing with Helm

Follow these steps to set up the Mondoo Operator using [Helm](https://helm.sh/).

Preconditions:

- `kubectl` with cluster admin access
- `helm 3`

1. Add the Helm repo:

   ```bash
   helm repo add mondoo https://mondoohq.github.io/mondoo-operator
   helm repo update
   ```

2. Deploy the operator using Helm:

   ```bash
   helm install mondoo-operator mondoo/mondoo-operator --namespace mondoo-operator --create-namespace
   ```

#### Customization

In case you set the Chart name to a different name, this will break parts of the operator, unless you also set:
```
fullnameOverride=mondoo-operator
```

### Installing with Operator Lifecycle Manager (OLM)

Follow these steps to set up the Mondoo Operator using [Operator Lifecycle Manager (OLM)](https://olm.operatorframework.io/):

Preconditions:

- kubectl with cluster admin access
- [`operator-lifecycle-manager`](https://olm.operatorframework.io/) installed in the cluster (see the [OLM QuickStart](https://olm.operatorframework.io/docs/getting-started/))
- [`operator-sdk`](https://sdk.operatorframework.io/docs/installation/) installed locally

1. Verify that operator-lifecycle-manager is up:

   ```bash
   operator-sdk olm status | echo $?
   0
   INFO[0000] Fetching CRDs for version "v0.20.0"
   INFO[0000] Fetching resources for resolved version "v0.20.0"
   INFO[0001] Successfully got OLM status for version "v0.20.0"
   ```

2. Install the Mondoo Operator bundle:

   ```bash
   kubectl create namespace mondoo-operator
   operator-sdk run bundle ghcr.io/mondoohq/mondoo-operator-bundle:latest --namespace=mondoo-operator
   ```

3. Verify that the operator is properly installed:

   ```bash
   kubectl get csv -n operators
   ```

## Configuring the Mondoo Secret

Follow these steps to configure the Mondoo Secret:

1. Create a new Mondoo service account to report assessments to [Mondoo Platform](https://mondoo.com/docs/platform/maintain/access/service_accounts/).
2. Store the service account json into a local file `creds.json`. The `creds.json` file should look like this:

   ```json
   {
     "mrn": "//agents.api.mondoo.app/spaces/<space name>/serviceaccounts/<Key ID>",
     "space_mrn": "//captain.api.mondoo.app/spaces/<space name>",
     "private_key": "-----BEGIN PRIVATE KEY-----\n....\n-----END PRIVATE KEY-----\n",
     "certificate": "-----BEGIN CERTIFICATE-----\n....\n-----END CERTIFICATE-----\n",
     "api_endpoint": "https://api.mondoo.com"
   }
   ```

3. Store the service account as a Secret in the Mondoo namespace:

   ```bash
   kubectl create secret generic mondoo-client --namespace mondoo-operator --from-file=config=creds.json
   ```

## Creating a MondooAuditConfig

Once the Secret is configured, configure the operator to define the scan targets:

1. Create `mondoo-config.yaml`:

   ```yaml
   apiVersion: k8s.mondoo.com/v1alpha2
   kind: MondooAuditConfig
   metadata:
     name: mondoo-client
     namespace: mondoo-operator
   spec:
     mondooCredsSecretRef:
       name: mondoo-client
     # Optional: route assets to a specific space (useful with org-level Service Accounts)
     # spaceId: "your-space-1234"
     kubernetesResources:
       enable: true
     nodes:
       enable: true
   ```

2. Apply the configuration:

   ```bash
   kubectl apply -f mondoo-config.yaml
   ```

### Filter Kubernetes objects based on namespace

To exclude specific namespaces add this to your `MondooAuditConfig`:

```
...
spec:
...
  filtering:
    namespaces:
      exclude:
        - kube-system
```

When you only want to scan specific namespaces:

```
...
spec:
...
  filtering:
    namespaces:
      include:
        - app1
        - backend2
        - ...
```

`include` takes precedence over `exclude`: when `include` is non-empty only the namespaces it matches are scanned, and `exclude` is not consulted at all.

#### Wildcards

Both lists accept glob patterns as well as literal namespace names:

```
...
spec:
...
  filtering:
    namespaces:
      exclude:
        - kube-*        # kube-system, kube-public, kube-node-lease
        - '*-canary'    # any namespace ending in -canary
```

| Pattern | Matches |
|---------|---------|
| `prod-*` | `prod-api`, `prod-web`, but not `staging-api` |
| `*-canary` | `api-canary`, `web-canary` |
| `team-?` | `team-a`, `team-b`, but not `team-payments` |
| `{frontend,backend}` | `frontend`, `backend` |
| `*` | every namespace |

Quote any pattern that starts with `*`, otherwise YAML parses it as an alias.

> **Note:** When `include` contains a wildcard, the resource watcher watches all namespaces and filters events as they arrive, because the set of matching namespaces can change while it is running. This needs cluster-wide list/watch permission on the resource types being watched, which the operator's default RBAC already grants. With only literal names, the watch is scoped to those namespaces.

### Filter Kubernetes objects based on labels

Use label selectors to scope scanning by namespace labels and by the labels of
the objects themselves. Both use the standard Kubernetes `matchLabels` /
`matchExpressions` syntax and are evaluated in addition to the namespace
include/exclude lists above.

- `namespaceLabelSelector` only scans namespaces with matching labels, along with
  all objects in those namespaces.
- `objectLabelSelector` only scans non-Namespace objects with matching labels.
  Namespace objects are gated by `namespaceLabelSelector` instead. For container
  image scanning, the selector is matched against the Pod that references the image.

```
...
spec:
...
  filtering:
    namespaceLabelSelector:
      matchLabels:
        tenant: team-a
    objectLabelSelector:
      matchExpressions:
        - key: mondoo.com/scan
          operator: NotIn
          values:
            - disabled
```

The selectors apply to the scheduled Kubernetes resource and container image
scans, external clusters (unless overridden by a per-cluster `filtering`
block), and the resource watcher. They require cnspec v13.30.1 or later.

> **Note:** The resource watcher only receives events for objects that match
> `objectLabelSelector`. If an object's labels change so that it no longer
> matches, no final scan is triggered for it.

### Inherit namespace labels onto workloads and container images

Namespaces often carry ownership facts, for example a team id, that the
workloads inside them do not repeat. `inheritNamespaceLabels` lists the
namespace label keys that every workload discovered in a namespace inherits
from that namespace. Entries are label keys or glob patterns. Quote a pattern
that starts with `*`, since YAML reads a bare `*` as an alias.

```
...
spec:
...
  inheritNamespaceLabels:
    - my.company.com/team
    - my.company.com/*
```

With this configuration a namespace labeled `my.company.com/team: aaabbbccc`
yields pods, deployments, jobs and the other workloads under it with the same
label. A label the workload already carries is kept: the namespace only fills
in keys the workload lacks and never overwrites or removes one.

The typical use is asset routing. With scans reporting at organization scope,
one routing rule per team (`LABEL my.company.com/team EQUAL <team id>`, target:
the team's space) places every workload of that team's namespaces in the
team's space, and a catch-all rule takes the workloads of namespaces without
the label.

#### Container images

A container image is one asset per digest, shared by every namespace that runs
it, so it cannot simply take its namespace's label: two teams may run the same
image. Instead, each inherited key is decided by a vote of the namespaces in
scope that run the image and carry the key. Namespaces without the key do not
vote.

- All voters agree → the image gets `key=value`.
- Voters disagree → the key stays unset and the image gets the marker label
  `k8s.mondoo.com/namespace-label-conflict`, whose value lists the keys they
  disagree on (comma-separated).
- No voter → the image is left as it is.

For example, with `my.company.com/team` inherited and four namespaces:

| Image | Run in | Result |
|---|---|---|
| `redis` | team-gamma | `my.company.com/team=gamma` |
| `busybox` | team-alpha, platform-tools (no team label) | `my.company.com/team=alpha` |
| `nginx` | team-alpha, team-beta | no team key, marker `k8s.mondoo.com/namespace-label-conflict=my.company.com/team` |

A routing rule can then send shared images to a space of their own, placed
before the catch-all: `LABEL k8s.mondoo.com/namespace-label-conflict CONTAINS
my.company.com/team`. Use `EQUAL` or `CONTAINS` for this rule, not
`MATCHES *`: an absent label matches `*` as the empty string, so that form
would catch every asset.

The vote is taken within one cluster scan, over the namespaces its `filtering`
selects. Under organization-scope routing that is sound, because the label
value selects the space, so two clusters that disagree about an image produce
two assets in two spaces. In a single space fed by several clusters, the one
shared image asset takes whichever cluster scanned last, and its team label
can flip between scans. A namespace running thousands of distinct images may
exceed the size the scan can carry for its verdicts; the scan then leaves that
namespace's images unlabeled and logs a warning.

#### Where it applies and when changes propagate

The setting applies to the scheduled Kubernetes resources scan, external
clusters, the container image scan, and the resource watcher, so a rescan by
any of them keeps the inherited labels. A namespace relabel reaches its
workloads on the next scheduled scan, or earlier through the resource watcher
when the workload itself changes; it reaches container images on the next
container image scan. With the scan cache enabled, an image scanned within the
cache TTL is skipped, so its labels refresh once the TTL has passed.

The feature requires the first k8s provider release after 14.2.0
(mondoohq/mql#12086 for workloads, mondoohq/mql#12102 for container images) in
the cnspec image the operator uses.

> **Note:** Remote-managed configurations (`remoteManaged: true`) are rebuilt
> from the Console on every reconcile and take `inheritNamespaceLabels` from the
> Console's Kubernetes integration settings, not from the local
> `MondooAuditConfig`.

### Tune the network inventory

Kubernetes resource scans collect normalized network posture: Services, Ingress, Gateway API
gateways and routes, NetworkPolicy, AdminNetworkPolicy and BaselineAdminNetworkPolicy, Calico and
Cilium policies, MultiNetworkPolicy and NetworkAttachmentDefinition, and HBN resources. Resource
types whose CRDs are not installed are skipped. Use `kubernetesResources.networkInventory` to
override the collection defaults:

```yaml
spec:
  kubernetesResources:
    enable: true
    networkInventory:
      hbn:
        # Collect HBN resources (default: true)
        enable: true
        # Also collect the legacy *.t-caas.telekom.com API groups (default: true)
        includeLegacyResources: false
      multiNetworkPolicy:
        # Collect MultiNetworkPolicy and NetworkAttachmentDefinition resources (default: true)
        enable: true
      classifications:
        publicCidrs:
          - 0.0.0.0/0
          - ::/0
        privateCidrs:
          - 10.0.0.0/8
        trustedEgressCidrs:
          - 203.0.113.0/24
```

The `classifications` CIDR lists override how network posture resources classify address ranges as
public, private, or approved egress destinations. Invalid CIDRs mark Kubernetes resource scanning
as degraded and are reported in the `MondooAuditConfig` status.

The settings also apply to [external clusters](#scanning-external-clusters). They require cnspec
v13.24.0 or later.

## GitOps installs: let the operator create its Console integration

A Kubernetes integration in the Mondoo Console gives you health check-ins, an integration status card, pause/resume scanning from the Console, and integration-scoped asset grouping. Normally a human creates the integration in the Console and pastes its long-lived token into the cluster.

For fully automated deployments (Argo CD, Flux, Terraform, Helm pipelines) the operator can create the integration itself. Provide a credential that is allowed to manage integrations in your space and enable console integration:

1. Create the credential. Either of these works:

   - A **registration token carrying the deployment-manager role** (via the Mondoo API or Terraform provider), stored as the token Secret:

     ```bash
     kubectl create secret generic mondoo-token --namespace mondoo-operator --from-literal=token=<TOKEN>
     ```

   - A **service account with the deployment-manager (or editor) role**, stored as the token Secret:

     ```bash
     kubectl create secret generic mondoo-token --namespace mondoo-operator --from-file=token=creds.json
     ```

   The default agent role is not sufficient to create integrations.

2. Reference it from the `MondooAuditConfig` and enable the integration:

   ```yaml
   apiVersion: k8s.mondoo.com/v1alpha2
   kind: MondooAuditConfig
   metadata:
     name: mondoo-client
     namespace: mondoo-operator
   spec:
     mondooCredsSecretRef:
       name: mondoo-client # created by the operator
     mondooTokenSecretRef:
       name: mondoo-token
     consoleIntegration:
       enable: true
       # autoCreate: true          # default; set to false to require a pre-created integration
       # name: "my-prod-cluster"   # display name in the Console; defaults to mondoo-operator-<cluster UID prefix>
       # deletionPolicy: Delete    # default; Retain keeps the integration when this CR is deleted
     kubernetesResources:
       enable: true
     nodes:
       enable: true
   ```

On first reconcile the operator creates a Kubernetes integration in the credential's space (or the space set via `spec.spaceId` for org-scoped credentials), registers a least-privilege runtime service account with it, and stores everything in the Secret referenced by `mondooCredsSecretRef`. Tokens that already carry an integration MRN keep working exactly as before; `autoCreate` only applies when the token is not bound to an integration.

Details worth knowing:

- **Idempotency**: the integration is tagged with the cluster UID and the `MondooAuditConfig` namespace/name. If the creds Secret is lost (e.g. reinstall), the operator re-attaches to the existing integration instead of creating a duplicate.
- **Deleting the integration in the Console** does not make the operator recreate it. The operator reports a degraded `MondooIntegrationDegraded` condition explaining the state; scanning continues. To re-provision, delete the Secret referenced by `mondooCredsSecretRef`.
- **Deleting the MondooAuditConfig** reports the integration as deleted in the Console and, with `deletionPolicy: Delete` (the default), removes operator-created integrations entirely. Assets and their history are kept. Integrations you created manually in the Console are never deleted.
- The credential from step 1 is kept in a companion Secret (`<creds secret name>-provisioner`) so the operator can clean up the integration later. Delete it if you prefer; the integration then stays in the Console when the CR is deleted.

## Scanning External Clusters

The Mondoo Operator can scan remote Kubernetes clusters from a central installation. This is useful for:

- Scanning clusters where you cannot or do not want to install the operator
- Centralizing security scanning in a management cluster
- Scanning development or staging clusters from a single location

### Creating a kubeconfig Secret

First, create a kubeconfig file that has access to the remote cluster. The kubeconfig should have read-only access to the Kubernetes API resources you want to scan.

1. Create a kubeconfig file for the remote cluster:

   ```bash
   # Example: Export kubeconfig from your current context
   kubectl config view --minify --flatten > remote-kubeconfig.yaml
   ```

2. Create a Secret containing the kubeconfig:

   ```bash
   kubectl create secret generic prod-kubeconfig \
     --namespace mondoo-operator \
     --from-file=kubeconfig=remote-kubeconfig.yaml
   ```

   > **Note**: The Secret must have a key named `kubeconfig` containing the kubeconfig content.

### Configuring external cluster scanning

Add the `externalClusters` field to your `MondooAuditConfig`:

```yaml
apiVersion: k8s.mondoo.com/v1alpha2
kind: MondooAuditConfig
metadata:
  name: mondoo-client
  namespace: mondoo-operator
spec:
  mondooCredsSecretRef:
    name: mondoo-client
  kubernetesResources:
    enable: true  # Scan local cluster (optional)
    externalClusters:
      - name: production
        kubeconfigSecretRef:
          name: prod-kubeconfig
      - name: staging
        kubeconfigSecretRef:
          name: staging-kubeconfig
```

Each external cluster will have its own CronJob created with the appropriate kubeconfig mounted.

### Per-cluster configuration

You can customize settings for each external cluster:

```yaml
externalClusters:
  - name: production
    kubeconfigSecretRef:
      name: prod-kubeconfig
    # Custom schedule for this cluster
    schedule: "0 */2 * * *"  # Every 2 hours
    # Pause this external cluster scan CronJob
    suspend: true
    # Cluster-specific namespace filtering
    filtering:
      namespaces:
        exclude:
          - kube-system
          - monitoring
    # Enable container image scanning for this cluster
    containerImageScanning: true
    # Private registry credentials for this cluster
    privateRegistriesPullSecretRef:
      name: prod-registry-creds
```

**Configuration options:**

| Field | Description |
|-------|-------------|
| `name` | Unique identifier for the cluster (used in CronJob names) |
| `kubeconfigSecretRef` | Reference to Secret containing kubeconfig |
| `schedule` | Override the default scan schedule (cron format) |
| `suspend` | Pause this external cluster scan CronJob without deleting it |
| `filtering` | Namespace include/exclude specific to this cluster |
| `containerImageScanning` | Enable container image scanning for this cluster |
| `privateRegistriesPullSecretRef` | Registry credentials for private images |

### Authentication methods

The operator supports five authentication methods for external clusters. Choose the one that best fits your security requirements:

#### 1. Kubeconfig (most flexible)

Use a kubeconfig file stored in a Secret. This works with any cluster and authentication method supported by kubectl.

```yaml
externalClusters:
  - name: production
    kubeconfigSecretRef:
      name: prod-kubeconfig
```

#### 2. Service Account Token

Use a Kubernetes service account token with CA certificate. Simpler than a full kubeconfig.

```yaml
externalClusters:
  - name: production
    serviceAccountAuth:
      server: "https://prod-cluster.example.com:6443"
      credentialsSecretRef:
        name: prod-sa-credentials  # Secret with "token" and "ca.crt" keys
```

Create the credentials Secret:

```bash
kubectl create secret generic prod-sa-credentials \
  --namespace mondoo-operator \
  --from-file=token=./token \
  --from-file=ca.crt=./ca.crt
```

#### 3. Workload Identity Federation (cloud-native)

Use cloud-native identity federation with no static credentials. Supports GKE, EKS, and AKS.

WIF requires setup in three places:

1. **Cloud IAM**: bind the Kubernetes ServiceAccount to the cloud identity
2. **Target cluster RBAC**: grant the cloud identity read access to the target cluster's Kubernetes API
3. **MondooAuditConfig**: configure the external cluster with WIF auth

**Networking note:** Cloud providers with both public and private endpoints enabled (e.g., EKS with split-horizon DNS) may resolve the API server hostname to a private IP that is unreachable from the scanner cluster. If you see `i/o timeout` errors connecting to a private IP, you can either configure network access (security group rules, VPC peering) or use the optional `endpoint` field on the provider config to override the API server URL with a reachable address.

**GKE example:**

```yaml
externalClusters:
  - name: gke-prod
    workloadIdentity:
      provider: gke
      gke:
        projectId: my-gcp-project
        clusterName: production-cluster
        clusterLocation: us-central1-a
        googleServiceAccount: scanner@my-gcp-project.iam.gserviceaccount.com
        # Optional: override the API server endpoint when the default is not
        # reachable (e.g., private clusters or restricted network access)
        # endpoint: "https://34.123.45.67"
```

GKE prerequisites:

- GKE cluster with Workload Identity enabled on both scanner and target clusters
- Google Service Account (GSA) with access to the target cluster
- IAM binding allowing the operator's KSA to impersonate the GSA:

  ```bash
  gcloud iam service-accounts add-iam-policy-binding \
    scanner@my-gcp-project.iam.gserviceaccount.com \
    --project=my-gcp-project \
    --role="roles/iam.workloadIdentityUser" \
    --member="serviceAccount:my-gcp-project.svc.id.goog[mondoo-operator/MONDOO_AUDIT_CONFIG_NAME-wif-gke-prod]"
  ```

  Replace `MONDOO_AUDIT_CONFIG_NAME` with your MondooAuditConfig name (e.g. `mondoo-client`). The KSA name follows the pattern `<auditconfig-name>-wif-<cluster-name>`.

- ClusterRole and ClusterRoleBinding on the **target cluster** granting the GSA read permissions:

  ```yaml
  apiVersion: rbac.authorization.k8s.io/v1
  kind: ClusterRole
  metadata:
    name: mondoo-operator-k8s-resources-scanning
  rules:
  - apiGroups: ['*']
    resources: ['*']
    verbs: [get, watch, list]
  ---
  apiVersion: rbac.authorization.k8s.io/v1
  kind: ClusterRoleBinding
  metadata:
    name: mondoo-operator-k8s-resources-scanning
  roleRef:
    apiGroup: rbac.authorization.k8s.io
    kind: ClusterRole
    name: mondoo-operator-k8s-resources-scanning
  subjects:
  - apiGroup: rbac.authorization.k8s.io
    kind: User
    name: scanner@my-gcp-project.iam.gserviceaccount.com
  ```

  Apply this to the target cluster: `kubectl apply --context <target-cluster-context> -f target-rbac.yaml`

**EKS example:**

```yaml
externalClusters:
  - name: eks-prod
    workloadIdentity:
      provider: eks
      eks:
        region: us-west-2
        clusterName: production-cluster
        roleArn: arn:aws:iam::123456789012:role/MondooScannerRole
        # Optional: override the API server endpoint when the default is not
        # reachable (e.g., split-horizon DNS resolving to an unreachable private IP)
        # endpoint: "https://ABCDEF1234567890.gr7.us-west-2.eks.amazonaws.com"
```

EKS prerequisites:

- EKS cluster with IRSA (IAM Roles for Service Accounts) enabled on the scanner cluster
- IAM role with a trust policy allowing the operator's KSA to assume it:

  ```json
  {
    "Effect": "Allow",
    "Principal": {
      "Federated": "arn:aws:iam::123456789012:oidc-provider/oidc.eks.us-west-2.amazonaws.com/id/OIDC_ID"
    },
    "Action": "sts:AssumeRoleWithWebIdentity",
    "Condition": {
      "StringEquals": {
        "oidc.eks.us-west-2.amazonaws.com/id/OIDC_ID:sub": "system:serviceaccount:mondoo-operator:MONDOO_AUDIT_CONFIG_NAME-wif-eks-prod"
      }
    }
  }
  ```

- The IAM role must be mapped to a Kubernetes user on the target cluster via [EKS access entries](https://docs.aws.amazon.com/eks/latest/userguide/access-entries.html) or the `aws-auth` ConfigMap
- ClusterRole and ClusterRoleBinding on the **target cluster** (same as the GKE example above, with the IAM role ARN as the subject `name`)

**AKS example:**

```yaml
externalClusters:
  - name: aks-prod
    workloadIdentity:
      provider: aks
      aks:
        subscriptionId: 12345678-1234-1234-1234-123456789012
        resourceGroup: my-resource-group
        clusterName: production-cluster
        clientId: abcdef12-3456-7890-abcd-ef1234567890
        tenantId: fedcba98-7654-3210-fedc-ba9876543210
        # Optional: override the API server endpoint when the default is not
        # reachable (e.g., private clusters or restricted network access)
        # endpoint: "https://my-cluster-abc123.hcp.westus2.azmk8s.io:443"
```

AKS prerequisites:

- AKS cluster with Workload Identity enabled on the scanner cluster
- User-assigned managed identity
- Federated identity credential trusting the operator's KSA:

  ```bash
  az identity federated-credential create \
    --name mondoo-scanner-aks-prod \
    --identity-name my-managed-identity \
    --resource-group my-resource-group \
    --issuer "$(az aks show -g my-resource-group -n scanner-cluster --query oidcIssuerProfile.issuerUrl -o tsv)" \
    --subject "system:serviceaccount:mondoo-operator:MONDOO_AUDIT_CONFIG_NAME-wif-aks-prod" \
    --audience api://AzureADTokenExchange
  ```

- ClusterRole and ClusterRoleBinding on the **target cluster** (same as the GKE example above, with the managed identity's object ID as the subject `name`)

#### 4. SPIFFE/SPIRE (zero-trust)

Use SPIFFE/SPIRE for zero-trust authentication with auto-rotating X.509 certificates.

```yaml
externalClusters:
  - name: spiffe-cluster
    spiffeAuth:
      server: "https://remote-cluster.example.com:6443"
      trustBundleSecretRef:
        name: remote-cluster-ca  # Secret with "ca.crt" key
      # Optional: custom socket path (default: /run/spire/sockets/agent.sock)
      # socketPath: "/run/spire/sockets/agent.sock"
```

SPIFFE prerequisites:

- SPIRE agent running on the scanner cluster nodes
- The target cluster must have a ClusterRole and ClusterRoleBinding granting read permissions to the SPIFFE identity (same pattern as WIF — use the SPIFFE ID as the subject `name`, e.g. `spiffe://trust-domain/ns/mondoo-operator/sa/scanner`)
- The target cluster's API server must be configured to authenticate SPIFFE/X.509 client certificates (e.g., via `--client-ca-file` including the SPIRE trust bundle)

> **Important: HostPath permissions required**
>
> SPIFFE authentication requires mounting the SPIRE agent socket from the host filesystem using a HostPath volume. This may require:
>
> - **Pod Security Admission**: Configure the namespace with a policy that allows HostPath volumes
> - **Pod Security Policy (deprecated)**: Allow HostPath in the PSP
> - **OpenShift SCC**: Use an SCC that permits HostPath mounts
>
> Ensure your cluster's security policies allow HostPath volumes for the mondoo-operator namespace before using SPIFFE authentication.

> **Note: Certificate TTL consideration**
>
> SPIFFE certificates are fetched once at the start of each scan job and are not rotated during the scan. SPIFFE SVIDs typically have a 1-hour TTL by default. For most K8s resource scans that complete within minutes, this is sufficient. If your scans consistently exceed the SVID TTL, consider increasing the TTL in your SPIRE server configuration or using a different authentication method.

#### 5. HashiCorp Vault (dynamic credentials)

Use HashiCorp Vault's [Kubernetes secrets engine](https://developer.hashicorp.com/vault/docs/secrets/kubernetes) to dynamically generate short-lived service account tokens for scanning external clusters. This avoids managing static credentials.

**Prerequisites:**
- Vault server with [Kubernetes auth method](https://developer.hashicorp.com/vault/docs/auth/kubernetes) configured for the operator's cluster
- Vault [Kubernetes secrets engine](https://developer.hashicorp.com/vault/docs/secrets/kubernetes) configured for the target cluster
- A Vault role that allows the operator's pod service account to authenticate
- A Vault credentials role that generates service account tokens on the target cluster

```yaml
externalClusters:
  - name: vault-cluster
    vaultAuth:
      server: "https://target-cluster.example.com:6443"
      vaultAddr: "https://vault.example.com:8200"
      authRole: mondoo-scanner        # Vault K8s auth role
      credsRole: target-cluster-creds  # Vault K8s secrets engine role
      # Optional fields:
      # vaultNamespace: "admin/team-a" # Vault Enterprise / HCP Vault namespace
      # authPath: "auth/kubernetes"    # Vault K8s auth mount path (default)
      # secretsPath: "kubernetes"      # Vault K8s secrets engine mount (default)
      # kubernetesNamespace: scanning  # Target namespace for generated token
      # ttl: "1h"                      # Requested token TTL
      # caCertSecretRef:               # Secret with Vault CA cert (ca.crt key)
      #   name: vault-ca-cert
      # targetCACertSecretRef:         # Secret with target cluster CA cert (ca.crt key)
      #   name: target-ca-cert
```

> **Note: Credential refresh timing**
>
> When VaultAuth is configured, the operator automatically reconciles at half the requested TTL (clamped between 10 minutes and 1 hour) to refresh credentials before they expire. For example, a `ttl: "1h"` results in a 30-minute refresh interval. If no TTL is specified, the operator defaults to refreshing every 30 minutes.

## Container Image Scanning

The Mondoo Operator can scan container images running in your cluster for vulnerabilities and security issues.

Enable container image scanning in your `MondooAuditConfig`:

```yaml
apiVersion: k8s.mondoo.com/v1alpha2
kind: MondooAuditConfig
metadata:
  name: mondoo-client
  namespace: mondoo-operator
spec:
  mondooCredsSecretRef:
    name: mondoo-client
  containers:
    enable: true
    schedule: "0 0 * * *"  # Daily at midnight
```

> [!WARNING]
> **GKE Autopilot ephemeral storage limit**: GKE Autopilot's Default compute class caps ephemeral storage at 2Gi per pod. Container image scanning pulls and analyzes images locally, which can exceed this limit when scanning large or numerous images. If scan jobs are evicted with `Pod ephemeral local storage usage exceeds the total limit`, switch to the `Scale-Out` or `Balanced` [compute class](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/balanced-scale-out-autopilot) by adding the `cloud.google.com/compute-class` annotation to the pod template, or use a GKE Standard cluster instead.
>
> ```yaml
> spec:
>   containers:
>     resources:
>       requests:
>         ephemeral-storage: "10Gi"
>       limits:
>         ephemeral-storage: "10Gi"
> ```

### Node-local runtime cache scanning

Runtime cache scanning runs a node-local DaemonSet that scans container images already present in the node runtime cache. This mode does not pull images from registries and does not need image pull secrets, so it can scan images from protected registries as long as those images are already in use on the node.

```yaml
apiVersion: k8s.mondoo.com/v1alpha2
kind: MondooAuditConfig
metadata:
  name: mondoo-client
  namespace: mondoo-operator
spec:
  mondooCredsSecretRef:
    name: mondoo-client
  containers:
    runtimeCache:
      enable: true
      scanOnlyInUse: true
      allowPull: false
      intervalTimer: 14400
      tempStorageSize: 1Gi
      maxConcurrentImageScans: 1
      maxConcurrentLayerReaders: 2
      delegates:
        - name: containerd-cri
          kind: containerd
          hostPath: /run/containerd/containerd.sock
          priority: 10
          namespaces:
            - k8s.io
```

Runtime cache delegate fields:

| Field | Description |
|-------|-------------|
| `name` | Stable delegate name used in generated volume names |
| `kind` | Runtime kind. This release supports `containerd`; other runtime delegates are reserved for future support |
| `hostPath` | Absolute path to the node runtime socket |
| `endpoint` | Reserved for future runtime delegates. For `containerd`, the operator derives the in-container endpoint from `hostPath` |
| `priority` | Lower values are tried first |
| `namespaces` | Runtime namespaces to inspect, such as `k8s.io` for containerd |
| `snapshotters` | Optional snapshotter allowlist |
| `readOnly` | Defaults to `true`; keep this enabled for runtime sockets |

Runtime cache scanning is intentionally node-local:

- It scans image content from the runtime cache on the node where the scanner pod runs.
- It only scans images referenced by pods on that node when `scanOnlyInUse: true`.
- It keeps `allowPull: false`; registry pulls are not performed by this scanner.
- It uses a read-only hostPath mount for each configured runtime socket.
- It interprets `intervalTimer` in seconds and converts it to the scanner's minute-based timer for timer-capable scanner images. The default scanner tag supports this; the default `14400` scans every four hours.
- It uses `tempStorageSize` for the scanner `/tmp` `emptyDir` size limit. Increase it when large cached images need more temporary export space.

### Scanner sets for node-targeted scanners

Use `scannerSets` when different node pools need different resources, tolerations, node selectors, priority classes, or environment variables. This is supported for node scanner DaemonSets and runtime cache scanner DaemonSets.

Node scanner sets require `nodes.style: daemonset`:

```yaml
spec:
  nodes:
    enable: true
    style: daemonset
    scannerSets:
      - name: control-plane
        nodeSelector:
          node-role.kubernetes.io/control-plane: ""
        tolerations:
          - key: node-role.kubernetes.io/control-plane
            operator: Exists
            effect: NoSchedule
        resources:
          requests:
            cpu: 25m
            memory: 128Mi
          limits:
            cpu: 200m
            memory: 512Mi
      - name: workers
        nodeSelector:
          node-role.kubernetes.io/worker: ""
        resources:
          requests:
            cpu: 100m
            memory: 256Mi
          limits:
            cpu: "1"
            memory: 2Gi
```

When `nodes.scannerSets` is configured, tolerations are explicit: each set uses its own `tolerations`, or the top-level `nodes.tolerations` when the set omits them. The legacy behavior that mirrors all node taints only applies to the single node scanner DaemonSet when `nodes.scannerSets` is omitted.

Runtime cache scanner sets use the same set fields under `containers.runtimeCache.scannerSets`:

```yaml
spec:
  containers:
    runtimeCache:
      enable: true
      scanOnlyInUse: true
      allowPull: false
      delegates:
        - name: containerd-cri
          kind: containerd
          hostPath: /run/containerd/containerd.sock
          namespaces:
            - k8s.io
      scannerSets:
        - name: control-plane
          nodeSelector:
            node-role.kubernetes.io/control-plane: ""
          tolerations:
            - key: node-role.kubernetes.io/control-plane
              operator: Exists
              effect: NoSchedule
          resources:
            requests:
              cpu: 25m
              memory: 128Mi
            limits:
              cpu: 200m
              memory: 512Mi
        - name: workers
          nodeSelector:
            node-role.kubernetes.io/worker: ""
          resources:
            requests:
              cpu: 100m
              memory: 512Mi
            limits:
              cpu: "2"
              memory: 4Gi
```

When `scannerSets` is configured, the operator creates one DaemonSet per set and deletes the legacy single DaemonSet for that scanner. Set names must be DNS label compatible, at most 63 characters, and unique within the scanner. Scanner sets inherit top-level scanner fields and override them only when a set field is provided. If `scannerSets` is omitted, the operator keeps the legacy single-DaemonSet behavior and uses the top-level scheduling and resource fields.

### Creating a secret for private image scanning

To allow the Mondoo operator to scan private images, it needs access to image pull secrets for these private registries.

#### Single registry secret

Create a secret with the name `mondoo-private-registries-secrets` within the same namespace as your `MondooAuditConfig`:

```bash
kubectl create secret docker-registry mondoo-private-registries-secrets \
  --namespace mondoo-operator \
  --docker-server=registry.example.com \
  --docker-username=user \
  --docker-password=password
```

Then reference it in your `MondooAuditConfig`:

```yaml
apiVersion: k8s.mondoo.com/v1alpha2
kind: MondooAuditConfig
spec:
  scanner:
    privateRegistriesPullSecretRef:
      name: mondoo-private-registries-secrets
  containers:
    enable: true
```

#### Multiple registry secrets

When you need credentials from multiple sources (e.g., managed by different teams or external secret operators like External Secrets or Vault), use `privateRegistriesPullSecretRefs`:

```yaml
apiVersion: k8s.mondoo.com/v1alpha2
kind: MondooAuditConfig
spec:
  scanner:
    privateRegistriesPullSecretRefs:
      - name: team-a-registry-creds
      - name: team-b-registry-creds
      - name: external-secrets-managed-creds
  containers:
    enable: true
```

The operator automatically merges credentials from all specified secrets. If the same registry appears in multiple secrets, the last one takes precedence.

You can also use both fields together - all secrets will be merged:

```yaml
spec:
  scanner:
    privateRegistriesPullSecretRef:
      name: default-registry-creds
    privateRegistriesPullSecretRefs:
      - name: additional-registry-creds
```

#### Default secret name

If no secret reference is specified, the operator looks for a secret named `mondoo-private-registries-secrets` by default.

#### RBAC considerations

The operator's default RBAC only allows reading secrets with specific names. If you use a custom secret name, extend RBAC so that the `ServiceAccount` `mondoo-operator-k8s-resources-scanning` has permission to read the secret.

You can find examples of creating Docker registry secrets [here](https://kubernetes.io/docs/tasks/configure-pod-container/pull-image-private-registry/).

### Private image scanning with Workload Identity Federation

Instead of managing static image pull secrets, you can use Workload Identity Federation (WIF) to authenticate to cloud container registries using the pod's cloud identity. The operator creates a dedicated Kubernetes ServiceAccount with the appropriate cloud annotations and adds an init container that obtains short-lived registry credentials at runtime.

This approach supports GCR, Artifact Registry, ECR, and ACR.

**GKE (Artifact Registry / GCR):**

```yaml
spec:
  containers:
    enable: true
    workloadIdentity:
      provider: gke
      gke:
        projectId: my-gcp-project
        clusterName: my-cluster          # required by schema
        clusterLocation: us-central1     # required by schema
        googleServiceAccount: scanner@my-gcp-project.iam.gserviceaccount.com
```

Prerequisites:

- GKE cluster with Workload Identity enabled
- Google Service Account with `roles/artifactregistry.reader` (or `roles/storage.objectViewer` for GCR)
- IAM policy binding the GSA to the Kubernetes ServiceAccount:

  ```bash
  gcloud iam service-accounts add-iam-policy-binding \
    scanner@my-gcp-project.iam.gserviceaccount.com \
    --project=my-gcp-project \
    --role="roles/iam.workloadIdentityUser" \
    --member="serviceAccount:my-gcp-project.svc.id.goog[mondoo-operator/mondoo-client-cr-wif]"
  ```

  The KSA name follows the pattern `<auditconfig-name>-cr-wif`.

**EKS (ECR):**

```yaml
spec:
  containers:
    enable: true
    workloadIdentity:
      provider: eks
      eks:
        region: us-west-2
        clusterName: my-cluster          # required by schema
        roleArn: arn:aws:iam::123456789012:role/MondooRegistryReader
```

Prerequisites:

- EKS cluster with IRSA (IAM Roles for Service Accounts) enabled
- IAM role with `ecr:GetAuthorizationToken`, `ecr:BatchGetImage`, `ecr:GetDownloadUrlForLayer`, and `ecr:BatchCheckLayerAvailability` permissions
- IRSA trust policy allowing the Kubernetes ServiceAccount `<auditconfig-name>-cr-wif` in the operator namespace (same trust policy pattern as external cluster WIF above)

**AKS (ACR):**

```yaml
spec:
  containers:
    enable: true
    workloadIdentity:
      provider: aks
      aks:
        subscriptionId: 12345678-1234-1234-1234-123456789012  # required by schema
        resourceGroup: my-resource-group                       # required by schema
        clusterName: my-cluster                                # required by schema
        clientId: abcdef12-3456-7890-abcd-ef1234567890
        tenantId: fedcba98-7654-3210-fedc-ba9876543210
        loginServer: myregistry.azurecr.io
```

Prerequisites:

- AKS cluster with Workload Identity enabled
- User-assigned managed identity with `AcrPull` role on the ACR
- Federated identity credential trusting the Kubernetes ServiceAccount `<auditconfig-name>-cr-wif` in the operator namespace:

  ```bash
  az identity federated-credential create \
    --name mondoo-cr-wif \
    --identity-name my-managed-identity \
    --resource-group my-resource-group \
    --issuer "$(az aks show -g my-resource-group -n my-cluster --query oidcIssuerProfile.issuerUrl -o tsv)" \
    --subject "system:serviceaccount:mondoo-operator:mondoo-client-cr-wif" \
    --audience api://AzureADTokenExchange
  ```

#### RBAC for the WIF ServiceAccount

The WIF ServiceAccount (`mondoo-client-cr-wif`) needs the same cluster read permissions as the default scanner ServiceAccount to discover container images running in the cluster. Add it to the scanning ClusterRoleBinding via the Helm chart:

```bash
helm upgrade mondoo-operator mondoo/mondoo-operator \
  --set "k8SResourcesScanning.extraClusterRoleBindingSubjects[0].name=mondoo-client-cr-wif" \
  --set "k8SResourcesScanning.extraClusterRoleBindingSubjects[0].namespace=mondoo-operator"
```

Or in `values.yaml`:

```yaml
k8SResourcesScanning:
  extraClusterRoleBindingSubjects:
    - name: mondoo-client-cr-wif
      namespace: mondoo-operator
```

### Scan cache

By default, every scan cycle pulls and analyzes all container images in scope. When scan cache is enabled, the operator asks the Mondoo platform to re-evaluate policies against stored scan data before each cycle. Images whose scores were successfully refreshed are excluded from the cnspec scan, skipping the image pull entirely. Only new or changed images (different digest) are scanned.

```yaml
spec:
  containers:
    enable: true
    scanCache:
      enable: true
```

This is most useful in clusters with many images that rarely change. The feature degrades gracefully: if the server is unreachable or returns an error, the operator falls back to a normal full scan.

## Routing assets to a specific space with `spaceId`

By default, scanned assets are sent to the space associated with the service account credentials. The `spaceId` field lets you override this, routing assets to any space the service account has access to. This is especially useful with **org-level service accounts**, which have access to all spaces in the organization.

### Use cases

- **Multi-space scanning**: A single operator with multiple `MondooAuditConfig` resources, each routing to a different space.
- **External cluster scanning**: Scan remote clusters and route each cluster's assets to its own space.
- **Simplified credential management**: Use one org-level service account instead of managing per-space service accounts.

### Example: Two MondooAuditConfigs routing to different spaces

Create an org-level service account in the [Mondoo Console](https://mondoo.com/docs/platform/maintain/access/service_accounts/) and store it as a Secret:

```bash
kubectl create secret generic mondoo-client --namespace mondoo-operator --from-file=config=org-creds.json
```

Then create two `MondooAuditConfig` resources, each targeting a different space:

```yaml
apiVersion: k8s.mondoo.com/v1alpha2
kind: MondooAuditConfig
metadata:
  name: mondoo-scanner
  namespace: mondoo-operator
spec:
  mondooCredsSecretRef:
    name: mondoo-client
  spaceId: "space-for-local-cluster"
  kubernetesResources:
    enable: true
  nodes:
    enable: true
---
apiVersion: k8s.mondoo.com/v1alpha2
kind: MondooAuditConfig
metadata:
  name: mondoo-target
  namespace: mondoo-operator
spec:
  mondooCredsSecretRef:
    name: mondoo-client
  spaceId: "space-for-remote-cluster"
  kubernetesResources:
    enable: true
    externalClusters:
      - name: remote-cluster
        kubeconfigSecretRef:
          name: remote-kubeconfig
```

Both configs share the same org-level service account but route assets to different spaces. The operator creates a derived config Secret for each `MondooAuditConfig` that has `spaceId` set, injecting the target space into the scanner configuration.

## Installing Mondoo into multiple namespaces

You can deploy the mondoo client into multiple namespaces with just a single operator running inside the cluster.

We assume you already have the operator running inside the default namespace.
Now you want to send the data from a different namespace into another Mondoo Space.
To do so, follow these steps:

1. Create an additional [Space in Mondoo](https://mondoo.com/docs/platform/start/organize/spaces/)
2. Create a [Mondoo Service Account](https://mondoo.com/docs/platform/maintain/access/service_accounts/) for this space
3. Create the new namespace in Kubernetes:

  ```bash
  kubectl create namespace 2nd-namespace
  ```

4. Create a Kubernetes Service Account in this namespace:

  ```yaml
  apiVersion: v1
  kind: ServiceAccount
  metadata:
    name: mondoo-operator-k8s-resources-scanning
    namespace: 2nd-namespace
  ```

5. Bind this Service Account to a Cluster Role which was created during the installation of the operator:

  ```yaml
  apiVersion: rbac.authorization.k8s.io/v1
  kind: ClusterRoleBinding
  metadata:
    name: k8s-resources-scanning
  roleRef:
    apiGroup: rbac.authorization.k8s.io
    kind: ClusterRole
    name: mondoo-operator-k8s-resources-scanning
  subjects:
    - kind: ServiceAccount
      name: mondoo-operator-k8s-resources-scanning
      namespace: 2nd-namespace
  ```

6. Add the Mondoo Service Account as a secret to the namespace as described [here](https://github.com/mondoohq/mondoo-operator/blob/main/docs/user-manual.md#configuring-the-mondoo-secret)
7. Create a `MondooAuditConfig` in `2nd-namespace` as described [here](https://github.com/mondoohq/mondoo-operator/blob/main/docs/user-manual.md#creating-a-mondooauditconfig)
8. (Optional) In case you want to separate which Kubernetes namespaces show up in which Mondoo Space, you can add [filtering](https://github.com/mondoohq/mondoo-operator/blob/main/docs/user-manual.md#filter-kubernetes-objects-based-on-namespace).

After some seconds, you should see that the operator picked up the new `MondooAuditConfig` and starts creating objects.

## Adjust the scan interval

You can adjust the interval for scans triggered via a CronJob.
Edit the `MondooAuditConfig` to adjust the interval:

```bash
kubectl -n mondoo-operator edit mondooauditconfigs.k8s.mondoo.com mondoo-client
```

```
  kubernetesResources:
    enable: true
    schedule: 41 * * * *
```

Node scan CronJobs can be spread across a bounded startup window to avoid
starting every node scan at the same time:

```yaml
spec:
  nodes:
    enable: true
    style: cronjob
    schedule: "0 */3 * * *"
    scheduleSpread: 30m
```

`scheduleSpread` derives a stable delay from each node name, so reconciles do
not reshuffle the schedule. It defaults to `0s` and applies only to CronJob
style node scanning. The CronJob schedule itself is unchanged; the scanner
waits before starting its scan. This smooths cluster-wide concurrent starts
(and aggregate memory/IO peaks); it does not reduce per-pod scan memory.
Keep `scheduleSpread` shorter than the cron interval. With
`ConcurrencyPolicy: Forbid`, a delayed scan that is still running when the
next cron trigger fires can cause that run to be skipped.

You can adjust the schedule for the following components:
- Kubernetes Resources Scanning
- Container Image Scanning
- Node Scanning

### Minimum scan interval

A scan pass of a larger cluster takes longer than a few minutes, and the operator's asset
cleanup window is derived from the schedule. A schedule that fires more often than once an
hour therefore makes scans run back-to-back, keeps purging and re-creating the same assets and
puts constant load on the Mondoo platform and on your container registry.

The operator guards against this by default. Every scan schedule
(`kubernetesResources.schedule`, `kubernetesResources.externalClusters[].schedule`,
`nodes.schedule` and `containers.schedule`) that would fire more often than once an hour is
run hourly instead: the minute field is replaced by the first minute it matches and the other
fields are kept, so `*/5 * * * *` runs as `0 * * * *` and `*/15 9-17 * * *` runs as
`0 9-17 * * *`. A `nodes.intervalTimer` below 60 minutes is raised to 60.

The guard only changes what the operator runs. The stored `MondooAuditConfig` keeps the
configured schedule, the Mondoo Console keeps showing it, and the guard also applies to
schedules that come from a remotely managed configuration. When the guard changes a schedule
it logs the change and sets the `ScanScheduleGuarded` condition on the `MondooAuditConfig`:

```bash
kubectl -n mondoo-operator get mondooauditconfigs.k8s.mondoo.com mondoo-client \
  -o jsonpath='{.status.conditions[?(@.type=="ScanScheduleGuarded")].message}'
```

To run scans more often than once an hour anyway, turn the guard off:

```yaml
spec:
  scheduleGuard:
    disable: true
  kubernetesResources:
    enable: true
    schedule: "*/30 * * * *"
```

## Customize the generated scan Jobs

The operator can apply common customizations to the Jobs spawned by the scan CronJobs, the
[resource watcher](#real-time-resource-watcher-opt-in) Deployment and the node scanning DaemonSet
directly, so you don't need mutating webhooks (such as Kyverno policies) to patch the generated
resources.
Each scanning component (`kubernetesResources`, `containers`, and `nodes`) accepts a `jobOverrides`
section:

```yaml
apiVersion: k8s.mondoo.com/v1alpha2
kind: MondooAuditConfig
metadata:
  name: mondoo-client
  namespace: mondoo-operator
spec:
  mondooCredsSecretRef:
    name: mondoo-client
  kubernetesResources:
    enable: true
    jobOverrides:
      # Delete finished scan Jobs (and their pods) after 5 minutes
      ttlSecondsAfterFinished: 300
      # Added to the Jobs and their pod templates
      annotations:
        karpenter.sh/do-not-disrupt: "true"
      # Schedule the scan pods to dedicated nodes
      nodeSelector:
        workload-type: mondoo-scan
      # Appended to the scan pods' tolerations
      tolerations:
        - key: workload-type
          operator: Equal
          value: mondoo-scan
          effect: NoSchedule
  containers:
    enable: true
    jobOverrides:
      ttlSecondsAfterFinished: 300
      annotations:
        karpenter.sh/do-not-disrupt: "true"
  nodes:
    enable: true
    jobOverrides:
      ttlSecondsAfterFinished: 300
```

Notes:

- `kubernetesResources.jobOverrides` also applies to the CronJobs created for
  [external clusters](#scanning-external-clusters) and to the resource watcher Deployment.
- `nodes.jobOverrides` applies to both node scanning styles: the CronJobs for `cronjob` style and
  the DaemonSet for `daemonset` style.
- `annotations` are added to both the Job metadata and the pod template. Annotations managed by
  the operator take precedence and cannot be overwritten.
- `ttlSecondsAfterFinished` only applies to Jobs, so it has no effect on the resource watcher
  Deployment or the node scanning DaemonSet.
- `nodeSelector` is ignored for `cronjob` style node scan pods because they are pinned to a
  specific node. For `daemonset` style it limits which nodes run a scanner pod, and so which
  nodes are scanned.

To pause scheduled scan CronJobs without deleting generated resources, set `suspend: true` on the relevant scan configuration:

```yaml
spec:
 kubernetesResources:
   enable: true
   suspend: true
 containers:
   enable: true
   suspend: true
 nodes:
   enable: true
   suspend: true
```

Suspending a scan type pauses future scheduled CronJob runs while leaving the
generated resources and last reported scan status intact. Mondoo status
reporting continues to show the most recent completed run until a later
unsuspended scan updates it.

## Set the image pull policy

By default every container the operator creates uses `IfNotPresent`. Set
`spec.scanner.image.pullPolicy` to change it for the scanner containers, and
`spec.scanner.initContainerImagePullPolicy` to change it for the helper init containers:

```yaml
apiVersion: k8s.mondoo.com/v1alpha2
kind: MondooAuditConfig
metadata:
  name: mondoo-client
  namespace: mondoo-operator
spec:
  scanner:
    image:
      pullPolicy: Always
    initContainerImagePullPolicy: IfNotPresent
```

Valid values for both are `Always`, `IfNotPresent`, and `Never`.

`spec.scanner.image.pullPolicy` applies to the scanner containers:

- the Kubernetes resource scan CronJobs, including those for [external clusters](#scanning-external-clusters)
- the container image scan CronJob
- the node scan CronJobs and DaemonSet
- the [resource watcher](#real-time-resource-watcher-opt-in) Deployment

`spec.scanner.initContainerImagePullPolicy` applies to the cloud CLI (`gcloud`/`aws`/`az`),
SPIFFE helper, and registry credential init containers. These use pinned third-party images, some
of them large, so they are configured separately and keep `IfNotPresent` unless you change it.

Two cases where this matters:

- **`Always`** — you publish a moving tag such as `14-rootless` and want each scan to pick up the
  newest push. Prefer pinning `spec.scanner.image.digest` when you need reproducibility instead.
- **`Never`** — an air-gapped cluster where images are preloaded onto the nodes and any registry
  round trip would fail. Set both fields. Note that the third-party init container images
  (`gcloud`, `aws`, `az`, the SPIFFE helper, `busybox`) are not rewritten by
  `imageRegistry`/`registryMirrors`, so preload those under their original names.

This setting does not affect the operator's own Deployment. Configure that through the Helm value
`controllerManager.manager.imagePullPolicy`.

## Real-time Resource Watcher (Opt-in)

The Resource Watcher is an **opt-in** feature that provides real-time scanning of Kubernetes resources as they change, rather than waiting for the scheduled CronJob scans.

> **Breaking Change (v1.x+):** If you previously had `resourceWatcher.enable: true` without specifying `resourceTypes`, the default watched resources changed from all resource types to only high-priority resources (Deployments, DaemonSets, StatefulSets, ReplicaSets). To restore the previous behavior, set `watchAllResources: true`.

### Enabling the Resource Watcher

To enable the resource watcher, add the following to your `MondooAuditConfig`:

```yaml
apiVersion: k8s.mondoo.com/v1alpha2
kind: MondooAuditConfig
metadata:
  name: mondoo-client
  namespace: mondoo-operator
spec:
  mondooCredsSecretRef:
    name: mondoo-client
  kubernetesResources:
    enable: true
    resourceWatcher:
      enable: true  # Opt-in: must be explicitly enabled
```

### Default Behavior

When enabled with default settings, the resource watcher:

- **Watches only high-priority resources**: Deployments, DaemonSets, StatefulSets, and ReplicaSets
- **Rate limits scans**: Minimum 2 minutes between scans to prevent excessive scanning
- **Batches changes**: 10-second debounce interval to batch rapid changes before scanning
- **Complements scheduled scans**: The hourly CronJob continues to run for full cluster coverage

### Configuration Options

| Option | Default | Description |
|--------|---------|-------------|
| `enable` | `false` | Must be set to `true` to enable the resource watcher |
| `minimumScanInterval` | `2m` | Minimum time between scans (rate limit) |
| `debounceInterval` | `10s` | Time to wait after last change before triggering a scan |
| `watchAllResources` | `false` | When `true`, watches all resources including Pods, Jobs, CronJobs |
| `resourceTypes` | (auto) | Explicit list of resource types to watch (overrides `watchAllResources`) |

### Example: Custom Configuration

```yaml
apiVersion: k8s.mondoo.com/v1alpha2
kind: MondooAuditConfig
metadata:
  name: mondoo-client
  namespace: mondoo-operator
spec:
  mondooCredsSecretRef:
    name: mondoo-client
  kubernetesResources:
    enable: true
    resourceWatcher:
      enable: true
      minimumScanInterval: 5m    # Scan at most every 5 minutes
      debounceInterval: 30s      # Wait 30s after last change
      watchAllResources: true    # Include Pods, Jobs, etc.
```

### Example: Watch Specific Resource Types

```yaml
apiVersion: k8s.mondoo.com/v1alpha2
kind: MondooAuditConfig
metadata:
  name: mondoo-client
  namespace: mondoo-operator
spec:
  mondooCredsSecretRef:
    name: mondoo-client
  kubernetesResources:
    enable: true
    resourceWatcher:
      enable: true
      resourceTypes:
        - deployments
        - services
        - ingresses
```

### Why High-Priority Resources by Default?

By default, the resource watcher only monitors stable workload resources (Deployments, DaemonSets, StatefulSets, ReplicaSets) because:

1. **Pods are ephemeral**: Pod changes are frequent but already covered by scanning their parent resources
2. **Jobs are transient**: Job resources change constantly in active clusters
3. **Reduces noise**: Fewer unnecessary scans means less resource consumption

If you need to monitor all resources, set `watchAllResources: true` or specify explicit `resourceTypes`.

## Configure resources for the operator and its components

### Configure resources for the operator-controller

To change resources for the `mondoo-operator-controller-manager`, you need to change the Deployment:

```
kubectl -n mondoo-operator edit deployment mondoo-operator-controller-manager
```

The `mondoo-operator-controller-manager` has predefined `requests` and `limits`.
Depending on your cluster size, something other than these might work better.
During editing, search for the defaults in the manifest:
```
        resources:
          limits:
            cpu: 200m
            memory: 140Mi
          requests:
            cpu: 100m
            memory: 70Mi

```
Increase them as required.

### Configure resources for the different scanning components

The `mondoo-operator-controller-manager` manages the other Deployments and CronJobs needed to scan your cluster.
If the provided `requests` and `limits` do not match your cluster size, increase them as needed.
For components, do **not** edit the Deployments or CronJobs directly.
The `mondoo-operator-controller-manager` will revert your changes.
Instead, edit the `MondooAuditConfig`:
```
kubectl -n mondoo-operator edit mondooauditconfigs.k8s.mondoo.com mondoo-client
```
You can change the resources for different components in the config:
```
spec:
...
  containers:
    resources: {}
...
  nodes:
    enable: true
    resources: {}
  scanner:
    image: {}
    privateRegistriesPullSecretRef: {}
    replicas: 1
    resources: {}
    serviceAccountName: mondoo-operator-k8s-resources-scanning
...
```

The `resources` field accepts the [Kubernetes resource definitions](https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/):
```
spec:
...
  containers:
    resources: {}
...
  nodes:
    enable: true
    resources:
      limits:
        cpu: 1
        memory: 1Gi
      requests:
        cpu: 500m
        memory: 200Mi
  scanner:
    image: {}
    privateRegistriesPullSecretRef: {}
    replicas: 1
    resources: {}
    serviceAccountName: mondoo-operator-k8s-resources-scanning
...
```
After you saved the changes, the `mondoo-operator-controller-manager` will adjust the corresponding Deployment or CronJob.

### Give groups of nodes their own node scanner settings

`spec.nodes.resources` sets one limit for every node. A cluster with nodes of different sizes then
has to use one limit sized for the largest node. Node scan pods are pinned with `spec.nodeName`, so
a limit near the memory of a small node can starve that node instead of stopping the scan.

Use `spec.nodes.profiles` to give groups of nodes their own settings. Each profile has a name, a
node selector, resources and tolerations:

```yaml
spec:
  nodes:
    enable: true
    style: cronjob
    # Nodes that match no profile use these settings.
    resources:
      limits:
        cpu: 300m
        memory: 250M
      requests:
        cpu: 100m
        memory: 150M
    profiles:
      - name: memory-optimized
        nodeSelector:
          node.kubernetes.io/instance-type: r5.4xlarge
        resources:
          limits:
            cpu: 1
            memory: 2G
          requests:
            cpu: 300m
            memory: 500M
        tolerations:
          - key: workload
            operator: Equal
            value: memory
            effect: NoSchedule
      - name: small
        nodeSelector:
          node.kubernetes.io/instance-type: t3.small
        resources:
          limits:
            cpu: 200m
            memory: 200M
          requests:
            cpu: 50m
            memory: 100M
```

Rules:

* A node matches a profile when it carries every label of the `nodeSelector`.
* The operator uses the first profile in the list that matches. Put the most specific profile first.
* A profile with an empty `nodeSelector` matches every node. Put such a profile last.
* A node that matches no profile uses `spec.nodes.resources` and `spec.nodes.jobOverrides`.
* A profile without `resources` falls back to `spec.nodes.resources`.
* Profile tolerations are added after the tolerations that the operator derives from the taints of
  the node. The operator always tolerates the taints of the node it scans.
* `GOMEMLIMIT` follows the memory limit of the matched profile.

Profiles apply to the `cronjob` style only, because one DaemonSet cannot set per-node resources.
The CRD rejects a config that sets `profiles` together with the `deployment` or `daemonset` style.

A config without `profiles` behaves exactly as before.

## Uninstalling the Mondoo operator

Before uninstalling the Mondoo operator, be sure to delete all `MondooAuditConfig` and `MondooOperatorConfig` objects. You can find any in your cluster by running:

```bash
kubectl get mondooauditconfigs.k8s.mondoo.com,mondoooperatorconfigs.k8s.mondoo.com -A
```

### Uninstalling the operator with kubectl

Run:

```bash
kubectl delete -f https://github.com/mondoohq/mondoo-operator/releases/latest/download/mondoo-operator-manifests.yaml
```

### Uninstalling the operator with Helm

Run:

```bash
helm uninstall mondoo-operator
```

### Uninstalling the operator with Operator Lifecycle Manager (OLM)

Run:

```bash
operator-sdk olm uninstall mondoo-operator
```

### Cleanup failed uninstalls

Under normal circumstances, the above steps clean up the complete operator installation.
In rare cases, the namespace gets stuck in `terminating` state.
This most likely happens because of [finalizers](https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers/).

This can happen when the operator-controller isn't running correctly during uninstall.

To clean up the namespace:
- Find objects that are still present in the namespace:
  ```
  kubectl api-resources --verbs=list --namespaced -o name | xargs -n 1 kubectl get --show-kind --ignore-not-found -n mondoo-operator
  ```
- Check the remaining objects for `finalizers`, e.g., the `MondooAuditConfig`:
  ```
  kubectl -n mondoo-operator get mondooauditconfigs.k8s.mondoo.com mondoo-client -o jsonpath='{.metadata.finalizers}'
  ```
- Remove the `finalizers` from the object:
  ```
  kubectl -n mondoo-operator patch --type=merge mondooauditconfigs.k8s.mondoo.com mondoo-client -p '{"metadata":{"finalizers":null}}'
  ```

The namespace should now automatically clean up after a short time.


## FAQ

### I do not see the service running, only the operator. What should I do?

1. Check that the CRD is properly registered with the operator:

```bash
kubectl get crd
NAME                           CREATED AT
mondooauditconfigs.k8s.mondoo.com   2022-01-14T14:07:28Z
```

2. Make sure a configuration for the Mondoo Client is deployed:

```bash
kubectl get mondooauditconfigs -A
NAME                  AGE
mondoo-client        2m44s
```

### How do I edit an existing operator configuration?

Run:

```bash
kubectl edit  mondooauditconfigs -n mondoo-operator
```

### Why is there a deployment marked as unschedulable?

For development testing, you can see the allocated resources for the Mondoo Client:

```yaml
spec:
  mondooCredsSecretRef: mondoo-client
  scanner:
    resources:
      limits:
        cpu: 500m
        memory: 900Mi
      requests:
        cpu: 100m
        memory: 20Mi
  kubernetesResources:
    enable: true
  nodes:
    enable: true
```

Node scanning pods include a lightweight `render-node-inventory` init container that renders the node-specific inventory file before `cnspec` starts. This keeps custom scanner images simple: the scanner image must provide `cnspec`, but it does not need a POSIX shell or `sed`. The init container image uses the same `imageRegistry`, `registryMirrors`, `imagePullSecrets`, and `skipContainerResolution` settings as other operator-managed images.

### Why are (some of) my nodes unscored?

In some cases a node scan can require more memory than initially allotted. You can check whether that is the case by running:

```bash
kubectl get pods -n mondoo-operator
```

Look for pods in the form of `<mondooauditconfig-name>-node-<node-name>-hash`. For example, if your `MondooAuditConfig` is called `mondoo-client` and you have a node called `node01`, you should be able to find a pod `mondoo-client-node-node01-<hash>`.

If the pod is crashing and restarting, it's most probably running out of memory and terminating. You can verify that by looking into the pod's status:

```bash
kubectl get pods -n mondoo-operator mondoo-client-node-node01-<hash> -o yaml
```

If you need to increase the resource limits for node scanning, change your `MondooAuditConfig`:

```bash
kubectl edit -n mondoo-operator mondooauditconfig mondoo-client
```

Search for the `nodes:` section and specify the new limits there. It should look like this:

```yaml
spec:
  nodes:
    enable: true
    # Optional: spread node CronJob startup within this window
    scheduleSpread: 30m
    resources:
      limits:
        cpu: 200m
        memory: 200Mi
```

Node scan pods automatically set `GOMEMLIMIT` from `nodes.resources.limits.memory` (set to 90% of the limit, leaving 10% headroom) and apply adaptive `GOGC` values (`50` up to `512Mi`, `75` above `512Mi` when a memory limit is set, and `100` when no memory limit is configured). This is intended to reduce peak memory under finite cgroup limits by triggering more frequent GC cycles, so scans can take longer and use more CPU. Exact impact depends on workload and should be validated in your cluster. You can still override either variable via `spec.nodes.env` when needed.

To scan only a subset of nodes, set `nodes.labelSelector`. In CronJob mode, the operator creates node scan CronJobs only for matching nodes and removes CronJobs for nodes that no longer match. In DaemonSet mode, the selector is enforced as required node affinity.
`labelSelector` decides *which* nodes are scanned; `nodes.profiles` decides the resources and tolerations a
selected node gets, and `nodes.jobOverrides.nodeSelector` only applies to the DaemonSet style. Nodes that
stop matching the selector have their CronJobs removed.

```yaml
spec:
  nodes:
    enable: true
    labelSelector:
      matchLabels:
        pool: platform
```

### How can I trigger a new scan?

The operator runs a full cluster scan and node scans hourly. If you need to manually trigger those scans there are two options:

Option A: Create a job from the existing cron job

1. Locate the cron job you want to trigger:

```bash
kubectl get cronjobs -n mondoo-operator
```

2. Create a new job from the existing cron job. To trigger a new cluster scan, the command is:

```bash
kubectl create job -n mondoo-operator my-job --from=cronjob/mondoo-client-k8s-scan
```

3. A job called `my-job` starts the scan immediately.

Option B: Turn scanning off and then on again

1. Edit the `MondooAuditConfig`:

```bash
kubectl edit -n mondoo-operator mondooauditconfig mondoo-client
```

2. Disable scanning by changing `enable: true` to `enable: false`:

```yaml
spec:
  kubernetesResources:
    enable: false
  nodes:
    enable: false
```

3. Make sure the scan cron jobs are deleted before proceeding:

```bash
kubectl get cronjobs -n mondoo-operator
```

4. Edit the `MondooAuditConfig` again and re-enable scanning:

```yaml
spec:
  kubernetesResources:
    enable: true
  nodes:
    enable: true
```

5. The scan cron jobs will be re-created and their initial run will occur within the next minute.
