# OCE Resource Controller Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development. Execute tasks with test-first implementation and task review.

**Goal:** Deliver a tested initial operator implementing the approved OCE API resource lifecycle without remote cluster access.

**Architecture:** Namespaced custom resources reference OCEConnection. A secure API client is separate from reconciliation. Resource adapters use pinned API contracts, while common lifecycle mechanics enforce ownership, suspension, deletion and polling.

**Tech Stack:** Go, controller-runtime, Kubebuilder/controller-gen, standard-library HTTP, Kubernetes APIs.

**Spec:** docs/superpowers/specs/2026-12-28-controller-design.md

## Global Constraints
- API-only access to OCE; one configured watch namespace; same-namespace references only.
- Never commit credentials, private endpoint URLs, local config, CA bundles or transcripts.
- No remote mutations in tests or development; mocks only unless explicitly authorized later.
- Git authoritative; explicit adoption; deletion finalizers; block dependents; no automatic replacement.
- Resource and connection suspension prohibit all remote writes; fixed polling.
- Support only verified API operations; report unsupported operations explicitly.
- Write a failing behavioral test, run it, implement, then run covering tests for each behavior.

### Task 1: Kubernetes API and buildable operator foundation
**Files:** api/v1alpha1/*, cmd/main.go, go.mod, go.sum, PROJECT, Makefile, config/crd/*, internal/controller/registration.go.
**Interfaces:** Produce registered namespaced API types for all six kinds, typed specs and common status/conditions, and generated DeepCopy/CRDs. OCEConnectionSpec: URL, APIKeySecretRef, optional CA Secret reference, Suspend, PollInterval (metav1.Duration), ExpectedServerCommit. Managed resource specs include ConnectionRef, AdoptID, Suspend plus typed kind-specific fields. Export exact type map in task report for later workers.
- [ ] Add tests rejecting non-HTTPS connections, unpinned imports, ambiguous workspace sources, invalid runtime states and missing refs; run tests and observe failure.
- [ ] Scaffold Go module github.com/eshulman2/oce-resource-controller using installed Kubebuilder, namespace-scoped types and validations. Keep secret refs name/key only. No fake production handlers.
- [ ] Generate deepcopy/structural CRDs with controller-gen and build manager with required watch namespace and fixed poll flag.
- [ ] Run API tests and build; report exact results; commit only owned files.

### Task 2: Verified secure OCE API client
**Files:** internal/oce/* and docs/api-compatibility.md.
**Interfaces:** Consume pinned contract audit /tmp/oce-api-audit.md. Produce context-aware typed client and request/response types for verified CRUD and agent lifecycle. Publish exact signatures in report before controller work.
- [ ] Write httptest cases for authentication, TLS trust, no auth redirect forwarding, envelopes, sanitized non-2xx, timeout/cancellation and representative payloads. Run failing tests.
- [ ] Implement standard-library HTTP client, x-api-key transport, custom CA roots, response bounds, typed error categories and explicit unsupported behavior.
- [ ] Implement adapters only for exact verified routes: namespace, configuration, agent, connection templates, credential sources and pinned plugin import/publication where supported. Include dependency query helpers.
- [ ] Run client tests including -race, record contract gaps and commit.

### Task 3: Reconciliation lifecycle and resource controllers
**Files:** internal/controller/*, cmd/main.go registration additions; tests alongside controllers.
**Interfaces:** Consume API types from Task 1 and client from Task 2. Use controller-runtime client.Client and injected API factory for fake-client/httptest tests. Publish manager setup exported function accepting manager, watch namespace and fixed poll.
- [ ] Add fake-client behavioral tests for suspension before deletion, same-namespace resolution, Secret rotation/ConfigMap changes, explicit adoption, name conflict, finalizer confirmation, blocked deletion and fixed polling. Run failures.
- [ ] Implement OCEConnection validation/readiness and owned lifecycle controllers. Record remote IDs before updates; avoid duplicate create after status-write failure by safe conflict behavior.
- [ ] Implement namespace/template/credential/plugin adapters only where verified. Unsupported capability gives Ready=False/Unsupported rather than remote mutations or false success.
- [ ] Implement agent configuration creation/update, immutable-change refusal, plugin selections, stop/deploy asynchronous state, revision readiness, workspace convergence, remote absence recovery and non-cascading deletion. Poll pending work at fixed interval and resume operations from status/remote observations.
- [ ] Watch local Secrets, ConfigMaps and referenced resource changes; ensure connections/shared resources requeue consumers. Run controller tests, full build and commit.

### Task 4: Packaging, samples, documentation and integration verification
**Files:** Dockerfile, config/rbac/*, config/manager/*, config/default/*, config/samples/*, .github/workflows/*, README.md, docs/*, test/*.
**Interfaces:** Consume generated CRDs and manager flags; do not invent supported capabilities.
- [ ] Provide namespaced Role/RoleBinding, service account, deployment with watch namespace and leader election; no cluster-wide credential access. Add Secret-safe samples for all supported resources.
- [ ] Provide Kind install/build/load instructions, Argo Application example, private CA setup, explicit adoption/deletion/suspension and actual capability matrix.
- [ ] Add mock integration covering desired resource -> API request -> observed ready and delete-blocked path. Run tests, race tests, vet, manifests generation, build and kustomize rendering.
- [ ] Review full diff for secrets and plan compliance, fix findings, push verified commits to private GitHub repo. Report gaps and tests honestly; no claim of production readiness or live deployment.
