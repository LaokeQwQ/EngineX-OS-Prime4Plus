#!/usr/bin/env python3
"""Unit, JS-runtime, and real-5.4.0-QRC build tests for the hijacked Chinese Pinyin Keyboard.qml."""

from __future__ import annotations

import importlib.util
import json
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
BUILD_PACKS = REPO / "tools/ui-mod/build_packs.py"
sys.path.insert(0, str(REPO / "tools/az01-packer"))
import legacy_names as legacy

SPEC = importlib.util.spec_from_file_location("ui_mod_build_packs_chinese_ime", BUILD_PACKS)
bp = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(bp)

STOCK_KEYBOARD_QML = """import QtQuick 2.0
import QtQuick.VirtualKeyboard 2.3
import QtQuick.VirtualKeyboard.Styles 2.2
import QtQuick.VirtualKeyboard.Settings 2.2
import Planck 1.0

InputPanel {
    id: inputPanel
    readonly property bool isPortraitView: PlanckGUI.views.isPortrait
    y: Qt.inputMethod.visible ? parent.height - inputPanel.height : parent.height
    anchors.left: parent.left
    anchors.right: parent.right

    opacity: Qt.inputMethod.visible && !root.isQuitting ? 1.0 : 0.0

    Behavior on y {
        NumberAnimation {
            duration: 200
            easing.type: Easing.OutQuad
        }
    }
    Behavior on opacity {
        NumberAnimation {
            duration: 200
            easing.type: Easing.OutQuad
        }
    }

    Component.onCompleted: {
        VirtualKeyboardSettings.styleName = inputPanel.isPortraitView ? "EngineOSPortrait" : "EngineOS"
    }
}
"""


def check_balanced_delimiters(src: str) -> None:
    """Verify balanced {}, [], () in QML/JS source, ignoring strings and comments."""
    stack: list[tuple[str, int]] = []
    pairs = {"}": "{", "]": "[", ")": "("}
    i = 0
    n = len(src)
    line = 1
    while i < n:
        ch = src[i]
        if ch == "\n":
            line += 1
            i += 1
            continue
        # Line comment
        if ch == "/" and i + 1 < n and src[i + 1] == "/":
            nl = src.find("\n", i + 2)
            i = n if nl < 0 else nl
            continue
        # Block comment
        if ch == "/" and i + 1 < n and src[i + 1] == "*":
            end = src.find("*/", i + 2)
            if end < 0:
                raise AssertionError(f"unterminated block comment starting at line {line}")
            line += src[i:end + 2].count("\n")
            i = end + 2
            continue
        # Quoted string literal
        if ch in ('"', "'", "`"):
            q = ch
            i += 1
            while i < n:
                c = src[i]
                if c == "\\":
                    i += 2
                    continue
                if c == "\n":
                    line += 1
                if c == q:
                    i += 1
                    break
                i += 1
            else:
                raise AssertionError(f"unterminated string literal ({q}) near line {line}")
            continue
        if ch in "{[(":
            stack.append((ch, line))
        elif ch in "}])":
            if not stack or stack[-1][0] != pairs[ch]:
                top = stack[-1] if stack else None
                raise AssertionError(f"mismatched {ch!r} at line {line} (stack top: {top})")
            stack.pop()
        i += 1
    if stack:
        raise AssertionError(f"unclosed delimiters remaining: {stack[:5]}")


def extract_qml_functions(src: str, names: list[str]) -> list[str]:
    """Extract top-level indented `function name(...) { ... }` blocks from KEYBOARD_QML_BODY."""
    out = []
    for name in names:
        m = re.search(rf"\n    function {re.escape(name)}\([^)]*\)\s*\{{[\s\S]*?\n    \}}\n", src)
        assert m is not None, f"missing function {name} in Keyboard.qml"
        out.append(m.group(0))
    return out


def extract_service_function(name: str) -> str:
    m = re.search(rf"\tfunction {re.escape(name)}\([^)]*\)\s*\{{[\s\S]*?\n\t\}}", bp.SERVICES_MAIN)
    assert m is not None, f"missing function {name} in SERVICES_MAIN"
    return m.group(0)


def apply_keyboard_edits(stock: str = STOCK_KEYBOARD_QML) -> str:
    bp.ROOT = "Skins/Embedded/"
    ed = bp.edits(False)
    key = bp.ROOT + "Items/Keyboard.qml"
    assert key in ed, f"{key} missing from edits()"
    text = stock
    for old, new in ed[key]:
        text = bp.patch(text, old, new, key)
    return text


