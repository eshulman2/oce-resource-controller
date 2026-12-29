# Operate the controller

## Ownership and adoption

Each declaration refers to an `OCEConnection` by its local Kubernetes name. Remote children also refer to an `OceNamespace`. Credentials, ConfigMaps and all other named Kubernetes inputs must share the declaration's Kubernetes namespace. The watch is restricted to one namespace. Run a single leader-elected installation there.

For a kind that supports creation, choose a new name and omit `adoptID`. A name collision reports `Conflict`. To adopt an existing object, verify its exact remote ID, OCE origin, remote namespace, creation-time settings and dependencies with the OCE administrator. Enter the ID before the first reconciliation. For example, the following fields on an `OceNamespace` would claim the existing object if its name and backing namespace match. Replace the illustrative ID with one from your installation.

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

- **Connection readiness.** Set `OCEConnection.spec.probeNamespaceID` to a readable existing OCE namespace when the key cannot list namespaces. This selects `GET /namespaces/{id}`; omitting the field uses namespace listing. An access denial stays a denial and does not trigger a broader probe. The key still needs each managed resource's own permissions.
- **Static templates and sources.** Each destination takes a host, port, path and one `method`. A source can select a template at creation. A Secret-backed source owns its complete non-secret config, including an empty map. Rotate its material by changing the selected Secret. The controller tracks Secret UID, selected key and resource version, since OCE cannot read the value back. For metadata-only adoption, omit `secretRef`, `config` and `connectionTemplateRef`. This preserves the external settings and template link. An explicit `config: {}` clears the static provider settings. When managing settings or material on a template-backed source, match the existing link with `connectionTemplateRef`.
- **Agent configuration.** Supply the complete non-secret native values under `configuration`. Put credential material in Secrets and select managed sources with `credentialSources` or `harnessCredentialSourceRef`. Keep raw credentials out of configurations, plugin policies and workspace files. OCE accepts `nativeAdmin` only at creation and may generate protected gateway settings. This controller reports `Unsupported` for `nativeAdmin: true` before making any remote change to configure the agent.
- **Harness login.** Both `embedded` and `dedicated` agents with `runtimeState: Running` require `harnessCredentialSourceRef` pointing to a ready declaration for a compatible OCE credential source. A missing reference reports `InvalidSpec`. The spec cannot establish that a host supports SSH runtime authentication from execution mode alone. A stopped declaration can omit this reference. If the existing draft already uses runtime authentication, the controller preserves that setting.
- **Credential bindings.** The controller includes the harness login in the agent’s credential list. Omit `environment` on that login. For a separate direct service credential associated with a template, set a distinct `environment` such as `EXAMPLE_SERVICE_KEY`. Use up to 128 uppercase letters, digits or underscores, starting with a letter. Reserved platform, runtime and host names are rejected. OCE also checks driver-specific constraints.
- **Plugins.** To enable an already published import, set `plugins[].catalogID` to `occ-import:<digest>` using the 64 lowercase hexadecimal digits of the reviewed release digest. Set `enabled: true`. Bare hosted and bundled catalog names report `Unsupported` when enabled because they depend on the installed version. A skills-only import needs no policy. For a hosted server, `policy.driverPolicy.releaseSha256` must equal the digest in the ID. Each entry in `policy.driverPolicy.servers` needs the exact server name, a `sourceId` and a `toolNames` list. Other supported policy fields are `approvers`, `toolDefaults` and `tools`. `OcePluginRelease` and `pluginReleaseRef` report `Unsupported`. The operator does not host external plugin services.
- **Workspace.** On a running agent, declare up to four distinct files named `AGENTS.md`, `SOUL.md`, `IDENTITY.md` and `USER.md`. For each name, choose either `inline` text or one `configMapKeyRef` into a local ConfigMap's `data`. Each file is limited to 16 KiB of UTF-8 and must contain no NUL characters. Removing a file from the spec stops management of that file and leaves its remote content in place.
- **Runtime.** `Running` can cause a deployment or redeployment. The controller tracks the specific revision and waits for deployment success, the active revision and declared workspace readback. `Stopped` requests a guarded stop and waits for stopped intent, no active revision and a matching draft. Remove file declarations before requesting verifiable stopped state. Live workspace reads require an active runtime.

## Network ceiling and agent additions

An `OceNetworkPolicyCeiling` lives in the controller's Kubernetes namespace but governs the whole OCE installation. Use one owner for the installation, including across clusters and connection aliases. Set `spec.adoptID` to the existing installation's exact `ins_…` ID and review the **complete** desired list of delegated rules. OCE previews each replacement against the current version. The controller saves it and reads it back before reporting Ready. The ceiling bounds the additions an agent may request. Changing the ceiling alone neither grants a network connection nor revokes existing running access.

