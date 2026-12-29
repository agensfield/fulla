# Fulla Product Spec

## Revision 6 · December 30, 2026

Fulla is a local-first secret manager for humans and unattended agents.
One Go binary runs on macOS and Linux, arm64 and amd64. An agent can find
a credential, supply it to a process, and share changes with an authorized
machine without placing the value in chat or relying on a central service.

This is the target behavior for the rewrite. See the [verification guide](implementation-plan.md)
for current checks. Existing users of `pa` should keep their stores intact.

### Vaults, history and agent access

Use Fulla-native per-entry history for sync and recovery. Revisit the choice
if it starts to require a general repository engine. Keep Git-hosted exchange
as a possible future transport. Defer Git transport code and plugin machinery.

One shared `default` vault handles ordinary commands. Use folders for
organization and create additional vaults only for distinct sharing needs.
Creation, membership and default changes are explicit. A working directory
cannot select a vault. An unknown vault fails without creation or fallback.
Ordinary sync covers all applicable shared vaults. Explicit cross-vault
search identifies the vault of each result.

New members receive current values and the ancestry needed to sync.
Automatically replicate subsequent revisions, including intermediate edits.
Sharing history predating membership, including deleted values, requires
explicit opt-in. Preserve no-history retention. A conflicted entry cannot
be used implicitly. An agent can select a revision
for one use without resolving the conflict. Unrelated entries stay usable.

Target unattended, full-access agents. Sandboxed execution is outside the
support matrix. Distinguish permission denial from lock contention.

### Entries and discovery

A credential has a permanent ID across renames and peers. Machine output
includes the full ID. Accept unambiguous short references such as
`@7km3w2df`. A revision has its own ID. Selecting a specific version must
remain distinct from following a credential through updates.

Keep single-value commands short. Support flat named fields with exact byte
values and one revision per credential. Select a field by `name::field` or
`@id::field`. Read related fields from the same revision. Require explicit
selection for a multi-field read. Provide `run --inject` to supply explicitly
configured environment mappings together.

Make `search` a first-class command. Search names, descriptions, tags, service
and field names without searching secret values. Give interactive terminals
distinctive, compact, width-aware output with the ᚠ mark, aligned columns,
relative times and clear change and conflict indicators. Support shell
completion, narrow terminals, plain pipes and `NO_COLOR`. Keep raw data and
machine output free of decoration. Prefer encrypted metadata if measured
discovery remains fast. The storage format remains open.

### What a provisioned agent can do

Ship the agent workflow guide with the CLI. Make it discoverable from
top-level help and usable without a separate skill installation.

Find a credential among hundreds by name, description or intended use, then
supply it to a program without reading the value into chat. Keep ordinary reads
local and fast. Check the material being used. Reserve full inspection for
migration, diagnostics and recovery. Give humans concise output and contextual
help. Give automation structured results and prompt-free operations, including
after a headless reboot. Report missing input, denied access and offline peers
without waiting for a terminal.

Support exact input from stdin, a file or an inherited descriptor. Accept a
private file delivered by a tool such as T3 Code without printing its contents.
Deliver values to children through selected environment variables, stdin,
descriptors or private temporary files. Use direct exec for ordinary injection.
A mode that owns cleanup may supervise the child. Preserve ordinary target
process behavior without promising signal state from before Go startup.
Programs running under the owning account and the chosen child remain trusted.

Never accept secret values in command arguments or ambient environment
variables. Keep them out of logs, diagnostics and metadata. Raw `show`
returns exactly the selected bytes. Explicit structured retrieval uses
base64. Preserve authenticated, private I/O and the versioned JSON command
contract. Keep child, raw and binary output streams separate from status.

### One invocation, several credentials

From the first usable build, support multiple entries and fields in create,
read, edit, move and remove operations. Keep single-entry commands short.
An add requires an absent name. Edits require existing entries. Moves never
overwrite a destination. Explicit lists identify destructive targets.
Return per-entry results. Never concatenate arbitrary plaintext values on
stdout. Use an explicit structured retrieval mode for multiple values.

Allow repeated `--inject` / `-i` and individual mappings together in `run`.
Resolve the complete request against one consistent view. Reject duplicate
destinations, missing inputs and unresolved selections before starting the
child. Release store locks before launch. The caller may explicitly launch a
shell. Fulla itself does not interpret shell syntax.

