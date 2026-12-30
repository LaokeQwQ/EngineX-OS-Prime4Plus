import hashlib
import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
CHECK = REPO / "tools/az01-packer/check-release-manifest.sh"
VERSION = "5.3.0.5"
TAG = "v5.3.0.5-r2"
MODELS = [f"M{i}" for i in range(16)]
BUNDLES = [f"B{i}" for i in range(8)]
PLATFORMS = ["linux-amd64.tar.gz", "macos-amd64.zip", "macos-arm64.zip", "windows-amd64.zip"]


def release_files(version=VERSION, bundles=False, rev="-r02"):
    names = [f"{m}-{version}-EngineX-OS-Model-{m}{rev}-Update.img" for m in MODELS]
    if bundles:
        names += [f"{b}-{version}-EngineX-OS-Data-Bundle.tar.gz" for b in BUNDLES]
    names += [f"EngineX-Installer-{version}{rev}-{p}" for p in PLATFORMS]
    return names


class ReleaseManifestCheck(unittest.TestCase):
    """#239 review: sign-release.sh matched names as substrings, so an entry for X-Update.img.bak
    satisfied the check for X-Update.img and an incomplete list was signed."""

    def setUp(self):
        self.dir = Path(tempfile.mkdtemp(prefix="manifest-"))
        self.addCleanup(shutil.rmtree, self.dir, True)

    def build(self, tag=TAG, version=VERSION, extra=(), skip=(), bundles=False, rev="-r02"):
        (self.dir / "RELEASE-TAG.txt").write_text(tag + "\n")
        names = [n for n in release_files(version, bundles=bundles, rev=rev) if n not in skip]
        for n in names:
            (self.dir / n).write_bytes(n.encode())
        for n in extra:
            (self.dir / n).write_bytes(n.encode())
        self.write_sums(names + ["RELEASE-TAG.txt"])

    def write_sums(self, names):
        lines = []
        for n in names:
            digest = hashlib.sha256((self.dir / n).read_bytes()).hexdigest()
            lines.append(f"{digest}  {n}\n")
        (self.dir / "SHA256SUMS.txt").write_text("".join(lines))

    def check(self, **env):
        e = dict(os.environ)
        e.update({k: str(v) for k, v in env.items()})
        return subprocess.run(["sh", str(CHECK), str(self.dir)], capture_output=True, text=True, env=e)

    def assertRefused(self, why, **env):
        r = self.check(**env)
        self.assertNotEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn(why, r.stderr)

    def test_a_complete_release_passes(self):
        self.build()
        r = self.check()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("21 entries", r.stdout)  # 20 artifacts + RELEASE-TAG.txt

    def test_signing_hook_uses_only_the_release_key_path(self):
        self.build()
        bin_dir = self.dir / "bin"
        bin_dir.mkdir()
        fake_go = bin_dir / "go"
        fake_go.write_text("""#!/bin/sh
while [ "$1" != -o ]; do shift; done
cat > "$2" <<'EOF'
#!/bin/sh
[ "$1" = --verify ] && exit 0
printf '%s\\n' "$ENGINEX_RELEASE_KEY" > "$KEY_PATH_LOG"
: > "$1.sig"
EOF
chmod 755 "$2"
""")
        fake_go.chmod(0o755)
        log = self.dir / "key-path"
        env = {**os.environ, "PATH": f"{bin_dir}:{os.environ['PATH']}",
               "ENGINEX_RELEASE_KEY": str(self.dir / "other.key"), "KEY_PATH_LOG": str(log)}
        r = subprocess.run(["sh", str(REPO / "tools/az01-packer/sign-release.sh"), str(self.dir)],
                           capture_output=True, text=True, env=env)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertEqual(log.read_text().strip(), "/root/.config/enginex/release.key")

    def test_plain_tag_and_legacy_bundle_override(self):
        self.build(tag="v5.4.0.1", version="5.4.0.1", rev="")
        self.assertEqual(self.check().returncode, 0)
        self.assertRefused("expected 8 *-Data-Bundle.tar.gz", ENGINEX_EXPECT_BUNDLES=8)

    def test_a_backup_file_does_not_stand_in_for_the_image(self):
        # The review's reproduction: both files exist, the list names only the backup.
        self.build(extra=["SC5000-x-Update.img", "SC5000-x-Update.img.bak"])
        names = [n for n in release_files()] + ["SC5000-x-Update.img.bak", "RELEASE-TAG.txt"]
        self.write_sums(names)
        self.assertRefused("not a release artifact")

    def test_an_artifact_missing_from_the_list_is_refused_by_its_whole_name(self):
        self.build(extra=["SC5000-5.3.0.5-EngineX-OS-x-Update.img"])  # in the directory, not in the list
        self.assertRefused("SC5000-5.3.0.5-EngineX-OS-x-Update.img is in the directory but not in SHA256SUMS.txt")

    def test_a_file_says_of_which_release_it_is(self):
        """Discussion 554: r9 and r10 had the same file name, and in one folder nobody could tell them apart."""
        self.build()
        self.assertEqual(self.check().returncode, 0, self.check().stderr)
        for tag, rev, why in (("v5.3.0.5-r2", "", "does not say that it is of release v5.3.0.5-r2"),
                              ("v5.3.0.5-r2", "-r2", "is not a file of release v5.3.0.5-r2"),  # after r10 for Engine: always two digits
                              ("v5.3.0.5-r10", "-r01", "is not a file of release v5.3.0.5-r10"),
                              ("v5.3.0.5-r1", "-r11", "is not a file of release v5.3.0.5-r1"),
                              ("v5.3.0.5", "-r02", "is not a file of release v5.3.0.5")):
            with self.subTest(tag=tag, rev=rev):
                self.setUp()
                self.build(tag=tag, rev=rev)
                self.assertRefused(why)
        for tag, rev in (("v5.3.0.5", ""), ("v5.3.0.5-r10", "-r10")):
            with self.subTest(tag=tag):
                self.setUp()
                self.build(tag=tag, rev=rev)
                self.assertEqual(self.check().returncode, 0, self.check().stderr)
        self.setUp()  # an installer without the number beside images that have it
        self.build(skip=[release_files()[-1]])
        old = f"EngineX-Installer-{VERSION}-{PLATFORMS[-1]}"
        (self.dir / old).write_bytes(b"x")
        self.write_sums([n for n in release_files() if n != release_files()[-1]] + [old, "RELEASE-TAG.txt"])
        self.assertRefused(f"{old} is not an installer of release {TAG}")

    def test_a_longer_name_does_not_cover_a_shorter_one(self):
        self.build()
        victim = release_files()[0]
        names = [n for n in release_files() if n != victim] + [victim + "x", "RELEASE-TAG.txt"]
        (self.dir / (victim + "x")).write_bytes(b"x")
        self.write_sums(names)
        self.assertRefused("not a release artifact")

    def test_wrong_counts(self):
        self.build(skip=[release_files()[0]])
        self.assertRefused("expected 16 *-Update.img")
        self.setUp()
        self.build(skip=[release_files()[-1]])
        self.assertRefused("expected 4 EngineX-Installer-*")

    def test_files_of_another_version(self):
        self.build(tag="v5.3.0.6")
        self.assertRefused("is not a file of version 5.3.0.6")

    def test_a_listed_file_that_changed(self):
        self.build()
        (self.dir / release_files()[3]).write_bytes(b"changed after the list was written")
        self.assertRefused("does not match SHA256SUMS.txt")

    def test_a_name_listed_twice(self):
        self.build()
        sums = self.dir / "SHA256SUMS.txt"
        first = sums.read_text().splitlines()[0]
        sums.write_text(sums.read_text() + first + "\n")
        self.assertRefused("twice")

    def test_a_malformed_line(self):
        self.build()
        sums = self.dir / "SHA256SUMS.txt"
        sums.write_text(sums.read_text() + "not a checksum line\n")
        self.assertRefused("not '<sha256>  <name>'")

    def test_the_release_tag_file(self):
        self.build()
        (self.dir / "RELEASE-TAG.txt").unlink()
        self.assertRefused("RELEASE-TAG.txt is missing")
        self.setUp()
        self.build(tag="5.3.0.5")
        self.assertRefused("does not hold a release tag")

    def test_scripts_carry_the_tag_entry_through(self):
        # build-release.sh writes RELEASE-TAG.txt and lists it; build-installer.sh keeps listing it when it
        # rewrites the list; sign-release.sh runs this check and verifies the signature for the tag.
        rel = (REPO / "tools/az01-packer/build-release.sh").read_text()
        self.assertIn('printf \'%s\\n\' "$TAG" > RELEASE-TAG.txt', rel)
        self.assertIn("sha256sum *-Update.img RELEASE-TAG.txt > SHA256SUMS.txt", rel)
        self.assertIn("RELEASE-TAG.txt; do", (REPO / "tools/az01-packer/build-installer.sh").read_text())
        sign = (REPO / "tools/az01-packer/sign-release.sh").read_text()
        self.assertIn("check-release-manifest.sh", sign)
        self.assertIn('--verify --tag "$TAG"', sign)

    def test_prime4plus_release_manifest_mode_and_sign_forwarding(self):
        ver = "5.4.0.1"
        tag = "v5.4.0.1"
        names = [
            f"PRIME4PLUS-{ver}-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img",
            f"PRIME4PLUS-{ver}-EngineX-OS-Data-Bundle.tar.gz",
        ] + [f"EngineX-Installer-{ver}-{p}" for p in PLATFORMS]
        (self.dir / "RELEASE-TAG.txt").write_text(tag + "\n")
        for n in names:
            (self.dir / n).write_bytes(n.encode())
        self.write_sums(names + ["RELEASE-TAG.txt"])

        # Default (full-release) mode refuses a PRIME4PLUS-only directory; --prime4plus & env mode accept it.
        self.assertRefused("expected 16 *-Update.img")
        r = subprocess.run(["sh", str(CHECK), "--prime4plus", str(self.dir)], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("7 entries", r.stdout)
        r_env = self.check(ENGINEX_RELEASE_MODE="prime4plus")
        self.assertEqual(r_env.returncode, 0, r_env.stderr)

        # Non-PRIME4PLUS image is rejected in --prime4plus mode.
        bad_dir = self.dir / "bad-model"
        bad_dir.mkdir()
        bad_names = [
            f"SC5000-{ver}-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img",
            f"PRIME4PLUS-{ver}-EngineX-OS-Data-Bundle.tar.gz",
        ] + [f"EngineX-Installer-{ver}-{p}" for p in PLATFORMS]
        (bad_dir / "RELEASE-TAG.txt").write_text(tag + "\n")
        lines = []
        for n in bad_names + ["RELEASE-TAG.txt"]:
            p = bad_dir / n
            if not p.exists():
                p.write_bytes(n.encode())
            lines.append(f"{hashlib.sha256(p.read_bytes()).hexdigest()}  {n}\n")
        (bad_dir / "SHA256SUMS.txt").write_text("".join(lines))
        r_bad = subprocess.run(["sh", str(CHECK), "--prime4plus", str(bad_dir)], capture_output=True, text=True)
        self.assertNotEqual(r_bad.returncode, 0)
        self.assertIn("not a PRIME4PLUS release artifact", r_bad.stderr)

        # sign-release.sh forwards --prime4plus cleanly.
        bin_dir = self.dir / "bin-p4p"
        bin_dir.mkdir()
        fake_go = bin_dir / "go"
        fake_go.write_text("""#!/bin/sh
while [ "$1" != -o ]; do shift; done
cat > "$2" <<'EOF'
#!/bin/sh
[ "$1" = --verify ] && exit 0
: > "$1.sig"
EOF
chmod 755 "$2"
""")
        fake_go.chmod(0o755)
        env = {**os.environ, "PATH": f"{bin_dir}:{os.environ['PATH']}"}
        r_sign = subprocess.run(
            ["sh", str(REPO / "tools/az01-packer/sign-release.sh"), "--prime4plus", str(self.dir)],
            capture_output=True, text=True, env=env,
        )
        self.assertEqual(r_sign.returncode, 0, r_sign.stdout + r_sign.stderr)
        self.assertTrue((self.dir / "SHA256SUMS.txt.sig").is_file())


if __name__ == "__main__":
    unittest.main()
