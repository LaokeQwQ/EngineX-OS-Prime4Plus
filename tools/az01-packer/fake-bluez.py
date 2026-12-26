#!/usr/bin/env python3
"""Sandbox only, never shipped: a stand-in BlueZ on the sandbox's system bus so Engine sees one adapter and one
connected phone that streams A2DP and has an AVRCP player that is playing.

    python3 tools/az01-packer/fake-bluez.py <system bus socket> <log file> [http port, default 8097]

jog-scratch-sandbox.sh starts it inside the sandbox's namespaces (JOG_FAKE_BLUEZ=1) after the chroot's dbus-daemon. Every
call Engine makes and every property it sets is logged. The probe drives the phone over HTTP on 127.0.0.1:<port>:
/disconnect, /connect (the link), /pause, /play (the player), /state (a one-line summary). Host python3 with gi (Gio)."""
import json
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer

from gi.repository import Gio, GLib

SOCKET, LOG = sys.argv[1], sys.argv[2]
PORT = int(sys.argv[3]) if len(sys.argv) > 3 else 8097
ADAPTER = "/org/bluez/hci0"
DEVICE = ADAPTER + "/dev_02_00_00_00_00_01"
PLAYER = DEVICE + "/player0"
TRANSPORT = DEVICE + "/fd0"
A2DP_SOURCE, A2DP_SINK = "0000110a-0000-1000-8000-00805f9b34fb", "0000110b-0000-1000-8000-00805f9b34fb"
AVRCP_TARGET, AVRCP = "0000110c-0000-1000-8000-00805f9b34fb", "0000110e-0000-1000-8000-00805f9b34fb"

log_lock = threading.Lock()


def log(text):
    with log_lock, open(LOG, "a", encoding="utf-8") as f:
        f.write("%.3f %s\n" % (time.monotonic(), text))


def v(sig, value):
    return GLib.Variant(sig, value)


# Object path -> interface -> property -> (signature, value)
objects = {
    "/org/bluez": {"org.bluez.AgentManager1": {}, "org.bluez.ProfileManager1": {}},
    ADAPTER: {
        "org.bluez.Adapter1": {
            "Address": ("s", "02:00:00:00:00:00"), "AddressType": ("s", "public"), "Name": ("s", "sandbox"),
            "Alias": ("s", "sandbox"), "Class": ("u", 0x6c0414), "Powered": ("b", True), "Discoverable": ("b", False),
            "DiscoverableTimeout": ("u", 180), "Pairable": ("b", True), "PairableTimeout": ("u", 0),
            "Discovering": ("b", False), "UUIDs": ("as", [A2DP_SINK, AVRCP, AVRCP_TARGET]), "Modalias": ("s", "usb:v1D6Bp0246d0537"),
        },
        "org.bluez.Media1": {"SupportedUUIDs": ("as", [A2DP_SINK])},
    },
    DEVICE: {
        "org.bluez.Device1": {
            "Address": ("s", "02:00:00:00:00:01"), "AddressType": ("s", "public"), "Name": ("s", "Sandbox Phone"),
            "Alias": ("s", "Sandbox Phone"), "Class": ("u", 0x5a020c), "Icon": ("s", "phone"), "Paired": ("b", True),
            "Bonded": ("b", True), "Trusted": ("b", True), "Blocked": ("b", False), "LegacyPairing": ("b", False),
            "Connected": ("b", True), "ServicesResolved": ("b", True), "Adapter": ("o", ADAPTER),
            "UUIDs": ("as", [A2DP_SOURCE, AVRCP_TARGET, AVRCP]), "Modalias": ("s", "bluetooth:v004Cp7205d1610"),
        },
        "org.bluez.MediaControl1": {"Connected": ("b", True), "Player": ("o", PLAYER)},
    },
    PLAYER: {
        "org.bluez.MediaPlayer1": {
            "Name": ("s", "Music"), "Type": ("s", "Audio"), "Subtype": ("s", "Audio Book"), "Status": ("s", "playing"),
            "Position": ("u", 12000), "Device": ("o", DEVICE), "Browsable": ("b", False), "Searchable": ("b", False),
            "Track": ("a{sv}", {"Title": v("s", "Sandbox Song"), "Artist": v("s", "Sandbox"), "Album": v("s", "Sandbox"),
                                "Duration": v("u", 240000), "TrackNumber": v("u", 1), "NumberOfTracks": v("u", 1)}),
        },
    },
    TRANSPORT: {
        "org.bluez.MediaTransport1": {
            "Device": ("o", DEVICE), "UUID": ("s", A2DP_SOURCE), "Codec": ("y", 0), "Configuration": ("ay", [0x21, 0x15, 2, 53]),
            "State": ("s", "active"), "Volume": ("q", 100),
        },
    },
}

