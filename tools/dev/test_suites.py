#!/usr/bin/env python3
"""The one-command test run (tools/dev/suites.py): nothing is left out, and its table tells the truth.

The end-to-end cases build a small repository and use this machine as two "hosts" through a stand-in for sshctl.
"""
import contextlib
import io
import json
import os
from pathlib import Path
import random
import re
import shutil
import subprocess
import sys
import tempfile
import textwrap
import threading
import time
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import suites  # noqa: E402

REPO = Path(__file__).resolve().parents[2]


class CoverageTest(unittest.TestCase):
    """Every test file of the repository is in the run or is named, with a reason, as not being in it."""

    @classmethod
    def setUpClass(cls):
        cls.files = suites.test_files(REPO)
        cls.units = suites.catalog(REPO)

    def test_every_test_file_is_run_or_named(self):
        run = {u["file"] for u in self.units if "file" in u}
        commands = "\n".join(u["command"] for u in self.units if "command" in u)
        packages = {p for u in self.units for p in u.get("pkgs", [u.get("pkg")]) if p}
        harness = "tools/ui-mod/colorfx/"
        left = []
        for f in self.files:
            name = os.path.basename(f)
            if name.endswith("_test.go"):
                if "/testdata/" not in f and os.path.dirname(f) not in packages:
                    left.append(f)
            elif re.fullmatch(r"test_\w+\.(py|sh|js|cjs|c)", name):
                # run_tests.sh and run_harness_tests.sh take every test_* file of their directories.
                if f not in run and f not in commands and f not in suites.NOT_RUN and f not in suites.RUN_BY \
                        and not f.startswith(harness):
                    left.append(f)
        self.assertEqual(left, [], "add these to tools/dev/c-tests.txt, or to NOT_RUN in suites.py with the reason")
        for script in ("run_tests.sh", "harness/run_harness_tests.sh"):
            self.assertIn(harness + script, commands)

    def test_the_tests_without_race_detection_exist_and_run_once(self):
        for pkg, names in suites.NO_RACE.items():
            text = "".join(p.read_text() for p in (REPO / pkg).glob("*_test.go"))
            for name in names:
                self.assertIn(f"func {name}(", text)
                runs = [u["id"] for u in self.units if u.get("pkg") == pkg and u["select"][0] == "-test.run"
                        and name in u["select"][1][2:-2].split("|")]
                self.assertEqual(runs, [f"go:{pkg}#norace"], name)

    def test_the_lists_name_files_that_exist(self):
        for f in [*suites.NOT_RUN, *suites.RUN_BY, *suites.RUN_BY.values(), *suites.PY_SCRIPTS]:
            self.assertTrue((REPO / f).is_file(), f)
        for t in suites.c_tests(REPO):
            for f in re.findall(r"\btools/[\w./-]+\.(?:c|sh)\b", t["command"]):
                self.assertTrue((REPO / f).is_file(), f"{t['name']}: {f}")

    def test_both_abis_are_built(self):
        tests = {t["name"]: t for t in suites.c_tests(REPO)}
        self.assertLess(100, len(tests))
        for name in ("hook", "rt-callback", "rt-budget", "color-fx-hook", "live-hook"):
            self.assertIn(name + "-armhf", tests)
            self.assertTrue(name in tests or name + "-arm64" in tests, name)
        for name, t in tests.items():
            self.assertEqual("-armhf" in name or name == "stems-encode", "arm32" in t["needs"], name)
            if "$A32" in t["command"]:
                self.assertIn("arm32", t["needs"], name)

    def test_the_parts_of_a_long_suite_cover_it(self):
        parts = {}
        for u in self.units:
            if u["kind"] in ("gobin", "py") and "#" in u["id"]:
                parts.setdefault(u["id"].split("#")[0], []).append(u)
        for name, group in parts.items():
            if group[0]["kind"] == "gobin":
                rest = [u for u in group if u["select"][0] == "-test.skip"]
                asked = sorted(n for u in group if u["select"][0] == "-test.run"
                               for n in u["select"][1][2:-2].split("|"))
                skipped = sorted(n for u in rest for n in u["select"][1][2:-2].split("|") if n)
            else:
                rest = [u for u in group if u["skip"] is not None]
                asked = sorted(n for u in group if u["classes"] is not None for n in u["classes"])
                skipped = sorted(n for u in rest for n in u["skip"])
            self.assertEqual(len(rest), 1, name)
            self.assertEqual(asked, skipped, name)   # the last part leaves out exactly what the others run
            self.assertEqual(len(asked), len(set(asked)), name)

    def test_a_unit_can_be_asked_for_alone(self):
        """The ARM check leaves c:rt-callback-armhf out on a machine that only emulates 32-bit programs, and c:rt-callback brought it back: it ran
        into its limit of 15 minutes there, and the job into its 40."""
        units = [dict(id="c:rt-callback"), dict(id="c:rt-callback-armhf"), dict(id="go:pkg/x")]
        self.assertEqual([u["id"] for u in suites.choose(units, mock.Mock(only="=c:rt-callback"))], ["c:rt-callback"])
        self.assertEqual([u["id"] for u in suites.choose(units, mock.Mock(only="c:rt-callback"))], ["c:rt-callback", "c:rt-callback-armhf"])
        workflow = (REPO / ".github/workflows/tests-arm.yml").read_text(encoding="utf-8")
        self.assertIn('{print "=" $2}', workflow)

    def test_a_choice_that_names_nothing_is_no_result_here_either(self):
        """--local said "0 units ... nothing new failed" with exit code 0, which read like a pass: the names had been given without their kind."""
        r = subprocess.run([sys.executable, str(REPO / "tools/dev/suites.py"), "--local", "--no-queue", "--no-base", "--only", "az04-hook"],
                           capture_output=True, text=True, timeout=110)
        self.assertEqual(r.returncode, 2, r.stdout + r.stderr)
        self.assertIn("nothing is called az04-hook", r.stderr)

    def test_a_short_go_package_can_be_asked_for_by_name(self):
        chosen = suites.choose(self.units, mock.Mock(only="go:internal/redirect,sh:tests/test_rkb_switch"))
        self.assertEqual([(u["id"].split("#")[0], u.get("only")) for u in chosen],
                         [("go:small", ["internal/redirect"]), ("sh:tests/test_rkb_switch.sh", None)])

    def test_every_host_cuts_the_work_the_same_way(self):
        self.assertEqual([u["id"] for u in self.units], [u["id"] for u in suites.catalog(REPO)])
        self.assertEqual(len({u["id"] for u in self.units}), len(self.units))


