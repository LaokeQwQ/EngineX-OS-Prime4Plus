"""tools/ui-mod/check_thread_stacks.py: the bound it computes, and what it refuses."""
import contextlib
import importlib.util
import io
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("stacks", ROOT / "tools/ui-mod/check_thread_stacks.py")
stacks = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(stacks)


def callgraph(frames, calls, growing=()):
    lines = ['node: { title: "%s" label: "%s\\nhook.c:1:1\\n%d bytes (%s)\\n0 dynamic objects" }' % (n, n, size, "dynamic" if n in growing else "static")
             for n, size in frames.items()]
    return "\n".join(lines + ['edge: { sourcename: "%s" targetname: "%s" label: "hook.c:1:1" }' % c for c in calls])


class ThreadStackTests(unittest.TestCase):
    FRAMES = {"worker": 1000, "a": 20000, "b": 30000, "c": 500, "leaf": 7000}

    def bound(self, frames, calls, root="worker"):
        _, frame, edges, _ = stacks.graph(callgraph(frames, calls))
        return stacks.bound(frame, edges, root)[0]

    def refused(self, frames, calls, stack=256 * 1024, growing=()):
        with contextlib.redirect_stdout(io.StringIO()):
            return stacks.check(callgraph(frames, calls, growing), ["worker"], stack)

    def test_the_heaviest_path_counts_once(self):
        calls = [("worker", "a"), ("worker", "b"), ("a", "leaf"), ("b", "c"), ("c", "leaf"), ("worker", "printf")]
        self.assertEqual(self.bound(self.FRAMES, calls), 1000 + 30000 + 500 + 7000)

    def test_a_circle_costs_all_its_frames(self):
        # From the worker either order is possible, and the way out can leave from any of them.
        calls = [("worker", "a"), ("a", "b"), ("b", "c"), ("c", "a"), ("a", "leaf")]
        self.assertEqual(self.bound(self.FRAMES, calls), 1000 + 20000 + 30000 + 500 + 7000)

    def test_a_thread_that_does_not_fit_is_named(self):
        calls = [("worker", "a"), ("a", "leaf")]
        self.assertEqual(self.refused(self.FRAMES, calls), [])
        errors = self.refused(dict(self.FRAMES, a=200000), calls)
        self.assertEqual(len(errors), 1)
        self.assertIn("worker can need 208000 bytes", errors[0])
        self.assertIn("a 200000", errors[0])

    def test_unbounded_things_are_refused(self):
        self.assertIn("a grows at run time", self.refused(self.FRAMES, [("worker", "a")], growing=("a",))[0])
        for name in ("sqlite3_open_v2", "snd_pcm_writei", "getaddrinfo"):
            self.assertIn("reaches " + name, self.refused(self.FRAMES, [("worker", "a"), ("a", name)])[0])

    def test_every_thread_of_the_hook_has_the_small_stack(self):
        source = (ROOT / "tools/ui-mod/engine_ui_hook.c").read_text()
        self.assertEqual(source.count("pthread_create("), 1)
        self.assertIn("pthread_attr_setstacksize(&attr, HOOK_THREAD_STACK)", source)
        self.assertNotIn("pthread_create(", (ROOT / "tools/edisksd-hook/edisksd_hook.c").read_text())
        # The drive service has one, the reader of folders (#508); test_folders_ahead.c runs it in this stack.
        ahead = (ROOT / "tools/edisksd-hook/folders_ahead.h").read_text()
        self.assertEqual(ahead.count("pthread_create("), 1)
        self.assertIn("#define FA_STACK (128 * 1024)", ahead)
        self.assertIn("pthread_attr_setstacksize(&attr, FA_STACK)", ahead)


if __name__ == "__main__":
    unittest.main()
