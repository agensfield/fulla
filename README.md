# Fulla

A local-first secret custodian for humans, agents, and independent machines.

Fulla is under implementation. It is not yet suitable for live credential
cutover. The current prototype uses name-only union sync. It skips shared names and
does not propagate deletions.

One Go binary, exact-byte entries, explicit process injection, mutually pinned
peer synchronization, encrypted history, and separately protected recovery.
See [the product contract](docs/product-spec.md) and
[proposed revision model](docs/revision-design.md) for the redesign.

## Ancestry and license

Fulla is an independent Agensfield descendant of [biox/pa](https://github.com/biox/pa)
and [Arda's safe-sync fork](https://github.com/ardasevinc/pa). It is not endorsed
by upstream. The transfer framing derives from fork commit
`f75734b8775f72d5d2f9630c08c2b48bdb6d8104`; original notices are preserved.
The combined work is licensed AGPL-3.0-or-later, see [LICENSE](LICENSE).
The maintained age plugin client adaptation retains its BSD notices in
[THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES).

Fulla protects stored and transported secrets. Processes running as the owning
Unix user, explicitly selected editors/plugins, and injected child programs
are trusted. It does not isolate agents sharing that account.

## Identity input

New stores use native age identities. Compatible age plugins use explicitly
installed executables. Encrypted OpenSSH Ed25519/RSA identities can be unlocked
through hidden controlling-terminal input; no decrypted identity is written.
`--json`, `--non-interactive`, and remote handlers never prompt and return
`interaction.required` if unlocking is necessary. Legacy encrypted PEM files
without an embedded public key are unsupported.

## Passphrase-protected recovery

`fulla transfer export --manifest names.json --output capsule.age --passphrase`
asks twice for a hidden recovery passphrase through the controlling terminal.
The manifest is a JSON array of exact entry names. `transfer verify capsule.age
--passphrase` verifies independently of a live store; `transfer import capsule.age
--passphrase` imports without replacing existing entries. Full-state backup
export/restore also accepts this protection source.

`--passphrase` is a boolean input selector, never a secret argument. Use
`--passphrase-fd N` for automation; JSON/noninteractive mode refuses terminal
input. Passphrases must contain 20 to 4096 bytes. Store the recovery passphrase
independently of the store being recovered.
