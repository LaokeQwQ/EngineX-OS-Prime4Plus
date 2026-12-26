#!/usr/bin/env python3
"""Every test, script and source file named in the regression checklist exists.

A row of docs/REGRESSION-CHECKLIST.md says how an old bug is kept from coming
back. When the test it names is renamed or removed, the row still reads fine and
the bug is no longer watched. This reads the verification columns of every row
and fails on a name the tree does not define. Prose is ignored; a name that looks
like a test or a source file must be exact.

Looked up: file paths and names (.py .go .c .h .sh .js, probe and shot QML),
`file::Class::method`, `Class.method`, `FooTest` / `FooTests`, `test_x`,
Go `TestX` (a trailing `*` is a prefix, `go test -run X` a pattern) and, for a
package (`pkg/webui::TestX`), that package.

`python3 test_checklist_citations.py [checklist]` prints the dead names.
"""

import ast
import fnmatch
import os
import re
import sys
import unittest

REPO = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
CHECKLIST = os.path.join(REPO, "docs", "REGRESSION-CHECKLIST.md")

FILE_EXT = ("py", "go", "c", "h", "sh", "js", "mjs", "qml")
# QML names without one of these are stock or packed screens, not repo files.
OWN_QML = re.compile(r"(-probe|-shot|_probe|_shot)\.qml$")
# Named in a row but made at build or run time, not tracked.
NOT_TRACKED = {"install.sh", "boot-activate.sh", "engine.sh", "encrypt-fs.sh",
               "launch.sh"}  # launch.sh: a user-installed runtime's own script
# Qt's test module, not ours.
FOREIGN = {"QtTest", "TestEvent"}

PATH_RE = re.compile(
    r"(?<![\w.*{}/-])((?:(?:[\w.*-]|\{[\w.*,-]*\})+/)*(?:[\w.*-]|\{[\w.*,/-]*\})*(?:[\w*]|\{[\w.*,/-]*\})\.(?:%s))(?![\w-]|\.\w)" % "|".join(FILE_EXT))
# A `*` inside or at the end of a name stands for anything.
NAME = r"(?:Test[A-Z0-9_*][\w*]*|test_[\w*]+|[A-Z]\w*Tests?\*?)"
CHAIN_RE = re.compile(
    r"(?<![\w.*/-])(?:(?P<owner>[\w.*{},/-]+?)::)?"
    r"(?P<chain>%s(?:(?:::|\.)%s)*)(?![\w*/{-]|\.(?:%s)\b)" % (NAME, NAME, "|".join(FILE_EXT)))
RUN_RE = re.compile(r"-run[ =]+['\"]?([\w^$|()*.\[\]]+)")


