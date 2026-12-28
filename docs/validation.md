# Initial implementation validation

Validated on 2026-12-28 using Go 1.26.5. The final implementation commit is `8823897`; later documentation commits do not change the tested code.

## Checks completed

- `go test -p 4 ./... -count=1`: API admission, controller, HTTP client and rendered-manifest packages passed; the manager package builds and has no standalone tests.
- `go test -race -p 3 ./internal/controller ./internal/oce -count=1`: passed.
- `go vet -p 4 ./...`: passed.
- `make generate manifests build`: passed. Regeneration left tracked files unchanged.
- `git diff --check 7b84bda..8823897`: passed.
- `kubectl kustomize config/default` and `config/samples`: rendered successfully offline.
- The tracked tree was checked against the locally configured API key, endpoint, namespace ID and private configuration path; none were present.
- Task-scoped implementation reviews and a final whole-branch review completed. The final scoped review found no remaining critical or important regressions and approved the code for development.

Tests use Kubernetes schema/CEL validators, fake Kubernetes clients and real HTTPS clients against scripted loopback servers. They do not establish behavior against a running Kubernetes API server.

## Live and image checks

The implemented Go client successfully performed GetNamespace, ListAgents and ListCredentialSources against the configured development instance with its CA bundle and service key. These were read-only requests. No live resources were created, updated, stopped, deployed or deleted.

The official `golang:1.26.5` builder image manifest resolved. A complete container image build, Kind installation, Argo sync and hosted CI run were not verified in this validation pass.

## Deliberate initial limits

The audited wire contract comes from CLI source revision `05d11db76c`; the recorded server revision `fec0f783` was unavailable. Successful reads do not prove write interoperability. Treat this as development code until a controlled live lifecycle test against a verified target release is complete.

Plugin release publication/import/deletion and destructive namespace deletion remain explicitly unsupported or blocked. Enabled agent plugin selections must identify already-published immutable imported releases. Native admin enabled is unsupported. Adopted shared configurations are never overwritten or deleted. Ambiguous API admissions, missing bound objects and unsupported observations retain ownership for investigation rather than guessing. See the capability matrix in the README and the operations guide for the exact current boundaries.

## Network policy and native automation extension (2026-12-28)

The final extension code at `7432515` passed fresh `go test -count=1 ./...`, `go test -race -count=1 ./...`, `go vet ./...`, and a stripped manager build. Deep-copy and CRD regeneration left tracked files unchanged. Independent review approved the final safety fixes with no remaining important findings. The tracked changes were checked against local credentials and private connection details; none were present. Linking initially exceeded the temporary filesystem quota, so the final build and tests used a temporary directory on the workspace filesystem.

The network profile was audited at OCE `392ee3a749` and checked against `826c587`. Go schema tests cover omitted and explicitly empty fields. Controller and HTTPS fixture tests cover ceiling adoption and blocked deletion, policy preview and enforcement evidence, native job ownership, revision conflicts and uncertain writes. Offline Kustomize tests check that all seven CRDs are namespaced, the Role covers their resources and subresources, and the suspended examples validate against the installed schemas. The sample cron job is disabled.

[OCE PR #9094](https://github.com/openclaw/openclaw-enterprise/pull/9094) contains the service-key authorization change at `e8f60e90ec`. It passed 19 backend HTTP tests and the required isolated source review with no actionable P0–P2 findings. Its native Gateway integration test was skipped because the Docker-compatible prerequisites were unavailable. No live network or automation writes or native prompt runs were performed. The initial branch's hosted CI does not establish an extension build. Hosted CI for this extension, a container/Kind installation and interoperability with the installed `fec0f783` server were unverified at this checkpoint.

## Namespace-specific probe and CVE kind trial (2026-12-28)

A live namespace-scoped service key received HTTP 403 from `GET /namespaces` and HTTP 200 from its own `GET /namespaces/{id}`. The connection regression reproduced the list request before the fix. With `spec.probeNamespaceID`, reconciliation uses the exact namespace read, validates the returned identity and retains failures without a list fallback. Omitting the field preserves listing behavior.

The change passed CRD/deep-copy regeneration, `go test -p 4 ./... -count=1`, `go test -race -p 3 ./internal/controller ./internal/oce -count=1`, `go vet ./...`, and an independent read-only review. The review found an inaccurate success message, which was corrected before the image build. The official multi-stage Dockerfile built successfully with rootless Podman 5.8.4 and Go 1.26.5. Build tools and image-export temporary files used the home filesystem after `/tmp` quota failures.

A dedicated kind cluster on Kubernetes 1.34.0 accepted all seven CRDs and the rendered CVE workflow declarations. The manager ran with one available replica, and the real `OCEConnection` reached Ready=True at its current generation using the existing namespace-scoped key and private CA. TLS verification remained enabled. The user's default kubeconfig remained byte-identical.

The six remote namespace/source/Agent declarations remained Suspended with no adopted remote identity. Both declared jobs were disabled. A before/after read confirmed the running remote CVE Agent was unchanged. The committed example contains placeholder resource IDs and a reserved origin; the live snapshot and credentials stayed outside Git.

This trial proves live connection readiness and local schema/application behavior. It does not prove CVE execution through the controller. The installed OCE automation API still returned HTTP 401 requiring a human session, and the controller's old imported-plugin profile does not manage the running Agent's newer catalog IDs and release pins. The example documents both prerequisites before resumption.

## Versioned plugin selections and live adoption (2026-12-28)

Regression tests first reproduced rejection of current `occ-plugin` IDs, lost release pins, and false drift for idle MCP accounts. The fix passed `go test ./... -count=1`, `go vet ./...`, and `go test -race ./internal/controller ./internal/oce -count=1`, including schema validation and rendered examples. Independent read-only review found an overly narrow package-name check; it was corrected before these final checks and the image build.

The rootless Podman image `localhost/oce-resource-controller:managed-plugin-pins` (`d3cbb273ba3f598283cb7158a21876ff3fdd959f98ff61141dc4b3eaf3b5fe9c`) ran in the same dedicated kind cluster. The updated CRD accepted both explicit release pins. The controller adopted the existing namespace, four credential sources and CVE Agent. At the current CR generation, the Agent reached `Ready=True` and `NetworkPolicyEnforced=True`. Independent OCE reads confirmed both requested pins in the saved draft and active revision.

The Agent's data and active revision remained unchanged: the controller recognized the matching deployment rather than restarting it. The default kubeconfig remained byte-identical. This proves live adoption and comparison of installed skills-only plugins; managed MCP bindings have controller/HTTPS fixture coverage but were not exercised against a live MCP server in this trial.

The trial omitted `spec.automations`, leaving existing native jobs unmanaged. The full example still declares disabled jobs and requires the OCE service-key authorization fix before their reconciliation can succeed. See the [plugin API profile](api-compatibility.md#plugin-selections) for the supported selection shapes.
