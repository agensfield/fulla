# Operating Fulla

Upgrade both ends together. This build speaks `fulla/2`. The first successful
write to a version 1 development catalog publishes version 2. Older builds
refuse it. Keep a separate recovery archive before upgrading. Start with disposable stores.
The default path is `$XDG_DATA_HOME/fulla` or `~/.local/share/fulla`.
Override it with `--store DIR`, `FULLA_DIR` or the TOML `store` key, in that
order of precedence. Use absolute, symlink-free paths. On macOS, resolve
temporary directories with `pwd -P`. Keep directories private (0700) and
files private (0600).

## Pair once

Initialize both machines with `fulla init --yes`. Start the joining machine
with an empty vault. For a separate sharing group, first run `vault create NAME`
on both sides and use `--vault NAME` throughout. Existing members have equal
authority. The machine with existing data initiates enrollment.

1. On each host, read `fulla identity show` independently. The first line is
   the age recipient. The second is the Fulla fingerprint. Verify the SSH
   host key separately and provision noninteractive SSH access.
2. On the joining machine, allow the existing member's verified fingerprint.
3. On the existing member, pin the joiner's fingerprint to a local SSH alias.

```sh
# Joiner
fulla peer accept --expect-fingerprint "$EXISTING_FP"

# Existing member
fulla peer add builder --host builder-ssh --expect-fingerprint "$JOINER_FP"
fulla sync builder --dry-run
fulla sync builder --yes
```

