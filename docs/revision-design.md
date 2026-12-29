# Proposed history and vault design

December 29, 2026. Design for discussion. The prototype at `e24c95d` still
uses local Git history and whole-tree snapshots.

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
public logs. Decide whether to encrypt the local catalog before fixing the
format. Validate that a machine can recover values using standard age tools.

## Boundaries to settle

- Prefer one configured default vault for ordinary commands. Paths such as
  `work/deploy` organize entries within it. Only an explicit administrative
  command creates a vault or changes its members. Never auto-create a missing
  vault or silently fall back to another. Report membership separately from
  last acknowledged sync. Offer explicit cross-vault discovery by metadata.
- Recommend refusing ambiguous use until resolution. Let an authorized agent
  select a particular revision for one command without resolving it globally.
- Decide whether a new member receives old secret values, including deleted
  ones. Ancestry can travel without all historical values. A no-history store
  still needs deletion and ancestry records. Do not purge these by age alone.
- Decide what a restored or retired machine must prove before rejoining.
  Test a stale restore, a revoked member, and a never-before-seen vault.
- A future Git remote could carry separately protected exchange bundles.
  Local private identities, machine-specific ciphertext and plaintext catalogs
  do not belong in that remote. Defer transport design and implementation.

## What would change the recommendation

Compare the native approach with Git on the same three-peer drill. Require
offline edits, deletion, rename, relay, concurrent changes, explicit resolution,
restoration and an interrupted retry. Measure fresh reads, write cost, storage
growth and the amount of recovery code. If native history needs a second
journal or a general repository engine, revisit the choice. No branches,
checkout, text merges, packfiles or plugin framework are needed for this trial.
