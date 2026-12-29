# OCE API compatibility

The core profile comes from OCE CLI source revision `05d11db76c6584d3ea3a91fdd23f23c7e1b15b14`. The network and automation extensions have separate requirements below. The target installation reported server revision `fec0f783`. Its exact source was unavailable, and write compatibility with that server remains unverified.

| Resource | Operations in this profile | Conditions callers must handle |
| --- | --- | --- |
| Namespace | List, read, create, request asynchronous deletion | Name and backing namespace are creation-time fields. Poll after a 202. Server teardown can remove seeded resources and retained archives. |
| Configuration | Create, read, patch with expected generation, delete | Patch replaces the complete values document. Omitted secret bindings survive, while an empty object clears them. There is no list or caller-selected creation ID. An unknown result after a create needs investigation. |
| Agent | List, read, create, patch draft, delete, guarded stop, first deployment and receipt recovery, deploy, revision list/read, deployment status | A draft read with configurationReadError omits editable fields. A stop and both deployments are asynchronous. Ordinary deployment has no idempotency key. Require a specific successful deployment and a matching active revision. Native admin is a creation option without a corresponding agent readback or patch field. |
| Workspace | Initial files at agent creation, live file read and put | Live files require an active runtime. Supported names are AGENTS.md, SOUL.md, IDENTITY.md and USER.md, with a 16 KiB UTF-8 limit per write. |
| Static credential source | List, read metadata, create, patch secret and/or config, delete | OCE accepts secret material on write only. A source may link to a template at creation. Static writes cover only static sources. |
| Static connection template | Admin list/read/create/patch/delete and namespaced list of usable templates | Admin operations require an installation-level grant even for namespace-owned templates. Each destination carries a singular method string. A rename and a settings update have different PATCH shapes. This profile does not manage OAuth templates. |
| Plugin archive | Preview and publish in an OCE namespace | Supply archive bytes and immutable pins for both the OCE release digest and the archive SHA-256. Compare the preview against both pins before publishing. The response carries the reviewed digest without a catalog resource ID. Agent selections refer to the archive as `occ-import:<digest>`. |
| Plugin catalog and Git | Unsupported | The baseline has no list, detail, delete or Git import route. These client methods return ErrUnsupported locally. A newer installation may expose routes outside this profile. |

The client can list visible agents, sources, usable templates, presets and service accounts. OCE filters several lists by authorization. An empty list cannot establish that deletion would have no dependents. There is no general configuration inventory or complete reverse dependency query. Callers must verify ownership, visibility and deletion safety before issuing DELETE. HTTP 403 means access was denied. A 404 may also hide a resource outside the caller's scope.

## Connection readiness

Set `OCEConnection.spec.probeNamespaceID` when using a namespace-scoped service key. The controller uses the existing `GET /namespaces/{id}` operation and validates the returned namespace identity. Without the field, it uses `GET /namespaces` as before. A failed namespace probe remains a readiness failure; the controller does not retry through installation-wide listing. This option changes the probe only, not the key's permissions or the targets of managed declarations.

## Plugin selections

The current selection contract was checked against OCE source commit `4f642abb9fbbbd26d21ad31b5b3cfcc571301ae1`, in `packages/contracts/src/drivers/plugin/import-package.ts` and `apps/controller/src/drivers/plugin/managed-catalog.ts` (`resolvePlugin` and `revisionSelections`). It extends the older imported-plugin profile without changing publication operations.

```yaml
plugins:
- catalogID: occ-plugin:cve-workflow@0.1.3
  enabled: true
  releaseSha256: <64-lowercase-hex-digest>
```

Copy the exact catalog ID, including its version suffix; OCE can encode a manifest version in that suffix. The controller carries `releaseSha256` in create/update requests and reads it from saved drafts and revisions. An enabled versioned selection without a valid pin fails before Agent writes. OCE resolves the published release and rejects a changed digest; the controller does not choose a newer release or substitute an ID.

Current managed releases accept `enabled`, `releaseSha256` and optional `policy.driverPolicy` component bindings. MCP server entries use `sourceId` and a map of selected `tools`, with optional per-tool `approval: none` or `all_actions`. A public server requires explicit `sourceId: null`. Skill account bindings use the `credentials` map. OCE validates the selected slots, Sources, tools and approval support. The older imported policy is not interchangeable with this shape.