class ShardTest(unittest.TestCase):
    def test_long_tests_are_spread(self):
        times = {f"T{i}": 10 for i in range(12)}
        cut = suites.shards(times, sorted(times), size=40)
        self.assertEqual([len(g) for _, g in cut], [4, 4, 4])
        self.assertEqual(sorted(n for _, g in cut for n in g), sorted(times))

    def test_one_short_test_is_one_part(self):
        self.assertEqual(suites.shards({}, ["T"]), [(0.0, ["T"])])


SSHCTL = r"""#!/bin/sh
# sshctl run HOST --no-stdin --timeout N --argv CMD... | sshctl put HOST LOCAL REMOTE, all on this machine
echo "$1 $2" >> "$FAKE_LOG"
if [ "$1" = put ]; then mkdir -p "$(dirname "$ROOT_OF/$2$4")"; cp "$3" "$ROOT_OF/$2$4"; exit; fi
host=$2; shift 6
if [ -e "$ROOT_OF/$host.drop" ]; then rm "$ROOT_OF/$host.drop"; echo connection lost >&2; exit 255; fi
[ ! -e "$ROOT_OF/$host.dead" ] || exit 255
n=$#; while [ $n -gt 0 ]; do a=$1; shift; case $a in /work/*) a="$ROOT_OF/$host$a";; esac; set -- "$@" "$a"; n=$((n-1)); done
exec "$@"
"""


