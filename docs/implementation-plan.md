# Verifying the rewrite

Read the [product contract](product-spec.md), [storage model](revision-design.md)
and [operator guide](operations.md). This is a development build. A local
drill, a hosted check and a production rollout answer different questions.

## Fast loop

```sh
go vet ./...
go test -count=1 ./...
go build -o dist/fulla .
```

Keep the uncached suite below 25 seconds on the development Mac. Keep tests
that catch meaningful failures such as a lost concurrent write, partial
batch, invalid membership or unrecoverable key transition.

## Disposable acceptance

```sh
go test -race -count=1 ./...
go build -o dist/sshd ./scripts/acceptance-sshd
python3 scripts/acceptance-fleet.py dist/fulla dist/sshd
python3 scripts/acceptance-pa.py dist/fulla /absolute/path/to/pa
python3 scripts/acceptance-clipboard.py dist/fulla
python3 scripts/acceptance-formula.py
```

Use OpenSSH, stock age, Git and the [pinned shell predecessor](https://github.com/ardasevinc/pa/tree/f75734b8775f72d5d2f9630c08c2b48bdb6d8104).
The fleet drill uses loopback SSH and private forced commands. It exercises
relay, sparse history, conflict resolution, rotation, removal and retry.
The pa drill builds Git and non-Git fixtures, checks source preservation,
reads migrated bytes with stock age and restores full and selected archives.
The clipboard and formula fixtures are separate from a desktop install.

## Before live adoption

- Verify host startup after a reboot with the intended scheduler and SSH
  setup. Repeat private file intake in the chosen agent host. Use synthetic
  data first and verify diagnostics and cleanup.
- Rehearse offline recovery from independently held media. Check all local
  vaults, deleted history, scope and data freshness.
- Measure the cost of edits and discovery as history grows. Repeat an
  independent complexity review before freezing the format.
- Review the security of the peer protocol and the release candidates.
  Perform a separate rollout with an inventory, conflict decisions and a
  rollback path. See [distribution](distribution.md) for packaging checks.
