import os
import subprocess
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
SCRIPT = HERE / 'host-install-fastboot.sh'

# A fastboot that answers getvar from $FB_DATA / $FB_PRODUCT and records every call.
FAKE = """#!/bin/sh
echo "$*" >> "$FB_LOG"
case "$*" in
"getvar partition-size:data") [ -z "$FB_DATA" ] && { echo "getvar:partition-size:data FAILED (remote: 'unknown partition')" >&2; exit 1; }
    echo "partition-size:data: $FB_DATA" >&2 ;;
"getvar product") [ -z "${FB_PRODUCT:-}" ] && { echo "getvar:product FAILED" >&2; exit 1; }
    echo "product: $FB_PRODUCT" >&2 ;;
esac
exit 0
"""


class HostInstallFastbootTest(unittest.TestCase):
    def run_script(self, data, product=''):
        with tempfile.TemporaryDirectory() as d:
            tmp = Path(d)
            (tmp / 'bin').mkdir()
            fb = tmp / 'bin/fastboot'
            fb.write_text(FAKE)
            fb.chmod(0o755)
            img = tmp / 'userdata.img'
            img.write_bytes(b'image')
            env = {
                'PATH': f"{tmp / 'bin'}:{os.environ.get('PATH', '/usr/bin:/bin')}",
                'FB_LOG': str(tmp / 'log'),
                'FB_DATA': data,
                'FB_PRODUCT': product,
            }
            r = subprocess.run(['sh', str(SCRIPT), str(img)], env=env, capture_output=True, text=True)
            log_lines = (tmp / 'log').read_text().splitlines() if (tmp / 'log').exists() else []
            flashes = [l.split() for l in log_lines if l.startswith('flash ')]
            return r, flashes, str(img)

    def flash_target(self, data, product=''):
        r, flashes, img = self.run_script(data, product=product)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(len(flashes), 1, flashes)
        self.assertEqual(flashes[0][2], img)
        return flashes[0][1]

    def test_data_only_when_it_has_a_size(self):
        # BH2-A7-12: a bootloader without a "data" partition may answer size 0; that is no partition.
        # Also verify zero-padded hex and unprefixed hex values do not trigger POSIX octal errors.
        for answer, want in (
            ('0x1d1c00000', 'data'),
            ('7812939776', 'data'),
            ('0000000080000000', 'data'),
            ('0a000000', 'data'),
            ('0000a000', 'data'),
            ('deadbeef', 'data'),
            ('0x0', 'userdata'),
            ('0', 'userdata'),
            ('0x00000000', 'userdata'),
            ('00000000', 'userdata'),
            ('', 'userdata'),
        ):
            with self.subTest(answer=answer):
                self.assertEqual(self.flash_target(answer), want)

    def test_jc11s_refuses_userdata_fallback(self):
        for prod in ('JC11S', 'inmusic,jc11s', 'rk3288-az01-jc11s'):
            for answer in ('', '0', '0x0', '00000000'):
                with self.subTest(product=prod, answer=answer):
                    r, flashes, _ = self.run_script(answer, product=prod)
                    self.assertNotEqual(r.returncode, 0)
                    self.assertEqual(flashes, [], 'JC11S must never flash userdata fallback')
                    self.assertIn('JC11S', r.stderr)
        self.assertEqual(self.flash_target('0000000080000000', product='JC11S'), 'data')


if __name__ == '__main__':
    unittest.main()