@unittest.skipUnless(sys.platform == "linux", "the worker runs on Linux")
@unittest.skipUnless(shutil.which("git"), "git required")
class EndToEndTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="su", dir="/tmp"))
        self.addCleanup(shutil.rmtree, self.tmp, ignore_errors=True)
        self.repo, self.hosts = self.tmp / "repo", self.tmp / "hosts"
        self.repo.mkdir()
        self.hosts.mkdir()
        self.git("init", "-q", "-b", "main")
        self.write("tools/dev/suite-times.json", "{}")
        self.write("tools/dev/c-tests.txt", "")
        self.write("tools/x/test_good.py", """
            import unittest
            class Good(unittest.TestCase):
                def test_one(self):
                    import os, stat, tempfile
                    self.assertEqual(stat.S_IMODE(os.stat(tempfile.gettempdir()).st_mode), 0o1777)
                def test_needs_the_lab(self): self.skipTest("needs the lab")
        """)
        self.write("tools/x/test_mixed.py", """
            import unittest
            class Mixed(unittest.TestCase):
                def test_was_broken(self): self.fail("old trouble")
                def test_breaks_now(self): pass
        """)
        self.write("tests/test_shell.sh", "true\n")
        self.commit("base")
        self.git("update-ref", "refs/remotes/origin/main", "HEAD")
        self.git("remote", "add", "origin", str(self.repo))
        fake = self.tmp / "sshctl"
        fake.write_text(SSHCTL)
        fake.chmod(0o755)
        self.env = dict(os.environ, SSHCTL=str(fake), ENGINEX_TEST_HOSTS="one two", ENGINEX_TEST_DIR="/work",
                        ROOT_OF=str(self.hosts), FAKE_LOG=str(self.tmp / "calls"), HOME=str(self.tmp),
                        ENGINEX_TEST_REMOTE=str(self.repo), ENGINEX_TEST_PAUSE="0.1", PATH=self.path_without_queue())

    def path_without_queue(self):
        return os.pathsep.join(p for p in os.environ["PATH"].split(os.pathsep) if not os.path.exists(p + "/enginex-run"))

    def git(self, *args):
        subprocess.run(["git", "-c", "user.name=t", "-c", "user.email=t@localhost", *args], cwd=self.repo, check=True,
                       stdout=subprocess.DEVNULL)

    def write(self, name, text):
        path = self.repo / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(textwrap.dedent(text).lstrip())

    def commit(self, text):
        self.git("add", "-A")
        self.git("commit", "-q", "-m", text)

    def run_suites(self, *args):
        p = subprocess.run([sys.executable, str(REPO / "tools/dev/suites.py"), "--only", "py,sh", "--jobs", "2",
                            "--details", str(self.tmp / "details"), *args], cwd=self.repo, env=self.env, text=True,
                           stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=110)
        return p.returncode, p.stdout

    def rows(self, out):
        cells = [re.split(r" {2,}", line) for line in out.split("\n") if re.match(r"(NEW|old|load\?) ", line)]
        return {c[2]: (c[0], c[3], c[4]) for c in cells}

    def test_new_old_and_flaky_failures_are_told_apart(self):
        self.write("tools/x/test_mixed.py", f"""
            import os, unittest
            class Mixed(unittest.TestCase):
                def test_was_broken(self): self.fail("old trouble")
                def test_breaks_now(self): self.fail("new trouble")
                def test_only_under_load(self):
                    flag = {str(self.tmp / 'flag')!r}
                    if not os.path.exists(flag):
                        open(flag, "w").close()
                        self.fail("too slow")
        """)
        self.write("tests/test_shell.sh", "echo no such luck; exit 3\n")
        self.commit("change")
        (self.hosts / "one.drop").touch()   # one lost connection is not the end of a host
        code, out = self.run_suites()
        rows = self.rows(out)
        self.assertEqual(code, 1, out)
        self.assertEqual(rows, {
            "Mixed.test_was_broken": ("old", "fail", "fail"),
            "Mixed.test_breaks_now": ("NEW", "fail", "pass"),
            "Mixed.test_only_under_load": ("load?", "pass", "no such test"),
            "(exit 3)": ("NEW", "fail", "pass"),
        }, out)
        self.assertIn("needs the lab", out)
        self.assertIn("RESULT: 3 failed that the base does not have", out)
        self.assertIn("new trouble", (self.tmp / "details").read_text())
        self.assertIn("no such luck", (self.tmp / "details").read_text())

    def test_green_run_and_nothing_left_behind(self):
        self.write("tools/x/test_mixed.py", "import unittest\nclass Mixed(unittest.TestCase):\n    def test_a(self): pass\n")
        self.commit("change")
        code, out = self.run_suites()
        self.assertEqual(code, 0, out)
        self.assertIn("3 units, 3 tests passed, 1 skipped, 0 failed", out)
        self.assertEqual(list(self.hosts.glob("*/work/runs/*")), [])
        self.assertEqual(subprocess.run(["git", "for-each-ref", "refs/suites"], cwd=self.repo, text=True,
                                        stdout=subprocess.PIPE).stdout, "")

    def test_a_host_that_cannot_be_reached_leaves_its_work_to_the_other(self):
        (self.hosts / "two.dead").touch()
        code, out = self.run_suites("--no-base")
        self.assertIn("two is gone", out)
        self.assertIn("3 units", out)
        self.assertEqual(set(self.rows(out)), {"Mixed.test_was_broken"}, out)
        self.assertEqual(code, 1)

    def test_a_big_upload_goes_in_parts_and_a_broken_one_goes_on(self):
        # A line that carries 40 000 bytes at a time and drops every third upload; the commits here are bigger than that.
        self.write("big.bin", "".join(random.Random(1).choices("0123456789abcdef", k=400000)))
        self.commit("big")
        fake = self.tmp / "sshctl"
        fake.write_text(SSHCTL.replace('if [ "$1" = put ]; then', '''if [ "$1" = put ]; then
  size=$(wc -c < "$3")
  case $4 in *bundle*) n=$(( $(cat "$FAKE_LOG.puts" 2>/dev/null || echo 0) + 1 )); echo $n > "$FAKE_LOG.puts"
    echo "$2 $4 $size" >> "$FAKE_LOG.sizes"; [ "$size" -le 40000 ] || exit 255; [ $((n % 3)) != 0 ] || exit 255;; esac
 ''', 1))
        self.env["ENGINEX_TEST_PART"] = "40000"
        code, out = self.run_suites("--no-base")
        self.assertEqual(code, 1, out)
        self.assertIn("3 units", out)
        self.assertNotIn("is gone", out)
        sent = [line.split() for line in Path(self.env["FAKE_LOG"] + ".sizes").read_text().splitlines()]
        self.assertGreater(len({name for host, name, size in sent if host == "one"}), 3)
        self.assertEqual(list(self.hosts.glob("*/work/runs/*")), [])

    def test_a_name_that_matches_nothing_is_said_at_once(self):
        code, out = self.run_suites("--only", "pkg/bridge")
        self.assertEqual(code, 2, out)
        self.assertIn("nothing is called pkg/bridge", out)

    def processes(self):
        """Command lines of everything that belongs to this test's directory."""
        found = []
        for path in Path("/proc").glob("[0-9]*/cmdline"):
            try:
                line = path.read_bytes().replace(b"\0", b" ").decode(errors="replace")
            except OSError:
                continue
            if str(self.tmp) in line and int(path.parent.name) != os.getpid():
                found.append(line)
        return found

    def wait_for(self, what, message):
        until = time.time() + 30
        while not what():
            self.assertLess(time.time(), until, message)
            time.sleep(0.05)

    def start_suites(self, *args):
        out = open(self.tmp / "out", "w")
        self.addCleanup(out.close)
        p = subprocess.Popen([sys.executable, str(REPO / "tools/dev/suites.py"), "--only", "py,sh", "--jobs", "1",
                              "--details", str(self.tmp / "details"), *args], cwd=self.repo, env=self.env,
                             stdout=out, stderr=out)
        self.addCleanup(lambda: p.poll() is None and p.kill())
        return p

    def test_a_worker_still_waiting_for_a_slot_ends_with_the_run(self):
        # The host's queue tool never lets host "two" in; host "one" does all the work.
        queue = self.tmp / "queue"
        queue.mkdir()
        (queue / "enginex-run").write_text(
            '#!/bin/sh\nshift 2\ncase "$*" in */hosts/two/*) while :; do sleep 5; done;; esac\nexec "$@"\n')
        (queue / "enginex-run").chmod(0o755)
        self.env["PATH"] = f"{queue}:{self.env['PATH']}"
        code, out = self.run_suites("--no-base")
        self.assertIn("3 units", out)
        self.assertEqual(code, 1, out)
        self.assertEqual(self.processes(), [], out)
        self.assertEqual(list(self.hosts.glob("*/work/runs/*")), [])
        self.assertIn("two: 0 units", out)
        # Asked to, the run does not wait for the queue.
        (queue / "enginex-run").write_text('#!/bin/sh\necho used >> "$FAKE_LOG.queue"\nexit 1\n')
        code, out = self.run_suites("--no-base", "--no-queue")
        self.assertIn("3 units", out)
        self.assertFalse(os.path.exists(self.env["FAKE_LOG"] + ".queue"))

    def test_interrupting_a_run_ends_it_on_the_hosts(self):
        started = self.tmp / "started"
        self.write("tests/test_shell.sh", f"echo x >> {started}\nsleep 300 # {self.tmp}\n")
        self.commit("change")
        p = self.start_suites("--only", "sh")
        self.wait_for(started.exists, "the test never started")
        p.terminate()
        self.assertEqual(p.wait(60), 2)
        self.assertEqual(self.processes(), [])
        self.assertEqual(list(self.hosts.glob("*/work/runs/*")), [])

    def test_interrupting_a_local_run_starts_nothing_more(self):
        started = self.tmp / "started"
        for n in range(4):
            self.write(f"tests/test_shell{n}.sh", f'echo "$TMPDIR" >> {started}\nsleep 300 # {self.tmp}\n')
        p = self.start_suites("--local", "--only", "sh:tests/test_shell")
        self.wait_for(started.exists, "the test never started")
        p.terminate()
        self.assertEqual(p.wait(60), 2)
        self.assertEqual(self.processes(), [])
        ran = started.read_text().split()
        self.assertEqual(len(ran), 1, "units started after the interrupt")
        self.assertFalse(os.path.exists(ran[0]), "a temporary directory is left")

    def test_local_run_of_the_tree_as_it_is(self):
        self.write("tests/test_shell.sh", "exit 1\n")   # not committed
        code, out = self.run_suites("--local")
        self.assertEqual(code, 1, out)
        self.assertEqual(set(self.rows(out)), {"(exit 1)", "Mixed.test_was_broken"}, out)
        one, first = self.run_suites("--local", "--part", "1/2")
        two, second = self.run_suites("--local", "--part", "2/2")
        ran = [re.findall(r"(?:ok  |FAIL) (\S+) \(", o) for o in (first, second)]
        self.assertEqual(sorted(ran[0] + ran[1]), ["py:tools/x/test_good.py", "py:tools/x/test_mixed.py",
                                                   "sh:tests/test_shell.sh"])
        self.assertTrue(ran[0] and ran[1])

    def test_a_local_run_does_not_fail_for_a_test_that_slipped_once(self):
        # Each test counts its runs in a file: the first is next to the others, the next three by itself.
        self.write("tools/x/test_mixed.py", f"""
            import unittest
            class Mixed(unittest.TestCase):
                def go(self, name, bad):
                    path = {str(self.tmp)!r} + "/" + name
                    with open(path, "a+") as f:
                        f.write("x")
                        f.seek(0)
                        n = len(f.read())
                    self.assertNotIn(n, bad)
                def test_slips(self): self.go("slips", [1])
                def test_now_and_then(self): self.go("now", [1, 3])
        """)
        self.env["GITHUB_ACTIONS"] = "true"
        code, out = self.run_suites("--local")
        self.assertEqual(code, 1, out)
        self.assertEqual(self.rows(out), {"Mixed.test_slips": ("load?", "pass", "-"),
                                          "Mixed.test_now_and_then": ("NEW", "fail", "-")}, out)
        self.assertEqual(re.findall("::warning title=.*::(.*)", out), ["py:tools/x/test_mixed.py Mixed.test_slips"])
        self.assertIn("RESULT: 1 failed that the base does not have; 1 failed next to other tests and passed by itself", out)
        self.assertEqual((self.tmp / "slips").read_text(), "xxxx", "three times by itself")

        (self.tmp / "slips").unlink()
        (self.tmp / "now").write_text("xxx")   # past its bad runs
        code, out = self.run_suites("--local")
        self.assertEqual(code, 0, out)
        self.assertEqual(self.rows(out), {"Mixed.test_slips": ("load?", "pass", "-")}, out)
        self.assertIn("RESULT: nothing new failed; 1 failed next to other tests and passed by itself", out)
        self.assertEqual((self.tmp / "now").read_text(), "xxxx", "what passed does not run again")

        (self.tmp / "slips").unlink()
        code, out = self.run_suites("--local", "--no-base")
        self.assertEqual((code, self.rows(out)), (1, {"Mixed.test_slips": ("NEW", "-", "-")}), out)