SSH runs `fulla --non-interactive remote serve` on the far end. If necessary
give `peer add` absolute `--remote-binary` and `--remote-store` paths and
a local `--ssh-config`. Batch login and strict SSH host verification are
required. A route is local. A vault introduction can travel through any
member. To dial in reverse after enrollment, add the reverse alias using
`peer add` with the independently checked fingerprint. Only one direction
needs to be reachable for a two-way exchange. On macOS, provision
[Local Network access](https://support.apple.com/en-gb/guide/mac-help/mchla4f49138/mac)
for the installed executable if prompted. Exercise the scheduled job while
someone is present before relying on unattended local SSH. Fulla uses the
named routes and does no LAN discovery.

## Keep it current

`fulla sync -n` previews entry changes and signed membership decisions
without committing on either side. A preview compares each peer with the
current local snapshot. An apply pass uses the result from each prior peer.
A later pass can relay changes that arrived after a peer was visited.

`fulla sync -y` exchanges changes including deletions across routed vaults.
A newly enrolled peer gets current values and ancestry. Once an author knows
about that member, its subsequent revisions are eligible for automatic
delivery in both directions, including through relays. An offline author
cannot reliably order its edits against a remote enrollment. It withholds
intermediate versions whose eligibility it cannot establish. The latest
value still travels. `history_withheld` counts older revisions omitted across
the pair. A no-history receiver skips historical payloads.

`fulla sync builder --history --yes` explicitly sends all available earlier
values **to builder** in the default vault. Choose `--vault NAME` for a
different one. This can disclose deleted values. Use only for an intentional
backfill. Normal sync never broadens who can receive that old history.

Reads stay local. `fulla run --sync -y -i ci/deploy -- ./deploy` first applies
ordinary sync changes including deletions in the selected vault. It requires
at least one active outgoing route and successful exchange on all such routes.
The child uses the reopened snapshot. A missing credential or conflicting
mapping can still prevent launch after sync. For one required peer run
`fulla sync builder -y && fulla run -i ci/deploy -- ./deploy`.
`run --dry-run` is local and rejects `--sync`.

`fulla sync status -j` shows `pending` for outgoing routes and
`unconfirmed_inbound` for members with no local route whose latest direct
inventory has not confirmed these changes. They may be current through
a relay. A later inbound visit can confirm the transfer. A shared vault
without any dialer reports `sync.no_route` when synced on its own.
An empty pending list cannot prove fleet-wide freshness.

For opportunistic sync set `sync_after_write = true` at the top level of
`~/.config/fulla/config.toml` (or `$XDG_CONFIG_HOME/fulla/config.toml`).
Override this location with `FULLA_CONFIG` or `--config`. Entry mutations
commit locally first. The opportunistic SSH pass has a shared two-second
budget across routes. Failed propagation returns a warning. Retry sync
instead of repeating an add. Each SSH attempt has an eight-second connect
timeout and a three-minute overall deadline.

For periodic sync use an OS timer per machine. On Linux, for example, place
these files in `~/.config/systemd/user/` and adjust the executable location.
Ensure the service account has noninteractive SSH access after login or boot.

```ini
# fulla-sync.service
[Service]
Type=oneshot
ExecStart=%h/.local/bin/fulla sync --yes --non-interactive --json
```

```ini
# fulla-sync.timer
[Timer]
OnStartupSec=1m
OnCalendar=*:0/5
Persistent=true
AccuracySec=1s

[Install]
WantedBy=timers.target
```

Enable with `systemctl --user daemon-reload` and
`systemctl --user enable --now fulla-sync.timer`. Use a launchd user agent
on macOS with the same argument vector, an absolute executable path,
`RunAtLoad` and a `StartCalendarInterval` array with Minute values 0, 5,
10 through 55. Calendar triggers allow a missed interval to run on wake.
Schedule both sides where routes exist. For an inbound-only machine, set
the timers on its dialers. Service logs may
contain entry names. Test the service environment before relying on it.

## Resolve and recover

Concurrent changes to one entry survive as separate heads, including an
edit versus deletion. Other credentials still work. Inspect `history list`
and choose explicitly. Use `@ENTRY~REVISION::field` for a one-off read.
For a durable choice supply the full comma-separated `heads` string and
the winning `revision` from the JSON history. Stale head sets fail.

```sh
fulla history list ci/deploy --json
fulla resolve ci/deploy --revision "$WINNER" --heads "$HEADS" -y
fulla history restore ci/deploy --revision "$OLDER" -y
```

Restore creates a new revision under the current name. An unavailable
revision has ancestry only. Ask a retaining peer to send history. If two
IDs share a name, use `move @ID new/name` or `remove @ID -y`. When the
same ID also has conflicting heads, use `resolve @ID ... --as new/name`.
If a deleted name was reused, address the older entry by ID.

## Change membership

- `peer list --json` distinguishes membership from saved outgoing routes.
  `peer remove builder -y` retires the member. Sync remaining peers.
  Removing a stale alias cleans up the route. Rotate exposed credentials
  at the issuing service. Copies and offline peers can outlive removal.
- `identity rotate -y` changes this machine's keys in every vault and
  re-encrypts retained values. Verify its new fingerprint separately.
  On a peer dialing the rotated host, use `peer rotate builder
  --expect-fingerprint "$NEW_FP"`. If the rotated machine dials out,
  the receiver runs `peer accept --expect-fingerprint "$NEW_FP"` first.
  If both rotated, do both steps. Approval is local even after a relay.
- If `status` reports interrupted key cleanup, run `identity finalize -y`.
  Fulla retains the key that opens the active catalog and retires
  unreferenced field files. Check `doctor --deep` for the selected vault.
- An offline grant unknown to a concurrent remover needs a fresh sponsor.
  A remaining member can pin the disputed machine with `peer add`. If a
  merge would leave no members, each side retains its local state. Keep
  independent backups and reconcile deliberately before forming a new group.

## Bring over pa stores

Stop writers. Make all source roots available locally, each with
`identities`, `recipients` and `passwords/`. Keep independent copies.
Choose a new destination outside all sources. Do not initialize it first.

```sh
fulla --store "$DEST" migrate --source laptop="$LEFT" --source server="$RIGHT" -n -j
fulla --store "$DEST" migrate --source laptop="$LEFT" --source server="$RIGHT" -y -j
fulla --store "$DEST" doctor --deep
```

Preview decrypts source entries to compare exact bytes. Labels identify
the sources in the report. Save the apply report privately to associate
revision IDs with their origins. Equal names and values coalesce. Different
values under one name become separate heads. Never infer extra fields from
a path. Use IDs from `list -j` for legacy names containing reserved syntax.
Inspect all conflicts before enrolling other machines. Preserve the original
names until migration is verified. Then reorganize by ID, adding fields,
descriptions, tags and mappings in a separate pass. Source Git history
stays with pa. There is no alternating-writer or prototype-store upgrade mode.

## Back up independently

Use a separate age recovery key and keep the private half apart from the
archive and the fleet. The archive covers every local vault and its retained
values at export time. It excludes machine keys, routes and membership.
An offline update may be absent. Check the timestamp and inventory on verify.

```sh
fulla backup export --output fleet.age --recipient "$RECOVERY_RECIPIENT"
fulla backup verify fleet.age --identity "$RECOVERY_KEY_FILE"
fulla --store "$NEW_PATH" backup restore fleet.age --identity "$RECOVERY_KEY_FILE" -y
fulla --store "$NEW_PATH" doctor --deep
```

The restore path must be absent. The replacement has a fresh identity and
independent vaults. To rejoin a surviving group, use a separate fresh empty
store, enroll it and reconcile missing credentials explicitly. A stale
archive cannot reauthorize a removed device.

For a limited recovery kit, export only named current entries. Verify
independently and import into an initialized vault without overwriting names.

```sh
fulla transfer export infra/dns infra/console --recipient "$RECOVERY_RECIPIENT" --output kit.age
fulla transfer verify kit.age --identity "$RECOVERY_KEY_FILE"
fulla --store "$ISOLATED" transfer import kit.age --identity "$RECOVERY_KEY_FILE" -y
```

`--manifest names.json` accepts a JSON list of entry names. For either
archive kind, `--passphrase` selects hidden terminal input and
`--passphrase-fd N` reads exactly 20 to 4096 bytes, including any newline.
Use these in place of recipient or identity flags. Keep the passphrase
separate. Use `--output -` only for a binary stream.
