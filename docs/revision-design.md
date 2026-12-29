# Native history and proposed entry design

December 30, 2026. [Revision 5](product-spec.md) chooses native history,
vault defaults, stable IDs, short references and flat fields. The storage
layout, ID encoding and invocation examples below are design proposals.
The prototype still addresses entries by file path.

## One question drives the design

If two machines changed an entry while apart, did either change already
incorporate the other? Fulla needs that answer even if the owner never opens
a history view. Use the same ancestry for history and conflict detection.

Give each vault, entry and revision a stable random ID. An entry keeps its ID
through renames. A revision records the entry ID, parent revision IDs, name,
description, originating device, display time and a reference to an encrypted
value or a deletion marker. Carry these logical IDs unchanged between machines.
Re-encryption for a different local identity changes the ciphertext. Never
identify a credential by hashing its plaintext.

## A concrete round trip

1. A and B know revision 1 of `deploy`. A edits it, creating 2 from 1.
2. B receives 2 and passes it to C. C can now return 2 to A without generating
   another edit. Repeating sync does no work.
3. C goes offline. A deletes the entry, creating 3 from 2. If C returns with
   2, it adopts 3. If C edited 2 into 4, both 3 and 4 remain pending.
4. Resolving that conflict creates 5 with parents 3 and 4. Either outcome
   propagates normally. An old copy of 4 cannot reopen the conflict.
5. Restoring an earlier value creates a new revision. It never rewinds a peer.

Exchange the current revision IDs for each entry, then fetch missing ancestry
and needed values. Drop an older head only if it is an ancestor of another.
Unknown ancestry requires more information. Never order changes by wall clock.
A name collision between different entry IDs also needs explicit resolution.
Resolve against the exact conflicting heads and reject stale choices.

## Storage sketch

Keep immutable revision records and ordinary age-encrypted value files. A small
per-vault catalog maps entry IDs to current heads and searchable metadata,
including conflicts. Keep deleted heads so a stale peer cannot resurrect a
value. A rename can reuse the same encrypted value locally. A new credential
value costs one new encrypted file plus metadata.

Stage and verify new objects first. Under the local writer lock recheck the
expected heads, sync objects and atomically replace the catalog. Only reachable
objects count. A stopped writer can leave unreferenced files. Ordinary reads
ignore them. Keep network exchanges outside the writer lock. Replan concurrent
local edits and report partial progress between peers. Test failure before and
after publication and an interrupted retry.

The catalog scales with the number of entries. Test its cost at hundreds and
thousands of names before adding an index. Keep names and descriptions out of
public logs. Measure the encrypted catalog first. Batch a sync into one catalog
publication per vault. Validate that a machine can recover values using standard age tools.

## Addresses and records

Treat a credential as the unit that rotates, syncs and restores together.
Use a short, editable name within a vault, such as `ci/publish`. Include the
service, purpose, account label and environment in searchable metadata when
useful. Keep credentials and sensitive account identifiers out of these hints.
Search returns metadata and available field names without retrieving values.

- Generate a random 128-bit ID for each entry, encoded as 26 lowercase
  Crockford Base32 characters. Return the full ID in JSON. Scripts should
  specify the vault and full ID. A rename preserves references. Reusing a
  deleted name creates a distinct ID.
- Display an unambiguous prefix such as `@7km3w2df`. Resolve within the
  selected vault, including known deleted IDs when checking uniqueness.
  Reject ambiguous prefixes and ask for more characters. A prefix unique on
  one offline peer can be ambiguous elsewhere. Never persist a prefix as
  identity or treat an ID as authorization.
- Give each revision a separate ID. Using an entry ID follows the current
  value. Selecting a revision pins a specific version. Resolve every field
  from the same entry against one revision per invocation.
- Start with one exact-byte field for a simple token. Support a flat set of
  named fields for credentials used together. Require a field for a record
  with several fields. Never pick the first field or dump the whole record.
  Each field can reference an ordinary age file. A revision references the
  complete set so unchanged fields can reuse existing ciphertext.
- A grouped write validates all inputs before publishing one revision. A
  stale edit fails or conflicts. Avoid automatic field merges, nested schemas
  and service-specific types. Independently rotated credentials stay separate.

Illustrative commands for a two-field credential supplied by a private card:

```sh
fulla add ci/publish --field-file client_id="$ID_FILE" --field-file client_secret="$SECRET_FILE"
fulla search publish --json
fulla run --env CLIENT_ID=ci/publish::client_id --env CLIENT_SECRET=ci/publish::client_secret -- deploy
fulla info @7km3w2df
```

A single-value entry remains usable as `fulla run --env TOKEN=ci/token -- deploy`.
Before fixing syntax, exercise literal names containing `@`, `::` or `=`.
Migration must preserve such names, with an unambiguous way to address them.
Import each pa entry independently. Never infer field groupings from paths.

## Combining credentials in one invocation

Proposed behavior for a task that needs two records and one extra field:

```sh
fulla run --inject ci/publish --inject staging/db \
  --env ALERT_TOKEN=alerts::token -- ./release
```

Resolve against one catalog snapshot. Expand only explicitly mapped fields.
Reject duplicate destinations across all sources and report both references.
Validate every selection before launching anything. A missing field, conflict
or bad destination prevents the entire launch. The required `run --dry-run`
shows references, revisions and destinations, excluding values. It cannot
guarantee that a value will decrypt or fit its destination.

An agent can pass an explicit shell for a chain. The injected environment
is available to all descendants unless the child removes it. Use separate
invocations when different steps need different secrets. Keep shell parsing
out of Fulla. For environment delivery, never interpolate values into argv.
Release the local lock before starting a potentially long command. An edit
during a run affects the next invocation. No persistent shell exports needed.

## Batch and membership proposals

Use the same planner for a single operation and a batch. Short forms accept
lists of names or explicit pairs. For a mixed batch, consider a JSON manifest
with operation, target and file or descriptor references. Keep secret values
out of the manifest. Preview the exact targets. For one vault, validate the
whole batch, stage its immutable objects, then publish one catalog update.
An error before publication leaves the old catalog usable. Keep peer
propagation separate. Avoid distributed atomicity claims.

For enrollment, separate the device identity from any SSH route. For example,
A verifies D and explicitly admits D to one vault. B learns that decision
from A. C can learn it through B without needing an SSH route to A. The
decision must travel with verifiable evidence of its author and scope. A
relay cannot grant itself authority by copying a peer name. A newly admitted
machine should receive a current snapshot, not pre-enrollment values relayed
by an older member. Local initiator preferences stay local.

Before implementing peer exchange, settle how concurrent removal and
introduction interact. In particular test B removing A while A introduces D
offline. Hold disputed membership changes for explicit resolution. Test that
old membership state cannot revive a removed identity after restore.

## Review before freezing the format

Ask a reviewer outside the implementation to walk through an offline edit,
delete, rename, relay, resolution, restore and interruption on three peers.
Show the files touched by one edit, read latency, write cost and retained
bytes as history grows. Ask which code can be removed. Reconsider Git before
adding a second journal, a separate history engine, branches, checkout or
packfiles. Do not build two backends for comparison.

Test enrolling a new machine through a relay. Ancestry must travel without
pre-enrollment secret values unless an explicit history transfer is requested.
A stale restore, revoked member and re-enrollment still need a concrete design.
A future Git host could store independently protected exchange bundles. Keep
local identities and private catalogs off that transport.
