"""Real shell pa import and offline recovery drill. Disposable sources only."""

import hashlib
import json
import os
import subprocess
import sys
import tempfile
from pathlib import Path

binary, pa = (str(Path(p).resolve()) for p in sys.argv[1:])
os.umask(0o077)
with tempfile.TemporaryDirectory() as tmp:
    home = Path(tmp).resolve()
    env = {
        "HOME": str(home),
        "PATH": os.environ["PATH"],
        "GIT_CONFIG_NOSYSTEM": "1",
        "GIT_CONFIG_GLOBAL": os.devnull,
        "GIT_AUTHOR_NAME": "Fixture",
        "GIT_AUTHOR_EMAIL": "fixture@localhost",
        "GIT_COMMITTER_NAME": "Fixture",
        "GIT_COMMITTER_EMAIL": "fixture@localhost",
    }

    def cmd(args, data=b"", code=0, **more):
        p = subprocess.run(
            args,
            check=False,
            env=env | more,
            input=data,
            capture_output=True,
            timeout=25,
        )
        assert p.returncode == code, (
            args,
            p.returncode,
            p.stderr[:300],
            p.stdout[:300],
        )
        return p.stdout

    def run(*args, target="vault", **kw):
        return cmd(
            [binary, "--non-interactive", "--store", str(home / target), *args], **kw
        )

    def snap():
        return {
            str(p): hashlib.sha256(p.read_bytes()).digest()
            for source in sources
            for p in source.rglob("*")
            if p.is_file()
        }

    sources = [home / "left", home / "right"]
    inputs = []
    blob = bytes(range(256)) * 1024
    for i, source in enumerate(sources):
        entries = {
            "nested/equal": blob,
            "shared": source.name.encode(),
            source.name: b"",
        }
        for name, value in entries.items():
            cmd(
                ["/bin/sh", pa, "add", "--stdin", name],
                data=value,
                PA_DIR=str(source),
                code=i,
                **({"PA_NOGIT": ""} if i else {}),
            )
        inputs += ["--source", source.name + "=" + str(source)]
    original = snap()
    preview = json.loads(run("migrate", *inputs, "--dry-run", "--json"))
    assert len(preview["data"]["entries"]) == 5 and not (home / "vault").exists()
    applied = json.loads(run("migrate", *inputs, "--yes", "--json"))["data"]
    assert snap() == original
    assert run("show", "nested/equal") == blob and run("show", "right") == b""
    # Independently read one migrated entry with stock age.
    vault = home / "vault"

    def decrypt(name):
        return cmd(["age", "-d", "-i", str(vault / "identity"), str(vault / name)])

    catalog = json.loads(decrypt("catalog.age"))
    records = catalog["Vaults"]["default"]["Revisions"].values()
    obj = next(r["Fields"]["value"] for r in records if r["Name"] == "nested/equal")
    assert decrypt(obj + ".age") == blob
    run("show", "shared", code=1)
    conflicts = [r for r in applied["entries"] if r["conflict"]]
    assert len(conflicts) == 2
    for row in conflicts:
        assert (
            run("show", "shared", "--revision", row["revision"])
            == row["sources"][0].encode()
        )
    run(
        "resolve",
        "shared",
        "--revision",
        conflicts[0]["revision"],
        "--heads",
        ",".join(sorted(row["revision"] for row in conflicts)),
        "-y",
    )
    recovery = home / "key"
    cmd(["age-keygen", "-o", str(recovery)])
    recipient = cmd(["age-keygen", "-y", str(recovery)]).decode().strip()
    current = json.loads(run("identity", "show", "--json"))["data"]
    full = str(home / "full.age")
    run(
        "backup",
        "export",
        "--recipient",
        current["recipient"],
        "--output",
        full,
        code=1,
    )
    assert not Path(full).exists()
    run("backup", "export", "--recipient", recipient, "--output", full)
    run("backup", "verify", full, "--identity", str(recovery), target="absent")
    run("backup", "restore", full, "--identity", str(recovery), "-y", target="restored")
    assert run("show", "nested/equal", target="restored") == blob
    assert (
        current["recipient"]
        != json.loads(run("identity", "show", "--json", target="restored"))["data"][
            "recipient"
        ]
    )
    run(
        "backup",
        "restore",
        full,
        "--identity",
        str(recovery),
        "-y",
        target="restored",
        code=1,
    )
    truncated = home / "bad"
    truncated.write_bytes(Path(full).read_bytes()[:-4])
    run(
        "backup",
        "restore",
        str(truncated),
        "--identity",
        str(recovery),
        "-y",
        target="absent",
        code=1,
    )
    assert not (home / "absent").exists()
    capsule = str(home / "capsule")
    run(
        "transfer",
        "export",
        "nested/equal",
        "--recipient",
        recipient,
        "--output",
        capsule,
    )
    run("transfer", "verify", capsule, "--identity", str(recovery), target="absent")
    run("init", "-y", target="isolated")
    run(
        "transfer",
        "import",
        capsule,
        "--identity",
        str(recovery),
        "-y",
        target="isolated",
    )
    assert run("list", target="isolated") == b"nested/equal\n"
    assert run("show", "nested/equal", target="isolated") == blob
    print(
        "passed: pa reconciliation, exact bytes, resolution, independent restore, truncation, scope"
    )
