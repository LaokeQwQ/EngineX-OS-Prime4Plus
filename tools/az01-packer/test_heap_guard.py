"""heap-guard.c reports each kind of damage it is there for, names who asked for the block, and says nothing about a sound program."""
import os
import platform
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

CC = "arm-linux-gnueabihf-gcc"
PROGRAM = r"""
#include <stdlib.h>
#include <string.h>
int main(int c, char **v) {
    char *volatile p = malloc(48);
    memset(p, 0, 48);
    switch (c > 1 ? *v[1] : 0) {
    case 'p': memset(p, 1, 58); free(p); return 0; /* 10 bytes past its end */
    case 'f': free(p); p[3] = 1; for (int i = 0; i < 60; i++) free(malloc(1 << 20)); return 0; /* seen when the block is given back at last */
    case 'n': free(p + 4); return 0;
    case 't': free(p); free(p); return 0;
    }
    p = realloc(p, 4000); memset(p, 2, 4000); free(p); free(calloc(3, 5)); free(NULL);
    void *q; if (posix_memalign(&q, 64, 100) || (size_t)q % 64) return 1;
    memset(q, 3, 100); free(q);
    return 0;
}
"""


@unittest.skipUnless(shutil.which(CC) and platform.machine() == "aarch64", "needs the ARM build host")
class HeapGuardTests(unittest.TestCase):
    CC = CC

    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory(prefix="heap-guard-")
        cls.addClassCleanup(cls.tmp.cleanup)
        d = Path(cls.tmp.name)
        (d / "prog.c").write_text(PROGRAM, encoding="utf-8")
        subprocess.run([cls.CC, "-O0", "-w", "-fno-builtin", "-o", str(d / "prog"), str(d / "prog.c")], check=True)
        subprocess.run([cls.CC, "-O2", "-Wall", "-Wextra", "-shared", "-fPIC", "-fno-omit-frame-pointer", "-o", str(d / "guard.so"),
                        str(Path(__file__).with_name("heap-guard.c")), "-ldl", "-lpthread"], check=True)

    def run_guarded(self, what):
        d = Path(self.tmp.name)
        out = d / f"{what}.txt"
        env = {**os.environ, "LD_PRELOAD": str(d / "guard.so"), "HEAP_GUARD_OUT": str(out), "QEMU_LD_PREFIX": "/usr/arm-linux-gnueabihf"}
        done = subprocess.run([str(d / "prog"), what], env=env, capture_output=True, text=True, timeout=60)
        self.assertEqual(done.returncode, 0, done.stderr)
        return out.read_text() if out.exists() else ""

    def test_a_write_past_a_block(self):
        said = self.run_guarded("p")
        self.assertRegex(said, r"HEAP-GUARD WROTE PAST a block of 48 bytes .* found at its free")
        self.assertRegex(said, r"asked for by:.* prog\+0x")

    def test_a_write_into_a_freed_block(self):
        said = self.run_guarded("f")
        self.assertRegex(said, r"HEAP-GUARD WROTE FREED block of 48 bytes .* changed at \+3,")
        self.assertRegex(said, r"freed by:.* prog\+0x")

    def test_a_free_of_no_block(self):
        self.assertRegex(self.run_guarded("n"), r"HEAP-GUARD NOT A BLOCK free[\s\S]*it is \+4 in a live block of 48 bytes")
        self.assertRegex(self.run_guarded("t"), r"HEAP-GUARD NOT A BLOCK free[\s\S]*it is \+0 in a block of 48 bytes made .* and freed at")

    def test_a_sound_program_gives_no_report(self):
        self.assertEqual(self.run_guarded("ok"), "")


@unittest.skipUnless(shutil.which("gcc") and platform.machine() == "aarch64", "needs the ARM build host")
class HeapGuard64Tests(HeapGuardTests):
    """The same for the 64-bit Engine (PRIME 4 G2, SYSTEM ONE)."""
    CC = "gcc"


if __name__ == "__main__":
    unittest.main()
