# Network policy and automation implementation plan

**Goal:** Extend the API-only operator with OCE network ceilings, per-agent network additions and managed native automations, plus a supported OCE service-principal path.
**Spec:** docs/superpowers/specs/2026-12-28-network-automations.md
**Architecture:** Shared typed API client and per-agent lifecycle hooks; singleton ceiling reconciler; separate isolated upstream auth change.

## Global constraints
Same-namespace references, blocked ceiling deletion, explicit ownership/adoption, fixed polling, suspension before remote writes. No live writes or grants. No secret or internal context publication. Preserve nil versus explicit empty across Kubernetes serialization. Never blindly repeat ambiguous automation creates or policy applications. Keep prior core lifecycle behavior. Tests must fail before implementation.

### Task 1: Controller API and HTTP clients
Own api/v1alpha1, internal/oce network+automation files, generated CRDs. Read /tmp/oce-network-api-audit.md and exact upstream contracts. Add ceiling kind, nested typed agent specs, operation status. Add strict typed client methods for policy GET/preview/save/apply, ceiling GET/preview/save and automation list/get/create/patch/delete/runs. Enforce response bounds, schema IDs and CAS versions; normalize native schedule/payload only according to verified responses. Write HTTPS tests and schema admission tests. Report exact types/interfaces before controllers start. No unauthenticated fallbacks.

### Task 2: Upstream machine authorization
Separate /tmp/oce-automation-api from upstream main826c587. Follow upstream AGENTS and local-dev/test-audit/enterprise-testing. Extend existing request-admission/operation dispatch with one clear service-principal authorization decision. Non-Agent keys require exact-agent administer plus operate; preserve humans, scope and CSRF, audit failures and success. Update OpenAPI permissions/security and existing feature/flow docs; no new Driver contract. Extend actual native cron integration workflow. Commit isolated changes; do not push/merge/deploy without verified destination and normal review.

### Task 3: Controllers and recovery
Consume Task1 interfaces; own internal/controller and manager registration. Add ceiling singleton owner and blocked-deletion. Integrate network save/apply/enforcement proof before Ready, and native jobs after agent+network convergence. Coordinate policy redeploy with existing durable deployment state, not parallel side effects. Preserve asynchronous and ambiguous outcomes across restart. Test policy CAS race, refusal200, pending/failed/stale apply, capability fallback, no destructive fallback on403/null, ceiling duplicates/suspend/delete, automation create/adopt/drift/delete, unknown admission, pagination, one-time disappearance, stopped agent, no unowned pruning.

### Task 4: Packaging, review and publication
Update namespaced RBAC, generated seventh CRD, suspended samples, operating/capability docs and API compatibility. Verify full Go/race/vet/build/generation, render/schema/scope, upstream selected tests and generated docs. Review both repositories independently, fix real findings, publish controller development branch and upstream branch/PR only to verified authorized destinations; no force push or live installation changes. Keep durable local checkout synchronized and report unverified live behavior.
