#!/usr/bin/env python3
"""Compare the migration chain at HEAD with a base commit.

https://github.com/Rekenraam/rekenraam/issues/197

backend/migrations/freeze_test.go pins every migration's checksum, but it can
only compare files with pins from the same commit: an edit that also re-pins
passes it. This check compares commits instead:

- once the base is frozen, no migration it contains may change or disappear,
  the baseline generation stays, and the freeze never lifts again;
- while the base is lifted, changing or removing one of its migrations needs a
  baseline generation (PRAGMA user_version in 0001_initial_schema.sql) higher
  than the base's, because Goose never reruns an applied migration and a
  development database under the old generation, or under any earlier one
  reused, would otherwise keep the old schema unnoticed;
- the freeze is set only on a collapsed chain, 0001_initial_schema.sql alone
  (issue 197, decision 2); migrations appended after it stay frozen.

A base from before the switch existed counts as frozen, except that it may lift.

Usage: check-migration-history.py --base <rev> [--head <rev>]
"""
import argparse
import datetime
import re
import subprocess
import sys

MIGRATIONS = "backend/migrations"
FREEZE_TEST = f"{MIGRATIONS}/freeze_test.go"
BASELINE = "0001_initial_schema.sql"
FROZEN = re.compile(rb"^const migrationsFrozen = (true|false)$", re.M)
GENERATION = re.compile(rb"^PRAGMA user_version = (\d+);", re.M)


def git(*args, cwd=None):
    return subprocess.run(("git", *args), cwd=cwd, check=True, capture_output=True).stdout


def chain(rev, cwd=None):
    """Return (frozen, generation, {name: bytes}) for the chain at rev.

    frozen is None when rev predates the migrationsFrozen switch.
    """
    names = git("ls-tree", "--name-only", f"{rev}:{MIGRATIONS}", cwd=cwd).decode().split()
    files = {name: git("show", f"{rev}:{MIGRATIONS}/{name}", cwd=cwd)
             for name in names if name.endswith(".sql")}
    match = GENERATION.search(files.get(BASELINE, b""))
    if not match:
        raise ValueError(f"{BASELINE} at {rev} must set PRAGMA user_version")
    frozen = None
    if "freeze_test.go" in names:
        switch = FROZEN.search(git("show", f"{rev}:{FREEZE_TEST}", cwd=cwd))
        if switch:
            frozen = switch.group(1) == b"true"
    return frozen, int(match.group(1)), files


def next_generation(current, today=None):
    """Today's date as YYYYMMDD when it exceeds current, else current + 1."""
    today = today or datetime.date.today()
    return max(int(today.strftime("%Y%m%d")), current + 1)


def problems(base, head):
    base_frozen, base_generation, base_files = base
    head_frozen, head_generation, head_files = head
    changed = sorted(name for name, contents in base_files.items()
                     if head_files.get(name) != contents)
    found = []
    if head_frozen is None:
        found.append(f"{FREEZE_TEST} must declare const migrationsFrozen = true or false")
    if base_frozen is not False:
        if base_frozen and head_frozen is False:
            found.append("the migration freeze never lifts again once set")
        found += [f"append-only migrations: {name} changed or disappeared; restore it and "
                  "put the change in the next migration" for name in changed]
        if head_generation != base_generation:
            found.append(f"append-only migrations: the baseline generation stays {base_generation}")
    elif changed and head_generation <= base_generation:
        # Strictly higher, never just different: returning to an earlier
        # generation would admit a database made under it with the new schema.
        suggested = next_generation(base_generation)
        found += [f"rewriting {name} needs a baseline generation higher than {base_generation} "
                  f"(for example {suggested}): change PRAGMA user_version in {BASELINE} and "
                  "db.BaselineIdentity, and mark the commit BREAKING DEV DATABASE" for name in changed]
    if base_frozen is not True and head_frozen is True:
        # Decision 2: the chain collapses before it freezes. Frozen first, the
        # collapse would be a refused change to frozen migrations.
        found += [f"set migrationsFrozen only on a collapsed chain: {name} must be folded "
                  f"into {BASELINE} first" for name in sorted(head_files) if name != BASELINE]
    return found


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("--base", required=True, help="commit to compare with")
    parser.add_argument("--head", default="HEAD", help="commit to check (default HEAD)")
    args = parser.parse_args(argv)
    found = problems(chain(args.base), chain(args.head))
    for problem in found:
        print(f"migration history: {problem}", file=sys.stderr)
    if found:
        return 1
    print(f"migration history: {args.head} keeps the chain rule against {args.base}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