@unittest.skipUnless(shutil.which("go"), "Go required")
class GoUnitTest(unittest.TestCase):
    """Real Go packages through the runner: two with the same last name, one that does not build, one with a race."""

    def test_packages_run_one_by_one(self):
        with tempfile.TemporaryDirectory(dir="/tmp") as tmp:
            tree = Path(tmp) / "tree"
            files = {"go.mod": "module example.com/a/b\n\ngo 1.24\n",
                     "tools/dev/c-tests.txt": "",
                     "one/x/x_test.go": 'package x\nimport "testing"\nfunc TestA(t *testing.T) {}\n',
                     "two/x/x_test.go": 'package x\nimport "testing"\nfunc TestB(t *testing.T) { t.Error("no") }\n',
                     "bad/bad_test.go": 'package bad\nfunc TestC(\n',
                     "racy/racy_test.go": 'package racy\nimport "testing"\nfunc TestD(t *testing.T) {\n\tn, c := 0, '
                                          'make(chan int)\n\tgo func() { n++; c <- 1 }()\n\tn++\n\t<-c\n}\n'}
            for name, text in files.items():
                (tree / name).parent.mkdir(parents=True, exist_ok=True)
                (tree / name).write_text(text)
            subprocess.run(["git", "init", "-q", str(tree)], check=True)
            runner = suites.Runner({"head": tree}, Path(tmp) / "work")
            unit = next(u for u in runner.units.values() if u["kind"] == "gotest")
            r = runner.run(dict(id=unit["id"], key="k"))
            self.assertEqual(r["passed"], 1, r)
            self.assertEqual(sorted(t for t, _ in r["failed"]), ["bad (build)", "racy TestD", "two/x TestB"], r)
            self.assertIn("DATA RACE", dict(r["failed"])["racy TestD"])
            again = runner.run(dict(id=unit["id"], key="k", again=True, only=["two/x TestB"]))
            self.assertEqual((again["ran"], [t for t, _ in again["failed"]]), (["two/x TestB"], ["two/x TestB"]))
            one = runner.run(dict(id=unit["id"], key="k", only=["one/x"]))   # suites.py --only go:one/x
            self.assertEqual((one["ran"], one["failed"]), (["one/x TestA"], []))
            self.assertEqual(list((Path(tmp) / "work/bin").iterdir()), [])

    def test_a_package_in_a_module_of_its_own(self):
        """A Mod of a community author brings its own go.mod (docs/mods/src/track-tags/src): it is built there, also a package below it, next to the tree's own."""
        with tempfile.TemporaryDirectory(dir="/tmp") as tmp:
            tree = Path(tmp) / "tree"
            files = {"go.mod": "module example.com/a/b\n\ngo 1.24\n",
                     "tools/dev/c-tests.txt": "",
                     "one/x/x_test.go": 'package x\nimport "testing"\nfunc TestA(t *testing.T) {}\n',
                     "mods/tags/src/go.mod": "module some-tags\n\ngo 1.24\n",
                     "mods/tags/src/main.go": 'package main\nimport "some-tags/web"\nfunc main() { web.Run() }\n',
                     "mods/tags/src/main_test.go": 'package main\nimport "testing"\nfunc TestE(t *testing.T) { main() }\n',
                     "mods/tags/src/web/web.go": "package web\nfunc Run() {}\n",
                     "mods/tags/src/web/web_test.go": 'package web\nimport "testing"\nfunc TestF(t *testing.T) { t.Error("no") }\n'}
            for name, text in files.items():
                (tree / name).parent.mkdir(parents=True, exist_ok=True)
                (tree / name).write_text(text)
            subprocess.run(["git", "init", "-q", str(tree)], check=True)
            runner = suites.Runner({"head": tree}, Path(tmp) / "work")
            unit = next(u for u in runner.units.values() if u["kind"] == "gotest")
            r = runner.run(dict(id=unit["id"], key="k"))
            self.assertEqual(sorted(r["ran"]), ["mods/tags/src TestE", "mods/tags/src/web TestF", "one/x TestA"], r)
            self.assertEqual((r["passed"], [t for t, _ in r["failed"]]), (2, ["mods/tags/src/web TestF"]), r)