The controller compares release pins before reporting readiness. OCE retains idle MCP accounts in a draft but omits them and their credentials from its revision; the controller applies the same comparison rule. Other missing or unexplained credential snapshots remain errors.

## Network policy

The networking contracts were audited at OCE `392ee3a749` and matched in the relevant files at `826c587`. The original core baseline lacks the installation ceiling administration endpoints. It also has older policy-view and preview shapes. Use a server supporting the audited network profile to manage these fields.

| Endpoint | Operations | Required OCE permissions |
| --- | --- | --- |
| `/installation/sandbox-network-policy-ceiling` | GET the singleton, POST `/validate` and PUT the complete rule list with `expectedVersion`. | Installation-scoped key with Installation `administer`. |
| `/namespaces/{namespaceId}/agents/{agentId}/sandbox-policy/networking` | GET the policy view, POST `/validate`, PUT additions, POST `/apply` for a particular saved version and revision. | Read requires Agent `read` and SandboxPolicy `read`. Preview and save require Agent `manage_policy` and SandboxPolicy `update`. Apply additionally requires SandboxPolicy `read`. All checks are on the target resources. |
| Agent networking `/editing` | PATCH the editing gate when `editingEnabled` explicitly requests a change. | Both Installation `administer` and exact-Agent `administer`. Upstream marks this endpoint temporary and subject to change. |

Each grant includes a rule ID, binary selector, hostname and inclusive port ranges. Both preview endpoints can reject a draft with HTTP 200 and `success: false`. The controller checks preview contents, sends the expected version on writes and rereads before reporting convergence. The controller uses OCE's reported driver capabilities and action availability. It makes no changes to driver contracts or IAM grants.

## Native agent automations

OCE `826c587` admits only human sessions to its six native job routes. The controller needs a deployment containing [OCE PR #9094](https://github.com/openclaw/openclaw-enterprise/pull/9094), which admits eligible non-Agent ServicePrincipal API keys. On that server, every route requires both `administer` and `operate` on the exact agent for a service key. Namespace keys remain confined to their own namespace. Human sessions retain their existing `operate`, Origin and CSRF checks.

The collection is `/namespaces/{namespaceId}/agents/{agentId}/automations`. The client lists and creates jobs there, reads, updates and deletes by opaque job ID, and reads paginated run history at `/{jobId}/runs` under the collection. Updates carry `expectedConfigRevision` in the body and deletes carry it in the query. These operations need a running agent. The controller uses only the OCE HTTPS API with `x-api-key`. It has no browser session, direct Gateway credentials, pod exec or Kubernetes CronJob integration.

Native jobs belong to the agent's Gateway and are shared with other authorized operators. Enabled jobs run under the Gateway's machine identity and native execution policy. Revoking a service key blocks further management through that key. Previously saved schedules can still run.

## Connection behavior

The client accepts an HTTPS origin and sends the API key only to that origin. TLS uses system trust roots and optionally adds a PEM CA bundle. The default timeout is 30 seconds per request. Redirects fail locally, including same-host redirects. Successful policy and ceiling reads, previews, saves and live apply responses are bounded at 64 MiB to accommodate full grant lists. Other successful responses, including the editing PATCH, are bounded at 4 MiB. Errors expose an HTTP status, category and recognized domain codes. Server-provided error text and request credentials stay out of error messages.

Unit tests use local HTTPS fixtures. They check authentication, redirects, TLS, timeout and cancellation, error handling, envelope bounds and method/path/payload contracts. No live mutation was used to establish this profile.

Successful replies must include a request ID. The client checks the type and scope of returned resource IDs, known request identities and required lifecycle fields before returning them. A malformed success on a write yields ErrProtocol. The server may already have admitted that write, so the caller must recover its result before retrying a non-idempotent operation.

The editable agent carries a plugin selection map. A saved revision includes the plugin driver and nests that same map under `plugins.plugins`. Its harness records the execution mode at deployment time. An unreadable revision carries a configuration read error instead. Revision history requires either a valid continuation cursor or an explicit null cursor at the end of the page.
