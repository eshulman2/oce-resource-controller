# OCE API compatibility

The controller uses one API profile, taken from the installed CLI's source revision `05d11db76c6584d3ea3a91fdd23f23c7e1b15b14`. The profile describes requests the client can issue. The target installation reported server revision `fec0f783`. Its exact source was unavailable, and write compatibility with that server remains unverified. The client does not infer server revision from the CLI revision or a successful list request.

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

## Connection behavior

The client accepts an HTTPS origin and sends the API key only to that origin. TLS uses system trust roots and optionally adds a PEM CA bundle. The default timeout is 30 seconds per request. Redirects fail locally, including same-host redirects. Successful JSON responses are limited to 4 MiB. Errors expose an HTTP status, category and recognized domain codes. Server-provided error text and request credentials stay out of error messages.

Unit tests use local HTTPS fixtures. They check authentication, redirects, TLS, timeout and cancellation, error handling, envelope bounds and method/path/payload contracts. No live mutation was used to establish this profile.

Successful replies must include a request ID. The client checks the type and scope of returned resource IDs, known request identities and required lifecycle fields before returning them. A malformed success on a write yields ErrProtocol. The server may already have admitted that write, so the caller must recover its result before retrying a non-idempotent operation.

The editable agent carries a plugin selection map. A saved revision includes the plugin driver and nests that same map under `plugins.plugins`. Its harness records the execution mode at deployment time. An unreadable revision carries a configuration read error instead. Revision history requires either a valid continuation cursor or an explicit null cursor at the end of the page.