`run --dry-run` works without a child command. Show selected references,
revisions and destinations, including the fields that each mapping expands
to. Support human and JSON plans. Never read credential payloads, write
temporary plaintext, run a child or mutate state during this preview. A
plan cannot guarantee decryption or successful execution. Recheck on use.

### Membership

All members of a vault have equal authority to enroll and remove machines
in that vault. An explicit enrollment names the vault, identifies the new
machine and independently confirms its public identity. A provisioned
agent can provide that evidence noninteractively. SSH connectivity, peer
discovery and routine `--yes` do not grant membership.

Other members learn an authorized introduction during sync without separate
enrollment ceremonies. Verify the introduction and the new machine's
identity before sharing secrets. A changed identity needs explicit approval.
A removal stops future exchange with that member once learned. Offline
machines can lag. Removal cannot recall credentials already copied.

### What travels

Named vaults group secrets by participating machines. Each machine keeps its
own identity. Two authorized peers can exchange changes in both directions
over one connection initiated by either side. No central service, elected
primary or agent host is required. A third member can receive an update through
an intermediate member after the origin goes offline.

Propagate adds, edits, renames and deletions. An unchanged offline copy must
never revive a deleted item. Preserve both sides of concurrent edits, including
edit versus deletion. Synchronize unrelated entries and let agents explicitly
resolve conflicts. A dry run only describes the plan. It is optional. Routine
approval (`--yes`) covers unambiguous changes including deletions, never a
conflict choice or new trust. Preview membership decisions too. Distinguish
outbound work from missing direct confirmation. Support explicit sync,
bounded opportunistic propagation after writes, periodic reconciliation
every five minutes with wake catch-up, and explicit freshness before a run.
Offline writes succeed locally and report pending propagation separately.

### What survives

Migrate from Git and non-Git `pa` stores into a separate verified store. Preview
all sources together. Coalesce identical names with identical values, retain
distinct names and surface divergent same-name values with their source
labels. Account for every source entry, preserve exact bytes and leave the
original stores and their Git history intact. Shell interoperability
after migration and importing old Git history are outside the requirement.
Preserve original names during import. Reorganize credentials only after
verifying the migration, in a separate pass using permanent IDs.

Keep ordinary age-readable ciphertext and support recovering an older or
deleted value months later. Avoid complete snapshots on ordinary
writes. An explicit no-history mode retains no automatic old values.
Sync must remember deletions separately from retained values. Keep
explicit disaster recovery and scoped recovery exports. Record durable
evidence where trust or recovery depends on it. Use one small metadata
layout, refuse incompatible writes, and require migration fixtures when a
format actually changes.

### Disaster recovery

A single independently protected archive can recover the entire collection
even after all enrolled machines are lost. Use a separate recovery recipient
or a passphrase supplied through a private channel. Report the coverage and
freshness of the data present at export. An offline peer may have changes
that the exporting machine has never received.

Verify the archive before publishing into an empty target. A replacement
machine gets a fresh identity. Reestablish membership deliberately. A stale
archive cannot grant access to a surviving fleet. Preserve the separate
ability to export and verify only explicitly named infrastructure credentials.

### Delivery

Ship useful, clearly scoped previews. Keep tests that demonstrate consequential
failures, including migration, offline convergence, secret delivery and restore.
Target under 25 seconds for the normal uncached Go test suite on the development
Mac. Measure expensive platform and interruption drills separately.

## Acceptance Contract

Prove that a private input can reach a second machine through a third,
survive a rename, and be used in a multi-credential command without leaking
values in diagnostics. Exercise offline edits, deletions, conflicts and
retries. Verify a failed batch, a stale enrollment, an isolated scoped
restore and recovery after total loss using synthetic data. Keep preview,
real adoption and stable release evidence distinct.

The [previous specification](https://github.com/agensfield/fulla/blob/95737b4827ff60098c51fd35ab8a308b8dac2544/docs/product-spec.md)
preserves the original contract and earlier amendments. Unchanged details
such as attribution, secret I/O, filesystem safety, identity rotation and
machine error semantics carry forward. This revision takes precedence where
they differ. Old implementation checklists do not define the new scope.