class GoEventsTest(unittest.TestCase):
    """What test2json prints, turned into rows."""

    def events(self, *events, rc=1, only=None, extra=""):
        with tempfile.TemporaryDirectory() as tmp:
            log = Path(tmp) / "log"
            log.write_text("\n".join(json.dumps(e) for e in events) + "\n" + extra)
            result = dict(passed=0, skipped=[], failed=[], times={})
            runner = suites.Runner.__new__(suites.Runner)
            runner.go_events(log, rc, result, only)
            return result

    P = "example.com/a/b/pkg/x"

    def test_a_crash_names_the_test_it_happened_in(self):
        r = self.events({"Action": "run", "Package": self.P, "Test": "TestA"},
                        {"Action": "pass", "Package": self.P, "Test": "TestA", "Elapsed": 2.5},
                        {"Action": "run", "Package": self.P, "Test": "TestB"},
                        {"Action": "output", "Package": self.P, "Test": "TestB", "Output": "panic: boom\n"},
                        {"Action": "fail", "Package": self.P})
        self.assertEqual((r["passed"], r["failed"]), (1, [["pkg/x TestB", "panic: boom\n"]]))
        self.assertEqual(r["times"], {"pkg/x TestA": 2.5})

    def test_a_package_that_does_not_build(self):
        r = self.events({"Action": "output", "Package": self.P, "Output": "FAIL [build failed]\n"},
                        {"Action": "fail", "Package": self.P}, extra="x.go:3: undefined: y\n")
        self.assertEqual([t for t, _ in r["failed"]], ["pkg/x (package)"])

    def test_a_failed_part_of_a_test_is_one_row(self):
        r = self.events({"Action": "run", "Package": self.P, "Test": "TestA"},
                        {"Action": "fail", "Package": self.P, "Test": "TestA/case"},
                        {"Action": "output", "Package": self.P, "Test": "TestA/case", "Output": "x_test.go:1: no\n"},
                        {"Action": "fail", "Package": self.P, "Test": "TestA", "Elapsed": 1},
                        {"Action": "fail", "Package": self.P})
        self.assertEqual(r["failed"], [["pkg/x TestA", "x_test.go:1: no\n"]])

    def test_the_words_of_a_test_come_before_a_long_log(self):
        loud = {"Package": self.P, "Test": "TestLoud"}
        noise = [dict(loud, Action="output", Output=f"2026/12/26 19:32:37 line {i} of the program's log\n") for i in range(200)]
        r = self.events(dict(loud, Action="run"), {"Action": "output", "Package": self.P, "Test": "TestLoud/one", "Output": "    loud_test.go:12: three are missing\n"},
                        *noise, dict(loud, Action="fail", Elapsed=1), {"Action": "fail", "Package": self.P})
        [[name, text]] = r["failed"]
        self.assertTrue(text.startswith("    loud_test.go:12: three are missing\n[...]\n"), text[:200])
        self.assertIn("line 199 of", text)
        self.assertLessEqual(len(text), 2600)

    def test_a_skip_gives_its_reason(self):
        r = self.events({"Action": "output", "Package": self.P, "Test": "TestA", "Output": "    x_test.go:9: needs root\n"},
                        {"Action": "skip", "Package": self.P, "Test": "TestA", "Elapsed": 0},
                        {"Action": "pass", "Package": self.P}, rc=0)
        self.assertEqual((r["skipped"], r["failed"]), ([["pkg/x TestA", "needs root"]], []))

    def test_an_exit_status_without_a_failed_test_is_a_failure(self):
        r = self.events({"Action": "pass", "Package": self.P, "Test": "TestA", "Elapsed": 0}, rc=2, extra="exit status 2\n")
        self.assertEqual(r["failed"][0][0], "(exit 2)")


