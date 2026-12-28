# OCE resource controller design

Approved in conversation on 2026-12-28. The user explicitly requested implementation and a new GitHub repository.

## Purpose
Run a Go controller-runtime/Kubebuilder operator on Kind, accessing an existing OCE installation only over its HTTPS API. Never depend on the remote Kubernetes API or OpenShift Routes. Start against the OCE server revision recorded as `fec0f783`; confirm API contracts from that source before implementing mutation adapters. The configured development connection is local evidence, not repository content.

## Approved decisions
1. Manage agents and plugin usage, plugin publication/import, OCE namespaces, connection templates and credential-source definitions where the target API supports them.
2. Hybrid model: separate shared resources; plugin selections, policies, workspace files and desired running state nested in OceAgent.
3. Git/Kubernetes spec authoritative for managed configuration; reconcile Console drift.
4. Deleting a declaration requests remote deletion. Finalizers wait for confirmed absence.
5. Adopt only by explicit remote ID; name collisions are conflicts. Never silently adopt.
6. Automatically stop/redeploy for updates that the API supports. Never automatically delete/recreate for immutable changes; report ReplacementRequired.
7. OCEConnection objects select endpoint and credential Secret; each resource explicitly references a connection.
8. All Kubernetes references remain in the object's namespace.
9. Block deletion on dependent resources; never implicitly cascade. If the API cannot prove safe deletion, fail closed and report why.
10. Initially support one OCE release, not an unverified compatibility range.
11. Manage OCE-side plugin resources only; don't host external plugin services.
12. Per-resource and connection suspension allow reads but no remote writes, including deletion.
13. Support adopted credential sources and Secret-backed source material. No secret values in custom-resource spec/status/logs.
14. Workspace files support inline text or ConfigMap keys. Reject duplicate/conflicting definitions; only API-supported workspace filenames.
15. Immutable plugin versions: exact commit/digest; no moving branch/latest imports.
16. Ready means desired deployment active/ready and declared workspace files match; stopped agents must be actually stopped and configured.
17. Fixed configurable polling for remote drift and progress; Kubernetes changes trigger immediate reconciliation. No adaptive business polling (controller-runtime transport retry remains normal error handling).
18. Go/controller-runtime, Kubebuilder project structure.
19. Watch one explicitly configured Kubernetes namespace; namespaced Role for CRs, Secrets, ConfigMaps and leader-election leases. Only CRD install is cluster-scoped.

## Resource model
API group oce.openclaw.dev/v1alpha1. OCEConnection; OceNamespace; OceConnectionTemplate; OceCredentialSource; OcePluginRelease; OceAgent. Local references contain names, never a namespace field. Object status records remote ID, observed generation, conditions and active/desired revision as appropriate. Secret material is write-only to OCE. Adoption asserts remote namespace/connection identity before ownership is recorded. Finalizer is oce.openclaw.dev/finalizer.

## Implementation boundaries
Use verified target contracts, typed requests and response envelopes. HTTP client verifies TLS with optional CA Secret, uses x-api-key, timeouts, rejects credential forwarding on redirects and sanitizes errors. No insecure TLS option. No live mutations during development/testing without user authorization of a concrete deployment. Unit HTTP fixtures and controller fake-client tests exercise real transitions. Mock tests do not prove live interoperability. Unsupported operations must return actionable Unsupported conditions rather than claim successful convergence.

## Delivery
Private repository eshulman2/oce-resource-controller. New isolated checkout; preserve existing work in oce and openclaw-enterprise. Commit design first, code on codex/initial-controller. Provide image build, namespace-scoped manifests, Kind instructions, mock tests and a read-only configured-instance probe. Never commit local configuration, endpoints, access details, keys or internal transcripts. Clearly document implemented and unimplemented capabilities.
