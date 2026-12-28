# Operate the controller

## Ownership and adoption

Each declaration refers to an `OCEConnection` by its local Kubernetes name. Remote children also refer to an `OceNamespace`. Credentials, ConfigMaps and all other named Kubernetes inputs must share the declaration's Kubernetes namespace. The watch is restricted to one namespace. Run a single leader-elected installation there.

To create an OCE object, choose a new name and omit `adoptID`. A name collision reports `Conflict`. To adopt an existing one, verify its exact remote ID, OCE origin, remote namespace, creation-time settings and dependencies with the OCE administrator. Enter the ID before the first reconciliation. For example, the following fields on an `OceNamespace` would claim the existing object if its name and backing namespace match. Replace the illustrative ID with one from your installation.

```yaml
spec:
  suspend: true
  connectionRef:
    name: example-connection
  name: example-team
  adoptID: ns_12345678-1234-4abc-8def-123456789abc
```

Inspect the desired fields before resuming. A successful adoption places the remote resource under the same reconciliation and deletion rules as a created resource. Agent configurations attached before adoption remain externally owned. Desired values must agree with that configuration or the agent reports `UnsupportedSharedConfiguration`.

The controller records the remote ID, remote namespace, connection UID and endpoint identity in status. A rejected move leaves the original connection protected while the declaration retains a remote identity or pending operation. Restore the original reference before cleanup. Duplicate local claims can report `OwnershipConflict`. Separate installations cannot detect each other's ownership. Coordinate across clusters and watched namespaces so only one declaration manages each remote object.

## Declare changes

The manager polls every 30 seconds by default. Use the manager's `--poll-interval` flag or `OCEConnection.spec.pollInterval` to set a different positive duration. Changes to local declarations, referenced Secrets and ConfigMaps also trigger reconciliation. Check that `status.observedGeneration` matches `metadata.generation` when interpreting `Ready`.

- **Static templates and sources.** Each destination takes a host, port, path and one `method`. A source can select a template at creation. A Secret-backed source owns its complete non-secret config, including an empty map. Rotate its material by changing the selected Secret. The controller tracks Secret UID, selected key and resource version, since OCE cannot read the value back. For metadata-only adoption, omit `secretRef`, `config` and `connectionTemplateRef`. This preserves the external settings and template link. An explicit `config: {}` clears the static provider settings. When managing settings or material on a template-backed source, match the existing link with `connectionTemplateRef`.
- **Agent configuration.** Supply the complete non-secret native values under `configuration`. Put credential material in Secrets and select managed sources with `credentialSources` or `harnessCredentialSourceRef`. Keep raw credentials out of configurations, plugin policies and workspace files. OCE accepts `nativeAdmin` only at creation and may generate protected gateway settings. This controller reports `Unsupported` for `nativeAdmin: true` before making any remote change to configure the agent.
- **Harness login.** Both `embedded` and `dedicated` agents with `runtimeState: Running` require `harnessCredentialSourceRef` pointing to a ready declaration for a compatible OCE credential source. A missing reference reports `InvalidSpec`. The spec cannot establish that a host supports SSH runtime authentication from execution mode alone. A stopped declaration can omit this reference. If the existing draft already uses runtime authentication, the controller preserves that setting.
- **Credential bindings.** The controller includes the harness login in the agent’s credential list. Omit `environment` on that login. For a separate direct service credential associated with a template, set a distinct `environment` such as `EXAMPLE_SERVICE_KEY`. Use up to 128 uppercase letters, digits or underscores, starting with a letter. Reserved platform, runtime and host names are rejected. OCE also checks driver-specific constraints.
- **Plugins.** To enable an already published import, set `plugins[].catalogID` to `occ-import:<digest>` using the 64 lowercase hexadecimal digits of the reviewed release digest. Set `enabled: true`. Bare hosted and bundled catalog names report `Unsupported` when enabled because they depend on the installed version. A skills-only import needs no policy. For a hosted server, `policy.driverPolicy.releaseSha256` must equal the digest in the ID. Each entry in `policy.driverPolicy.servers` needs the exact server name, a `sourceId` and a `toolNames` list. Other supported policy fields are `approvers`, `toolDefaults` and `tools`. `OcePluginRelease` and `pluginReleaseRef` report `Unsupported`. The operator does not host external plugin services.
- **Workspace.** On a running agent, declare up to four distinct files named `AGENTS.md`, `SOUL.md`, `IDENTITY.md` and `USER.md`. For each name, choose either `inline` text or one `configMapKeyRef` into a local ConfigMap's `data`. Each file is limited to 16 KiB of UTF-8 and must contain no NUL characters. Removing a file from the spec stops management of that file and leaves its remote content in place.
- **Runtime.** `Running` can cause a deployment or redeployment. The controller tracks the specific revision and waits for deployment success, the active revision and declared workspace readback. `Stopped` requests a guarded stop and waits for stopped intent, no active revision and a matching draft. Remove file declarations before requesting verifiable stopped state. Live workspace reads require an active runtime.

