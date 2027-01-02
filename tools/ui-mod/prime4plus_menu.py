"""Group the final JC11S Control Center rows before localization, not a second settings UI.

Each boundary names an untranslated row in Engine 5.4 or an injected EngineX
object. A changed or missing boundary is a pack error, never a partial menu.
Stock controls stay alive with their native bindings. Only the current section's
additional controls need to be instantiated. All groups use the same Flickable
and native controls, including when a rotary encoder scrolls a long page.
"""

from collections import Counter
import itertools
import json
from pathlib import Path
import re
import textwrap

HERE = Path(__file__).resolve().parent

# Compact navigation captions are contextual: e.g. "Performance" means system
# resource policy here, not the existing "Performance" (deck) display mode.
TITLES = {
    # Stable section name: Simplified Chinese, Traditional Chinese, Spanish.
    "General": ("常用", "常用", "General"),
    "Roll": ("Roll", "Roll", "Roll"),
    "Key Play": ("Key Play", "Key Play", "Key Play"),
    "Stem FX": ("分轨效果", "分軌效果", "FX de Stems"),
    "A/B Radar": ("双盘雷达", "雙盤雷達", "Radar A/B"),
    "Mix History": ("混音记录", "混音記錄", "Historial"),
    "Tempo": ("速度同步", "速度同步", "Tempo"),
    "FX": ("效果器", "效果器", "FX"),
    "Decks": ("盘面", "盤面", "Decks"),
    "Display": ("显示", "顯示", "Pantalla"),
    "Mode keys": ("模式键", "模式鍵", "Modos"),
    "Custom pads": ("自定义垫", "自訂墊", "Pads propios"),
    "Browse": ("浏览", "瀏覽", "Explorar"),
    "Analysis": ("分析", "分析", "Análisis"),
    "Stems": ("分轨", "分軌", "Stems"),
    "Storage": ("存储", "儲存", "Almacenamiento"),
    "Appearance": ("外观", "外觀", "Aspecto"),
    "Performance": ("性能", "效能", "Rendimiento"),
    "Connections": ("连接", "連線", "Conexiones"),
    "Jog wheels": ("转盘", "轉盤", "Platos"),
    "Transfer": ("迁移", "移轉", "Transferir"),
    "Date & time": ("日期时间", "日期時間", "Fecha y hora"),
    "Output & cue": ("输出与监听", "輸出與監聽", "Salida y cue"),
    "Gain": ("增益与响度", "增益與響度", "Ganancia"),
    "EQ": ("均衡器", "等化器", "EQ"),
    "Faders": ("推子", "推桿", "Faders"),
    "DVS": ("DVS", "DVS", "DVS"),
    "Streaming": ("流媒体", "串流", "Streaming"),
    "Link": ("联机", "連線", "Red"),
    "Record & lights": ("录制与灯光", "錄製與燈光", "Grabación y luces"),
    "Updates": ("更新", "更新", "Actualizaciones"),
    "Console": ("控制台", "控制台", "Consola"),
    "Maintenance": ("维护", "維護", "Mantenimiento"),
}