XML = """<node>
<interface name="org.freedesktop.DBus.ObjectManager">
  <method name="GetManagedObjects"><arg type="a{oa{sa{sv}}}" direction="out"/></method>
  <signal name="InterfacesAdded"><arg type="o"/><arg type="a{sa{sv}}"/></signal>
  <signal name="InterfacesRemoved"><arg type="o"/><arg type="as"/></signal>
</interface>
<interface name="org.freedesktop.DBus.Properties">
  <method name="Get"><arg type="s" direction="in"/><arg type="s" direction="in"/><arg type="v" direction="out"/></method>
  <method name="GetAll"><arg type="s" direction="in"/><arg type="a{sv}" direction="out"/></method>
  <method name="Set"><arg type="s" direction="in"/><arg type="s" direction="in"/><arg type="v" direction="in"/></method>
  <signal name="PropertiesChanged"><arg type="s"/><arg type="a{sv}"/><arg type="as"/></signal>
</interface>
<interface name="org.bluez.AgentManager1">
  <method name="RegisterAgent"><arg type="o" direction="in"/><arg type="s" direction="in"/></method>
  <method name="UnregisterAgent"><arg type="o" direction="in"/></method>
  <method name="RequestDefaultAgent"><arg type="o" direction="in"/></method>
</interface>
<interface name="org.bluez.ProfileManager1">
  <method name="RegisterProfile"><arg type="o" direction="in"/><arg type="s" direction="in"/><arg type="a{sv}" direction="in"/></method>
  <method name="UnregisterProfile"><arg type="o" direction="in"/></method>
</interface>
<interface name="org.bluez.Adapter1">
  <method name="StartDiscovery"/><method name="StopDiscovery"/>
  <method name="RemoveDevice"><arg type="o" direction="in"/></method>
  <method name="SetDiscoveryFilter"><arg type="a{sv}" direction="in"/></method>
  <method name="GetDiscoveryFilters"><arg type="as" direction="out"/></method>
</interface>
<interface name="org.bluez.Media1">
  <method name="RegisterEndpoint"><arg type="o" direction="in"/><arg type="a{sv}" direction="in"/></method>
  <method name="UnregisterEndpoint"><arg type="o" direction="in"/></method>
  <method name="RegisterPlayer"><arg type="o" direction="in"/><arg type="a{sv}" direction="in"/></method>
  <method name="UnregisterPlayer"><arg type="o" direction="in"/></method>
  <method name="RegisterApplication"><arg type="o" direction="in"/><arg type="a{sv}" direction="in"/></method>
  <method name="UnregisterApplication"><arg type="o" direction="in"/></method>
</interface>
<interface name="org.bluez.Device1">
  <method name="Connect"/><method name="Disconnect"/><method name="Pair"/><method name="CancelPairing"/>
  <method name="ConnectProfile"><arg type="s" direction="in"/></method>
  <method name="DisconnectProfile"><arg type="s" direction="in"/></method>
</interface>
<interface name="org.bluez.MediaControl1">
  <method name="Play"/><method name="Pause"/><method name="Stop"/><method name="Next"/><method name="Previous"/>
  <method name="VolumeUp"/><method name="VolumeDown"/><method name="FastForward"/><method name="Rewind"/>
</interface>
<interface name="org.bluez.MediaPlayer1">
  <method name="Play"/><method name="Pause"/><method name="Stop"/><method name="Next"/><method name="Previous"/>
  <method name="FastForward"/><method name="Rewind"/><method name="Press"><arg type="y" direction="in"/></method>
  <method name="Hold"><arg type="y" direction="in"/></method><method name="Release"/>
</interface>
<interface name="org.bluez.MediaTransport1">
  <method name="Acquire"><arg type="h" direction="out"/><arg type="q" direction="out"/><arg type="q" direction="out"/></method>
  <method name="TryAcquire"><arg type="h" direction="out"/><arg type="q" direction="out"/><arg type="q" direction="out"/></method>
  <method name="Release"/>
</interface>
</node>"""
NODE = Gio.DBusNodeInfo.new_for_xml(XML)
IFACE = {i.name: i for i in NODE.interfaces}
conn = None


def props_variant(path, iface):
    return {k: v(sig, val) if not isinstance(val, GLib.Variant) else val for k, (sig, val) in objects[path][iface].items()}


def managed():
    out = {}
    for path, ifaces in objects.items():
        out[path] = {name: props_variant(path, name) for name in ifaces}
    return v("(a{oa{sa{sv}}})", (out,))


def set_prop(path, iface, name, value, why):
    sig = objects[path][iface][name][0]
    objects[path][iface][name] = (sig, value)
    log("CHANGE %s %s.%s=%r (%s)" % (path, iface, name, value, why))
    conn.emit_signal(None, path, "org.freedesktop.DBus.Properties", "PropertiesChanged",
                     v("(sa{sv}as)", (iface, {name: v(sig, value)}, [])))


def set_connected(on, why):
    if objects[DEVICE]["org.bluez.Device1"]["Connected"][1] == on:
        return
    set_prop(DEVICE, "org.bluez.Device1", "Connected", on, why)
    set_prop(DEVICE, "org.bluez.MediaControl1", "Connected", on, why)
    set_prop(DEVICE, "org.bluez.Device1", "ServicesResolved", on, why)
    if on:
        for path in (PLAYER, TRANSPORT):
            ifaces = REMOVED.pop(path, None)
            if ifaces:
                objects[path] = ifaces
                conn.emit_signal(None, "/", "org.freedesktop.DBus.ObjectManager", "InterfacesAdded",
                                 v("(oa{sa{sv}})", (path, {n: props_variant(path, n) for n in ifaces})))
    else:
        for path in (TRANSPORT, PLAYER):
            if path in objects:
                REMOVED[path] = objects.pop(path)
                conn.emit_signal(None, "/", "org.freedesktop.DBus.ObjectManager", "InterfacesRemoved",
                                 v("(oas)", (path, list(REMOVED[path]))))