def assert_keyboard_qml_contract(tc: unittest.TestCase, qml: str, label: str = "Keyboard.qml") -> None:
    check_balanced_delimiters(qml)
    tc.assertIn("import QtQuick 2.12", qml, label)
    tc.assertIn("import QtQuick.VirtualKeyboard 2.3", qml, label)
    tc.assertIn("import QtQuick.VirtualKeyboard.Styles 2.2", qml, label)
    tc.assertIn("import QtQuick.VirtualKeyboard.Settings 2.2", qml, label)
    tc.assertIn("import Planck 1.0", qml, label)

    # Zero focus stealing anywhere in the keyboard file.
    tc.assertNotIn("forceActiveFocus", qml, label)

    # Must NOT hardcode the user's casual meme example in shipping code.
    tc.assertNotIn("只因你太美", qml, label)
    tc.assertNotIn("zyntm", qml, label)

    # Wrapper architecture keeping stock InputPanel instantiated.
    tc.assertIn("id: kbRoot", qml, label)
    tc.assertIn("InputPanel {", qml, label)
    tc.assertIn("id: inputPanel", qml, label)
    tc.assertIn('VirtualKeyboardSettings.styleName = inputPanel.isPortraitView ? "EngineOSPortrait" : "EngineOS"', qml, label)

    # Qt 6.7.2 InputContext APIs.
    tc.assertIn("InputContext.commit(", qml, label)
    tc.assertIn("InputContext.sendKeyClick(Qt.Key_Backspace", qml, label)
    tc.assertIn("InputContext.sendKeyClick(Qt.Key_Return", qml, label)
    tc.assertIn("InputContext.sendKeyClick(Qt.Key_Space", qml, label)
    tc.assertIn("InputContext.inputItem", qml, label)

    # Password field native-fallback guard.
    for guard_tok in (
        "TextInput.Password",
        "TextInput.PasswordEchoOnEdit",
        "Qt.ImhHiddenText",
        "Qt.ImhSensitiveData",
        "Qt.ImhNoPredictiveText",
        "showPassword",
        "!isPasswordField",
        "!kbRoot.isPasswordField",
    ):
        tc.assertIn(guard_tok, qml, f"{label}: missing password guard token {guard_tok}")

    # Standalone root guard.
    tc.assertIn('typeof root !== "undefined"', qml, label)

    # All 3 localhost IME HTTP endpoints.
    tc.assertIn("/v1/enginex/ime/candidates?q=", qml, label)
    tc.assertIn("/v1/enginex/ime/predict?prev=", qml, label)
    tc.assertIn("/v1/enginex/ime/commit?text=", qml, label)

    # Core UI features: bottom-docked 1-tap switchers, composing/correction, candidate strip + 4-col drawer, predictions, fuzzy toggle.
    for feature_tok in (
        "EngineX_ImeNativeBottomBar",
        "EngineX_ImeNativeSwitchPill",
        "EngineX_ImeBottomNativeBtn",
        "EngineX_ZhPinyinPanel",
        "EngineX_ImePreeditChip",
        "EngineX_ImePredictBadge",
        "EngineX_ImeCandidateStrip",
        "EngineX_ImeCandidateDrawer",
        "EngineX_ImeDrawerToggle",
        "EngineX_ImeFuzzyToggle",
        "拼",
        "中文",
        "原生",
        "模糊",
        "联想",
        "确定",
        "清空",
        "123/符",
        "中/英",
        "空格",
        "选首项",
        "columns: 4",
        "#ffb74d",
        "#00b0ff",
        "scImeMode",
        "scImeFuzzy",
        "Qt.inputMethod.hide()",
    ):
        tc.assertIn(feature_tok, qml, f"{label}: missing UI feature token {feature_tok}")
    # Top candidate bar must not duplicate the Native switcher; switching lives strictly at the bottom.
    tc.assertNotIn("EngineX_ImeTopNativeBtn", qml, f"{label}: top native button should be removed")
    tc.assertIn("y: inputPanel.y + inputPanel.height", qml, f"{label}: native switcher must dock at keyboard bottom")

    # All 26 lowercase letters in QWERTY alphaRows, digits 0..9, and required ASCII/CJK symbols.
    for ch in "qwertyuiopasdfghjklzxcvbnm":
        tc.assertIn(f'k: "{ch}"', qml, f"{label}: missing letter key {ch}")
    for d in "1234567890":
        tc.assertIn(f'k: "{d}"', qml, f"{label}: missing digit key {d}")
    for sym in list("-_/.?,!()[]&#@+:~，。？！（）《》【】"):
        tc.assertIn(f'k: "{sym}"', qml, f"{label}: missing symbol key {sym!r}")


