#!/usr/bin/env python3
"""Check publishable text without printing private values.

Modes:
    python3 scripts/privacy_check.py                          # working tree files (tracked + untracked non-ignored)
    python3 scripts/privacy_check.py --staged                 # staged blobs in the Git index
    python3 scripts/privacy_check.py --staged --commit-msg F  # staged blobs + commit message file
    python3 scripts/privacy_check.py --range <base>..<head>   # blobs changed from merge-base(base, head) to head + commit messages
"""

import argparse
import ipaddress
import os
from pathlib import Path
import re
import subprocess
import sys


ROOT = Path(__file__).resolve().parent.parent
IPV4 = re.compile(r"(?<![\d.])\d{1,3}(?:\.\d{1,3}){3}(?!\d|\.\d)")
EMAIL = re.compile(r"[A-Za-z0-9._%+-]+@([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,})")
EXAMPLE_DOMAIN = re.compile(r"(?:^|\.)(?:example(?:\.(?:com|net|org))?|test|invalid|localhost)$", re.I)
DOC_NETS = tuple(ipaddress.ip_network(n) for n in (
    "192.0.0.0/24", "192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24",
))
RULES = (
    ("home directory", re.compile(r"/(?:Users|home)/[^/\s\"'<>`]+")),
    ("home directory", re.compile(r"\b[A-Za-z]:[\\/]+Users[\\/]+[^\\/\s\"'<>`]+", re.I)),
    ("intranet URL", re.compile(
        r"\b(?:https?|wss?|ssh)://[^/\s\"'<>]+\.(?:corp|internal|intranet|local)(?=[:/\s\"'<>]|$)", re.I,
    )),
    ("private key", re.compile(r"-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----")),
    ("access token", re.compile(
        r"\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|"
        r"sk-(?:proj-|ant-)?[A-Za-z0-9_-]{20,}|(?:AKIA|ASIA)[A-Z0-9]{16}|"
        r"xox[baprs]-[A-Za-z0-9-]{10,}|ph[xs]_[A-Za-z0-9_-]{20,})\b",
    )),
    ("JWT", re.compile(r"\beyJ[A-Za-z0-9_-]{15,}\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b")),
)
GIT_OID = re.compile(rb"[0-9a-f]{40}|[0-9a-f]{64}")
EMPTY_TREE = {
    40: "4b825dc642cb6eb9a060e54bf8d69288fbee4904",
    64: "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321",
}
CUT_LINE = " ------------------------ >8 ------------------------"


def git(*args, input_bytes=None):
    return subprocess.run(
        ["git", "-C", str(ROOT), *args], input=input_bytes, capture_output=True, check=True,
    ).stdout


def git_file_data(files, prefix):
    """Read Git blobs for files in a single `git cat-file --batch` invocation."""
    if not files:
        return {}
    specs = "".join(f"{prefix}{name}\n" for name in files).encode("utf-8")
    raw = git("cat-file", "--batch", input_bytes=specs)
    out = {}
    pos = 0
    for name in files:
        nl = raw.find(b"\n", pos)
        if nl == -1:
            raise ValueError("truncated git cat-file header")
        header = raw[pos:nl].decode("utf-8", "replace")
        pos = nl + 1
        if header.endswith(" missing"):
            continue
        parts = header.split()
        if len(parts) < 3:
            raise ValueError(f"unexpected git cat-file header: {header}")
        size = int(parts[2])
        end = pos + size
        if end > len(raw):
            raise ValueError("truncated git cat-file body")
        out[name] = raw[pos:end]
        pos = end + 1  # trailing newline after object payload
    return out


def git_config(key):
    result = subprocess.run(
        ["git", "-C", str(ROOT), "config", "--get", key], capture_output=True, text=True,
    )
    if result.returncode == 1:
        return ""
    result.check_returncode()
    return result.stdout.strip()


def comment_string():
    commented = subprocess.run(
        ["git", "-C", str(ROOT), "stripspace", "--comment-lines"],
        input="x\n", capture_output=True, text=True, check=True,
    ).stdout
    comment = commented.rpartition(" x\n")[0]
    if not comment:
        sys.exit("privacy_check: cannot tell git's comment string")
    return comment


def commit_msg_lines(path):
    """Yield (line_number, line) for lines Git will record from a commit message file."""
    edited = os.environ.get("GIT_EDITOR") != ":"
    cleanup = git_config("commit.cleanup") or "default"
    strip = cleanup == "strip" or (cleanup == "default" and edited)
    comment = comment_string()
    text = Path(path).read_text(encoding="utf-8", errors="replace")
    for number, line in enumerate(text.split("\n"), 1):
        if edited and line == comment + CUT_LINE:
            break
        if not (strip and line.startswith(comment)):
            yield number, line


def commit_range(spec):
    """Resolve <base>..<head> to (merge_base_or_empty_tree, head_commit_sha)."""
    base, sep, head = spec.partition("..")
    if not sep or not base or not head or head.startswith("."):
        sys.exit("privacy_check: --range wants <base>..<head>")
    try:
        head_sha = git("rev-parse", "--verify", head + "^{commit}").decode().strip()
        base_sha = git("rev-parse", "--verify", base + "^{commit}").decode().strip()
    except subprocess.CalledProcessError:
        sys.exit(f"privacy_check: --range {spec} does not name two commits; scan did not complete")
    fork = subprocess.run(["git", "-C", str(ROOT), "merge-base", base_sha, head_sha], capture_output=True)
    if fork.returncode == 1 and not fork.stdout:
        return EMPTY_TREE[len(head_sha)], head_sha
    if fork.returncode:
        sys.exit("privacy_check: git merge-base failed; scan did not complete")
    return fork.stdout.decode().strip(), head_sha


