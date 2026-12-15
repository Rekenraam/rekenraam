#!/usr/bin/env python3
"""Tests for check-migration-history.py on throwaway git repositories (#197).

https://github.com/Rekenraam/rekenraam/issues/197
"""
import importlib.util
from pathlib import Path
import subprocess
import tempfile
import unittest

SPEC = importlib.util.spec_from_file_location(
    "check_migration_history", Path(__file__).with_name("check-migration-history.py"))
history = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(history)

FORWARD = b"-- +goose Up\nALTER TABLE t ADD COLUMN v TEXT;\n"


def baseline(generation, extra=b""):
    return b"-- +goose Up\nPRAGMA user_version = %d;\nCREATE TABLE t (id INTEGER);\n" % generation + extra


class MigrationHistory(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.git("init", "-q")
        self.git("config", "user.email", "test@example.invalid")
        self.git("config", "user.name", "test")
        (self.root / history.MIGRATIONS).mkdir(parents=True)

    def git(self, *args):
        return subprocess.run(("git", *args), cwd=self.root, check=True,
                              capture_output=True).stdout.decode().strip()

    def commit(self, files, frozen="false", remove=()):
        """Write files and the switch, commit, return the commit id."""
        directory = self.root / history.MIGRATIONS
        for name in remove:
            (directory / name).unlink()
        for name, contents in files.items():
            (directory / name).write_bytes(contents)
        switch = b"" if frozen is None else b"const migrationsFrozen = %s\n" % frozen.encode()
        (directory / "freeze_test.go").write_bytes(b"package migrations\n\n" + switch)
        self.git("add", "-A")
        self.git("commit", "-q", "--allow-empty", "-m", "change")
        return self.git("rev-parse", "HEAD")

    def check(self, base, head):
        return history.problems(history.chain(base, self.root), history.chain(head, self.root))

    def start(self, frozen="false"):
        return self.commit({history.BASELINE: baseline(20261122), "0002_forward.sql": FORWARD}, frozen)

    def test_appending_a_migration_passes_in_either_state(self):
        for frozen in ("false", "true"):
            with self.subTest(frozen=frozen):
                base = self.start(frozen)
                head = self.commit({"0003_next.sql": b"-- +goose Up\nCREATE INDEX i ON t (v);\n"}, frozen)
                self.assertEqual(self.check(base, head), [])

    def test_lifted_rewrite_under_the_old_generation_is_refused_even_when_repinned(self):
        # The Codex reproduction on PR 198: an edit plus a re-pin passes freeze_test.go.
        base = self.start()
        head = self.commit({"0002_forward.sql": FORWARD + b"ALTER TABLE t ADD COLUMN w TEXT;\n"})
        self.assertEqual(len(self.check(base, head)), 1)
        self.assertIn("needs a baseline generation higher than 20261122", self.check(base, head)[0])

    def test_lifted_rewrite_or_collapse_under_a_new_generation_passes(self):
        base = self.start()
        rewritten = self.commit({history.BASELINE: baseline(20261216),
                                 "0002_forward.sql": FORWARD + b"-- reworded\n"})
        self.assertEqual(self.check(base, rewritten), [])
        collapsed = self.commit({history.BASELINE: baseline(20261217, FORWARD)},
                                remove=("0002_forward.sql",))
        self.assertEqual(self.check(rewritten, collapsed), [])

    def test_lifted_rewrite_cannot_return_to_an_earlier_generation(self):
        # Codex re-review of PR 198: 20261122 -> 20261215 -> 20261122 would
        # admit a database from the first state under the third's schema.
        first = self.start()
        second = self.commit({history.BASELINE: baseline(20261215)})
        self.assertEqual(self.check(first, second), [])
        back = self.commit({history.BASELINE: baseline(20261122),
                            "0002_forward.sql": FORWARD + b"ALTER TABLE t ADD COLUMN w TEXT;\n"})
        found = self.check(second, back)
        self.assertTrue(found)
        self.assertTrue(all("higher than 20261215" in problem for problem in found), found)
        lower = self.commit({history.BASELINE: baseline(20261201)})
        self.assertTrue(self.check(second, lower), "a never-used but lower generation")

    def test_suggested_generation_is_today_or_the_next_integer(self):
        # Codex P3 on PR 198: a second rewrite on the same day cannot reuse
        # today's date; a suffixed date would outrank every later date.
        today = history.datetime.date(2026, 12, 15)
        self.assertEqual(history.next_generation(20261122, today), 20261215)
        self.assertEqual(history.next_generation(20261215, today), 20261216)
        self.assertEqual(history.next_generation(20261220, today), 20261221)

    def test_lifted_removal_under_the_old_generation_is_refused(self):
        base = self.start()
        head = self.commit({history.BASELINE: baseline(20261122, FORWARD)}, remove=("0002_forward.sql",))
        self.assertTrue(self.check(base, head))

    def test_setting_the_freeze_requires_the_collapsed_chain(self):
        # Codex re-review of PR 198: freezing 0001-0021 as they are would make
        # the planned collapse a refused change to frozen migrations.
        for base_switch in ("false", None):
            with self.subTest(base=base_switch):
                base = self.start(base_switch)
                head = self.commit({}, "true")
                self.assertEqual(self.check(base, head), [
                    "set migrationsFrozen only on a collapsed chain: 0002_forward.sql must "
                    f"be folded into {history.BASELINE} first"])

    def test_refreezing_is_allowed_and_may_carry_the_collapse(self):
        base = self.start()
        head = self.commit({history.BASELINE: baseline(20261216, FORWARD)}, "true", remove=("0002_forward.sql",))
        self.assertEqual(self.check(base, head), [])

    def test_frozen_chain_refuses_any_rewrite_even_under_a_new_generation(self):
        base = self.start("true")
        head = self.commit({history.BASELINE: baseline(20261216),
                            "0002_forward.sql": FORWARD + b"-- reworded\n"}, "true")
        found = self.check(base, head)
        self.assertTrue(any("0002_forward.sql changed" in problem for problem in found))
        self.assertTrue(any("generation stays 20261122" in problem for problem in found))

    def test_frozen_chain_never_lifts_again(self):
        base = self.start("true")
        head = self.commit({}, "false")
        self.assertEqual(self.check(base, head), ["the migration freeze never lifts again once set"])

    def test_base_before_the_switch_is_frozen_but_may_lift(self):
        base = self.start(None)
        self.assertEqual(self.check(base, self.commit({}, "false")), [])
        edited = self.commit({"0002_forward.sql": FORWARD + b"-- edited\n"}, "false")
        self.assertTrue(self.check(base, edited))

    def test_head_must_declare_the_switch(self):
        base = self.start()
        head = self.commit({}, None)
        self.assertEqual(self.check(base, head),
                         [f"{history.FREEZE_TEST} must declare const migrationsFrozen = true or false"])

    def test_repository_chain_is_readable(self):
        frozen, generation, files = history.chain("HEAD", Path(__file__).resolve().parent.parent)
        self.assertIsNotNone(frozen)
        self.assertGreater(generation, 0)
        self.assertIn(history.BASELINE, files)


if __name__ == "__main__":
    unittest.main()
