"""Sandbox only: stands in for the deck's drive service (edisksd), which quits without udev, so the real Engine sees USB
drives appear, be ejected and be pulled. Runs on the host's Python inside the sandbox's mount namespace.
  python3 edisksd_fixture.py <root> <folder with one folder per drive> <http port> [drive plugged in at the start ...]
GET /plug?<drive> puts a drive in, /pull?<drive> takes it out without asking (the files go first, then the service says so).
Engine itself calls Mount and Unmount (its eject)."""
import subprocess
import sys
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

import dbus
import dbus.service
from dbus.mainloop.glib import DBusGMainLoop
from gi.repository import GLib

NAME, ROOT = "io.github.inmusicdev.edisksd", "/io/github/inmusicdev/edisksd"
BLOCK, FS, PROPS, OM = NAME + ".Block", NAME + ".Filesystem", "org.freedesktop.DBus.Properties", "org.freedesktop.DBus.ObjectManager"


def raw(text):
    return dbus.ByteArray(text.encode() + b"\0")


class Drive(dbus.service.Object):
    def __init__(self, bus, root, source, number):
        self.name, self.root, self.source, self.number, self.mounted = source.name, root, source, number, False
        self.path = f"{ROOT}/sd{chr(97 + number)}1"
        super().__init__(bus, self.path)

    def values(self):
        node = f"/dev/sd{chr(97 + self.number)}1"
        points = dbus.Array([raw(f"/media/{self.name}")] if self.mounted else [], signature="ay")
        return dbus.Dictionary({
            BLOCK: dbus.Dictionary({"Device": raw(node), "DeviceLinks": dbus.Array([raw("/dev/disk/by-label/" + self.name)], signature="ay"),
                                    "DeviceNumber": dbus.UInt64(2048 + 16 * self.number + 1), "HintIgnore": False, "ReadOnly": False, "Removable": True,
                                    "Media": "", "ConnectionBus": "usb", "Size": dbus.UInt64(32 << 30),
                                    "SysPath": f"/sys/devices/platform/usb/{self.number}/block/sda/sda1"}, signature="sv"),
            FS: dbus.Dictionary({"Label": self.name, "Type": "vfat", "UUID": f"C20A-000{self.number}", "Mountpoints": points}, signature="sv"),
        }, signature="sa{sv}")

    def folder(self):
        return Path(self.root) / "media" / self.name

    @dbus.service.method(FS, in_signature="a{sv}", out_signature="s")
    def Mount(self, options):
        print("mount", self.name, flush=True)
        if not self.mounted:
            self.folder().mkdir(parents=True, exist_ok=True)
            subprocess.run(["mount", "--bind", str(self.source), str(self.folder())], check=True)
            self.mounted = True
            self.PropertiesChanged(FS, {"Mountpoints": self.values()[FS]["Mountpoints"]}, [])
        return f"/media/{self.name}"

    def drop(self):
        if self.mounted:
            subprocess.run(["umount", "-l", str(self.folder())], check=False)
            self.folder().rmdir()
            self.mounted = False

    @dbus.service.method(FS, in_signature="a{sv}")
    def Unmount(self, options):
        print("unmount", self.name, flush=True)
        self.drop()
        self.PropertiesChanged(FS, {"Mountpoints": self.values()[FS]["Mountpoints"]}, [])

    @dbus.service.method(PROPS, in_signature="ss", out_signature="v")
    def Get(self, interface, name):
        return self.values()[interface][name]

    @dbus.service.method(PROPS, in_signature="s", out_signature="a{sv}")
    def GetAll(self, interface):
        return self.values()[interface]

    @dbus.service.signal(PROPS, signature="sa{sv}as")
    def PropertiesChanged(self, interface, changed, invalidated):
        pass


class Manager(dbus.service.Object):
    def __init__(self, bus, root, drives):
        super().__init__(bus, "/")  # edisksd's object manager is at the root, its drives are below ROOT
        self.bus, self.root, self.sources, self.drives = bus, root, sorted(p for p in Path(drives).iterdir() if p.is_dir()), {}

    @dbus.service.method(OM, out_signature="a{oa{sa{sv}}}")
    def GetManagedObjects(self):
        return dbus.Dictionary({dbus.ObjectPath(d.path): d.values() for d in self.drives.values()}, signature="oa{sa{sv}}")

    @dbus.service.signal(OM, signature="oa{sa{sv}}")
    def InterfacesAdded(self, path, interfaces):
        pass

    @dbus.service.signal(OM, signature="oas")
    def InterfacesRemoved(self, path, interfaces):
        pass

    def plug(self, name):
        number = [p.name for p in self.sources].index(name)
        if name not in self.drives:
            d = self.drives[name] = Drive(self.bus, self.root, self.sources[number], number)
            self.InterfacesAdded(dbus.ObjectPath(d.path), d.values())
        print("plugged", name, flush=True)

    def pull(self, name):
        d = self.drives.pop(name, None)
        if d:
            d.drop()
            self.InterfacesRemoved(dbus.ObjectPath(d.path), [BLOCK, FS])
            d.remove_from_connection()
        print("pulled", name, flush=True)


def main(root, drives, port, *start):
    DBusGMainLoop(set_as_default=True)
    # DBus unix addresses are ASCII percent-encoded. Do not use str.isalnum here:
    # it accepts non-ASCII Unicode characters and can break paths with non-ASCII roots.
    safe = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_/.*"
    where = "".join(chr(b) if b in safe else f"%{b:02X}" for b in f"{root}/run/dbus/system_bus_socket".encode("utf-8"))  # a "+" in a folder's name is no address
    bus = dbus.bus.BusConnection(f"unix:path={where}")
    held = dbus.service.BusName(NAME, bus)  # noqa: F841 (the name goes with the object)
    manager = Manager(bus, root, drives)
    for name in start:
        manager.plug(name)

    class Control(BaseHTTPRequestHandler):
        def do_GET(self):
            what, _, name = self.path.lstrip("/").partition("?")
            if what in ("plug", "pull"):
                GLib.idle_add(getattr(manager, what), name)
            self.send_response(200)
            self.end_headers()

        def log_message(self, *args):
            pass
    threading.Thread(target=HTTPServer(("127.0.0.1", int(port)), Control).serve_forever, daemon=True).start()
    print("ready", flush=True)
    GLib.MainLoop().run()


if __name__ == "__main__":
    main(*sys.argv[1:])