## Suspend and resume

Set `spec.suspend: true` on an individual declaration to pause its remote writes, including deletion. Setting it on the connection pauses all resources that select that connection. Commit the pause to Git if Argo CD manages the resource. Wait until the `Ready` condition has status `False`, reason `Suspended` and an `observedGeneration` equal to that object's `metadata.generation`. For a connection-wide pause, confirm this on the connection **and every declaration that selects it**.

For example, use the Kind guide's `kc` command and `jq` to check the sample connection. Repeat the check with each affected resource's kind and name. The check prints `true` and exits successfully once the controller acknowledges suspension.

```sh
kc -n oce-system get oceconnection example-connection -o json |
  jq -e '.metadata.generation as $g | any(.status.conditions[]?;
    .type == "Ready" and .status == "False" and
    .reason == "Suspended" and .observedGeneration == $g)'
```

Suspension blocks new remote writes. An operation OCE already accepted can continue after the controller acknowledges the pause. Verify those operations have settled in OCE before making Console changes.

When ready to resume, first update Git to reflect the intended final state, then clear suspension. The controller reconciles supported drift, so Console-only changes can be overwritten after resumption. To retain a pause through an Argo CD sync, retain the field in its source.

## Delete and recover

Deleting a declaration requests deletion of its managed remote object, including **objects adopted by ID**. The `oce.openclaw.dev/finalizer` keeps Kubernetes from discarding its ownership record until cleanup completes. Deleting an `OCEConnection` only removes that local connection after its dependents are gone.

1. Remove local consumers first. For the samples, retire the agent before the credential source, then the template, then the OCE namespace. Keep the connection, access key and manager available until cleanup finishes. A suspended bound object needs an intentional resume to process deletion.
2. Check `Ready.reason` on a terminating declaration. Local dependents and OCE conflicts block deletion. OCE filters lists by permission, so consult an administrator about external consumers. A remote namespace stays `DeletionBlocked` while it exists because OCE teardown can remove seeded resources and retained archives. Review the full impact separately with the OCE administrator before requesting namespace removal directly in OCE.
3. The controller confirms deletion by observing a recorded delete admission or an in-progress deletion followed by a scoped 404. A first 404, a lost admission response or a changed API-key Secret during deletion can leave the finalizer in place. Keep the manager running during an administrator-initiated namespace deletion so it can observe the deleting state. Never use a simple 404 as proof of absence.

| Ready reason | Operator action |
| --- | --- |
| `AccessDenied`, `SecretUnavailable` or `ObservationFailed` | Check key scope, Secret name and data key, network reachability and CA trust. |
| `RemoteNotFound` | Check the pinned identity and scope using an administrator with full visibility. The controller retains ownership of a missing bound object. |
| `AdmissionUnknown` or a stuck deployment | Inspect the recorded pending operation, exact remote IDs and OCE history. A create, stop or deploy may already have been accepted. Verify the outcome before any retry or status repair. |
| `DeploymentSuperseded` | OCE completed the recorded deployment, but that revision is no longer selected. Inspect the active revision and deployment history with the OCE administrator. Confirm a stopped state before requesting another deployment. |
| `ReplacementRequired` | Restore creation-time fields or plan an explicit replacement with the resource owner. |
| `Unsupported` or `UnsupportedSharedConfiguration` | Inspect the condition message. Unexpected credential bindings in the active revision can report `Unsupported` and leave the agent running. Check the draft, configuration and hosted plugin bindings, including any managed by a repository or driver. The controller does not repeatedly restart the agent to clear these bindings. See the [capability table](../README.md#what-the-controller-manages). |

Avoid removing finalizers manually. This can strand remote resources or discard the only ownership record after an ambiguous request. Retain the declaration and investigate with the OCE administrator. Before uninstalling the manager, removing CRDs or deleting a local Kind cluster, account for every managed or adopted resource in OCE.
