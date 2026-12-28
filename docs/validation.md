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

The network profile was audited at OCE `392ee3a749` and checked against `826c587`. Go schema tests cover omitted and explicitly empty fields. Controller and HTTPS fixture tests cover ceiling adoption and blocked deletion, policy preview and enforcement evidence, native job ownership, revision conflicts and uncertain writes. Offline Kustomize tests check that all seven CRDs are namespaced, the Role covers their resources and subresources, and the suspended examples validate against the installed schemas. The sample cron job is disabled.

The separate development change to OCE service-key authorization passed 19 backend HTTP tests. Its native Gateway integration test was skipped because the Docker-compatible prerequisites were unavailable. No live network or automation writes or native prompt runs were performed. The initial branch's hosted CI does not establish an extension build. Hosted CI for this extension, a container/Kind installation and interoperability with the installed `fec0f783` server were unverified at this checkpoint.