class ChineseImeKeyboardStaticTest(unittest.TestCase):
    def test_keyboard_patch_contract_and_balanced_delimiters(self):
        qml = apply_keyboard_edits()
        assert_keyboard_qml_contract(self, qml)

    def test_embedded_main_and_settings_entries_and_i18n(self):
        self.assertIn('property string scImeMode: "native"', bp.SERVICES_MAIN)
        self.assertIn("property bool scImeFuzzy: true", bp.SERVICES_MAIN)

        # IME mode switching lives at the bottom of the keyboard itself (not in Device Settings);
        # only Fuzzy Pinyin stays in Device Settings.
        self.assertNotIn('objectName: "EngineX_ImeMode"', bp.IME_ENTRIES)
        self.assertNotIn('text: "Keyboard IME"', bp.IME_ENTRIES)
        self.assertIn("EntryBase.SwitchEntry {", bp.IME_ENTRIES)
        self.assertIn('objectName: "EngineX_ImeFuzzy"', bp.IME_ENTRIES)
        self.assertIn('text: "Fuzzy Pinyin"', bp.IME_ENTRIES)
        self.assertIn("checkedExternally: !!root.scImeFuzzy", bp.IME_ENTRIES)
        self.assertIn('root.scCall("imeFuzzy=" + (root.scImeFuzzy ? 0 : 1))', bp.IME_ENTRIES)
        self.assertNotIn('values: ["Off", "On"]', bp.IME_ENTRIES)

        # Wired into DeviceTabContent.qml directly after Language and before Pad LED Brightness.
        bp.ROOT = "Skins/Embedded/"
        dev_edits = bp.edits(False)["Skins/Embedded/Views/ControlCenter/Tabs/Preferences/DeviceTabContent.qml"]
        dev_joined = "\n".join(new for _, new in dev_edits)
        self.assertNotIn('objectName: "EngineX_ImeMode"', dev_joined)
        self.assertLess(dev_joined.index('text: "Language"'), dev_joined.index('objectName: "EngineX_ImeFuzzy"'))
        self.assertLess(dev_joined.index('objectName: "EngineX_ImeFuzzy"'), dev_joined.index('text: "Pad LED Brightness"'))

        # AboutTabContent.qml introduces this PRIME 4+ edition (LaokeQwQ/EngineX-OS-Prime4Plus).
        about_edits = bp.edits(False)["Skins/Embedded/Views/ControlCenter/Tabs/Preferences/AboutTabContent.qml"]
        about_joined = "\n".join(new for _, new in about_edits)
        self.assertIn('objectName: "EngineX_AboutProjectCard"', about_joined)
        self.assertIn("LaokeQwQ/EngineX-OS-Prime4Plus", about_joined)

        # Verify 4-language i18n coverage and zero lookup collisions.
        rows = bp.load_dict()
        expected = {
            "Keyboard IME": ("键盘输入法", "鍵盤輸入法", "Teclado IME"),
            "Native": ("原生", "原生", "Nativo"),
            "Chinese Pinyin": ("中文拼音", "中文拼音", "Pinyin chino"),
            "Fuzzy Pinyin": ("模糊音", "模糊音", "Pinyin aproximado"),
        }
        for en, (hans, hant, es) in expected.items():
            self.assertIn(en, rows, en)
            self.assertEqual(rows[en]["zh-Hans"], hans, en)
            self.assertEqual(rows[en]["zh-Hant"], hant, en)
            self.assertEqual(rows[en]["es"], es, en)
        # Ensure encoded_dicts preserves English lookup round-trips cleanly.
        for en, t in rows.items():
            for lang, val in t.items():
                if val != en:
                    self.assertNotIn(val, rows, f"{en!r} ({lang}) = {val!r} collides with another English key")
        dicts = bp.encoded_dicts(rows)
        for lang in bp.LANGUAGES:
            parsed = json.loads(dicts[lang])
            for en, (hans, hant, es) in expected.items():
                want = en if lang == "en" else {"zh-Hans": hans, "zh-Hant": hant, "es": es}[lang]
                self.assertEqual(parsed[en], want, (lang, en))


