#!/usr/bin/env python3
"""Sandbox only, never shipped: a stand-in ConnMan on the sandbox's system bus, with one wired network that is online. Without it Engine
takes the deck for offline and opens no streaming source.

    python3 tools/az01-packer/fake-connman.py <system bus socket> <log file> [<state file>]

<state file> holds what the network is, read again while Engine runs: "online" (default), "ready" (an address but no internet: a
cable to another player, or Wi-Fi without a way out) or "idle" (nothing connected). A change is told as ConnMan tells it.

Engine also asks http://ipv4.connman.inmusicbrands.com/ for the header "x-connman-status: online"; the sandbox points that name at
127.0.0.1, where tidal-stems-mock.py answers it. Host python3 with gi (Gio)."""
import ctypes
import sys
import time

from gi.repository import Gio, GLib

SOCKET, LOG = sys.argv[1], sys.argv[2]
STATE_FILE = sys.argv[3] if len(sys.argv) > 3 else None
TECHNOLOGY, SERVICE = "/net/connman/technology/ethernet", "/net/connman/service/ethernet_020000000001_cable"
MANAGER_STATE = {"State": GLib.Variant("s", "online"), "OfflineMode": GLib.Variant("b", False), "SessionMode": GLib.Variant("b", False)}
WIRED = {"Name": GLib.Variant("s", "Wired"), "Type": GLib.Variant("s", "ethernet"), "Powered": GLib.Variant("b", True),
         "Connected": GLib.Variant("b", True), "Tethering": GLib.Variant("b", False)}
IPV4 = {"Method": GLib.Variant("s", "dhcp"), "Address": GLib.Variant("s", "192.0.2.10"), "Netmask": GLib.Variant("s", "255.255.255.0"),
        "Gateway": GLib.Variant("s", "192.0.2.1")}
CABLE = {"Type": GLib.Variant("s", "ethernet"), "Security": GLib.Variant("as", []), "State": GLib.Variant("s", "online"), "Name": GLib.Variant("s", "Wired"),
         "Favorite": GLib.Variant("b", True), "Immutable": GLib.Variant("b", False), "AutoConnect": GLib.Variant("b", True), "Strength": GLib.Variant("y", 100),
         "Nameservers": GLib.Variant("as", ["192.0.2.1"]), "Nameservers.Configuration": GLib.Variant("as", []), "Domains": GLib.Variant("as", []),
         "IPv4": GLib.Variant("a{sv}", IPV4), "IPv4.Configuration": GLib.Variant("a{sv}", {"Method": GLib.Variant("s", "dhcp")}),
         "IPv6": GLib.Variant("a{sv}", {}), "IPv6.Configuration": GLib.Variant("a{sv}", {"Method": GLib.Variant("s", "off")}),
         "Ethernet": GLib.Variant("a{sv}", {"Method": GLib.Variant("s", "auto"), "Interface": GLib.Variant("s", "eth0"),
                                              "Address": GLib.Variant("s", "02:00:00:00:00:01"), "MTU": GLib.Variant("q", 1500)}),
         "Proxy": GLib.Variant("a{sv}", {"Method": GLib.Variant("s", "direct")}), "Provider": GLib.Variant("a{sv}", {})}
XML = """<node>
<interface name="net.connman.Manager">
 <method name="GetProperties"><arg type="a{sv}" direction="out"/></method>
 <method name="SetProperty"><arg type="s" direction="in"/><arg type="v" direction="in"/></method>
 <method name="GetTechnologies"><arg type="a(oa{sv})" direction="out"/></method>
 <method name="GetServices"><arg type="a(oa{sv})" direction="out"/></method>
 <method name="RegisterAgent"><arg type="o" direction="in"/></method>
 <method name="UnregisterAgent"><arg type="o" direction="in"/></method>
 <signal name="PropertyChanged"><arg type="s"/><arg type="v"/></signal>
</interface>
<interface name="net.connman.Technology">
 <method name="GetProperties"><arg type="a{sv}" direction="out"/></method>
 <method name="SetProperty"><arg type="s" direction="in"/><arg type="v" direction="in"/></method>
 <method name="Scan"/>
</interface>
<interface name="net.connman.Service">
 <method name="GetProperties"><arg type="a{sv}" direction="out"/></method>
 <method name="SetProperty"><arg type="s" direction="in"/><arg type="v" direction="in"/></method>
 <method name="Connect"/><method name="Disconnect"/><method name="Remove"/>
</interface>
</node>"""


