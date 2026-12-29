# How one edit reaches another machine

## One local commit point

A private directory contains `identity` (a native age secret key),
`catalog.age` and one immutable `<object-id>.age` per stored field version.
Each field decrypts independently to the exact bytes originally supplied.
The encrypted JSON catalog contains names, descriptions, tags, mappings,
revision ancestry, local object IDs, routes and signing material. File sizes,
counts and filesystem timestamps remain visible. Treat the whole directory
as sensitive. The unattended machine can decrypt it without a password.

Entry, revision and object IDs are separate random 128-bit values in a
26-character, lowercase base32 encoding. Entry and revision IDs travel.
The receiving machine gives each encrypted field a fresh local object ID.

Changing a single field stages its new ciphertext. Unchanged fields reuse
their existing objects. A rename needs only a new catalog. Readers see one
catalog snapshot. A writer locks the directory briefly, checks the version
it read, syncs new objects, then renames and syncs the encrypted catalog.
Disjoint entry edits can reapply against a newer snapshot. A changed parent
set fails. No lock spans terminal input, a child process or SSH.

An interruption before publication can leave unreferenced ciphertext.
After publication the new catalog is authoritative. A failed final sync or
cleanup is reported as applied. In no-history vaults, superseded field
references are discarded and unshared objects removed after commit.
This cannot erase outside copies or guarantee forensic erasure. A reader
racing removal or rotation may need to reopen the store.

Rotation verifies a new encrypted copy of each retained object. The identity
file temporarily lists both keys. Whichever key opens the published catalog
is active. Under the writer lock, cleanup removes unreferenced object files
and retires the unused key. An interrupted transition can be finalized.

## One history for restore and sync

A revision records its entry ID and parent revision IDs. A head is a revision
with no known child. A deletion is a head without values. Restore makes a
new descendant. Clocks affect display only. Peers union the ancestry,
recompute heads and exchange missing current fields over SSH. A receiver
stores links for unseen older revisions. Each new revision records which members were active at publication. For
superseded revisions, ordinary sync sends values only to that audience.
Signed, authorized identity succession preserves eligibility. A disputed
succession followed by an independent admission begins a fresh boundary.
This also works through relays without relying on device clocks. Earlier
revisions, including version 1 records, require explicit backfill. A
no-history receiver keeps only ancestry for prior revisions. Restore clears
the old audience and uses a fresh vault identity.

Two incomparable heads are a conflict. Resolution names every current head
and selects one of them. The new revision descends from all of them. Different
entries occupying one name keep distinct IDs. No field-level merge or
last-writer-wins rule is applied.

Each peer publishes independently. The responder commits first and sends
an acknowledgement. Losing that reply leaves the initiator uncertain.
Retrying the exchange is safe because revision IDs are stable. A confirmed
busy response gets a bounded fresh attempt. A competing local write can
still require retry. An acknowledgement is evidence about that exchange only.

## Trust

OpenSSH supplies the authenticated transport. Both parties also prove control
of their age and Ed25519 keys against a fresh challenge. A fingerprint binds
both public keys. A joining vault explicitly accepts the existing member's
fingerprint and adopts its vault ID and initial membership. A signed
introduction grants the same rights to the next member. Routes, local
replacement approvals and SSH configuration stay on the local machine.

A retirement records which decisions by the departing identity were known.
Compute membership from verified introductions starting at the founder.
An introduction unknown to a concurrent remover needs an active sponsor.
A disputed successor cannot retire another device. Established members'
removals stand even when simultaneous. Reject a merge that would empty
the group. Rotation signs the successor introduction before retiring the
old identity. A saved route still needs a new pin. Inbound approval of
a changed identity must also be local.

Members are trusted writers and can disclose any value they receive.
Fulla does not promise protection from a malicious member, local account
takeover, rollback of the entire store or a compromised SSH endpoint.

## Recovery and limits

An age-encrypted archive contains a length-prefixed JSON inventory and exact
field blocks in sorted object-ID order. Each length is a four-byte big-endian
integer. Restore authenticates the stream to EOF before publishing a fresh
store. It gives each vault a new group identity. Scoped import creates new
entries in an existing vault.

Fulla caps each field and the plaintext catalog at 64 MiB. Metadata cost grows
with retained revisions. Every command opens the catalog and sync exchanges
ancestry. Large writes, restore and rotation stage ciphertext in memory.
For small vaults this keeps the commit and merge rules short. Measure
long histories before growing the format. Reconsider SQLite if lookup or
publication needs an on-disk index or a transaction log. Reconsider Git
before introducing branches, checkouts, packfiles or a second history
engine. There is no hosted transport in this build.