class SurroundingsTest(unittest.TestCase):
    """A unit sees what a plain root shell has. Otherwise it can fail on the head and on the base alike, and a real
    failure of it hides behind "old"."""

    def runner(self, tmp):
        tree = Path(tmp) / "tree"
        for name, text in {"tools/dev/c-tests.txt": "",
                           "tests/test_env.sh": 'umask > "$SEEN"; touch "$TMPDIR/file"; ls -ld "$TMPDIR" "$TMPDIR/file" >> "$SEEN"; '
                                                'env >> "$SEEN"\n'}.items():
            (tree / name).parent.mkdir(parents=True, exist_ok=True)
            (tree / name).write_text(text)
        subprocess.run(["git", "init", "-q", str(tree)], check=True)
        return suites.Runner({"head": tree}, Path(tmp) / "work")

    def test_a_unit_does_not_know_it_runs_under_a_service(self):
        service = dict(INVOCATION_ID="1", JOURNAL_STREAM="8:1", SYSTEMD_EXEC_PID="1", NOTIFY_SOCKET="/run/x", LISTEN_FDS="1",
                       MANAGERPID="1", RUNTIME_DIRECTORY="/run/x", ENGINEX_BUILD_LOCK="/x")
        with tempfile.TemporaryDirectory() as tmp:
            seen = Path(tmp) / "seen"
            old = os.umask(0o077)
            try:
                with mock.patch.dict(os.environ, service, SEEN=str(seen), KEPT="yes"):
                    result = self.runner(tmp).run(dict(id="sh:tests/test_env.sh", key="k"))
            finally:
                os.umask(old)
            self.assertEqual((result["passed"], result["failed"]), (1, []))
            umask, folder, file, *env = seen.read_text().split("\n")
            names = {line.split("=")[0] for line in env}
            self.assertEqual(int(umask, 8), 0o022)
            self.assertTrue(folder.startswith("drwxrwxrwt"), folder)   # as /tmp
            self.assertTrue(file.startswith("-rw-r--r--"), file)
            self.assertEqual(names & set(service), set())
            self.assertIn("KEPT", names)

    def test_temporary_files_are_not_under_dev(self):
        # A host whose /tmp is a disk and that has much free memory: the runner used /dev/shm there.
        with tempfile.TemporaryDirectory() as tmp, mock.patch.object(suites, "out_of", lambda command: "ext2/ext3"), \
                mock.patch.object(suites.os, "access", lambda *_: True), mock.patch.object(Path, "is_dir", lambda _: True), \
                mock.patch.object(suites.shutil, "disk_usage", lambda _: mock.Mock(free=16 << 30)):
            self.assertEqual(self.runner(tmp).scratch, "/tmp")


