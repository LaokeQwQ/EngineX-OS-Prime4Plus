"""Legacy build inputs and readers for upgrades from released images."""
import os
from pathlib import Path

LAB = os.environ.get('ENGINEX_LAB', '/root/build/sc5000-lab')  # Existing read-only firmware fixture.


def lab_engine(build, lab=LAB):
    """The lab's stock 5.4.0 Engine of a build ('gen1', 'sclive4', 'az04') in any of its layouts, or None."""
    tree = '5.4.0' if build == 'gen1' else '5.4.0-' + build
    for rel in (tree + '/tree/usr/Engine/Engine', 're-library/inputs/engine-5.4.0-' + build,
                '5.4.0/engine-5.4.0-' + build, *(['systemone-stock/rootfs/usr/Engine/Engine'] if build == 'az04' else [])):
        if (Path(lab) / rel).is_file():
            return Path(lab) / rel
    return None


DATA_NAME = 'sc5000-custom'  # Data layout in releases before the rename.
ALSA_FILE = '99-sc5000-custom.conf'  # Installed ALSA configs, accepted during migration.
SUITE = 'sc5000-suite'  # Older bundle executable.
IMAGE_DIR = '/etc/sc5000'  # Version and release-tag reader.


def path_is_dir(path):
    """Like Path(path).is_dir(), returning False on PermissionError (non-root probing /root/...)."""
    try:
        return Path(path).is_dir()
    except OSError:
        return False


def path_is_file(path):
    """Like Path(path).is_file(), returning False on PermissionError (non-root probing /root/...)."""
    try:
        return Path(path).is_file()
    except OSError:
        return False


def path_exists(path):
    """Like Path(path).exists(), returning False on PermissionError (non-root probing /root/...)."""
    try:
        return Path(path).exists()
    except OSError:
        return False


def _resolve_540_qrc(lab_root=None):
    """Resolve 5.4.0 QRC root from ENGINEX_QRC_DIR/ENGINEX_TEST_QRC or direct QRC path in ENGINEX_LAB."""
    env_qrc = os.environ.get('ENGINEX_QRC_DIR') or os.environ.get('ENGINEX_TEST_QRC')
    if env_qrc:
        return LabPath(env_qrc)
    if lab_root:
        root = LabPath(lab_root)
        if not (root / '5.4.0/qrc').is_dir():
            if (root / 'Skins/Embedded').is_dir():
                return root
            if (root / 'qrc/Skins/Embedded').is_dir():
                return root / 'qrc'
    return None


def qrc_dir(version='5.4.0', lab=None):
    """Return the QRC directory for *version*, honoring ENGINEX_QRC_DIR (and ENGINEX_TEST_QRC) for 5.4.0."""
    if version == '5.4.0':
        p = _resolve_540_qrc(LAB if lab is None else lab)
        if p is not None and p.is_dir():
            return p
    return lab_path(lab) / version / 'qrc'


class LabPath(type(Path())):
    """Path subclass that treats PermissionError as absent (non-root probing /root/...)
    and redirects <lab>/5.4.0/qrc[...] to ENGINEX_QRC_DIR (or direct QRC ENGINEX_LAB) when set."""
    _lab_root = None

    @classmethod
    def for_root(cls, root):
        obj = cls(root)
        obj._lab_root = str(Path(root))
        return obj

    def _remap(self, result):
        if self._lab_root:
            prefix = self._lab_root.rstrip('/') + '/5.4.0/qrc'
            s = str(result)
            if s == prefix or s.startswith(prefix + '/'):
                target = _resolve_540_qrc(self._lab_root)
                if target is not None:
                    rel = s[len(prefix) + 1:] if len(s) > len(prefix) else ''
                    return target / rel if rel else target
        if isinstance(result, LabPath):
            result._lab_root = self._lab_root
        return result

    def __truediv__(self, other):
        return self._remap(super().__truediv__(other))

    def joinpath(self, *other):
        return self._remap(super().joinpath(*other))

    def is_dir(self):
        try:
            return super().is_dir()
        except PermissionError:
            return False

    def is_file(self):
        try:
            return super().is_file()
        except PermissionError:
            return False

    def exists(self, *args, **kwargs):
        try:
            return super().exists(*args, **kwargs)
        except PermissionError:
            return False


def lab_path(root=None):
    return LabPath.for_root(LAB if root is None else root)


def managed_paths(managed):
    """Clear upper-layer files left by old released images before installing ours."""
    managed += sorted({p.replace('enginex', 'sc5000') for p in managed} - set(managed))
    # default/*-perf is retired (5.3.0.5, #298): no image ships it, so name it to drop old copies.
    # rb-bridge.service and enginex-deemixd.service moved in-process into stream-sync (3-in-1):
    # clear any stale multi-user.target.wants symlinks from upgrading Gen-1 /etc upper layers.
    return sorted(set(managed) | {'sc5000', 'sc5000/stems-runtime-prepare', 'enginex',
                                  'dnsmasq.d/sc5000-telemetry.conf', 'default/sc5000-perf', 'default/enginex-perf',
                                  'systemd/system/multi-user.target.wants/rb-bridge.service',
                                  'systemd/system/multi-user.target.wants/enginex-deemixd.service',
                                  'systemd/system/multi-user.target.wants/sc5000-deemixd.service'})
DATA_DIR = '/data/sc5000-custom'  # Legacy migration fixture or reader.
CUSTOM_ENV = 'SC5000_CUSTOM'  # Legacy migration fixture or reader.
ALSA_ENV = 'SC5000_ALSA_OVERLAY'  # Legacy migration fixture or reader.
DEEMIX_UNIT = 'enginex-sc5000-deemixd.service'  # Legacy migration fixture or reader.
DEEMIX = 'sc5000-deemixd'  # Legacy migration fixture or reader.
DROPIN = '99-sc5000.conf'  # Legacy migration fixture or reader.
ENGINE_SCRIPT = 'sc5000-engine-script'  # Legacy migration fixture or reader.
ASSIGNMENTS = 'sc5000-assignments'  # Legacy migration fixture or reader.
BOOT_CONVERTED = 'sc5000-boot-converted'  # Legacy migration fixture or reader.
TZ_NEWER = 'sc5000-tz-newer'  # Legacy migration fixture or reader.
PROJECT = 'sc5000'  # Legacy migration fixture or reader.
UI_HOOK_ENV = 'SC5000_UI_HOOK'  # Environment carried by an older runtime unit.
