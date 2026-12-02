# Implementation plan: exposure and web access

**Spec**: [spec.md](./spec.md) — **Research**: [research.md](./research.md) —
**Data model**: [data-model.md](./data-model.md) — **Contract**:
[contracts/exposure-k8s.md](./contracts/exposure-k8s.md)

## Approach

Five increments, each independently testable. Increments 1–3 correct the
release-blocking exposure defects; increment 4 adds the service set; increment 5
is documentation and the accepted zellij fallback. No platform WebSocket,
proxy or egress-policy change is made.

### Increment 1 — the Gateway reference and truthful `Exposed`

1. Replace `--gateway-listener` with `--route-gateway`,
   `--route-gateway-namespace`, `--route-section`; retire the old flag (alias the
   section with a warning if kept).
2. Build `parentRefs` from the three values; fail closed when the Gateway name
   is unset and writes are enabled.
3. After applying the objects, read each route with an uncached reader and set
   `Exposed` from `Accepted`/`ResolvedRefs` for the configured parent. Reasons:
   `RouteNotConfigured`, `RoutePending`, `RouteNotAccepted`,
   `RouteBackendUnresolved`.
4. Requeue shortly while pending; no false `True`, no terminal failure.

### Increment 2 — scope- and service-qualified objects

5. Name the route `<scope>--<sandbox>--<service>` and the policy
   `<scope>--<sandbox>--<service>-streaming`; add the scope label.
6. Compute `routeRefs` from the declared services; delete removed services and
   clean the previous gateway namespace **and previous OpenShell scope**.
7. Leave legacy `<sandbox>-*` objects to the runbook; never auto-delete across
   installations.

### Increment 3 — the public URL

8. One `publicURL(host)` helper using `--gateway-public-scheme` and
   `--gateway-public-port` (default `https`/`443`, 443 omitted).
9. Use it for `PairURL`, the pairing-link rewrite, the `Exposed` message and
   `status.exposedServices[].url`; stop copying the platform service URL. Do not
   emit a `WebOrigin` for a host that is not exposed (4096 is not).

### Increment 4 — the service set

10. Add `spec.exposure.services[]` (additive) with `name`, `port`, `origin`,
    `authorizationMode`, `streaming`; default to one `svc` when empty.
11. Apply one route and one policy per service; keep the existing Origin rewrite
    default and streaming timeouts.
12. Report each service in status; withdraw and delete a service removed from
    the spec.
13. Validate names, uniqueness, count, ports and the 63-character host label.
14. Do not expose 4096; document why.

### Increment 5 — documentation and the zellij fallback

15. Runbook: new flags, multi-service examples (`svc`+`zellij`), derived URLs,
    legacy cleanup, scope-change cleanup.
16. Zellij: page exposure is opt-in; document `openshell forward service` and
    token retrieval as the terminal path; no route WebSocket claim.
17. `hack/apply-site-args.sh`, install overlays, `docs/write-mode.md`, README,
    contract and release notes.

## File map

| File | Change |
|---|---|
| `cmd/main.go` | route Gateway/namespace/section flags; public scheme/port |
| `internal/controller/exposure.go` | parent refs, names, per-service objects, URL |
| `internal/controller/workspace_controller.go` | expose set, cleanup, status |
| `internal/controller/inference.go` | scope helper reused; no change in semantics |
| `api/v1alpha1/workspace_types.go` | additive `ExposureService` list |
| `config/crd/bases/...` | regenerated (additive) |
| `internal/controller/*_test.go` | parent, naming, URL, gating, multi-service |
| `config/install/{dev,prod}` | `--route-gateway` etc.; services example |
| `hack/apply-site-args.sh` | route flags, public port; retire listener naming |
| `config/install/README.md` | runbook: services, legacy cleanup, zellij forward |
| `docs/write-mode.md`, `README.md` | flags and exposure semantics |
| `specs/002-.../contracts/exposure-k8s.md` | point at the 007 contract |
| `joczbox-image/docs/...` | zellij forward/token; 4096 caveat |

## Risks

| Risk | Mitigation |
|---|---|
| The flag rename breaks existing manifests | update overlays/apply-site-args in the same change; fail closed with a clear reason |
| Route status is read from a namespace outside the cache | use `mgr.GetAPIReader()`; add a test with a route in the gateway namespace |
| Object names change, orphaning 0.3.0 routes | label-checked runbook cleanup; document the window |
| Two installations share a workspace name during legacy cleanup | never auto-delete; the runbook verifies labels and ownership |
| A removed service's route leaks | reconcile the declared set; delete extras by scope+sandbox+service |
| A wrong public port makes status URLs unusable | validate the flags; default to 443; a live test opens the URL |
| Multi-service CRD change breaks old specs | additive field; empty list behaves exactly as before; `crd-compat` |
| Someone expects the zellij terminal over the route | explicit docs and status wording; the forward is the supported path |
| Scope change orphans old objects | previous-scope cleanup where possible; scope names are permanent |

## Verification

- Unit: parent refs from the three flags; names; labels; hosts; URL derivation
  (443 and non-443); acceptance gating (missing status, wrong parent, refused
  backend); multi-service reconciliation and removal; validation.
- Envtest: `Exposed` transitions; two reconcilers with the same names but
  different scopes; deletion isolation; CRD default for an empty `services`.
- Live: two installations, same workspace, `svc`+`zellij`; four objects; both
  OpenCode URLs `200`; an authenticated OpenCode write; both zellij pages `200`
  and a token login; status URL == browser URL with no `:8080`; delete one and
  the other keeps serving.
- Zellij terminal: the documented forward returns `200` and the upgrade reaches
  zellij (`401` unauthenticated, `101` with a session); the route does not claim
  it.
- Gates: `make generate manifests`, `make test`, `make test-race`, `make lint`,
  `hack/coverage.sh`, `hack/crd-compat.sh v0.3.0-rc.0`,
  `releases/test/apply-release-test.sh`; image `hack/test.sh`.

## Deferred (manual after 007)

- **Upstream ask**: ingress WebSocket for loopback service exposure, with the
  101/502 evidence, the no-log result, both backend ports, the
  `enable_websocket_tunnel` experiment and the component versions.
- **Optional task**: outbound WebSocket for sandbox workloads (egress proxy
  awareness, `protocol: websocket`, limits); confirm the proxy variables exist
  first.

Neither is an increment, a file-map entry, a task or a success criterion.