@unittest.skipUnless(shutil.which("node"), "Node is required for JS runtime verification")
class ChineseImeKeyboardRuntimeTest(unittest.TestCase):
    def test_embedded_main_ime_settings_plumbing_js(self):
        fns = [
            extract_service_function(n)
            for n in ("scSameItems", "scFxMsApply", "scFxMsInteger", "scApplyQuery", "scApply", "scParseSettingsConf")
        ]
        script = f"""
const assert = require('node:assert/strict');
const vm = require('vm');
const noop = new Proxy(function() {{}}, {{ get: () => noop, apply: () => noop }});
const state = {{
    scImeMode: "native", scImeFuzzy: true,
    scFanMode: "auto", scPerfProfile: "balanced", scGitHubMirror: "auto", scAutoGc: true,
    scLedBrightness: 100, scLedBrightnessSaved: 100, scUIScale: 100,
    scCueCountdown: true, scDriveProtect: true, scBpmDecimals: 2, scTracklistWaveform: true,
    scRbLibraryView: "folders", scReverseJogLeft: false, scReverseJogRight: false, scSdHighSpeed: false,
    scBeatJumpPads: false, scRollHideTriplets: false, scPadModeSlots: ["Default","Default","Default","Default"],
    scPadModeSlotAll: ["Default","CUES","LOOPS","AUTO","ROLL","SLICER","FIXED","SAMPLER","STEMS","BEAT_JUMP"],
    scColorFxSlot: "all", scColorFxSlots: ["stock","stock","stock","stock"], scCfxLastStyle: "dub_echo",
    scShadowDebug: false, scSources: [], scLoggedIn: [], scFeaturesOff: [],
    scHasStemsEq: false, scStemsEqApplied: false, scUiLoaded: true, scLastGoodTimeZone: "",
    scFxTimeMode: "beats", scFxTimeMs: 500, scFxMsWanted: -1, scSearchFields: ["song", "artist"],
    Number, String, Array, Math, JSON, parseInt, isNaN, decodeURIComponent,
    Planck: {{ getProperty: () => ({{ translator: {{ index: 0 }} }}) }}, Config: noop,
}};
state.root = state;
const ctx = new Proxy(state, {{
    has: () => true,
    get: (o, k) => k in o ? o[k] : noop,
    set: (o, k, v) => {{ o[k] = v; return true; }},
}});
vm.createContext(ctx);
for (const src of {json.dumps(fns)}) vm.runInContext(src, ctx);

// 1. Optimistic query apply
state.scApplyQuery("imeMode=zh&imeFuzzy=0");
assert.equal(state.scImeMode, "zh");
assert.equal(state.scImeFuzzy, false);
// Invalid imeMode ignored
state.scApplyQuery("imeMode=bogus&imeFuzzy=1");
assert.equal(state.scImeMode, "zh");
assert.equal(state.scImeFuzzy, true);

// 2. JSON apply from /v1/enginex/ui (camelCase + snake_case)
state.scApply({{ imeMode: "native", imeFuzzy: false }});
assert.equal(state.scImeMode, "native");
assert.equal(state.scImeFuzzy, false);
state.scApply({{ ime_mode: "zh", ime_fuzzy: "1" }});
assert.equal(state.scImeMode, "zh");
assert.equal(state.scImeFuzzy, true);

// 3. Offline settings.conf parser & defaults
state.scParseSettingsConf("ime_mode=zh\\nime_fuzzy=0\\n");
assert.equal(state.scImeMode, "zh");
assert.equal(state.scImeFuzzy, false);
state.scParseSettingsConf("");
assert.equal(state.scImeMode, "native");
assert.equal(state.scImeFuzzy, true);
console.log("IME_SETTINGS_JS_PASS");
"""
        r = subprocess.run(["node", "-e", script], capture_output=True, text=True, timeout=30)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("IME_SETTINGS_JS_PASS", r.stdout)

    def test_keyboard_qml_ime_flow_password_guard_and_user_phrase_learning_js(self):
        qml = apply_keyboard_edits()
        fn_names = [
            "abortXhr", "candidateText", "clearPhraseSession", "clearComposing",
            "stopBackspaceHold", "resetSession", "setImeMode", "toggleFuzzy",
            "applyOfflineFallback", "queryCandidates", "queryPredictions",
            "postCommit", "commitLiteral", "commitRawPreedit", "commitCandidate",
            "handleLetterKey", "handleSeparatorKey", "handleClearOrDash",
            "handleBackspace", "startBackspaceHold", "handleEnter", "handleSpace",
            "handleComma", "toggleEnSubMode", "handleKeyAction", "keyLabel", "keyActive",
        ]
        fns = extract_qml_functions(qml, fn_names)
        m_dict = re.search(r"readonly property var offlineFallbackDict:\s*\((\{[\s\S]*?\n    \})\)", qml)
        assert m_dict is not None, "missing offlineFallbackDict"
        m_pwd = re.search(r"readonly property bool isPasswordField:\s*\{([\s\S]*?)\n    \}", qml)
        assert m_pwd is not None, "missing isPasswordField binding"

        script = f"""
const assert = require('node:assert/strict');
const vm = require('vm');

const committed = [];
const keyClicks = [];
const scCalls = [];
const xhrs = [];
let hideCount = 0;

class FakeXHR {{
    constructor() {{
        this.readyState = 0;
        this.status = 0;
        this.responseText = "";
        this.aborted = false;
        xhrs.push(this);
    }}
    open(method, url) {{ this.method = method; this.url = url; }}
    abort() {{ this.aborted = true; }}
    send() {{ this.sent = true; }}
    respond(status, body) {{
        this.status = status;
        this.responseText = typeof body === "string" ? body : JSON.stringify(body);
        this.readyState = 4;
        if (this.onreadystatechange) this.onreadystatechange();
    }}
}}

const Qt = {{
    Key_Backspace: 0x01000003,
    Key_Return: 0x01000004,
    Key_Space: 0x20,
    NoModifier: 0,
    ImhHiddenText: 0x1,
    ImhSensitiveData: 0x2,
    ImhNoPredictiveText: 0x8,
    inputMethod: {{ visible: true, hide() {{ hideCount++; this.visible = false; }} }},
}};
const TextInput = {{ Normal: 0, Password: 2, PasswordEchoOnEdit: 3 }};
const InputContext = {{
    inputItem: {{ echoMode: TextInput.Normal, inputMethodHints: 0, parent: {{}} }},
    commit(text) {{ committed.push(text); }},
    sendKeyClick(key, text, mod) {{ keyClicks.push({{ key, text, mod }}); }},
}};
const root = {{
    isQuitting: false,
    scImeMode: "native",
    scImeFuzzy: true,
    scCall(q) {{ scCalls.push(q); }},
}};
const timers = {{ holdStopped: 0, repeatStopped: 0, holdRestarted: 0 }};
const backspaceHoldTimer = {{
    stop() {{ timers.holdStopped++; }},
    restart() {{ timers.holdRestarted++; }},
}};
const backspaceRepeatTimer = {{ stop() {{ timers.repeatStopped++; }} }};

const kbRoot = {{
    hasRoot: true,
    localImeMode: "native",
    localFuzzy: true,
    imeBaseUrl: "http://127.0.0.1:8080",
    preeditRaw: "",
    preeditDisplay: "",
    correctedHint: "",
    candidates: [],
    predictions: [],
    lastCommitted: "",
    sessionText: "",
    sessionPinyin: "",
    sessionPrev: "",
    sessionSegments: 0,
    drawerOpen: false,
    symbolMode: false,
    symCjkPage: false,
    enSubMode: false,
    shiftOn: false,
    candReqSeq: 0,
    predReqSeq: 0,
    candXhr: null,
    predXhr: null,
    bsRepeatTicks: 0,
    offlineFallbackDict: {m_dict.group(1)},
    get activeInput() {{ return InputContext.inputItem; }},
    get isPasswordField() {{
        const activeInput = this.activeInput;
        {m_pwd.group(1)}
    }},
    get imeModePref() {{ return root.scImeMode === "zh" ? "zh" : "native"; }},
    get fuzzyOn() {{ return !!root.scImeFuzzy; }},
    get useZh() {{ return this.imeModePref === "zh" && !this.isPasswordField; }},
    get correctionLabel() {{
        if (!this.correctedHint || this.correctedHint === this.preeditRaw) return "";
        return this.correctedHint.indexOf("→") >= 0 ? this.correctedHint : (this.preeditRaw + " → " + this.correctedHint);
    }},
}};

const env = {{
    kbRoot, root, Qt, TextInput, InputContext, XMLHttpRequest: FakeXHR,
    backspaceHoldTimer, backspaceRepeatTimer,
    encodeURIComponent, JSON, Array, String, Number, Math, Object,
}};
const ctx = new Proxy(env, {{
    has: () => true,
    get(o, k) {{
        if (k in o) return o[k];
        if (k in kbRoot) return kbRoot[k];
        return undefined;
    }},
    set(o, k, v) {{
        if (k in kbRoot) {{ kbRoot[k] = v; return true; }}
        o[k] = v;
        return true;
    }},
}});
vm.createContext(ctx);
for (const src of {json.dumps(fns)}) {{
    vm.runInContext(src, ctx);
}}
for (const name of {json.dumps(fn_names)}) {{
    kbRoot[name] = ctx[name];
}}

// 1. Native -> Chinese 1-tap toggle updates root + persists via scCall
assert.equal(kbRoot.useZh, false);
kbRoot.setImeMode("zh");
assert.equal(root.scImeMode, "zh");
assert.equal(kbRoot.useZh, true);
assert.equal(scCalls.at(-1), "imeMode=zh");

// 2. Password field ALWAYS forces native fallback even when scImeMode === "zh"
for (const badInput of [
    {{ echoMode: TextInput.Password, inputMethodHints: 0, parent: {{}} }},
    {{ echoMode: TextInput.PasswordEchoOnEdit, inputMethodHints: 0, parent: {{}} }},
    {{ echoMode: TextInput.Normal, inputMethodHints: Qt.ImhHiddenText, parent: {{}} }},
    {{ echoMode: TextInput.Normal, inputMethodHints: Qt.ImhSensitiveData, parent: {{}} }},
    {{ echoMode: TextInput.Normal, inputMethodHints: Qt.ImhNoPredictiveText, parent: {{}} }},
    // PasswordTextInput with showPassword toggled ON (echoMode becomes Normal!)
    {{ echoMode: TextInput.Normal, inputMethodHints: 0, parent: {{ showPassword: true }} }},
]) {{
    InputContext.inputItem = badInput;
    assert.equal(kbRoot.isPasswordField, true);
    assert.equal(kbRoot.useZh, false);
}}
InputContext.inputItem = {{ echoMode: TextInput.Normal, inputMethodHints: 0, parent: {{}} }};
assert.equal(kbRoot.isPasswordField, false);
assert.equal(kbRoot.useZh, true);

// 3. Pipelined typing + stale XHR discard + typo correction label
kbRoot.handleLetterKey("n");
const xhr1 = xhrs.at(-1);
assert.equal(xhr1.method, "GET");
assert.ok(xhr1.url.includes("/v1/enginex/ime/candidates?q=n&fuzzy=1&correct=1&limit=24"), xhr1.url);
for (const ch of "ihoa") kbRoot.handleLetterKey(ch);
assert.equal(xhr1.aborted, true, "stale in-flight XHR must be aborted");
const xhrLatest = xhrs.at(-1);
assert.ok(xhrLatest.url.includes("q=nihoa&fuzzy=1&correct=1&limit=24"), xhrLatest.url);
// Late stale reply must be ignored
xhr1.respond(200, {{ query: "n", preedit: "n", candidates: [{{ text: "你", pinyin: "ni", consumed: 1 }}] }});
assert.equal(kbRoot.candidates.length, 0);
// Current reply populates preedit + typo correction hint
xhrLatest.respond(200, {{
    query: "nihoa", preedit: "ni'hao", corrected: "nihao",
    candidates: [{{ text: "你好", pinyin: "ni hao", consumed: 5, kind: "corrected" }}],
}});
assert.equal(kbRoot.preeditDisplay, "ni'hao");
assert.equal(kbRoot.correctionLabel, "nihoa → nihao");
assert.equal(kbRoot.keyLabel({{ act: "space" }}), "选首项 · 你好");

// 4. Live Fuzzy Pinyin toggle updates root, persists via scCall, and re-queries current preedit
kbRoot.toggleFuzzy();
assert.equal(root.scImeFuzzy, false);
assert.equal(scCalls.at(-1), "imeFuzzy=0");
assert.ok(xhrs.at(-1).url.includes("q=nihoa&fuzzy=0&correct=1&limit=24"), xhrs.at(-1).url);
kbRoot.toggleFuzzy(); // restore fuzzy=1
assert.equal(root.scImeFuzzy, true);

// 5. Partial-phrase commit + continuous multi-segment user phrase learning (#101) + 联想
kbRoot.clearComposing(true);
for (const ch of "laokedianyin") kbRoot.handleLetterKey(ch);
xhrs.at(-1).respond(200, {{
    query: "laokedianyin", preedit: "lao'ke'dian'yin", corrected: "",
    candidates: [{{ text: "老柯", pinyin: "lao ke", consumed: 5, kind: "partial" }}],
}});
const xhrBeforeSeg1 = xhrs.length;
kbRoot.commitCandidate(kbRoot.candidates[0]);
assert.equal(committed.at(-1), "老柯");
assert.equal(kbRoot.preeditRaw, "dianyin");
assert.equal(kbRoot.sessionText, "老柯");
assert.equal(kbRoot.sessionPinyin, "lao ke");
assert.equal(kbRoot.sessionSegments, 1);
const seg1Xhrs = xhrs.slice(xhrBeforeSeg1);
assert.ok(seg1Xhrs.some(x => x.method === "POST" && x.url.includes("/v1/enginex/ime/commit?text=" + encodeURIComponent("老柯"))));
assert.ok(seg1Xhrs.some(x => x.method === "GET" && x.url.includes("/v1/enginex/ime/candidates?q=dianyin&")));

// Finish second segment -> commits "电音", teaches combined phrase "老柯电音", AND triggers 联想 predict
xhrs.at(-1).respond(200, {{
    query: "dianyin", preedit: "dian'yin", corrected: "",
    candidates: [{{ text: "电音", pinyin: "dian yin", consumed: 7, kind: "exact" }}],
}});
const xhrBeforeSeg2 = xhrs.length;
kbRoot.handleSpace(); // Space commits #1 candidate when composing
assert.equal(committed.at(-1), "电音");
assert.equal(kbRoot.preeditRaw, "");
assert.equal(kbRoot.sessionText, "");
assert.equal(kbRoot.sessionSegments, 0);
const seg2Xhrs = xhrs.slice(xhrBeforeSeg2);
const commitPosts = seg2Xhrs.filter(x => x.method === "POST" && x.url.includes("/v1/enginex/ime/commit"));
assert.equal(commitPosts.length, 2, "must commit segment AND combined multi-segment user phrase");
assert.ok(commitPosts[0].url.includes("text=" + encodeURIComponent("电音") + "&pinyin=" + encodeURIComponent("dian yin") + "&prev=" + encodeURIComponent("老柯")));
assert.ok(commitPosts[1].url.includes("text=" + encodeURIComponent("老柯电音") + "&pinyin=" + encodeURIComponent("lao ke dian yin") + "&prev="));
const predXhr = seg2Xhrs.find(x => x.method === "GET" && x.url.includes("/v1/enginex/ime/predict?prev=" + encodeURIComponent("电音")));
assert.ok(predXhr, "must immediately request 联想 predictions");
predXhr.respond(200, {{ prev: "电音", predictions: ["舞曲", "节", "混音"] }});
assert.deepEqual(kbRoot.predictions, ["舞曲", "节", "混音"]);

// Tapping a 联想 prediction commits it and chains next prediction (single POST commit, no duplicate)
const xhrBeforePredTap = xhrs.length;
kbRoot.commitCandidate(kbRoot.predictions[0]);
assert.equal(committed.at(-1), "舞曲");
const predTapPosts = xhrs.slice(xhrBeforePredTap).filter(x => x.method === "POST");
assert.equal(predTapPosts.length, 1);
assert.ok(predTapPosts[0].url.includes("text=" + encodeURIComponent("舞曲") + "&pinyin=&prev=" + encodeURIComponent("电音")));

// 6. Separator, Backspace, Enter, Space, Clear/Dash, EN sub-mode, Hide
kbRoot.clearComposing(true);
kbRoot.handleLetterKey("x");
kbRoot.handleLetterKey("i");
kbRoot.handleSeparatorKey();
kbRoot.handleLetterKey("a");
kbRoot.handleLetterKey("n");
assert.equal(kbRoot.preeditRaw, "xi'an");
kbRoot.handleBackspace();
assert.equal(kbRoot.preeditRaw, "xi'a");
kbRoot.handleClearOrDash();
assert.equal(kbRoot.preeditRaw, "");
kbRoot.handleClearOrDash();
assert.equal(committed.at(-1), "-");
kbRoot.handleBackspace();
assert.equal(keyClicks.at(-1).key, Qt.Key_Backspace);
kbRoot.handleSpace();
assert.equal(keyClicks.at(-1).key, Qt.Key_Space);
kbRoot.handleEnter();
assert.equal(keyClicks.at(-1).key, Qt.Key_Return);

// EN sub-mode + auto-unshift
kbRoot.toggleEnSubMode();
assert.equal(kbRoot.enSubMode, true);
kbRoot.handleKeyAction({{ act: "shiftOrLang" }});
assert.equal(kbRoot.shiftOn, true);
kbRoot.handleLetterKey("d");
assert.equal(committed.at(-1), "D");
assert.equal(kbRoot.shiftOn, false);
kbRoot.handleLetterKey("j");
assert.equal(committed.at(-1), "j");
kbRoot.toggleEnSubMode();
assert.equal(kbRoot.enSubMode, false);

// 7. Offline fallback activates ONLY on XHR error and resolves clean DJ booth terms
for (const ch of "yng") kbRoot.handleLetterKey(ch);
xhrs.at(-1).respond(0, "");
assert.equal(kbRoot.candidates[0].text, "越南鼓");
assert.equal(kbRoot.candidates[0].kind, "fallback");

// 8. Hide key resets state cleanly and hides Qt.inputMethod
kbRoot.drawerOpen = true;
kbRoot.symbolMode = true;
kbRoot.handleKeyAction({{ act: "hide" }});
assert.equal(hideCount, 1);
assert.equal(kbRoot.preeditRaw, "");
assert.equal(kbRoot.drawerOpen, false);
assert.equal(kbRoot.symbolMode, false);
assert.equal(kbRoot.candidates.length, 0);
assert.equal(kbRoot.predictions.length, 0);

console.log("IME_KBD_RUNTIME_PASS");
"""
        r = subprocess.run(["node", "-e", script], capture_output=True, text=True, timeout=30)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("IME_KBD_RUNTIME_PASS", r.stdout)