# (Start row, run name). A section can collect more than
# one run; its order is explicit in SECTIONS, rather than dependent on load order.
RUNS = {
    "Playback": [
        ("EngineX_PerformanceRoll", "roll"),
        ("EngineX_PerformancePads", "custom"),
        ("EngineX_PerformanceKey", "key"),
        ("EngineX_PerformanceFX", "effects"),
        ("EngineX_PerformancePair", "radar"),
        ("EngineX_PerformanceMemory", "memory"),
        ("EngineX_PerformanceStream", "auto_stream"),
        ("MotorizedPlatterStart", "play"),
        ("StemFxBehavior", "stem_behavior"),
        ("DefaultSpeedRange", "speed"),
        ("EngineX_Continue", "automix"),
        ("Restore BPM on Sync Off", "glide"),
        ("Master Soft Clipper", "gain"),
        ("DVS Deck 1", "dvs"),
        ("Fader Echo", "legacy_fader"),
        ("FX Off on Track Load", "fx_load"),
        ("Stems EQ Mode", "stem_eq"),
        ("Stems FX Pads", "stem_pads"),
        ("Hot Cue Parameter Arrows", "cue_arrows"),
        ("EntryBase.PrefsConditionalEntry", "stem_decks"),
        ("Color FX Button", "fx"),
    ],
    "Layout": [
        ("PERFORMANCE LAYOUT", "decks"),
        ("ENGINEX VIEW PRESET", "legacy_heading"),
        ("Cue Countdown", "appearance"),
        ("Key Shift (Shift + HOT CUE)", "legacy_key"),
        ("Beat Jump Pad Bank", "jump"),
        ("Hide Roll Triplets (1/4T, 1/2T)", "triplets"),
        ("Pad Mode Button 1", "buttons"),
        ("Linked View", "linked"),
    ],
    "Device": [
        ("Language", "language"),
        ("EngineX_UiTheme", "theme"),
        ("EngineX_StageLinqRelay", "stage"),
        ("EngineX_PerformanceMode", "mode"),
        ("Pad LED Brightness", "led"),
        ("EngineX_FanMode", "performance"),
        ("EngineX_GitHubMirror", "mirror"),
        ("EngineX_ProfileLoadMode", "power"),
        ("EngineX_CopySettings", "transfer"),
        ("EngineX_SdHighSpeed", "sd"),
        ("EngineX_RemoteAccess", "access"),
        ("PlayerNumber", "network"),
        ("StemsDownload", "download"),
        ("Time", "clock"),
        ("HotCueCountdown", "jog_cue"),
        ("ScratchMode", "jog"),
        ("PlayheadPosition", "position"),
        ("TrackPreview", "preview"),
        ("ScreensaverEntry", "brightness"),
        ("BrowseEncoderBehavior", "encoder"),
    ],
    "Library": [
        ("EngineX_StemsProcessingLibrary", "stems"),
        ("StemsList", "list"),
        ("KeyNotation", "notation"),
        ("CollectionBrowseBehavior", "browse"),
        ("rekordbox Library View", "media"),
        ("Analysis Engine", "analysis"),
    ],
    "Mixer": [
        ("SamplerOutput", "output"),
        ("PlaylistCrossfadeTime", "crossfade"),
        ("MasterLimiter", "limiter"),
        ("VUMeterMode", "meter"),
        ("EqType", "eq_type"),
        ("HeadphoneGain", "monitor"),
        ("OutputEQ", "eq"),
        ("Crossfader Reverse", "faders"),
    ],
    "Services": [
        ("LightingServices", "lights"),
        ("SyncServices", "sync"),
        ("StreamingServices", "services"),
        ("Stems Processing", "legacy_stems"),
        ("Instant Stems", "instant"),
        ("ControlCenter_LiveStream", "live"),
        ("SoundSwitch Quick Access", "record"),
        ("Pro DJ Link", "link"),
    ],
    "About": [
        ("ProductName", "updates"),
        ("EngineX_AboutProjectCard", "project"),
        ("UpdateFirmware", "firmware"),
        ("Analytics", "maintenance"),
        ("EngineX_AboutConsoleQR", "web"),
    ],
}

SECTIONS = {
    "Playback": {
        "General": "play",
        "Roll": "roll triplets",
        "Key Play": "key",
        "Stem FX": "stem_pads stem_behavior stem_eq stem_decks effects",
        "A/B Radar": "radar",
        "Mix History": "memory automix",
        "Tempo": "speed glide",
        "FX": "fx_load fx",
    },
    "Layout": {
        "Decks": "decks linked",
        "Display": "appearance",
        "Mode keys": "buttons cue_arrows jump",
        "Custom pads": "custom",
    },
    "Device": {
        "General": "language power preview encoder",
        "Appearance": "theme led brightness position",
        "Performance": "mode performance",
        "Connections": "network access mirror",
        "Jog wheels": "jog jog_cue",
        "Date & time": "clock",
        "Transfer": "transfer",
    },
    "Library": {
        "Browse": "browse",
        "Analysis": "notation analysis",
        "Stems": "stems instant auto_stream list download",
        "Storage": "media sd",
    },
    "Mixer": {
        "Output & cue": "output meter monitor",
        "Gain": "limiter gain",
        "EQ": "eq_type eq",
        "Faders": "faders crossfade",
        "DVS": "dvs",
    },
    "Services": {
        "Streaming": "services",
        "Link": "sync stage link",
        "Record & lights": "live lights record",
    },
    "About": {
        "Updates": "updates firmware",
        "Console": "web project",
        "Maintenance": "maintenance",
    },
}

