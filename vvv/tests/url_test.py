#!/usr/bin/env python3
"""Az Url unit összevetése a Python urljoin-jával a freeTVC-ben."""
import os
import pathlib
import random
import re
import subprocess
import sys
import tempfile
from urllib.parse import urldefrag, urljoin, urlsplit

HERE = pathlib.Path(__file__).resolve().parent
FREETVC = os.environ.get("FREETVC", pathlib.Path.home() / "freeTVC/build/gcc-release/src/freetvc-headless")
BASES = ["http://t8wn.com/@dey/index.8tml", "http://t8wn.com/", "http://t8wn.com", "http://h:8080/a/b/c.8tml?x=1&y=/z", "https://vanenet.hu/a/b/"]
REFS = ["diary.8tml", "/", "/x.8tml", "../x.8tml", "../../../x", "./y", ".", "..", "a/./b/../c", "?q=1", "", "#top", "p.8tml#x", "//other.hu/z",
        "http://t8wn.com/a/../b", "https://a.hu", "HTTP://A.hu/x", "mailto:a@b.hu", "a/b/", "x?y=../z", ".hidden", "..x/y", "/a/..", "/a/.", "/../a", "page:1"]


def expected(base, ref):
    if re.match(r"[A-Za-z]+:", ref) and not re.match(r"(?i)https?:", ref):
        return ref
    out = urldefrag(urljoin(base, ref))[0]
    if ref.startswith("?") or ref in ("",) or ref.startswith("#"):
        return urldefrag(base)[0].split("?")[0] + ref if ref.startswith("?") else base
    parts = urlsplit(out)
    # RFC 3986 5.2.4: a gyökér fölé nem lehet menni (a Python régebben meghagyta a "..".-ot)
    path = re.sub(r"^(/\.\.)+(?=/|$)", "", parts.path) or parts.path
    if re.match(r"(?i)https?:", ref):
        # RFC 3986 5.2.2: a teljes címben is feloldandó; az urljoin ezt kihagyja
        path = urlsplit(urljoin("http://x/", path)).path if path else path
        head = re.match(r"(?i)https?://[^/?]*", ref)[0]
    elif ref.startswith("//"):
        head = parts.scheme + "://" + parts.netloc
    else:
        head = re.match(r"https?://[^/?]*", base)[0]
    return head + path + ("?" + parts.query if parts.query else "")


def main():
    rnd = random.Random(5)
    cases = [(b, r) for b in BASES for r in REFS]
    for _ in range(170):
        ref = rnd.choice(["", "/"]) + "/".join(rnd.choice(["a", "..", ".", "b.8tml", "cc"]) for _ in range(rnd.randint(1, 6))) + rnd.choice(["", "/", "?k=v"])
        cases.append((rnd.choice(BASES), ref))
    sym = {m[2]: int(m[1], 16) for m in re.finditer(r"al\s+\$([0-9a-fA-F]+)\s+\.(\S+)", (HERE / "url_test.sym").read_text())}
    lines = [f"break {sym['ut_next']:04x}", f'autostart "{HERE / "url_test.cas"}"', f"break {sym['ut_mid']:04x}", f"break {sym['ut_done']:04x}"]
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        for i, (b, r) in enumerate(cases):
            for name, s in (("Url_Base", b), ("Url_Ref", r)):
                (tmp / f"{i}{name}").write_bytes(s.encode() + b"\0")
                lines.append(f'bload "{tmp / f"{i}{name}"}" {sym[name]:04x}')
            lines += ["x", f'bsave "{tmp / f"{i}.a"}" 0000 7fff', "x", f'bsave "{tmp / f"{i}.b"}" 0000 7fff', "x"]
        (tmp / "m").write_text("\n".join(lines + ["quit"]) + "\n")
        log = subprocess.run([FREETVC, "--preset", "64k-1.2", "--frames", "4000", "--moncommands", tmp / "m"], capture_output=True, text=True, timeout=55)
        bad = 0
        get = lambda blob, name: blob[sym[name]:blob.index(0, sym[name])].decode("latin-1")
        for i, (b, r) in enumerate(cases):
            a, z = (tmp / f"{i}.a").read_bytes(), (tmp / f"{i}.b").read_bytes()
            want = expected(b, r)
            web = int(bool(re.match(r"(?i)https?://.", want)))
            head = re.match(r"(?i)https?://[^/?]*", want)
            checks = [("Resolve", get(a, "Url_Res"), want), ("IsWeb", a[sym["web"]], web)]
            if web:
                path, q = (want[head.end():].split("?") + [None])[:2] if "?" in want else (want[head.end():], None)
                path = path or "/"
                checks.append(("Request", get(a, "request"), head[0] + path + ("index.8tml" if path.endswith("/") else "") + ("" if q is None else "?" + q)))
                checks.append(("SiteSheet", get(a, "site"), head[0] + "/site.8ss"))
            typed = r.split("#")[0]
            checks.append(("FromTyped", get(z, "Url_Res"), typed if re.match(r"[A-Za-z]+:/", typed) else "http://" + typed))
            for name, got, ok in checks:
                if got != ok:
                    bad += 1
                    if bad < 15:
                        print(f"{name}: {b!r} + {r!r}\n  kell:   {ok!r}\n  kapott: {got!r}")
    print(f"{len(cases)} címpár, {bad} eltérés")
    return bad != 0


if __name__ == "__main__":
    sys.exit(main())
