"""Disposable three-host workflow via real OpenSSH and forced Fulla commands."""

import contextlib
import json
import os
import subprocess
import sys
import tempfile
from pathlib import Path

binary, sshd = (str(Path(x).resolve()) for x in sys.argv[1:])
os.umask(0o077)
with tempfile.TemporaryDirectory() as tmp, contextlib.ExitStack() as cleanup:
    root = Path(tmp).resolve()
    env = {"HOME": str(root), "PATH": os.environ["PATH"]}

    def call(host, *args, status=0, data=b""):
        r = subprocess.run(
            [binary, "--store", str(root / host), "--non-interactive", *args],
            env=env,
            capture_output=True,
            timeout=12,
            input=data,
            check=False,
        )
        assert r.returncode == status, (
            host,
            args,
            r.returncode,
            r.stderr[:300],
            r.stdout[:500],
        )
        return r.stdout

    def api(host, *args):
        return json.loads(call(host, *args, "--json"))["data"]

    def close(proc):
        proc.terminate()
        proc.wait(timeout=5)

    def serve(host):
        proc = subprocess.Popen(
            [
                sshd,
                "--dir",
                str(root / (host + "-ssh")),
                "--binary",
                binary,
                "--store",
                str(root / host),
                "--remote-port",
                "0",
            ],
            env=env,
            stdout=subprocess.PIPE,
        )
        cleanup.callback(close, proc)
        assert proc.stdout
        info = json.loads(proc.stdout.readline())
        port = info["address"].split(":")[-1]
        with config.open("a") as f:
            f.write(f"""Host {host}
 HostName 127.0.0.1
 User fulla-fixture
 Port {port}
 IdentitiesOnly yes
 IdentityFile {info["client_key"]}
 UserKnownHostsFile {info["known_hosts"]}
 GlobalKnownHostsFile /dev/null
""")

    fp = {}
    config = root / "config"
    for host in ["a", "b", "c"]:
        call(host, "init", "--yes")
        fp[host] = api(host, "identity", "show")["fingerprint"]
        serve(host)

    def connect(a, b, expected=0):
        call(
            a,
            "peer",
            "add",
            b,
            "--expect-fingerprint",
            fp[b],
            "--ssh-config",
            str(config),
            status=expected,
        )

    def enroll(a, b):
        call(b, "peer", "accept", "--expect-fingerprint", fp[a])
        connect(a, b)

    def sync(a, b):
        return api(a, "sync", b, "-y")["peers"][0]["state"]

    connect("a", "b", 1)
    enroll("a", "b")
    call("a", "add", "service", "--stdin", data=b"original")
    call("a", "edit", "service", "--stdin", data=b"binary\x00\xff")
    assert [
        ch["action"] for ch in api("a", "sync", "b", "-n")["peers"][0]["state"]["push"]
    ] == ["add", "history"]
    call("b", "show", "service", status=1)
    sync("a", "b")
    assert call("b", "show", "service") == b"binary\x00\xff"
    delivery = root / "delivery"
    delivery.write_bytes(os.urandom(23))
    call("a", "add", "deploy", "--from-file", str(delivery))
    token_id = api("a", "info", "deploy")["id"]
    sync("a", "b")
    enroll("b", "c")
    intro = api("a", "sync", "b", "-n")["peers"][0]["state"]["membership"]
    assert intro[0]["direction"] == "pull" and intro[0]["fingerprint"] == fp["c"]
    assert fp["c"] not in api("a", "peer", "list")["members"]
    sync("b", "c")
    assert call("c", "show", "service") == b"binary\x00\xff"
    call("c", "move", "deploy", "ci/deploy")
    call(
        "c",
        "run",
        "--fd",
        "3=@" + token_id,
        "--input",
        "service",
        "--",
        sys.executable,
        "-c",
        r'from pathlib import Path; import os,sys; assert os.read(3,1024)==Path(sys.argv[1]).read_bytes() and sys.stdin.buffer.read()==b"binary\x00\xff"',
        str(delivery),
    )
    original = api("a", "history", "list", "service")["revisions"][-1]["revision"]
    call("c", "show", "service", "--revision", original, status=1)
    sync("a", "b")
    assert fp["c"] in api("a", "peer", "list")["members"]
    call("c", "add", "series", "--stdin", data=b"one")
    call("c", "edit", "series", "--stdin", data=b"two")
    mid = api("c", "info", "series")["revision"]
    call("c", "edit", "series", "--stdin", data=b"three")
    assert api("c", "sync", "status")["unconfirmed_inbound"]
    call("c", "sync", "-y", status=1)
    call("c", "run", "--sync", "-y", "--env", "TOKEN=series", "--", "true", status=1)
    sync("b", "c")
    call("a", "run", "--sync", "-y", "--env", "BAD-DEST=series", "--", "true", status=2)
    call("a", "run", "--sync", "--env", "TOKEN=series", "--", "true", status=1)
    call("a", "show", "series", status=1)
    call(
        "a",
        "run",
        "--sync",
        "-y",
        "--env",
        "TOKEN=series",
        "--",
        "sh",
        "-ec",
        'test "$TOKEN" = three',
    )
    assert call("a", "show", "series", "--revision", mid) == b"two"
    call("c", "show", "service", "--revision", original, status=1)
    connect("a", "c")
    assert api("a", "sync", "c", "--history", "-y")["peers"][0]["state"]["push"]
    assert call("c", "show", "service", "--revision", original) == b"original"
    assert not api("a", "sync", "c", "--history", "-y")["peers"][0]["state"]["push"]
    call("c", "move", "service", "renamed")
    sync("a", "c")
    assert call("a", "show", "renamed") == b"binary\x00\xff"
    call("a", "remove", "renamed", "-y")
    sync("a", "b")
    assert not sync("b", "c")["pull"]
    call("c", "show", "renamed", status=1)
    deletion = api("a", "history", "list", "renamed")["revisions"][0]
    call("a", "history", "restore", "renamed", "--revision", original, "-y")
    late = api("a", "info", "renamed")["id"]
    call("a", "remove", "renamed", "-y")
    sync("a", "b")
    api("a", "sync", "b", "--history", "-y")
    timeline = api("b", "history", "list", "@" + late)["revisions"]
    assert any(
        r["revision"] == deletion["revision"]
        and r["deleted"]
        and r["name"] == "renamed"
        for r in timeline
    )
    call("a", "add", "renamed", "--stdin", data=b"new entry")
    assert not sync("a", "c")["conflicts"]
    assert not api("c", "info", "renamed")["conflict"]
    call("a", "add", "other", "--stdin", data=b"base")
    sync("a", "c")
    call("a", "edit", "other", "--stdin", data=b"new")
    choice = api("a", "info", "other")["revision"]
    call("c", "remove", "other", "-y")
    assert sync("a", "c")["conflicts"]
    call("a", "show", "other", status=1)
    entry = api("a", "history", "list", "other")["revisions"][0]["id"]
    call(
        "a",
        "run",
        "--env",
        "CHOICE=@" + entry + "~" + choice,
        "--",
        "sh",
        "-ec",
        'test "$CHOICE" = new',
    )
    heads = api("c", "history", "list", "other")["revisions"][0]["heads"]
    call(
        "c", "resolve", "other", "--revision", choice, "--heads", choice, "-y", status=1
    )
    call("c", "resolve", "other", "--revision", choice, "--heads", heads, "-y")
    sync("a", "c")
    assert call("a", "show", "other") == b"new"
    assert not sync("a", "c")["push"]
    call("c", "identity", "rotate", "-y")
    assert call("c", "show", "other") == b"new"
    call("a", "sync", "c", "-y", status=1)
    call("c", "peer", "accept", "--expect-fingerprint", fp["a"])
    fp["c"] = api("c", "identity", "show")["fingerprint"]
    call("a", "peer", "rotate", "c", "--expect-fingerprint", fp["c"])
    sync("a", "c")
    # B learns the retirement indirectly. Its old route still needs an explicit repin.
    sync("a", "b")
    connect("c", "b", 1)
    call("b", "peer", "rotate", "c", "--expect-fingerprint", fp["c"])
    sync("b", "c")
    connect("c", "b")
    call("a", "peer", "remove", "c", "-y")
    # Rotate before B learns the removal.
    call("a", "identity", "rotate", "-y")
    fp["a"] = api("a", "identity", "show")["fingerprint"]
    call("b", "peer", "accept", "--expect-fingerprint", fp["a"])
    sync("a", "b")
    assert fp["c"] not in api("b", "peer", "list")["members"]
    call("b", "sync", "c", "-y", status=1)
    # A can dial B. B has no return route to A.
    call("a", "identity", "rotate", "-y")
    fp["a"] = api("a", "identity", "show")["fingerprint"]
    call("a", "sync", "b", "-y", status=1)
    call("b", "peer", "accept", "--expect-fingerprint", fp["a"])
    sync("a", "b")
    call("a", "identity", "rotate", "-y")
    call("b", "identity", "rotate", "-y")
    for host in ["a", "b"]:
        fp[host] = api(host, "identity", "show")["fingerprint"]
    call("b", "peer", "accept", "--expect-fingerprint", fp["a"])
    call("a", "peer", "rotate", "b", "--expect-fingerprint", fp["b"])
    sync("a", "b")
    cfg = root / "on-write.toml"
    cfg.write_text("sync_after_write = true\n")
    call(
        "a", "add", "rejoined", "--config", str(cfg), "--stdin", data=b"after-rotation"
    )
    assert call("b", "show", "rejoined") == b"after-rotation"
    print(
        "passed: enrollment, preview, relay, current-only join, rename, delete, conflict, retry, rotation, removal"
    )