# Only remove known redundant controls. Validate both the old and retained
# actions, plus the old row count, so new settings cannot vanish with a duplicate.
DUPLICATES = {
    "legacy_heading": (1, "decks", ()),
    "legacy_key": (3, "key", ("keyShiftPads=", "keyShiftCue=")),
    "legacy_stems": (2, "stems", ("stemsTarget=", "stemsQuality=")),
    "legacy_fader": (1, "faders", ("upfaderEcho=",)),
}


def _list(text, split, name):
    hits = list(re.finditer(r"\bcontent:\s*\[", text))
    if len(hits) != 1:
        raise ValueError(f"{name}: expected one content list")
    start = hits[0].end() - 1
    end, spans = split(text, start)
    return start, end, [text[a:b] for a, b in spans]


def _marker(row, anchor):
    # Only the outer object's own name, title or type. In particular a
    # sub-editor can have a nested label identical to a normal page entry.
    head = re.sub(r"(?m)^\s*//.*$", "", row).strip()
    if re.match(re.escape(anchor) + r"\s*\{", head):
        return True
    outer = head[head.index("{") + 1:].split("{", 1)[0]
    return re.search(r'\b(?:text|objectName):\s*"' + re.escape(anchor) + '"', outer) is not None


def _collect(page, rows):
    anchors = RUNS[page]
    starts = []
    for anchor, _ in anchors:
        matches = [i for i, row in enumerate(rows) if _marker(row, anchor)]
        if len(matches) != 1:
            raise ValueError(f"{page}: expected one {anchor}, got {matches}")
        starts.append(matches[0])
    if starts[0] != 0 or starts != sorted(set(starts)):
        raise ValueError(f"{page}: changed row order: {starts}")
    return {key: rows[start:end] for (_, key), start, end in zip(anchors, starts, starts[1:] + [len(rows)])}


def _check_routes(runs):
    used = Counter(key for groups in SECTIONS.values() for run in groups.values() for key in run.split())
    used.update(DUPLICATES.keys())
    if used != Counter(runs.keys()):
        raise ValueError(f"PRIME 4+ menu coverage changed: {used - Counter(runs.keys())}, {Counter(runs.keys()) - used}")
    for key, (count, dest, actions) in DUPLICATES.items():
        if len(runs[key]) != count or not all(
                action in "\n".join(runs[src]) for action in actions for src in (key, dest)):
            raise ValueError(f"PRIME 4+ menu: no longer duplicate: {key}")


def _nav(page):
    # Localize short tab names independently from list values and job IDs.
    groups = list(SECTIONS[page])
    expressions = [f"root.scLang === {json.dumps(lang)} ? " +
                   json.dumps([TITLES[name][i] for name in groups], ensure_ascii=False) + " :"
                   for i, lang in enumerate(("zh-Hans", "zh-Hant", "es"))]
    return "scSections: " + json.dumps(groups) + "\nscSectionTitles: " + "\n    ".join(expressions + ["scSections"])