class Tree:
    """The names the tree defines."""

    def __init__(self, root):
        self.files = []
        self.py_classes = {}  # name -> [(path, {methods}, [base names])]
        self.py_defs = {}  # path -> names of classes and functions
        self.go = {}  # directory -> Test/Benchmark/Fuzz names
        self.go_files = {}  # path -> the same
        self.other = {}  # path -> C, shell and JS function names
        for base, dirs, names in os.walk(root):
            dirs[:] = [d for d in dirs if d not in (".git", "node_modules", "__pycache__")]
            for name in names:
                rel = os.path.relpath(os.path.join(base, name), root).replace(os.sep, "/")
                self.files.append(rel)
                self._index(os.path.join(base, name), rel)
        self.basenames = {}
        for rel in self.files:
            self.basenames.setdefault(rel.rsplit("/", 1)[-1], []).append(rel)

    def _index(self, path, rel):
        ext = rel.rsplit(".", 1)[-1]
        if ext not in FILE_EXT:
            return
        with open(path, encoding="utf-8", errors="replace") as handle:
            text = handle.read()
        if ext == "py":
            try:
                module = ast.parse(text)
            except SyntaxError:
                return
            names = self.py_defs.setdefault(rel, set())
            for node in ast.walk(module):
                if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
                    names.add(node.name)
                elif isinstance(node, ast.ClassDef):
                    names.add(node.name)
                    methods = {n.name for n in node.body
                               if isinstance(n, (ast.FunctionDef, ast.AsyncFunctionDef))}
                    bases = [b.id if isinstance(b, ast.Name) else getattr(b, "attr", "")
                             for b in node.bases]
                    self.py_classes.setdefault(node.name, []).append((rel, methods, bases))
        elif ext == "go":
            found = set(re.findall(r"^func (?:\([^)]*\) )?((?:Test|Benchmark|Fuzz)\w*)\s*[(\[]", text, re.M))
            self.go_files[rel] = found
            self.go.setdefault(os.path.dirname(rel), set()).update(found)
        else:
            found = set(re.findall(r"^[ \t]*(?:[A-Za-z_][\w \t\*]*?[ \t\*])?(\w+)[ \t]*\([^;{}]*\)\s*\{", text, re.M))
            found.update(re.findall(r"\bfunction\s+(\w+)", text))
            self.other[rel] = found

    # Lookups.

    def paths(self, cited):
        """Tracked files a cited path or file name stands for."""
        out = []
        for one in braces(cited[2:] if cited.startswith("./") else cited):
            if "/" not in one and "*" not in one:
                out.append(self.basenames.get(one, []))
            else:
                out.append([f for f in self.files
                            if fnmatch.fnmatchcase(f, one) or fnmatch.fnmatchcase(f, "*/" + one)])
        return [f for hits in out for f in hits] if all(out) else []

    def methods(self, cls, seen=()):
        found = set()
        for _, methods, bases in self.py_classes.get(cls, []):
            found |= methods
            for base in bases:
                if base not in seen:
                    found |= self.methods(base, seen + (cls,))
        return found

    def defined(self, name, files=None, directory=None):
        """Whether name is defined: in these files, this Go package, or anywhere."""
        if directory is not None:
            pools = [names for d, names in self.go.items()
                     if d == directory or d.endswith("/" + directory)]
        else:
            pools = []
            for table in (self.py_defs, self.go_files, self.other):
                pools += [table.get(f, ()) for f in files] if files else list(table.values())
        if "*" in name:
            return any(fnmatch.fnmatchcase(n, name) for pool in pools for n in pool)
        if any(name in pool for pool in pools):
            return True
        # A test file cited by its stem, `test_apfs_mount`.
        return not files and directory is None and any(
            f.rsplit("/", 1)[-1].rsplit(".", 1)[0] == name for f in self.files)


def braces(cited):
    match = re.search(r"\{([^{}]*)\}", cited)
    if not match:
        return [cited]
    return [x for part in match.group(1).split(",")
            for x in braces(cited[:match.start()] + part.strip() + cited[match.end():])]


def dead_in_cell(tree, cell):
    """The names cited in one cell that the tree does not have."""
    dead = []
    text = cell.replace("\\|", "|")
    for match in PATH_RE.finditer(text):
        cited = match.group(1)
        base = cited.rsplit("/", 1)[-1]
        if base in NOT_TRACKED or (base.endswith(".qml") and not OWN_QML.search(base)):
            continue
        # A path into a deck's file system or a scratch directory.
        if text[max(0, match.start() - 1):match.start()] == "/":
            continue
        if base.startswith("*."):
            continue
        if not tree.paths(cited):
            dead.append(cited)
    for pattern in RUN_RE.findall(text):
        for part in pattern.strip("'\"").split("|"):
            part = part.strip("^$()")
            if part.startswith("Test") and not any(
                    re.search(part, n) for names in tree.go.values() for n in names):
                dead.append("-run " + part)
    for match in CHAIN_RE.finditer(RUN_RE.sub(" ", text)):
        owner, chain = match.group("owner"), match.group("chain")
        parts = [p for p in re.split(r"::|\.", chain) if p]
        if parts[0] in FOREIGN:
            continue
        files = directory = None
        if owner and (re.fullmatch(NAME, owner) or owner in tree.py_classes):
            parts.insert(0, owner)  # `SomeTest::test_x`, not a package
        elif owner:
            if owner.rsplit(".", 1)[-1] in FILE_EXT:
                files = tree.paths(owner)
                if not files:
                    continue  # the file is already reported
            else:
                directory = owner.rstrip("/")
        cls = None
        for part in parts:
            if cls:
                methods = tree.methods(cls)
                ok = any(fnmatch.fnmatchcase(n, part) for n in methods)
            else:
                ok = tree.defined(part, files=files, directory=directory)
            if not ok:
                dead.append(match.group(0))
                break
            cls = part if part in tree.py_classes else None
    return dead


