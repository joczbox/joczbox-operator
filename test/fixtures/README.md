# Golden fixtures

A fixture records the *reported* state of a live workspace so a later change can
be compared against it without re-deriving what "correct" means by hand.

## Capturing

```sh
hack/capture-golden.sh --redact-hosts > test/fixtures/workspace-joczbox.golden.json

# A created (not adopted) workspace, selected by environment:
WORKSPACE_NAME=demo hack/capture-golden.sh --redact-hosts \
  > test/fixtures/workspace-demo.golden.json
```

- `--redact-hosts` replaces every hostname with `https://gateway.example` /
  `https://example.test/`, so the fixture can be committed. Never capture
  without it into a tracked file.
- Volatile fields are removed and lists are sorted, so two consecutive captures
  of a healthy workspace are identical.
- The capture contains only `status`; no Secret value is ever read, and none can
  appear.

The `workspace-demo.golden.json` fixture describes a *created* workspace, so it
is only comparable while a workspace named `demo` exists. After a delete, capture
a new fixture (or drop it) rather than treating the difference as drift.

## Comparing

```sh
hack/parity-diff.sh

# The created-workspace fixture:
WORKSPACE_NAME=demo GOLDEN=test/fixtures/workspace-demo.golden.json hack/parity-diff.sh
```

Exit status 0 means the live status still matches the fixture; 1 prints a diff.
To compare two files without a cluster:

```sh
hack/parity-diff.sh --golden <recorded>.json --actual <captured>.json
```

## When to re-capture

Re-capture deliberately, in a commit that explains the change, when the reported
shape changes on purpose (a new status field, a new condition reason). Do not
re-capture to make a failing parity check pass.