Deleting a finalized ceiling declaration always leaves it terminating with `DeletionBlocked` and keeps its remote rules. The controller never deletes the singleton or converts deletion into an empty rule list. To intentionally clear all delegated rules, set `spec.rules: []` on a live declaration and resume it after reviewing the installation-wide impact.

Omit `spec.networkPolicy` from an `OceAgent` to leave its networking settings unmanaged. When present, `additions` is the full desired list. `additions: []` clears the agent's saved additions. The sample selects one executable, host and port. Each `ports` entry needs both `from` and `to`, even for a single port. OCE checks that the rule fits the ceiling and the selected sandbox driver.

Omit `editingEnabled` to preserve the administrative gate. A changed list waits with `PolicyEditingDisabled` if the gate is closed. To manage it explicitly, set `editingEnabled: true` or `false`. Either change requires Installation and exact-Agent `administer`. Setting it to false leaves previously saved policy in place and prevents further edits that require the gate. Ordinary policy reconciliation uses the scoped permissions in the [API profile](api-compatibility.md#network-policy).

The controller saves and reads back the desired policy before deploying a stopped agent. If the intended state is `Stopped`, Ready can confirm saved additions with `NetworkPolicyEnforced=False`. For `Running`, check both Ready and `NetworkPolicyEnforced=True` at the current generation. This requires the exact successful active revision and evidence that it enforces the current saved policy version. `status.networkPolicy` records the version, revision and application details for review.

When OCE offers live apply, the controller requests it for the saved version and revision, then observes pending work. A failed application, an uncertain admission or missing enforcement evidence needs investigation. An already saved change can require a guarded stop and redeploy when OCE explicitly identifies a protected revision or a driver without live apply. This path requires current revision/version evidence and another successful preview. A permission failure, rejected preview, unavailable action or unknown capability cannot authorize a restart.

## Native automations

Each `spec.automations` entry declares a unique name, an explicit `enabled` boolean, a prompt and a schedule. Managers and readers of the Kubernetes declaration can see prompt text. Use non-secret content. The sample saves a disabled daily job at 09:00 UTC. Other schedule shapes include `{kind: every, everyMs: 3600000}` and `{kind: at, at: "2030-01-01T09:00:00Z"}`. Use a future timestamp for a new enabled one-time job.

For `AccessDenied`, verify that the deployed OCE server supports the proposed service-key authorization change. Check the key's namespace scope and its non-Agent service principal's `manage_automations` and `operate` permissions on this agent. A successful Console session checks the human caller's access. The controller authenticates independently with its service key.

Job management starts after the running agent, revision, declared network policy and workspace have converged. A stopped agent with outstanding job management reports `AutomationsRequireRunning`. The controller keeps it stopped. Reconciliation only manages job definitions and reads history. It never runs prompts on demand or configures notifications. The Gateway can execute an enabled job on schedule, including after controller suspension or service-key revocation.

| Declaration or observation | Behavior |
| --- | --- |
| `automations` omitted | Leaves native jobs and existing status bindings alone. |
| `automations: []` | Removes only jobs tracked by this agent declaration. Other native jobs are preserved. |
| New entry with a matching native name | Reports a conflict. To adopt, inspect the existing editable job, match its name and supply its exact `adoptID`. A name is never proof of ownership. |
| Change or remove a bound entry | Reads by native job ID and sends the current opaque `configRevision` as a write precondition. The controller records identity and pending writes under `status.automations`. |
| Create with unknown outcome | Retains the pending record. Check native jobs across all pages and inspect run history with the owner. A verified ID can be explicitly adopted under the same entry name. Without proof, keep the declaration for reviewed manual recovery. Replaying a create can schedule a duplicate. |
| Missing bound job or uncertain delete | Retains the binding. Releasing it requires confirmed deletion followed by a scoped 404 with the pinned key identity and version. Check access, job history and recorded intent before any manual status repair. |
| Finished, elapsed or missing one-time job | Blocks changes that could re-arm a finished or elapsed job. A missing tracked one-time job reports `OneTimeAutomationMissing` and is never automatically recreated. Resolve the old binding with the owner. Use a fresh entry name and future time for an intentionally new run. |

All authorized automation operators can manage shared native jobs on the agent. Scheduled jobs use the Gateway's native policy and machine identity. Account for existing jobs when revoking a key or transferring ownership. OCE has no atomic reservation between listing names and creating a job, so coordinate changes with other operators.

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

For resources that support remote deletion, deleting a declaration requests deletion of its managed object, including **objects adopted by ID**. The `oce.openclaw.dev/finalizer` keeps Kubernetes from discarding its ownership record until cleanup completes. Ceiling declarations block deletion. Deleting an `OCEConnection` only removes that local connection after its dependents are gone.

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
