#!/usr/bin/env python3
"""Write packaging/flatpak/{go,cargo}-sources.json, the pinned downloads for the offline build.

Run after changing core/go.sum or native/kymessages-crypto/Cargo.lock; --check only compares.
Needs go, and the network for Go's .info files.
"""
import hashlib, json, subprocess, sys, tomllib, urllib.request
from pathlib import Path

root = Path(__file__).resolve().parent.parent


def go():
    raw = subprocess.check_output(["go", "mod", "download", "-json"], cwd=root / "core", text=True)
    decode, modules = json.JSONDecoder(), []
    while raw := raw.lstrip():
        module, end = decode.raw_decode(raw)
        modules.append(module)
        raw = raw[end:]
    for m in sorted(modules, key=lambda m: m["Path"]):
        name = "".join("!" + c.lower() if c.isupper() else c for c in m["Path"])
        for suffix, field in (("info", "Info"), ("mod", "GoMod"), ("zip", "Zip")):
            url = f"https://proxy.golang.org/{name}/@v/{m['Version']}.{suffix}"
            # The cached .info may carry extra fields: hash what the proxy serves.
            data = urllib.request.urlopen(url, timeout=30).read() if suffix == "info" else Path(m[field]).read_bytes()
            yield {"type": "file", "url": url, "sha256": hashlib.sha256(data).hexdigest(),
                   "dest": f".go-mod/cache/download/{name}/@v", "dest-filename": f"{m['Version']}.{suffix}"}


def cargo():
    lock = tomllib.loads((root / "native/kymessages-crypto/Cargo.lock").read_text())
    for p in lock["package"]:
        if "source" not in p:
            continue
        assert p["source"].startswith("registry+"), p
        dest = f".cargo-home/vendor/{p['name']}-{p['version']}"
        yield {"type": "archive", "archive-type": "tar-gzip", "sha256": p["checksum"], "dest": dest,
               "url": f"https://static.crates.io/crates/{p['name']}/{p['name']}-{p['version']}.crate"}
        yield {"type": "inline", "dest": dest, "dest-filename": ".cargo-checksum.json",
               "contents": json.dumps({"package": p["checksum"], "files": {}})}
    yield {"type": "inline", "dest": ".cargo-home", "dest-filename": "config.toml", "contents":
           '[source.crates-io]\nreplace-with = "vendored"\n[source.vendored]\ndirectory = ".cargo-home/vendor"\n'}


stale = False
for name, sources in (("go", go()), ("cargo", cargo())):
    path = root / f"packaging/flatpak/{name}-sources.json"
    text = json.dumps(list(sources), indent=1) + "\n"
    if "--check" not in sys.argv:
        path.write_text(text)
    elif not path.exists() or path.read_text() != text:
        print(f"{path.relative_to(root)} is out of date: run scripts/flatpak-sources.py", file=sys.stderr)
        stale = True
sys.exit(stale)
