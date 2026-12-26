#!/usr/bin/env python3
"""Helpers of the second-generation release gate (release-gate-gen2.sh).

    gen2_gate_tool.py image <img>                     header, payload digest and bundle metadata as JSON
    gen2_gate_tool.py unit-env <unit file>...         Environment= (and EnvironmentFile=) as KEY=VALUE, NUL separated
    gen2_gate_tool.py unit-exec <unit file>... --key ExecStart
                                                     the values of one key, last unit file wins for ExecStart=
    gen2_gate_tool.py audit <root> [--unit-dir D]...  dependency audit of what boot-activate.sh generated
    gen2_gate_tool.py break-image <img> <out> <mode>  a deliberately broken copy (mode: requires, corrupt)
    gen2_gate_tool.py retag-image <img> <out> <tag>   a well-formed copy whose bundle release-tag is <tag> (a -rN re-release of
                                                     the same version, for the gate's GATE_RELEASE_TAG dry run)

The audit reuses rootfs_audit.Audit, the check of the first-generation gate, on the units the bundle's
boot-activate.sh writes to /run/systemd/system and the scripts it installs under /data/enginex/bundle.
"""
import argparse
import hashlib
import io
import json
import os
import re
import shlex
import sys
import tarfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import rootfs_audit as ra

IMG_MAGIC = b'ENGINEX_DATA_BUNDLE_IMG_V1\n'
IMG_HEADER = 128
BUNDLE_SCRIPTS = ('boot-activate.sh', 'install.sh', 'uninstall.sh')
UNIT_DIRS = ('/run/systemd/system',)


def read_image(path):
    """(header fields, payload bytes) of a second-generation *-Update.img."""
    with open(path, 'rb') as f:
        data = f.read()
    if not data.startswith(IMG_MAGIC):
        raise SystemExit('%s: not an EngineX data bundle image (no ENGINEX_DATA_BUNDLE_IMG_V1 magic)' % path)
    head = data[:IMG_HEADER].rstrip(b'\0').decode('ascii').split('\n')
    # head: magic, sha256, prefix, version, ''
    if len(head) < 4:
        raise SystemExit('%s: header has %d lines, want magic, sha256, prefix, version' % (path, len(head)))
    return {'magic': head[0], 'sha256': head[1], 'prefix': head[2], 'version': head[3]}, data[IMG_HEADER:]


def bundle_files(payload):
    """{path inside the top directory: bytes}, and the top directory name."""
    files, top = {}, None
    with tarfile.open(fileobj=io.BytesIO(payload), mode='r:gz') as tar:
        for m in tar.getmembers():
            parts = m.name.split('/', 1)
            top = top or parts[0]
            if m.isfile() and len(parts) == 2:
                files[parts[1]] = tar.extractfile(m).read()
    return files, top


def cmd_image(a):
    head, payload = read_image(a.img)
    files, top = bundle_files(payload)
    sums = {}
    for line in files.get('SHA256SUMS', b'').decode().splitlines():
        digest, _, name = line.partition('  ')
        sums[name] = digest
    bad = sorted(n for n, d in sums.items() if n not in files or hashlib.sha256(files[n]).hexdigest() != d)
    extra = sorted(n for n in files if n not in sums and n != 'SHA256SUMS')
    machines = {}
    for n, b in files.items():
        if b[:4] == b'\x7fELF':
            machines[n] = int.from_bytes(b[18:20], 'little')
    out = {
        'header': head,
        'payload_sha256_ok': hashlib.sha256(payload).hexdigest() == head['sha256'],
        'top': top,
        'version': files.get('version.txt', b'').decode().strip(),
        'model': files.get('model', b'').decode().strip(),
        'release_tag': files.get('release-tag', b'').decode().strip(),
        'manifest_mismatch': bad,
        'unlisted': extra,
        'elf_machines': machines,
    }
    print(json.dumps(out, sort_keys=True))


def logical_lines(path):
    """Lines of a unit file with the "\\" continuation applied."""
    with open(path, errors='replace') as f:
        text = f.read().replace('\\\n', ' ')
    return [l.strip() for l in text.splitlines()]


def cmd_unit_env(a):
    out = []
    for path in a.files:
        for line in logical_lines(path):
            key, _, value = line.partition('=')
            if key == 'Environment':
                out.extend(shlex.split(value))
            elif key == 'EnvironmentFile':
                optional = value.startswith('-')
                env_path = value.lstrip('-')
                if a.root:
                    env_path = a.root + env_path
                if os.path.isfile(env_path):
                    for l in logical_lines(env_path):
                        if l and not l.startswith(('#', ';')) and '=' in l:
                            out.extend(shlex.split(l))
                elif not optional:
                    raise SystemExit('%s: EnvironmentFile %s not found' % (path, value))
    sys.stdout.write(''.join(item + '\0' for item in out))