def _body(page, owner, index, sections, eager):
    """Keep side-effecting controls alive, including the loudness probe.

    Stock and eager entries have the same owning QML component as before.
    Inactive EngineX editors (including the preview) have no timer or bindings.
    """
    rows = sections[index]
    visible = f"{owner}.scSection === {index}"
    children = []
    for live, group in itertools.groupby(rows, key=eager):
        group = list(group)
        chunk = "\n".join(group)
        if live:
            children.append(chunk)
            continue
        if "parent.parent" in chunk:
            raise ValueError(f"{page}: lazy entry reaches outside its section")
        names = set(re.findall(r"(?m)^\s*id:\s*([A-Za-z_]\w*)\s*$", chunk))
        if names:
            rest = "\n".join(row for other in sections for row in other if row not in group)
            for ident in names:
                if re.search(r"\b" + ident + r"\b", rest):
                    raise ValueError(f"{page}: id {ident} escapes section {index}")
        children.append(f"""Loader {{
    Layout.fillWidth: true
    active: {owner}.scBuilt && {visible}
    visible: !!item && item.implicitHeight > 0
    sourceComponent: Component {{
        ColumnLayout {{
            spacing: {owner}.scSpacing
{textwrap.indent(chunk, '            ')}
        }}
    }}
}}""")
    body = "\n".join(children).replace("scPage.scSpacing", f"{owner}.scSpacing")
    return f"""ColumnLayout {{
    objectName: "EngineX_Section_{page}_{index}"
    Layout.fillWidth: true
    spacing: {owner}.scSpacing
    visible: {visible}
{textwrap.indent(body, '    ')}
}}"""


def _render(page, text, bounds, sections, stock):
    owner = "flickable" if page == "Layout" else "scPage"
    start, end = bounds
    before = text[:start].rstrip()
    at = before.rindex("content:")
    indent = before[before.rfind("\n", 0, at) + 1:at]
    if indent.strip():
        raise ValueError(f"{page}: expected content at start of line")
    prefix = before[:at]
    # Grouped pages no longer pass through lazy_engine_rows, which also
    # supplied this import for bare stock pages such as Mixer.
    if not re.search(r"(?m)^import QtQuick\.Layouts(?:\s+\d+\.\d+)?[ \t]*$", prefix):
        qt = re.search(r"(?m)^import QtQuick \d+\.\d+\n", prefix)
        if not qt:
            raise ValueError(f"{page}: expected QtQuick import")
        prefix = prefix[:qt.end()] + "import QtQuick.Layouts 1.12\n" + prefix[qt.end():]
    if not re.search(r"\bid:\s*" + owner + r"\b", prefix):
        if page == "Layout" or prefix.count("FlickableTabContent {") != 1:
            raise ValueError(f"{page}: lost FlickableTabContent")
        prefix = prefix.replace("FlickableTabContent {", "FlickableTabContent {\n    id: scPage", 1)

    def eager(row):
        return (re.sub(r"\s+", "", row) in stock
                or ("EngineX_PerformancePair" not in row and
                    re.search(r"Component\.onCompleted|\b(?:Timer|Connections)\s*\{", row) is not None))

    body = ",\n".join(_body(page, owner, i, sections, eager) for i in range(len(sections)))
    return (prefix + _nav(page).replace("\n", "\n" + indent) + "\n" + indent +
            "content: [\n" + textwrap.indent(body, indent + "    ") + "\n" + indent + text[end:])


def _flickable(text):
    header = (HERE / "prime4plus_sections.qml").read_text(encoding="utf-8")
    if not header.startswith("Flickable {") or not header.rstrip().endswith("}"):
        raise ValueError("PRIME 4+ control center: missing section header")
    header = header.split("{", 1)[1].rsplit("}", 1)[0]
    for old, new in (("contentHeight: columnLayout.height", "contentHeight: columnLayout.height + scBarHeight"),
                     ("    ColumnLayout {\n        id: columnLayout",
                      header + "\n    ColumnLayout {\n        id: columnLayout\n        y: flickable.scBarHeight")):
        if text.count(old) != 1:
            raise ValueError("PRIME 4+ control center: missing " + old)
        text = text.replace(old, new)
    return text


