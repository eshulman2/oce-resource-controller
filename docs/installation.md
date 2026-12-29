# Install on Kind

The manager runs in a local Kubernetes namespace named `oce-system`. It connects to an existing OCE installation using an API key over HTTPS. It needs network reachability from the manager pod to that origin. Its Kubernetes service account is used only in the local cluster. The remote installation requires no kubeconfig or Argo CD cluster registration.

## Build and install the manager

Run these commands from the repository root in the same shell with Docker, Kind and `kubectl` available. Use a fresh cluster name. This example creates its kubeconfig in a private temporary directory and selects the named context on each Kubernetes command.

```sh
export KUBECONFIG="$(mktemp -d /tmp/oce-kind.XXXXXXXX)/kubeconfig"
kind create cluster --name oce-dev --kubeconfig "$KUBECONFIG" --wait 2m
kc() { kubectl --kubeconfig "$KUBECONFIG" --context kind-oce-dev "$@"; }

docker build -t oce-resource-controller:dev .
kind load docker-image oce-resource-controller:dev --name oce-dev
```

A cluster administrator creates the dedicated namespace and installs the seven custom resource definitions (CRDs). Upgrading an existing controller also requires reapplying `config/crd` and the namespaced manager Role in `config/default`. The manager's Role grants no CRD or Namespace permissions.

```sh
kc create namespace oce-system
kc apply -k config/crd
kc wait --for=condition=Established --timeout=90s -f config/crd/bases/
```

Install the namespace-scoped service account, Role, RoleBinding and Deployment. The manager derives `WATCH_NAMESPACE` from its pod namespace and elects a leader there. The probes on port 8081 check the manager process. OCE connectivity appears separately in the `OCEConnection` Ready condition.

```sh
kc apply -k config/default
kc -n oce-system rollout status deployment/oce-resource-controller --timeout=2m
kc -n oce-system get leases
```

The manager reads Secrets and ConfigMaps throughout its watched namespace. Use a dedicated namespace and restrict who may change declarations, especially connections and credential references. Someone who can change a connection's URL or key selector can direct authenticated requests to another host.

## Supply local Secrets

Use an API key issued for the intended OCE origin with the permissions required for the chosen resources. Static template administration requires an installation-level grant. In the examples, `oce-api-key` holds the controller's OCE API key, while `example-service-credential` holds different material to send to a managed credential source. Provision them through your secret manager or the commands below.

The optional `example-ceiling-admin` connection references a separate `oce-ceiling-api-key` Secret with data key `api-key`. Supply an installation-scoped service key with Installation `administer` only if managing the ceiling. Configure the same OCE origin and any private CA on both connections. For a namespace-scoped key, set `OCEConnection.spec.probeNamespaceID` to an existing namespace the key can read. Readiness then calls `GET /namespaces/{id}` and needs no namespace-list or installation-administrator grant. When this field is omitted, readiness still calls `GET /namespaces`. The probe does not grant access to other resource operations.