class ChineseImeKeyboardReal540BuildTest(unittest.TestCase):
    def test_build_all_four_language_packs_against_540_qrc(self):
        qrc = legacy.qrc_dir("5.4.0")
        if not qrc.is_dir():
            self.skipTest(f"{qrc} not found (set ENGINEX_LAB to 5.4.0 QRC)")
        with tempfile.TemporaryDirectory(prefix="ime-kbd-540-") as td:
            out = Path(td) / "packs"
            r = subprocess.run(
                [sys.executable, str(BUILD_PACKS), "--qrc", str(qrc), "--out", str(out)],
                capture_output=True,
                text=True,
                timeout=120,
            )
            self.assertEqual(r.returncode, 0, r.stdout + r.stderr)

            expected_fuzzy_labels = {
                "en": "Fuzzy Pinyin",
                "zh-Hans": "模糊音",
                "zh-Hant": "模糊音",
                "es": "Pinyin aproximado",
            }
            for lang in bp.LANGUAGES:
                with self.subTest(lang=lang):
                    kbd_path = out / lang / "Skins/Embedded/Items/Keyboard.qml"
                    self.assertTrue(kbd_path.is_file(), f"missing {kbd_path}")
                    kbd_text = kbd_path.read_text(encoding="utf-8")
                    assert_keyboard_qml_contract(self, kbd_text, f"{lang}/Keyboard.qml")
                    # Keyboard.qml keycaps must not be rewritten by scI18n.
                    self.assertNotIn("Math.scI18n", kbd_text, f"{lang}/Keyboard.qml")

                    main_text = (out / lang / "Skins/Embedded/EmbeddedMain.qml").read_text(encoding="utf-8")
                    self.assertIn('property string scImeMode: "native"', main_text)
                    self.assertIn("property bool scImeFuzzy: true", main_text)
                    self.assertIn('key === "imeMode"', main_text)
                    self.assertIn('key === "imeFuzzy"', main_text)
                    self.assertIn('key === "ime_mode"', main_text)
                    self.assertIn('key === "ime_fuzzy"', main_text)

                    dev_text = (
                        out / lang / "Skins/Embedded/Views/ControlCenter/Tabs/Preferences/DeviceTabContent.qml"
                    ).read_text(encoding="utf-8")
                    self.assertNotIn('objectName: "EngineX_ImeMode"', dev_text)
                    self.assertIn('objectName: "EngineX_ImeFuzzy"', dev_text)
                    fuzzy_label = expected_fuzzy_labels[lang]
                    self.assertIn(fuzzy_label, dev_text, (lang, fuzzy_label))

                    about_text = (
                        out / lang / "Skins/Embedded/Views/ControlCenter/Tabs/Preferences/AboutTabContent.qml"
                    ).read_text(encoding="utf-8")
                    self.assertIn('objectName: "EngineX_AboutProjectCard"', about_text)
                    self.assertIn("LaokeQwQ/EngineX-OS-Prime4Plus", about_text)


if __name__ == "__main__":
    unittest.main()
