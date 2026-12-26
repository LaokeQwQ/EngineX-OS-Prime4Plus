#!/usr/bin/env python3
"""A check in a shell script must be able to fail.

"set -e" does not stop a script at "! command": the shell never exits for a command whose status is inverted. A line such
as ! grep -q ERROR "$log" is a check only where its status is used, at the end of a script or a function. Anywhere else it
lets everything pass; two lines of the bootstrap test that every release runs were like that.
Write: if grep ERROR "$log" >&2; then exit 1; fi
"""
import re
import subprocess
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
GOES_ON = ("\\", "|", "&&")   # "|" stands for "||" as well


def idle_checks(text):
    """Line numbers of the statements that begin with "!" and whose status nothing uses."""
    lines, found, n = text.split("\n"), [], 0
    while n < len(lines):
        start, statement = n, lines[n].strip()
        n += 1
        if not statement.startswith("! "):
            continue
        while statement.endswith(GOES_ON) and n < len(lines):
            statement = statement.rstrip("\\") + " " + lines[n].strip()
            n += 1
        if "||" in statement or "&&" in statement:
            continue
        after = next((s for s in map(str.strip, lines[n:]) if s and not s.startswith("#")), "exit")
        if not after.startswith(("exit", "return", ")", "}", '"', "'")):
            found.append(start + 1)
    return found


class ShellChecksTest(unittest.TestCase):
    def test_what_is_found(self):
        self.assertEqual(idle_checks("set -e\n! grep -q x f\necho ok\n"), [2])
        self.assertEqual(idle_checks("set -e\n! find d \\\n  | grep -q .\n# why\necho ok\n"), [2])
        self.assertEqual(idle_checks("f() {\n    ! grep x f |\n        grep -q y\n    echo ok\n}\n"), [2])
        for fine in ("! grep -q x f || exit 1\necho ok\n", "! grep -q x f\nexit\n", "f() {\n! grep -q x f\n}\n",
                     "echo ok\n! grep -q x f\n", "! grep -q x f ||\n    exit 1\necho ok\n", "! grep -q x f && break\necho ok\n",
                     "if grep x f; then exit 1; fi\necho ok\n"):
            self.assertEqual(idle_checks("set -e\n" + fine), [], fine)

    def test_no_check_is_idle(self):
        names = subprocess.run(["git", "ls-files", "*.sh"], cwd=REPO, text=True, stdout=subprocess.PIPE, check=True).stdout.split()
        found = []
        for name in names:
            text = (REPO / name).read_text(errors="replace")
            if re.search(r"^\s*set -[a-z]*e", text, re.M):
                found += [f"{name}:{n}" for n in idle_checks(text)]
        self.assertGreater(len(names), 100)
        self.assertEqual(found, [], "these lines cannot fail, whatever they find")


if __name__ == "__main__":
    unittest.main()