def state():
    try:
        with open(STATE_FILE, encoding="utf-8") as f:
            return f.read().strip() or "online"
    except (OSError, TypeError):
        return "online"


def become(now):
    MANAGER_STATE["State"] = CABLE["State"] = GLib.Variant("s", now)
    WIRED["Connected"] = GLib.Variant("b", now != "idle")
    if now == "ready":  # what ConnMan gives itself on a cable without DHCP
        CABLE["IPv4"] = GLib.Variant("a{sv}", {"Method": GLib.Variant("s", "auto"), "Address": GLib.Variant("s", "169.254.10.1"), "Netmask": GLib.Variant("s", "255.255.0.0")})
    else:
        CABLE["IPv4"] = GLib.Variant("a{sv}", IPV4 if now == "online" else {})


def follow():
    now = state()
    if now != MANAGER_STATE["State"].unpack():
        become(now)
        with open(LOG, "a", encoding="utf-8") as f:
            f.write("%.3f state %s\n" % (time.monotonic(), now))
        changed = "PropertyChanged"
        bus.emit_signal(None, SERVICE, "net.connman.Service", changed, GLib.Variant("(sv)", ("State", CABLE["State"])))
        bus.emit_signal(None, SERVICE, "net.connman.Service", changed, GLib.Variant("(sv)", ("IPv4", CABLE["IPv4"])))
        bus.emit_signal(None, TECHNOLOGY, "net.connman.Technology", changed, GLib.Variant("(sv)", ("Connected", WIRED["Connected"])))
        bus.emit_signal(None, "/", "net.connman.Manager", changed, GLib.Variant("(sv)", ("State", MANAGER_STATE["State"])))
    return True


def call(_bus, _sender, path, interface, method, args, invocation):
    with open(LOG, "a", encoding="utf-8") as f:
        f.write("%.3f %s %s.%s %s\n" % (time.monotonic(), path, interface, method, args.print_(False)[:200]))
    out = None
    if method == "GetProperties":
        out = GLib.Variant("(a{sv})", ({"net.connman.Manager": MANAGER_STATE, "net.connman.Technology": WIRED, "net.connman.Service": CABLE}[interface],))
    elif method == "GetTechnologies":
        out = GLib.Variant("(a(oa{sv}))", ([(TECHNOLOGY, WIRED)],))
    elif method == "GetServices":
        out = GLib.Variant("(a(oa{sv}))", ([(SERVICE, CABLE)],))
    invocation.return_value(out)


become(state())
ctypes.CDLL(None).prctl(15, b"connmand", 0, 0, 0)  # PR_SET_NAME: Engine looks for the daemon by its name
flags = Gio.DBusConnectionFlags.AUTHENTICATION_CLIENT | Gio.DBusConnectionFlags.MESSAGE_BUS_CONNECTION
bus = Gio.DBusConnection.new_for_address_sync("unix:path=" + SOCKET, flags, None, None)
interfaces = {i.name: i for i in Gio.DBusNodeInfo.new_for_xml(XML).interfaces}
for path, name in (("/", "net.connman.Manager"), (TECHNOLOGY, "net.connman.Technology"), (SERVICE, "net.connman.Service")):
    bus.register_object(path, interfaces[name], call, None, None)
owned = bus.call_sync("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName",
                      GLib.Variant("(su)", ("net.connman", 0)), None, Gio.DBusCallFlags.NONE, -1, None).unpack()[0]
if owned != 1:
    sys.exit("net.connman is not ours: %d" % owned)
if STATE_FILE:
    GLib.timeout_add(300, follow)
GLib.MainLoop().run()
