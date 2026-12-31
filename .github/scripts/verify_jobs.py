"""Check the required jobs of a successful main push before release."""
import json
import sys

REQUIRED = {
    "Check scaffold readiness", "Test and coverage", "Browser regression",
    "Smoke ubuntu-latest", "Smoke windows-latest",
    *(f"Build {system}/{arch}" for system in ("linux", "darwin", "windows")
      for arch in ("amd64", "arm64")),
}


def verify(pages, sha):
    jobs = [job for page in pages for job in page["jobs"]]
    if not pages or len(jobs) != pages[0]["total_count"]:
        raise SystemExit("Incomplete CI job list")
    pending = REQUIRED.copy()
    for job in jobs:
        name = job["name"]
        if name not in REQUIRED:
            continue
        if (name not in pending or job["head_sha"] != sha or job["status"] != "completed"
                or job["conclusion"] != "success"):
            raise SystemExit(f"Invalid CI result for {name}")
        pending.remove(name)
    if pending:
        raise SystemExit(f"Missing CI jobs: {', '.join(sorted(pending))}")


if __name__ == "__main__":
    verify(json.load(sys.stdin), sys.argv[1])
