# Fulla for agents

Use a credential without bringing its value into the conversation.
Start with discovery. Use --json for data and --non-interactive for real
child execution. Commands run locally unless you ask for sync or enable
sync_after_write. A new tool call may use a fresh shell.

## Find → inspect → preview → run

    fulla search deploy --limit 6 --json
    fulla info ci/deploy --json
    fulla run -i ci/deploy --file KEY_PATH=ci/signing -n -j
    fulla run -i ci/deploy --file KEY_PATH=ci/signing --non-interactive -- ./deploy

Search checks metadata only. Try --tag, --service or --all-vaults on a miss.
Keep the vault and full @ID in persistent configuration. Short IDs need at
least eight unique characters. Use folders within default. Create a vault
only for a distinct sharing or retention requirement.

-i expands the entry's saved mappings. Repeat it or choose fields explicitly.
Each destination must be unique. Choose one revision per credential.

    fulla run --env TOKEN=ci/deploy::token --input ci/pass --fd 3=ci/key -- ./job

File variables hold private temporary paths for the child's lifetime.
Prefer stdin or descriptors for binary data. The child owns stdout, stderr
and exit status. Choose programs that keep secrets out of their output.
Avoid show, including show --json. Base64 still exposes the value.

## Supply missing input

Confirm the credential is absent in the intended vault. If T3 is available,
request private file delivery. Pass its path directly and let the provider
or caller clean up the source. Keep values out of argv, chat and metadata.

    fulla add ci/key --from-file "$DELIVERED_PATH" --description "Staging signing key" -j
    fulla edit ci/deploy::token --from-fd 3 -j 3< "$DELIVERED_PATH"

Use --stdin for exact bytes from a pipe. For structured records see
fulla add --help. For mixed changes see fulla batch --help. Reuse neither
stdin nor a descriptor across rows. Review destructive targets before -y.

## Freshness and recovery

    fulla status -j
    fulla sync -n -j
    fulla sync -y -j
    fulla run --sync -y -i ci/deploy --non-interactive -- ./deploy

--sync applies ordinary changes including deletions in the selected vault
before execution. It requires a successful exchange on all active outgoing
routes. For one peer use fulla sync PEER -y first. An inbound-only member
needs another machine to dial it. Local reads remain available offline.
Never use --history for routine sync. It releases retained older values.
Use independently verified fingerprints for membership changes.

Check ok, warnings and error.code. After a local save with pending sync,
retry sync. Never repeat the write blindly. For entry.conflict inspect
fulla history list NAME -j. Pin @ENTRY~REVISION::field for one use.
Resolve only with evidence for a winner and the latest heads string.
For a sync.partial result, retry sync and inspect the new state.
For denied access check the owner, path and permissions. For store.locked
retry later. Never delete lock files or initialize over an existing store.