def rows(path):
    with open(path, encoding="utf-8") as handle:
        for line in handle:
            if re.match(r"\|\s*(\d+|NEW)\s*\|", line):
                cells = re.split(r"(?<!\\)\|", line.rstrip("\n"))
                # "", number, behaviour, issue, then how it is checked.
                yield cells[1].strip(), cells[4:-1]


def dead_citations(path=CHECKLIST, tree=None):
    tree = tree or Tree(REPO)
    out = []
    for number, cells in rows(path):
        for cell in cells:
            for name in dead_in_cell(tree, cell):
                if (number, name) not in out:
                    out.append((number, name))
    return out


class ChecklistCitationTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tree = Tree(REPO)

    def test_every_cited_test_and_file_exists(self):
        dead = dead_citations(tree=self.tree)
        self.assertEqual(dead, [], "rows citing names that do not exist:\n" + "\n".join(
            "  row %s: %s" % item for item in dead))

    def test_the_table_is_read(self):
        found = list(rows(CHECKLIST))
        self.assertGreater(len(found), 700)
        self.assertTrue(all(cells for _, cells in found))

    def test_real_names_pass_and_prose_is_left_alone(self):
        here = "tools/az01-packer/test_checklist_citations.py"
        for cell in (
                "`%s::ChecklistCitationTest::test_the_table_is_read`" % here,
                "`ChecklistCitationTest.test_the_table_is_read` and test_checklist_citations.py",
                "`ChecklistCitationTest::test_the_table_is_read`",
                "`tools/az01-packer/test_checklist_{citations}.py`",
                "`tools/az01-packer/{test_checklist_citations.py,test_az01_packer.py}`",
                "`test_checklist_*.py`, `ChecklistCitationTest::test_the_table_*read`",
                "Test the deck by hand; tests pass; see `/etc/enginex/version.txt`, `Main.qml`, *.py",
        ):
            self.assertEqual(dead_in_cell(self.tree, cell), [], cell)

    def test_invented_names_are_reported(self):
        here = "tools/az01-packer/test_checklist_citations.py"
        for cell, name in (
                ("`tools/az01-packer/test_nothing_here.py`", "tools/az01-packer/test_nothing_here.py"),
                ("`pkg/webui/test_checklist_citations.py`", "pkg/webui/test_checklist_citations.py"),
                ("`NothingAtAllTest`", "NothingAtAllTest"),
                ("`test_the_table_is_reads`", "test_the_table_is_reads"),
                ("`%s::ChecklistCitationTest::test_gone`" % here,
                 "%s::ChecklistCitationTest::test_gone" % here),
                ("`pkg/webui::TestNothingAtAll_1`", "pkg/webui::TestNothingAtAll_1"),
                ("`go test ./pkg/webui -run TestNothingAtAll`", "-run TestNothingAtAll"),
                ("`nothing-at-all-probe.qml`", "nothing-at-all-probe.qml"),
        ):
            self.assertIn(name, dead_in_cell(self.tree, cell), cell)


if __name__ == "__main__":
    if len(sys.argv) > 1 and os.path.isfile(sys.argv[-1]):
        for item in dead_citations(sys.argv[-1]):
            print("row %s: %s" % item)
    else:
        unittest.main()