REMOVED = {}


def set_status(status, why):
    if PLAYER in objects:
        set_prop(PLAYER, "org.bluez.MediaPlayer1", "Status", status, why)


def on_call(connection, sender, path, iface, method, params, invocation):
    log("CALL %s %s.%s%s from %s" % (path, iface, method, params.unpack() if params else "()", sender))
    if iface == "org.freedesktop.DBus.ObjectManager" and method == "GetManagedObjects":
        return invocation.return_value(managed())
    if iface == "org.freedesktop.DBus.Properties":
        if path not in objects:
            return invocation.return_dbus_error("org.freedesktop.DBus.Error.UnknownObject", path)
        if method == "GetAll":
            name = params.unpack()[0]
            return invocation.return_value(v("(a{sv})", (props_variant(path, name) if name in objects[path] else {},)))
        if method == "Get":
            name, prop = params.unpack()
            sig, val = objects[path][name][prop]
            return invocation.return_value(v("(v)", (v(sig, val),)))
        if method == "Set":
            name, prop, value = params.unpack()
            set_prop(path, name, prop, value, "Set by Engine")
            return invocation.return_value(None)
    if iface == "org.bluez.Device1" and method == "Disconnect":
        set_connected(False, "Device1.Disconnect")
    elif iface == "org.bluez.Device1" and method == "Connect":
        set_connected(True, "Device1.Connect")
    elif iface in ("org.bluez.MediaPlayer1", "org.bluez.MediaControl1") and method in ("Play", "Pause", "Stop"):
        set_status({"Play": "playing", "Pause": "paused", "Stop": "stopped"}[method], iface + "." + method)
    elif iface == "org.bluez.MediaTransport1" and method in ("Acquire", "TryAcquire"):
        return invocation.return_dbus_error("org.bluez.Error.NotAvailable", "sandbox has no audio stream")
    elif iface == "org.bluez.Adapter1" and method == "GetDiscoveryFilters":
        return invocation.return_value(v("(as)", ([],)))
    invocation.return_value(None)


def ifaces_at(path):
    names = ["org.freedesktop.DBus.Properties"]
    if path == "/":
        names.append("org.freedesktop.DBus.ObjectManager")
    names += list(objects.get(path, {}))
    names += list(REMOVED.get(path, {}))
    return names


class Http(BaseHTTPRequestHandler):
    def do_GET(self):
        cmd = self.path.strip("/").split("?")[0]
        actions = {"disconnect": lambda: set_connected(False, "probe"), "connect": lambda: set_connected(True, "probe"),
                   "pause": lambda: set_status("paused", "probe"), "play": lambda: set_status("playing", "probe")}
        if cmd in actions:
            GLib.idle_add(lambda: (actions[cmd](), False)[1])
            log("HTTP " + cmd)
        state = {"connected": objects[DEVICE]["org.bluez.Device1"]["Connected"][1],
                 "status": objects[PLAYER]["org.bluez.MediaPlayer1"]["Status"][1] if PLAYER in objects else "-"}
        body = json.dumps(state).encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


def main():
    global conn
    conn = Gio.DBusConnection.new_for_address_sync(
        "unix:path=" + SOCKET,
        Gio.DBusConnectionFlags.AUTHENTICATION_CLIENT | Gio.DBusConnectionFlags.MESSAGE_BUS_CONNECTION, None, None)
    # One subtree handler serves every path, so objects can come and go.
    def enumerate_nodes(connection, sender, path):
        return [p[len("/"):].split("/")[0] for p in objects] if path == "/" else []

    def introspect(connection, sender, path, node):
        full = "/" + node if node else "/"
        return [IFACE[n] for n in ifaces_at(full) if n in IFACE]

    def dispatch(connection, sender, path, iface, node):
        return on_call
    # Plain registration per path (Gio's Python bindings do not expose subtree registration).
    for path in ["/", "/org", "/org/bluez", ADAPTER, DEVICE, PLAYER, TRANSPORT]:
        for name in ifaces_at(path):
            if name in IFACE:
                conn.register_object(path, IFACE[name], on_call, None, None)
    owned = threading.Event()
    Gio.bus_own_name_on_connection(conn, "org.bluez", Gio.BusNameOwnerFlags.NONE,
                                   lambda *a: (owned.set(), log("OWN org.bluez")), lambda *a: log("LOST org.bluez"))
    threading.Thread(target=HTTPServer(("127.0.0.1", PORT), Http).serve_forever, daemon=True).start()
    log("READY http=%d" % PORT)
    GLib.MainLoop().run()


if __name__ == "__main__":
    main()
