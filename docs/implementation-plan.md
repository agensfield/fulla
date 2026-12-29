# Fulla rewrite plan

Target [spec revision 5](product-spec.md). The [storage sketch](revision-design.md)
is a proposal. The [old plan](https://github.com/agensfield/fulla/blob/95737b4827ff60098c51fd35ab8a308b8dac2544/docs/implementation-plan.md)
and [prototype acceptance index](acceptance-matrix.md) preserve the reasoning
and evidence behind the current executable.

## 1. Replace the local core

Use the prototype as a reference. Keep age interoperability, upstream
notices, useful filesystem primitives and high-value black-box fixtures.
Retire whole-store snapshots, speculative compatibility, generic human
rendering and tests tied to the retired mechanisms.

Deliver one usable path through init, exact-byte and structured writes,
discovery, multi-entry operations, injection preview, execution, edit, move,
remove and restoration. A failed member of a local batch must not leave an
unintended partial change. Test a long-running child while another writer
edits. Measure uncached tests, process startup, reads, edits and retained
bytes as the vault grows. Require an independent complexity review before
freezing the layout. Reconsider SQLite if the catalog grows a database engine.

## 2. Prove migration and recovery

Use generated Git and non-Git pa stores with overlap and divergence.
Reconcile them without changing the sources. Verify the complete inventory
and exact bytes. Exercise scoped export, isolated verification, total loss,
independent restore and identity rotation. Demonstrate a recovery path using
standard age tools.

## 3. Prove the fleet workflow

Settle disputed membership changes before implementing trust propagation.
Enroll three disposable machines over one-way routes. Relay a new credential
after its author disconnects. Exercise edits, deletion, concurrent changes,
resolution, reconnect, removal, stale restore and retry. Run from a headless
service after reboot. Repeat the private-input and chained-command journey
through actual agent tools. Verify terminal output at narrow widths too.

## 4. Qualify the preview

Keep fast development checks separate from expensive operating-system,
interruption and packaging drills. Verify native macOS and Linux behavior and
four-platform builds. Publish limitations with the preview. Live credentials,
peer changes and a production migration belong to a separate rollout.
