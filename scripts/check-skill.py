"""Verify the local m2h Skill before publication."""
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SKILL = ROOT / "skills/m2h"


def check_version(expected):
    log = (ROOT / "CHANGELOG.md").read_text(encoding="utf-8")
    latest = re.search(r"^## \[(\d+\.\d+\.\d+)\] - ", log, re.M)
    if not latest or (expected is not None and expected != latest[1]):
        sys.exit("The latest CHANGELOG release must match the target version.")
    entry = (SKILL / "SKILL.md").read_text(encoding="utf-8")
    header = entry.split("\n---\n", 1)[0]
    if re.findall(r'^  version: "([^"]+)"$', header, re.M) != [latest[1]]:
        sys.exit(f"Set the m2h Skill version to {latest[1]} in SKILL.md.")
    print(f"Skill version {latest[1]}", flush=True)


def check_install(tmp):
    home = tmp / "home"
    project = tmp / "project"
    home.mkdir()
    project.mkdir()
    env = dict(os.environ, HOME=str(home), CODEX_HOME=str(home / ".codex"),
               XDG_CONFIG_HOME=str(home / ".config"), DISABLE_TELEMETRY="1", NO_COLOR="1")
    add = ["npx", "--yes", "skills@1.13.1", "add", str(ROOT), "--no-config"]
    listing = subprocess.run([*add, "--list"], cwd=project, env=env, check=True,
                             text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    print(listing.stdout, flush=True)
    if not re.search(r"^[│\s]*m2h[ \t]*$", listing.stdout, re.M):
        sys.exit("The Skills CLI did not discover m2h.")
    subprocess.run([*add, "--skill", "m2h", "--project", "--copy", "-a", "codex", "-y"],
                   cwd=project, env=env, check=True)
    installed = project / ".agents/skills/m2h"
    for src in SKILL.rglob("*"):
        if src.is_file():
            dest = installed / src.relative_to(SKILL)
            if dest.resolve() != dest or not dest.is_file() or src.read_bytes() != dest.read_bytes():
                sys.exit(f"Missing or modified Skill file: {src.relative_to(SKILL)}")
    print("The installed m2h Skill matches the checkout.")


if __name__ == "__main__":
    if len(sys.argv) > 2:
        sys.exit("Usage: python3 scripts/check-skill.py [X.Y.Z]")
    check_version(sys.argv[1] if len(sys.argv) == 2 else None)
    with tempfile.TemporaryDirectory() as directory:
        check_install(Path(directory).resolve())