def cmd_unit_exec(a):
    out = []
    for path in a.files:
        for line in logical_lines(path):
            key, _, value = line.partition('=')
            if key != a.key:
                continue
            if not value:  # "ExecStart=" resets the list, as in a drop-in
                out = []
            else:
                out.append(value)
    for v in out:
        print(v)


class Gen2Audit(ra.Audit):
    """rootfs_audit.Audit, except that the bundle's own programs count as tools: a script's "$dir/bin/enginex-suite"
    reads as a call to /bin/enginex-suite to the pattern that finds absolute tool paths."""
    bundle_bins = frozenset()
    in_script = False

    def command(self, cmd):
        m = re.fullmatch(r'/s?bin/([A-Za-z0-9._+-]+?)\.?', cmd)
        if m and m.group(1) in self.bundle_bins:
            return self.root + '/data/enginex/bundle/bin/' + m.group(1)
        found = super().command(cmd)
        if not found and self.in_script and cmd in self.stock_dangling():
            return self.root + '/dev/null'  # the stock engine script names it too, and the bundle only rewrites that line
        return found

    def stock_dangling(self):
        """Tools the stock engine script itself calls although the base does not ship them (the AZ04 base has no
        /usr/bin/planck-remote-screen: its stock UpdateFromUrl branch is dangling, and the bundle's sed only rewrites
        the line when it exists)."""
        if not hasattr(self, '_dangling'):
            self._dangling = set()
            engine = ra.resolve(self.root, '/usr/Engine/Scripts/engine')
            if engine:
                with open(engine, 'rb') as f:
                    self._dangling = set(ra.TOOL_RE.findall(f.read().decode(errors='replace')))
        return self._dangling

    def script(self, path):
        self.in_script = True
        try:
            return super().script(path)
        finally:
            self.in_script = False


def cmd_audit(a):
    root = a.root.rstrip('/')
    ra.UNIT_DIRS = ra.UNIT_DIRS + tuple(a.unit_dir or UNIT_DIRS)
    audit = Gen2Audit.__new__(Gen2Audit)
    bins = ra.resolve(root, '/data/enginex/bundle/bin')
    audit.bundle_bins = frozenset(os.listdir(bins)) if bins else frozenset()
    audit.root, audit.overlay = root, None
    audit.fails, audit.warns, audit.ours = [], [], set()
    for d in a.unit_dir or UNIT_DIRS:
        host = ra.resolve(root, d)
        for dirpath, _, names in os.walk(host or os.devnull):
            for n in names:
                audit.ours.add('/' + os.path.relpath(os.path.join(dirpath, n), root))
    for n in BUNDLE_SCRIPTS:
        p = '/data/enginex/bundle/' + n
        if ra.resolve(root, p):
            audit.ours.add(p)
    audit.our_units = {os.path.basename(p) for p in audit.ours if p.endswith(ra.UNIT_SUFFIX)}
    audit.fstab = set()
    fstab = ra.resolve(root, '/etc/fstab')
    with open(fstab or os.devnull, errors='replace') as f:
        for line in f.read().splitlines():
            fields = line.split()
            if len(fields) > 1 and not fields[0].startswith('#') and fields[1].startswith('/'):
                audit.fstab.add(ra.mount_unit(fields[1]))
    # What is audited: every generated unit and drop-in, plus the shell scripts the bundle runs.
    ok = audit.run(a.require_cmd)
    for m in audit.warns:
        print('WARN ' + m)
    for m in audit.fails:
        print('FAIL ' + m)
    units = sorted(p for p in audit.ours if '/systemd/system/' in p)
    print('audit: %d files (%d units), %d FAIL, %d WARN' % (len(audit.ours), len(units), len(audit.fails), len(audit.warns)))
    return 0 if ok and units else 1


def write_image(path, payload, head):
    line = (IMG_MAGIC.decode() + '%s\n%s\n%s\n' % (hashlib.sha256(payload).hexdigest(), head['prefix'], head['version'])).encode()
    with open(path, 'wb') as f:
        f.write(line.ljust(IMG_HEADER, b'\0') + payload)


