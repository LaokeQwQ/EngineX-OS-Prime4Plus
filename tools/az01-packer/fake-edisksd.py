#!/usr/bin/env python3
"""Sandbox only (browse-storm.sh), never shipped: a stand-in for edisksd, the deck's disk service, with USB drives that can be put in,
ejected and pulled at any moment. The stock edisksd needs udev and real devices; Engine only sees the D-Bus side of it.

    python3 fake-edisksd.py <system bus socket> <sandbox root> <work dir> <port> [--prepare <program in the sandbox>] NAME=<FAT image> ...

Engine learns of a drive from InterfacesAdded, asks Filesystem.Mount, and ejects with Filesystem.Unmount. The drive is a copy of the
image, loop-mounted at /media/NAME of the sandbox, inside its mount namespace. A pulled drive is gone as a real one is: the copy is cut
to nothing under the mount (reads fail with EIO), InterfacesRemoved is sent and the mount is let go lazily.
--prepare runs "<program> --mount-path /media/NAME" before the answer to Mount, as the edisksd hook runs rb-bridge.

The probe drives it over HTTP on 127.0.0.1:<port>: /plug?d=NAME /pull?d=NAME /state. Host python3 with gi (Gio)."""
import http.server
import json
import os
import subprocess
import sys
import threading
import time
import urllib.parse

from gi.repository import Gio, GLib

BUS = "io.github.inmusicdev.edisksd"
BLOCK, FILESYSTEM, MANAGER = BUS + ".Block", BUS + ".Filesystem", "org.freedesktop.DBus.ObjectManager"
ROOT_PATH = "/"
XML = """<node>
<interface name="org.freedesktop.DBus.ObjectManager">
 <method name="GetManagedObjects"><arg type="a{oa{sa{sv}}}" direction="out"/></method>
 <signal name="InterfacesAdded"><arg type="o"/><arg type="a{sa{sv}}"/></signal>
 <signal name="InterfacesRemoved"><arg type="o"/><arg type="as"/></signal>
</interface>
<interface name="io.github.inmusicdev.edisksd.Block">
 <property name="Device" type="ay" access="read"/><property name="DeviceLinks" type="aay" access="read"/>
 <property name="DeviceNumber" type="t" access="read"/><property name="HintIgnore" type="b" access="read"/>
 <property name="ReadOnly" type="b" access="read"/><property name="Removable" type="b" access="read"/>
 <property name="Size" type="t" access="read"/><property name="SysPath" type="ay" access="read"/>
</interface>
<interface name="io.github.inmusicdev.edisksd.Filesystem">
 <method name="Mount"><arg type="a{sv}" direction="in"/><arg type="s" direction="out"/></method>
 <method name="Unmount"><arg type="a{sv}" direction="in"/></method>
 <property name="Label" type="s" access="read"/><property name="Mountpoints" type="aay" access="read"/>
 <property name="Type" type="s" access="read"/><property name="UUID" type="s" access="read"/>
</interface>
</node>"""

args = sys.argv[1:]
prepare = None
if "--prepare" in args:
    at = args.index("--prepare")
    prepare = args[at + 1]
    del args[at:at + 2]
SOCKET, ROOT, WORK, PORT = args[0], args[1], args[2], int(args[3])
t0 = time.monotonic()
log_lock = threading.Lock()


def log(text):
    with log_lock, open(WORK + "/edisksd.log", "a", encoding="utf-8") as f:
        f.write("%.3f %s\n" % (time.monotonic() - t0, text))


