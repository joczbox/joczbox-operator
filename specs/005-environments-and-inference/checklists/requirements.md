# Requirements checklist: environments and inference classes

## Scope and completeness

- [x] Every functional requirement names an observable behaviour
- [x] Every success criterion is measurable without reading the code
- [x] Four user stories, each independently testable
- [x] Edge cases enumerated (missing provider, collision, CRD drift, legacy workspace)
- [x] Non-goals recorded (second gateway/cluster, OpenShell scope, image rollout)

## Consistency with the delivered system

- [x] Backward compatible: the inference field is optional and unclassified
      workspaces keep working (R10)
- [x] Additive only: no field removed or retyped (R6)
- [x] Reuses the existing provider mechanism rather than inventing a second one
- [x] Reuses the existing environment channel rather than a new contract file

## Enforceability

- [x] The allowlist fails closed and is checked before a sandbox exists
- [x] The class lock fails closed
- [x] Immutability is a validation failure, not a silent re-point
- [x] The egress boundary is the provider attachment, which is already enforced

## Operational readiness

- [x] A release manifest defines an installation without new controller logic
- [x] The naming convention is documented and validated
- [x] The two-namespace layout is documented with the shared-gateway constraint
- [x] A CRD compatibility gate protects the pinned installation

## Open items carried from the plan

- [x] Confirmed: the gateway's local provider is `local-llm` and is in use
- [x] `status` carries both the class and the attached provider list (R13)
- [x] Confirmed: production publishes too, interactive and task (publish flags in
      its installation)
- [x] Decisions taken: allowlist constrains inference providers only; unclassified
      means local; a name over 19 characters is rejected; the remote credential
      comes from a Secret
- [ ] Create `joczbox-bootstrap/joczbox-enmaas` (key `ENMAAS_API_KEY`) before the
      bootstrap runs; it is deliberately outside the operator's namespace
- [ ] Recreate `remote-rh-enmaas` from the `enmaas` profile (no rename) and retire
      `enmaas` after the switch (R11, R14, R16)
- [ ] Recreate `local-llm` from `joczbox-local-llm`: the current instance is a
      fullsend profile marked `inference=false` (R14)
- [ ] Confirm the installation profile grants the lab egress the local provider
      needs, on all three ports
- [x] Verified as a workspace admin: two inference-capable profiles and their
      providers coexist in one scope (`hack/provider-capability-probe.sh`)
- [x] Confirmed: an unclassified workspace is local and is refused only by a
      `remote` lock
- [x] The credential is stored where the operator cannot read it; the Secret-based
      bootstrap defaults to it and `--from-env` is an explicit opt-in