def repack(files, top):
    """A gzip tar of {path: bytes} under the top directory, as build-data-bundle.py lays a bundle out."""
    import gzip
    buf = io.BytesIO()
    with gzip.GzipFile(filename='', fileobj=buf, mode='wb', mtime=0) as gz, tarfile.open(fileobj=gz, mode='w', format=tarfile.PAX_FORMAT) as tar:
        dirs = sorted({'%s/%s' % (top, n) for n in files if '/' in n for n in [n.rsplit('/', 1)[0]]} | {top})
        for d in dirs:
            info = tarfile.TarInfo(d)
            info.type, info.mode = tarfile.DIRTYPE, 0o755
            tar.addfile(info)
        for n, d in sorted(files.items()):
            info = tarfile.TarInfo('%s/%s' % (top, n))
            info.size = len(d)
            info.mode = 0o755 if n.endswith('.sh') or n.startswith('bin/') or n == 'install.sh' else 0o644
            tar.addfile(info, io.BytesIO(d))
    return buf.getvalue()


def cmd_retag_image(a):
    """Same version, same programs, a different release-tag: what a -rN re-release looks like to the gate."""
    if not re.fullmatch(r'v[0-9]+(\.[0-9]+){3,4}-r[0-9]+', a.tag):
        raise SystemExit('tag %r is not v<VERSION>-rN' % a.tag)
    head, payload = read_image(a.img)
    files, top = bundle_files(payload)
    if 'release-tag' not in files:
        raise SystemExit('the bundle has no release-tag file')
    files['release-tag'] = (a.tag + '\n').encode()
    sums = files['SHA256SUMS'].decode().splitlines()
    digest = hashlib.sha256(files['release-tag']).hexdigest()
    out, seen = [], False
    for line in sums:
        if line.endswith('  release-tag'):
            line, seen = '%s  release-tag' % digest, True
        out.append(line)
    if not seen:
        out.append('%s  release-tag' % digest)
    files['SHA256SUMS'] = ('\n'.join(out) + '\n').encode()
    write_image(a.out, repack(files, top), head)
    return 0


def cmd_break_image(a):
    head, payload = read_image(a.img)
    if a.mode == 'corrupt':
        # One byte of the payload flips; the header keeps the digest of the good one.
        bad = bytearray(payload)
        bad[len(bad) // 2] ^= 0xFF
        line = IMG_MAGIC + ('%s\n%s\n%s\n' % (head['sha256'], head['prefix'], head['version'])).encode()
        with open(a.out, 'wb') as f:
            f.write(line.ljust(IMG_HEADER, b'\0') + bytes(bad))
        return 0
    if a.mode != 'requires':
        raise SystemExit('unknown mode %s' % a.mode)
    # A well-formed image (correct digests all the way down) whose generated stream-sync unit hard-requires
    # a unit the stock base does not ship: the 5.3.0.1 failure (var.mount) that the gate exists to catch.
    files, top = bundle_files(payload)
    script = files['boot-activate.sh'].decode()
    needle = 'Description=EngineX Stream Sync & Audio Analyzer Console\nAfter=local-fs.target\n'
    if needle not in script:
        raise SystemExit('boot-activate.sh no longer has the stream-sync unit the fixture edits')
    files['boot-activate.sh'] = script.replace(needle, needle + 'Requires=var.mount\n').encode()
    files['SHA256SUMS'] = ''.join('%s  %s\n' % (hashlib.sha256(d).hexdigest(), n)
                                  for n, d in sorted(files.items()) if n != 'SHA256SUMS').encode()
    write_image(a.out, repack(files, top), head)
    return 0


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split('\n')[0])
    sub = ap.add_subparsers(dest='cmd', required=True)
    p = sub.add_parser('image'); p.add_argument('img'); p.set_defaults(fn=cmd_image)
    p = sub.add_parser('unit-env'); p.add_argument('files', nargs='+'); p.add_argument('--root', default=''); p.set_defaults(fn=cmd_unit_env)
    p = sub.add_parser('unit-exec'); p.add_argument('files', nargs='+'); p.add_argument('--key', default='ExecStart'); p.set_defaults(fn=cmd_unit_exec)
    p = sub.add_parser('audit'); p.add_argument('root'); p.add_argument('--unit-dir', action='append')
    p.add_argument('--require-cmd', action='append', default=[]); p.set_defaults(fn=cmd_audit)
    p = sub.add_parser('retag-image'); p.add_argument('img'); p.add_argument('out'); p.add_argument('tag'); p.set_defaults(fn=cmd_retag_image)
    p = sub.add_parser('break-image'); p.add_argument('img'); p.add_argument('out'); p.add_argument('mode'); p.set_defaults(fn=cmd_break_image)
    a = ap.parse_args(argv)
    return a.fn(a) or 0


if __name__ == '__main__':
    sys.exit(main())