Even the disabled sample job needs a server with the proposed automation authorization change. The proposal grants existing keys no new permissions. Use a dedicated OCE Role with `manage_automations` and `operate`. Bind it on the specific Agent to both the human responsible for granting access and the controller's non-Agent service principal. The human needs coverage of both permissions before delegating them. Issuing a service key also requires Installation `administer` and coverage of the principal's grants. Keep the automation permissions out of the shared bootstrap Role. See the [automation API profile](api-compatibility.md#native-agent-automations).

If your local `API_KEY_FILE` contains just the printable API key with no trailing newline, create the first Secret directly.

```sh
kc -n oce-system create secret generic oce-api-key --from-file=api-key="$API_KEY_FILE"
```

For a CLI configuration whose `key_file` points to a JSON response, the credential is the **plaintext string at `data.key`**. As an alternative to the command above, set `CONFIG_PATH` to your local configuration file. This Linux example streams the extracted bytes directly into the Secret.

```sh
python3 - <<'PY'
import json
import os
from pathlib import Path
import subprocess

config_path = Path(os.environ["CONFIG_PATH"]).expanduser()
config = json.loads(config_path.read_text())
key_path = config_path.parent / Path(config["key_file"]).expanduser()
key = json.loads(key_path.read_text())["data"]["key"]
if not isinstance(key, str) or not key or any(not 33 <= ord(ch) <= 126 for ch in key):
    raise SystemExit("Expected a printable API key without whitespace")
subprocess.run([
    "kubectl", "--kubeconfig", os.environ["KUBECONFIG"], "--context", "kind-oce-dev",
    "-n", "oce-system", "create", "secret", "generic", "oce-api-key",
    "--from-file=api-key=/dev/stdin",
], input=key.encode("ascii"), check=True)
PY
```

For a private certificate authority, supply the PEM CA certificate or chain and uncomment `caSecretRef` in your copy of the connection. The controller adds these roots to system trust and verifies the server certificate and hostname. TLS verification is mandatory.

```sh
kc -n oce-system create secret generic oce-ca --from-file=ca.crt="$CA_PEM_FILE"
```

If using the sample static source, supply its separate nonempty UTF-8 credential from a local file.

```sh
kc -n oce-system create secret generic example-service-credential \
  --from-file=material="$SERVICE_CREDENTIAL_FILE"
```

## Apply declarations

The [samples](../config/samples) use reserved `.invalid` hosts, contain no credentials and set `suspend: true` on every OCE declaration. Render and apply them to inspect the Kubernetes objects.

```sh
kc apply -k config/samples
kc -n oce-system get oceconnections,ocenamespaces,oceconnectiontemplates,ocecredentialsources,oceagents,ocenetworkpolicyceilings
```

For a real run, work from a private copy or Kustomize overlay. Set the connection origin, the intended OCE namespace, the allowed template destination and the agent's complete non-secret native configuration. The dedicated running agent selects a harness login through `harnessCredentialSourceRef`. Replace the illustrative ID and name on `example-model-login` with a compatible source and verify any template link. Adopting that source grants deletion ownership. Review this with its owner before resuming. Enable only previously published imports available to the remote namespace. Use the exact `occ-import:<digest>` ID with a 64-character lowercase hexadecimal release digest. For server policies, match `driverPolicy.releaseSha256` to that digest.

Review the optional agent fields before resuming. To leave network additions or jobs unmanaged, omit `networkPolicy` or `automations` respectively. The sample's network rule requires the agent policy permissions and an editing gate opened by an OCE administrator. Its disabled job still needs the pending OCE service-key change and both exact-Agent permissions to be saved. See the [API profile](api-compatibility.md#network-policy).

To manage the installation ceiling, replace the illustrative `ins_…` ID with the verified installation ID. Preserve every delegated rule that should remain in OCE. The sample's single rule would replace the entire existing ceiling. Resume the admin connection, then the reviewed ceiling, and wait for Ready before requesting an agent addition that depends on it. Leave both suspended if the ceiling is managed elsewhere.

Resume the agent's connection, then the namespace, template, credential sources and agent, as needed. A Ready connection verifies authentication and access to its configured namespace probe, or the namespace list when `probeNamespaceID` is omitted. Each resumed declaration can make changes in OCE. Check its observed generation and Ready condition before proceeding.

```sh
kc -n oce-system get oceconnection example-connection -o yaml
kc -n oce-system describe oceagent example-agent
```

## Install the manager with Argo CD

Use the [example Argo CD Application](../config/samples/argocd/application.yaml) in a cluster where Argo CD is already installed. A cluster administrator must first install the CRDs and create the target namespace as above. Grant the Argo CD project access to this repository and the namespaced installation resources.

Set `source.repoURL` to your repository and `targetRevision` to a reviewed commit. The sample tracks `config/default` in the same cluster (`destination.name: in-cluster`). For Kind, load the development image into its nodes. For a registry deployment, change the image in a Kustomize overlay to your published image digest and set `source.path` to that overlay. Configure private Git or registry credentials in the respective systems.

Sync this Application to install the manager. Manage the OCE declarations in a separate namespaced path or Application if desired. Treat pruning those declarations as an OCE deletion request. Keep Secrets outside Git, and preserve any intentional suspension in the Git desired state.
