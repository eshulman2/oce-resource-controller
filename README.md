# OCE resource controller

This Kubernetes controller manages resources in an existing OpenClaw Enterprise (OCE) installation through its HTTPS API. A namespaced Kubernetes custom resource declares the desired state. The controller observes OCE, applies supported changes and records the result in the declaration's `status`.

**Initial implementation for development.** The HTTP contracts come from CLI source revision `05d11db76c`. Write compatibility with server revision `fec0f783` is unverified. Selected namespace, agent and credential-source reads succeeded against a development instance. All mutation tests use loopback fixtures. Production readiness and live lifecycle interoperability remain unverified.

[Install on Kind](docs/installation.md) · [Operate and troubleshoot](docs/operations.md) · [HTTP API profile](docs/api-compatibility.md)

## What the controller manages

All declarations use `oce.openclaw.dev/v1alpha1` and live in one Kubernetes namespace. A remote OCE namespace is a separate object declared by an `OceNamespace`.

| Kind | Implemented behavior | Limits |
| --- | --- | --- |
| `OCEConnection` | Probes authenticated namespace listing. Selects an HTTPS origin, local API-key Secret and optional CA Secret. | A nonempty `expectedServerCommit` reports `Unsupported` and blocks writes through the connection. |
| `OceNamespace` | Creates or adopts a namespace by explicit ID and waits for provisioning. | Name and backing namespace are creation-time fields. Remote deletion is blocked while the namespace exists because OCE can cascade to other resources. |
| `OceConnectionTemplate` | Creates, adopts and updates namespace-owned static templates, including display name and destinations. Each destination has one HTTP method. | Template management requires an OCE installation-administrator grant. |
| `OceCredentialSource` | Creates static sources, updates configuration and rotates write-only material from a local Secret. Can adopt existing sources by ID. | Non-static sources support metadata-only adoption. An adopted source without a Secret or declared config retains its external configuration. |
| `OceAgent` | Creates or adopts an agent, reconciles its draft, requests asynchronous deployment or stop, enables previously published imports pinned by `occ-import:<digest>` and verifies declared files on a running agent. | Both `embedded` and `dedicated` agents require `harnessCredentialSourceRef` to run. Requesting `nativeAdmin: true` reports `Unsupported` before any remote change to configure the agent. A stopped agent with declared workspace files reports `Unsupported`. An adopted agent's external configuration is preserved. Incompatible values report `UnsupportedSharedConfiguration`. |
| `OcePluginRelease` | The API type is installed so a declaration can report `Unsupported`. | The controller cannot observe or remove published releases in this profile. Plugin publication, Git import and an agent's `pluginReleaseRef` are unsupported. Enabled plugins require a pinned imported ID. Bare hosted or bundled catalog names cannot select a verifiable release. |

**Deletion applies to adopted resources too.** Keep one declaration per remote object across all controller installations. A missing bound object or a request with an unknown outcome can require administrator intervention. See the [ownership and recovery guide](docs/operations.md).

## Development

Use Go 1.26.5 to reproduce CI. Install `kubectl` for the offline manifest tests.

```sh
make generate manifests
make test
go test -race ./...
make vet build
kubectl kustomize config/default
kubectl kustomize config/samples
```

The [mock integration tests](internal/controller/reconcile_test.go) use a fake Kubernetes client and loopback HTTPS to exercise ownership, readiness and blocked deletion. The [agent tests](internal/controller/agent_test.go) cover deployment and workspace readback. The [manifest tests](test/manifests) check the rendered namespace boundary, RBAC and samples against the generated CRDs.