class Drive:
    def __init__(self, number, name, image):
        self.name, self.image = name, image
        self.copy = "%s/%s.img" % (WORK, name)
        self.node = "sd%s1" % "abcdefgh"[number]
        self.path = "%sio/github/inmusicdev/edisksd/block/%s" % (ROOT_PATH, self.node)
        self.number = os.makedev(8, 16 * number + 1)
        self.point = "/media/" + name
        self.lock = threading.RLock()
        self.plugged = self.mounted = False
        self.ids = []

    def fields(self, interface):
        if interface == BLOCK:
            return {"Device": GLib.Variant("ay", ("/dev/" + self.node).encode()), "DeviceLinks": GLib.Variant("aay", []),
                    "DeviceNumber": GLib.Variant("t", self.number), "HintIgnore": GLib.Variant("b", False), "ReadOnly": GLib.Variant("b", False),
                    "Removable": GLib.Variant("b", True), "Size": GLib.Variant("t", os.path.getsize(self.image)),
                    "SysPath": GLib.Variant("ay", ("/sys/devices/usb/%s" % self.node).encode())}
        return {"Label": GLib.Variant("s", self.name), "Mountpoints": GLib.Variant("aay", [self.point.encode()] if self.mounted else []),
                "Type": GLib.Variant("s", "vfat"), "UUID": GLib.Variant("s", "57%02X-%04X" % (self.number & 255, self.number * 7 & 0xFFFF))}

    def interfaces(self):
        return {i: self.fields(i) for i in (BLOCK, FILESYSTEM)}

    def changed(self):
        bus.emit_signal(None, self.path, "org.freedesktop.DBus.Properties", "PropertiesChanged",
                        GLib.Variant("(sa{sv}as)", (FILESYSTEM, {"Mountpoints": self.fields(FILESYSTEM)["Mountpoints"]}, [])))

    def plug(self):
        with self.lock:
            if self.plugged:
                return "in already"
            subprocess.run(["cp", "--sparse=always", self.image, self.copy + ".new"], check=True)
            os.replace(self.copy + ".new", self.copy)  # a new file: a mount of the pulled one may still be held open
            self.plugged = True
            for i in (BLOCK, FILESYSTEM):
                self.ids.append(bus.register_object(self.path, interfaces[i], self.call, lambda _b, _s, _p, i, n: self.fields(i)[n], None))
            log("plug %s" % self.name)
            bus.emit_signal(None, ROOT_PATH, MANAGER, "InterfacesAdded", GLib.Variant("(oa{sa{sv}})", (self.path, self.interfaces())))
        return "in"

    def pull(self):
        if not self.plugged:
            return "out already"
        # Not under the lock: a real drive does not wait until its mount is through either.
        was = "mounted" if self.mounted else "not mounted"
        if self.mounted:
            os.truncate(self.copy, 0)
        self.plugged = False
        for i in self.ids:
            bus.unregister_object(i)
        self.ids = []
        log("pull %s (%s)" % (self.name, was))
        bus.emit_signal(None, ROOT_PATH, MANAGER, "InterfacesRemoved", GLib.Variant("(oas)", (self.path, [BLOCK, FILESYSTEM])))
        with self.lock:
            if self.mounted:
                subprocess.run(["umount", "-l", ROOT + self.point], check=False)
                self.mounted = False
                self.rmdir()
        return "out, " + was

    def rmdir(self):
        try:
            os.rmdir(ROOT + self.point)
        except OSError as e:
            log("rmdir %s: %s" % (self.point, e))

    def call(self, _bus, _sender, _path, _interface, method, _args, invocation):
        threading.Thread(target=self.mount if method == "Mount" else self.unmount, args=(invocation,), daemon=True).start()

    def fail(self, invocation, error, text):
        log("%s: %s" % (self.name, text))
        invocation.return_dbus_error(BUS + "." + error, text)

    def mount(self, invocation):
        with self.lock:
            if self.mounted:
                return self.fail(invocation, "AlreadyMounted", "Already mounted")
            if not self.plugged:
                return self.fail(invocation, "Failed", "no medium")
            os.makedirs(ROOT + self.point, exist_ok=True)
            r = subprocess.run(["mount", "-t", "vfat", "-o", "loop,nosuid,nodev,noexec,utf8=1,shortname=mixed,errors=continue", self.copy, ROOT + self.point],
                               capture_output=True, text=True)
            if r.returncode:
                return self.fail(invocation, "Failed", "mount: " + r.stderr.strip())
            if prepare and os.path.isdir(ROOT + self.point + "/PIONEER"):
                r = subprocess.run(["chroot", ROOT, "/usr/bin/env", "ENGINEX_HOOK_REMAINING_MS=17000", prepare, "--mount-path", self.point],
                                   capture_output=True, text=True, timeout=30)
                log("prepare %s: %d %s" % (self.name, r.returncode, (r.stdout + r.stderr).strip()[-300:].replace("\n", " / ")))
            self.mounted = True
        log("mount %s" % self.name)
        invocation.return_value(GLib.Variant("(s)", (self.point,)))
        if self.plugged:
            self.changed()
        else:  # pulled while it was being mounted
            with self.lock:
                subprocess.run(["umount", "-l", ROOT + self.point], check=False)
                self.mounted = False
                self.rmdir()

    def unmount(self, invocation):
        with self.lock:
            if not self.mounted:
                return self.fail(invocation, "NotMounted", "Not mounted")
            r = None
            for _ in range(10):
                r = subprocess.run(["umount", ROOT + self.point], capture_output=True, text=True)
                if not r.returncode:
                    break
                time.sleep(0.1)
            if r.returncode:
                return self.fail(invocation, "Failed", "umount: " + r.stderr.strip())
            self.mounted = False
            self.rmdir()
        log("unmount %s" % self.name)
        invocation.return_value(None)
        if self.plugged:
            self.changed()


def managed(_bus, _sender, _path, _interface, _method, _args, invocation):
    log("GetManagedObjects at " + _path)
    invocation.return_value(GLib.Variant("(a{oa{sa{sv}}})", ({d.path: d.interfaces() for d in drives.values() if d.plugged},)))


class Control(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        url = urllib.parse.urlsplit(self.path)
        d = drives.get(urllib.parse.parse_qs(url.query).get("d", [""])[0])
        said = {"/plug": lambda: d.plug(), "/pull": lambda: d.pull(), "/state": lambda: ""}.get(url.path, lambda: "unknown")
        try:
            said = said()
        except (OSError, AttributeError, subprocess.CalledProcessError) as e:
            log("control %s: %s" % (self.path, e))
            said = "error"
        body = json.dumps({"said": said, "in": [x.name for x in drives.values() if x.plugged],
                           "mounted": [x.name for x in drives.values() if x.mounted]}).encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


flags = Gio.DBusConnectionFlags.AUTHENTICATION_CLIENT | Gio.DBusConnectionFlags.MESSAGE_BUS_CONNECTION
bus = Gio.DBusConnection.new_for_address_sync("unix:path=" + SOCKET, flags, None, None)
interfaces = {i.name: i for i in Gio.DBusNodeInfo.new_for_xml(XML).interfaces}
drives = {}
for spec in args[4:]:
    drive_name, _, file = spec.partition("=")
    drives[drive_name] = Drive(len(drives), drive_name, file)
bus.register_object(ROOT_PATH, interfaces[MANAGER], managed, None, None)
owned = bus.call_sync("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName",
                      GLib.Variant("(su)", (BUS, 0)), None, Gio.DBusCallFlags.NONE, -1, None).unpack()[0]
if owned != 1:
    sys.exit("%s is not ours: %d" % (BUS, owned))
threading.Thread(target=http.server.ThreadingHTTPServer(("127.0.0.1", PORT), Control).serve_forever, daemon=True).start()
log("ready with " + " ".join(drives))
GLib.MainLoop().run()