class PoolTest(unittest.TestCase):
    def test_a_unit_that_measures_time_runs_by_itself(self):
        running, seen, lock = set(), [], threading.Lock()

        class Fake:
            units = {n: {"alone": n == "timing"} for n in ("a", "b", "timing", "c")}
            builder = None

            def needs_build(self, item):
                return False

            def run(self, item):
                with lock:
                    running.add(item["id"])
                    seen.append(set(running))
                time.sleep(0.05)
                with lock:
                    running.discard(item["id"])
                return dict(id=item["id"], failed=[], secs=0)

        pool = suites.Pool(Fake(), 4)
        pool.add([dict(id=n, key=n) for n in ("a", "b", "timing", "c")])
        pool.start()
        with pool.cond:
            self.assertTrue(pool.cond.wait_for(lambda: len(pool.results) == 4, 20))
            pool.closed = True
        self.assertEqual([s for s in seen if "timing" in s], [{"timing"}])

    def test_one_build_at_a_time_and_other_work_next_to_it(self):
        lock, building, most, overlap = threading.Lock(), set(), [0], []

        class Fake:
            units = {n: {"alone": False} for n in ("build1", "build2", "build3", "x", "y")}
            builder = None

            def needs_build(self, item):
                return item["id"].startswith("build")

            def run(self, item):
                with lock:
                    if self.needs_build(item):
                        building.add(item["id"])
                        most[0] = max(most[0], len(building))
                    else:
                        overlap.append(len(building))
                time.sleep(0.05)
                with lock:
                    building.discard(item["id"])
                    if self.builder == item["key"]:
                        self.builder = None
                return dict(id=item["id"], failed=[], secs=0)

        pool = suites.Pool(Fake(), 3)
        pool.add([dict(id=n, key=n) for n in ("build1", "build2", "build3", "x", "y")])
        pool.start()
        with pool.cond:
            self.assertTrue(pool.cond.wait_for(lambda: len(pool.results) == 5, 20))
            pool.closed = True
        self.assertEqual(most[0], 1)
        self.assertEqual(overlap, [1, 1])


class ReportTest(unittest.TestCase):
    def test_work_no_host_can_do_is_shown(self):
        options = mock.Mock(details="", save_times=None)
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            unit = dict(id="c:x", needs=["arm32", "gcc14"])
            code = suites.report([], {}, [(unit["id"], suites.missing_text(unit, {"gcc14"}))], 0, options)
        self.assertEqual(code, 0)
        self.assertIn("Not run here (1)", out.getvalue())
        self.assertIn("needs a machine that runs the decks' 32-bit programs", out.getvalue())


if __name__ == "__main__":
    unittest.main()