def _settle_drawer(text):
    """Keep the stock top Drawer in sole control of position and touch arbitration.

    Qt snapshots NumberAnimation's duration and easing for each transition.
    A button starts at rest; a drag or a reversal is already moving. Settle
    only the remaining travel, without animating the drag itself or copying
    a screen-sized texture. Other performance profiles keep the stock timing.
    """
    if text.count("    id: drawer\n") != 1 or text.count("    edge: Qt.TopEdge\n") != 1:
        raise ValueError("PRIME 4+ control center: expected a top Drawer")
    for direction, rest, duration in (("enter", 0, "200 - 136 * drawer.position"),
                                      ("exit", 1, "56 + 120 * drawer.position")):
        old = f"""    {direction}: Transition {{
        NumberAnimation {{
            property: "position"
            duration: 200
            easing.type: Easing.OutQuad
        }}
    }}"""
        if text.count(old) != 1:
            raise ValueError(f"PRIME 4+ control center: expected one {direction} slide")
        new = old.replace("duration: 200", f"duration: drawer.scSoftSettle ? Math.round({duration}) : 200")
        new = new.replace("easing.type: Easing.OutQuad",
                          f"easing.type: !drawer.scSoftSettle ? Easing.OutQuad : drawer.position === {rest} ? Easing.InOutSine : Easing.OutSine")
        if direction == "enter":
            new = ('    readonly property bool scSoftSettle: typeof root !== "undefined" && !!root && '
                   'root.scBoard === "JC11S" && root.scPerformanceMode === "standard"\n' + new)
        text = text.replace(old, new)
    return text


def organize(base, root, qrc, split):
    """Operate only on the JC11S skin. Short pages keep the stock, ungrouped UI."""
    tabs = root + "Views/ControlCenter/Tabs/"
    prefs = tabs + "Preferences/"
    if "EngineX_PerformanceRoll" not in base.get(prefs + "PlaybackTabContent.qml", ""):
        return set()
    drawer = root + "Views/ControlCenter/ControlCenter.qml"
    base[drawer] = _settle_drawer(base[drawer])
    paths = {name: tabs + "LayoutManagerTab.qml" if name == "Layout" else prefs + name + "TabContent.qml"
             for name in RUNS}
    runs, bounds, stock = {}, {}, set()
    for name, rel in paths.items():
        a, b, rows = _list(base[rel], split, name)
        bounds[name] = (a, b)
        parts = _collect(name, rows)
        if parts.keys() & runs.keys():
            raise ValueError(f"{name}: duplicate menu route")
        runs.update(parts)
        original = (qrc / rel).read_text(encoding="utf-8")
        stock.update(re.sub(r"\s+", "", row) for row in _list(original, split, rel)[2])
    _check_routes(runs)
    # The stock Engine target is the default. Keep the missing prerequisite
    # discoverable on this page instead of hiding the switch users need.
    hidden = 'visible: ["lan", "server", "auto"].indexOf(root.scStemsTarget) >= 0'
    if len(runs["instant"]) != 1 or runs["instant"][0].count(hidden) != 1:
        raise ValueError("PRIME 4+ menu: Instant Stems availability changed")
    runs["instant"][0] = runs["instant"][0].replace(
        hidden, 'enabled: root.scInstantStems || root.scInstantTarget')
    # DeckSwap has a directly assigned id in the edited skin. Its companion
    # headline reads that id, so it too must stay in the enclosing component.
    stock.update(re.sub(r"\s+", "", row) for row in runs["decks"])
    runs["dvs"].append("""Text {
    Layout.fillWidth: true
    visible: !root.scHasDvs
    leftPadding: 24; rightPadding: 24
    wrapMode: Text.WordWrap
    font.pixelSize: 20; color: "#ffbe65"
    text: root.scT("Enable DVS and DSP Guards in the web console.")
}""")
    for name, rel in paths.items():
        sections = [[row for part in keys.split() for row in runs[part]] for keys in SECTIONS[name].values()]
        base[rel] = _render(name, base[rel], bounds[name], sections, stock)
    flick = prefs + "Base/FlickableTabContent.qml"
    base[flick] = _flickable(base[flick])
    return set(paths.values())