def commit_messages(base, head):
    """Return [(commit_sha, message_body), ...] in base..head."""
    commits = head if base in EMPTY_TREE.values() else f"{base}..{head}"
    raw = git("log", "-z", "--no-show-signature", "--format=%H%x00%B", commits)
    if not raw:
        return []
    parts = raw.split(b"\0")
    if len(parts) % 2 != 1 or parts[-1] or not all(GIT_OID.fullmatch(c) for c in parts[0:-1:2]):
        raise ValueError("unexpected git log output")
    return [
        (parts[i].decode(), parts[i + 1].decode("utf-8", "replace"))
        for i in range(0, len(parts) - 1, 2)
    ]


def private_rules():
    config = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home() / ".config")
    words = set()
    for path in (ROOT / ".private-words.txt", config / "lever" / "private-words.txt"):
        if not path.exists():
            continue
        for line in path.read_text(encoding="utf-8").splitlines():
            word = line.strip()
            if word and not word.startswith("#"):
                words.add(word.casefold())
    rules = list(RULES)
    for word in sorted(words):
        pattern = re.escape(word)
        if word.isascii() and word.isalnum() and len(word) < 6:
            pattern = r"(?<![a-z0-9])" + pattern + r"(?![a-z0-9])"
        rules.append(("local private term", re.compile(pattern, re.I)))
    return rules, len(words)


def problems(text, rules):
    kinds = {kind for kind, pattern in rules if pattern.search(text)}
    for match in IPV4.finditer(text):
        try:
            address = ipaddress.ip_address(match.group())
        except ValueError:
            continue
        if (address.is_private and not address.is_loopback and not address.is_unspecified
                and not any(address in network for network in DOC_NETS)):
            kinds.add("private IPv4")
    if any(not EXAMPLE_DOMAIN.search(match[1]) for match in EMAIL.finditer(text)):
        kinds.add("email")
    return sorted(kinds)


def safe_path(name, rules):
    for _, pattern in rules:
        name = pattern.sub("[redacted]", name)
    name = IPV4.sub("[redacted]", EMAIL.sub("[redacted]", name))
    return name.replace("\n", r"\n").replace("\r", r"\r")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--staged", action="store_true", help="scan staged blobs instead of working files")
    mode.add_argument("--range", dest="span", metavar="BASE..HEAD", help="scan files and commit messages in BASE..HEAD")
    parser.add_argument("--commit-msg", metavar="FILE", help="also scan a Git commit message file")
    parser.add_argument("--message", metavar="FILE", help="also scan a plain message file")
    args = parser.parse_args()

    rules, word_count = private_rules()
    span = commit_range(args.span) if args.span else None

    if args.staged:
        names = git("diff", "--cached", "--name-only", "--diff-filter=ACMRT", "-z")
    elif span:
        names = git("diff", "--name-only", "--diff-filter=ACMRT", "-z", span[0], span[1])
    else:
        names = git("ls-files", "--cached", "--others", "--exclude-standard", "-z")

    file_names = [os.fsdecode(raw) for raw in names.split(b"\0") if raw]
    snapshots = {}
    if args.staged:
        snapshots = git_file_data(file_names, ":")
    elif span:
        snapshots = git_file_data(file_names, f"{span[1]}:")

    hits = 0
    scanned = 0

    def report(name, location, text):
        nonlocal hits
        for kind in problems(text, rules):
            print(f"{safe_path(name, rules)}:{location}: {kind}")
            hits += 1

    for name in file_names:
        report(name, "path", name)
        if args.staged or span:
            data = snapshots.get(name)
            if data is None:
                continue
        else:
            path = ROOT / name
            try:
                # Inspect the link target itself, never a file outside the checkout.
                data = os.fsencode(os.readlink(path)) if path.is_symlink() else path.read_bytes()
            except FileNotFoundError:
                continue  # A tracked file deleted from the working tree.
        scanned += 1
        if b"\0" in data[:4096]:
            continue
        for number, line in enumerate(data.decode("utf-8", "replace").splitlines(), 1):
            report(name, number, line)

    if span:
        for commit_sha, body in commit_messages(*span):
            for number, line in enumerate(body.splitlines(), 1):
                report(f"commit {commit_sha[:9]} message", number, line)

    for label, path in (("--commit-msg", args.commit_msg), ("--message", args.message)):
        if path is not None and not Path(path).is_file():
            sys.exit(f"privacy_check: {label} {path} is not a file; scan did not complete.")
    if args.message is not None:
        text = Path(args.message).read_text(encoding="utf-8", errors="replace")
        for number, line in enumerate(text.splitlines(), 1):
            report("commit message", number, line)
    if args.commit_msg is not None:
        for number, line in commit_msg_lines(args.commit_msg):
            report("commit message", number, line)

    if hits:
        print(f"privacy_check: {hits} hit(s); replace private values with placeholders.", file=sys.stderr)
        return 1
    print(f"privacy_check: clean ({scanned} files, {word_count} local private terms)")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (OSError, UnicodeError, ValueError, subprocess.CalledProcessError):
        sys.exit("privacy_check: unable to read files or Git objects; scan did not complete.")
