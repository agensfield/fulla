# ᚠ Fulla

Find a credential, give it to a program and sync it across machines. Fulla
keeps the values out of your agent's conversation. It runs locally on macOS
and Linux. A single SSH connection moves changes in both directions.

**Development build.** Use disposable credentials while evaluating this
rewrite. Keep existing pa stores intact. There is no stable release yet.

**Agents** · Start with `fulla docs agents` or `fulla --skill`. The binary
includes its own workflow guide. It works offline before initialization.

## Try it in a fresh shell

Build with Go 1.26. Run from a checkout with a new private store.

```sh
go build -o dist/fulla .
export PATH="$PWD/dist:$PATH"
export FULLA_DIR="$(cd "$(mktemp -d)" && pwd -P)/vault"

fulla init --yes
fulla add ci/publish --generate --map PUBLISH_TOKEN=value \
  --description 'Publish staging packages' --tag staging
fulla search publish
fulla run -i ci/publish --dry-run
fulla run -i ci/publish -- sh -ec 'test -n "$PUBLISH_TOKEN"'
```

Each machine owns an age identity. Anyone with access to the store directory
and its identity can read the collection. Protect the owning Unix account
and disk. Trust the programs, editors and plugins you select. A child can
print or forward its inputs. Agents sharing the account have equal access.

## Find once, use by ID

```sh
fulla search staging --tag staging --limit 6 --json
fulla info ci/publish
fulla move ci/publish packages/staging
fulla history list packages/staging
```

Search looks through names, fields, descriptions, tags and services. Put only
non-secret usage hints there. Exact names rank first, followed by matching
final path components, prefixes, substrings and other metadata. `data.total`
counts matches before the limit. A name can change. The full ID returned in
`data.entries[].id` survives renames and sync. Use `@` followed by that ID in
automation. An unambiguous prefix of at least eight characters also works.

- `@7km3w2df` follows the current credential.
- `ci/deploy::token` selects one named field.
- `@7km3w2df~REVISION::token` pins one version for this invocation.

Use folders inside `default` for organization. Create another vault only
when its membership or retention should differ. Select it explicitly with
`--vault NAME`. `search --all-vaults` includes each result's vault. Running
in a different working directory never selects another vault.

## Private input and delivery

For a tool such as T3 Code, request private file delivery. Pass the path to
Fulla without opening the file in chat. The caller owns the original file
and its cleanup. Fulla also takes exact bytes from `--stdin` and `--from-fd N`.
Use `add` without a source for the interactive prompt.

```sh
fulla add ci/deploy --field-file user="$USER_FILE" --field-file token="$TOKEN_FILE" \
  --map DEPLOY_USER=user --map DEPLOY_TOKEN=token --service staging
fulla add ci/signing --from-file "$KEY_FILE"
fulla run -i ci/deploy --file SIGNING_KEY=ci/signing -n --json
fulla run -i ci/deploy --file SIGNING_KEY=ci/signing -- ./deploy
fulla run --env USERNAME=ci/deploy::user --input ci/deploy::token \
  --fd 3=ci/signing -- ./worker
```

Repeat `-i` to expand several saved maps. Use `--env NAME=REF` to choose a
single field. `--clean-env` limits inheritance to configured names and
repeated `--inherit NAME` flags. Environment values cannot contain NUL.
Fulla checks all mappings together before starting the child. A preview
shows destinations and revisions without decrypting values. It cannot
verify that the child will run or that payloads are readable.

Environment-only delivery replaces the Fulla process. Files and pipes use a
supervisor. `--file` sets the named variable to a private file path valid for
the child's lifetime. A forced kill or power loss can leave a file behind.
Prefer a descriptor or stdin when available. Avoid passing secret material
in arguments. `show REF` writes **raw bytes**. `show REF... --json` returns
base64 values. Both expose secrets to whoever captures stdout.

## Change several things at once

```sh
fulla add api/a api/b --from-file "$A_FILE" --from-file "$B_FILE"
fulla edit api/a api/b --generate
fulla move api/a apps/a api/b apps/b
fulla remove apps/a apps/b --yes
```

For mixed changes, put a JSON array of argument arrays in `changes.json`.
File paths are relative to the process working directory. The manifest
contains paths and metadata only. Each descriptor can be consumed once.

```json
[
  ["edit", "ci/deploy::token", "--from-file", "./new-token"],
  ["move", "ci/deploy::user", "ci/deploy::account"],
  ["add", "ci/reader", "--field-fd", "key=3", "--map", "READ_KEY=key"],
  ["remove", "ci/retired"]
]
```

```sh
fulla batch changes.json --dry-run --json 3< ./reader-key
fulla batch changes.json --yes --json 3< ./reader-key
```

The rows run in order in one vault. A rejected row publishes nothing.
`edit --field-file FIELD=PATH` adds or changes a field. Renaming a field
updates its maps. Removing one drops its maps. Remove the entry explicitly
to delete the last field. Supplying `--map` on edit replaces the map.

## Share changes

An established member receives subsequent revisions automatically, including
intermediate edits. Sharing older history requires an explicit backfill.
A machine that has yet to learn an introduction treats its offline history
conservatively. See [operations](docs/operations.md) for the precise boundary.

```sh
fulla sync status
fulla sync --dry-run
fulla sync --yes
fulla run --sync --yes -i ci/deploy -- ./deploy
```

## Operate it

- [Connect peers, resolve conflicts, migrate and recover](docs/operations.md)
- [Storage and trust model](docs/revision-design.md) · [Product spec](docs/product-spec.md)
- [Verification](docs/implementation-plan.md) · [Distribution](docs/distribution.md)

`--json` and `--non-interactive` disable Fulla prompts. Provide `--yes` for
routine confirmation. JSON replies use `fulla.cli/v1` with `ok`, `command`
and either `data` plus `warnings` or `error`. Check warnings after local
writes. Exit 1 indicates an operation failed, 2 indicates usage and 3 can
indicate partial application or output failure. Inspect state before retrying
a mutation. Real `run` owns its streams and returns the child's status.

Use `fulla COMMAND --help` for syntax and `fulla completion bash`, `zsh` or
`fish` for shell setup. `NO_COLOR=1` disables terminal color.

## Origins

Fulla is an independent Agensfield descendant of [biox/pa](https://github.com/biox/pa)
and [Arda's safe-sync fork](https://github.com/ardasevinc/pa). Upstream has
not endorsed Fulla. The transfer framing derives from fork commit
`f75734b8775f72d5d2f9630c08c2b48bdb6d8104`. Original notices are preserved.
The combined work is [AGPL-3.0-or-later](LICENSE). The maintained age plugin
client retains its BSD notices in [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES).
