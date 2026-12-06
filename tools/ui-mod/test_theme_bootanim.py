#!/usr/bin/env python3
"""Static, JS-runtime (Node VM), and real-5.4.0-QRC 4-pack build tests for
EngineX Custom UI Skins (EngineOS.UI.Style 1.0), Custom Animated Boot Splash
(SplashScreen.qml + live on-deck preview), and On-Deck Device Settings
(UI Skin, Boot Animation, StageLinQ Bridge)."""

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

SPEC = importlib.util.spec_from_file_location("ui_mod_build_packs_theme_bootanim", BUILD_PACKS)
bp = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(bp)

STOCK_SPLASH_QML = """import QtQuick 2.0
import airQuick 1.0
import StateMap 1.0

Loader {
    id: splashscreenLoader
    anchors.fill: parent

    property url source

    active: !Planck.hasCommandLineArgument("noSplashScreen")
    sourceComponent: FocusScope {
        id: splashscreen

        AIRMouseEventBlocker {}

        property string geometryTag: `${PlanckGUI.views.isPortrait ? "_portrait" : PlanckGUI.views.isAspect16x9 ? "_16x9" : ""}`

        readonly property bool hasConfirmation: PlanckGUI.views.splashScreenController.viewModel.hasConfirmation
        readonly property bool isReady: PlanckGUI.views.splashScreenController.viewModel.isReady

        Image {
            source: splashscreen.hasConfirmation && splashscreen.isReady
                ? Qt.resolvedUrl(`../img/SplashScreen_NoText${geometryTag}.png`)
                : splashscreenLoader.source
        }

        Image {
            id: overlay
            visible: planckQuickView.isMainScreen &&
                source.toString().length > 0 &&
                !(splashscreen.hasConfirmation && !splashscreen.isReady)

            states: [
                State {
                    when: Planck.isInternalBuild()
                    PropertyChanges {
                        target: overlay
                        source: Qt.resolvedUrl(`../img/SplashScreen_InternalOverlay${geometryTag}.png`)
                    }
                },
                State {
                    when: Planck.isBetaBuild()
                    PropertyChanges {
                        target: overlay
                        source: Qt.resolvedUrl(`../img/SplashScreen_BetaOverlay${geometryTag}.png`)
                    }
                }
            ]
        }

        SequentialAnimation {
            running: PlanckGUI.views.splashScreenController.viewModel.isUnlocked

            PauseAnimation {
                duration: PlanckGUI.views.splashScreenController.viewModel.hasConfirmation ? 0 : 500
            }

            NumberAnimation {
                target: splashscreen
                property: "opacity"
                duration: PlanckGUI.views.splashScreenController.viewModel.hasConfirmation ? 1000 : 2000
                from: 1
                to: 0
                easing.type: Easing.OutQuad
            }

            PropertyAction {
                target: splashscreenLoader
                property: "active"
                value: false
            }
        }

        Loader {
            anchors.fill: parent
            sourceComponent: SplashScreenWithAcknowledgement {}
            active: splashscreen.hasConfirmation && splashscreen.isReady
        }
    }
}
"""

VERIFIED_STYLE_KEYS = {
    "base01Color", "opaqueBase01Color", "surfaceCast01Color",
    "surface01Color", "surface02Color", "surface03Color", "surface04Color",
    "font01Color", "font02Color", "fontStaticBrightColor", "fontInverted02Color",
    "icon01Color", "icon02Color", "icon03Color", "iconStaticBrightColor",
    "active01Color", "active02Color", "active03Color", "activeFauxOpacityColor", "activePadFontColor",
    "focus01Color", "focus02Color",
    "disabled01Color", "disabled02Color", "error01Color",
    "loopActiveColor", "loopInactiveColor", "loopLabelBackgroundColor",
    "stemsEnabledColor", "slicer01Color", "slicer02Color", "gridlinesColor",
    "waveformRGBLowColor", "waveformRGBMidColor", "waveformRGBHighColor",
    "waveformLowColor", "waveformMidColor", "waveformHighColor",
    "keyboardAlphanumericColor", "keyboardNonAlphanumericColor",
    "screenSaverBackgroundColor", "splashScreenBackgroundColor",
    "deckBlueColor", "deckCyanColor", "deckGreenColor", "deckLimeColor",
    "deckOrangeColor", "deckPurpleColor", "deckRedColor", "deckYellowColor",
}

PRESET_IDS = ("gothic-void", "cyber-booth", "aurora-nebula", "sakura-night")
BOOT_ANIM_IDS = ("stock", "cyber", "vinyl", "minimal", "custom")


def check_balanced_delimiters(src: str, label: str = "QML") -> None:
    """Verify balanced {}, [], () in QML/JS source, ignoring strings, comments, and regex literals."""
    stack: list[tuple[str, int]] = []
    pairs = {"}": "{", "]": "[", ")": "("}
    regex_prev_words = {"return", "case", "in", "of", "typeof", "void", "delete", "throw", "new", "else", "do"}
    i = 0
    n = len(src)
    line = 1
    last_tok = ""
    while i < n:
        ch = src[i]
        if ch == "\n":
            line += 1
            i += 1
            continue
        if ch in " \t\r":
            i += 1
            continue
        if ch == "/" and i + 1 < n and src[i + 1] == "/":
            nl = src.find("\n", i + 2)
            i = n if nl < 0 else nl
            continue
        if ch == "/" and i + 1 < n and src[i + 1] == "*":
            end = src.find("*/", i + 2)
            if end < 0:
                raise AssertionError(f"{label}: unterminated block comment starting at line {line}")
            line += src[i:end + 2].count("\n")
            i = end + 2
            continue
        if ch == "/" and (last_tok == "" or last_tok in "({[=,:;!?&|+-*~^%<>" or last_tok in regex_prev_words):
            j = i + 1
            in_class = False
            closed = False
            while j < n and src[j] != "\n":
                c = src[j]
                if c == "\\":
                    j += 2
                    continue
                if c == "[":
                    in_class = True
                elif c == "]":
                    in_class = False
                elif c == "/" and not in_class:
                    j += 1
                    while j < n and src[j].isalpha():
                        j += 1
                    closed = True
                    break
                j += 1
            if closed:
                i = j
                last_tok = "regex"
                continue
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
                raise AssertionError(f"{label}: unterminated string literal ({q}) near line {line}")
            last_tok = "str"
            continue
        if ch in "{[(":
            stack.append((ch, line))
            last_tok = ch
            i += 1
            continue
        if ch in "}])":
            if not stack or stack[-1][0] != pairs[ch]:
                top = stack[-1] if stack else None
                raise AssertionError(f"{label}: mismatched {ch!r} at line {line} (stack top: {top})")
            stack.pop()
            last_tok = ch
            i += 1
            continue
        if ch.isalnum() or ch in ("_", "$"):
            j = i + 1
            while j < n and (src[j].isalnum() or src[j] in ("_", "$")):
                j += 1
            last_tok = src[i:j]
            i = j
            continue
        last_tok = ch
        i += 1
    if stack:
        raise AssertionError(f"{label}: unclosed delimiters remaining: {stack[:5]}")


def extract_service_function(name: str) -> str:
    m = re.search(rf"\tfunction {re.escape(name)}\([^)]*\)\s*\{{[\s\S]*?\n\t\}}", bp.SERVICES_MAIN)
    assert m is not None, f"missing function {name} in SERVICES_MAIN"
    return m.group(0)


def extract_service_obj(prop_name: str) -> str:
    m = re.search(rf"readonly property var {re.escape(prop_name)}:\s*\((\{{[\s\S]*?\n\t\}})\)", bp.SERVICES_MAIN)
    assert m is not None, f"missing property {prop_name} in SERVICES_MAIN"
    return m.group(1)


def apply_splash_edits(stock: str = STOCK_SPLASH_QML) -> str:
    old_root = bp.ROOT
    try:
        bp.ROOT = "Skins/Embedded/"
        ed = bp.edits(False)
        key = bp.ROOT + "Items/SplashScreen.qml"
        assert key in ed, f"{key} missing from edits()"
        text = stock
        for old, new in ed[key]:
            text = bp.patch(text, old, new, key)
        return text
    finally:
        bp.ROOT = old_root


class ThemeBootAnimStaticTest(unittest.TestCase):
    def test_splash_screen_contract_and_175_preserved(self):
        splash = apply_splash_edits()
        check_balanced_delimiters(splash, "SplashScreen.qml")

        # #175 anchors.fill: parent preserved verbatim on stock Image and overlay
        self.assertIn("anchors.fill: parent\n\t\t\tsource:", splash)
        self.assertIn("id: overlay\n\t\t\tanchors.fill: parent\n", splash)

        # Stock non-blocking lifecycle and acknowledgement dialog remain intact
        self.assertIn("SequentialAnimation {", splash)
        self.assertIn("PlanckGUI.views.splashScreenController.viewModel.isUnlocked", splash)
        self.assertIn("hasConfirmation", splash)
        self.assertIn("isReady", splash)
        self.assertIn("SplashScreenWithAcknowledgement {}", splash)
        self.assertIn("readonly property bool ackActive: splashscreen.hasConfirmation && splashscreen.isReady", splash)
        self.assertIn("visible: !splashscreen.ackActive && splashscreen.bootAnim !== \"stock\"", splash)

        # Cold-start local QML config + loopback HTTP reader (no Qt6-blocked file:// XHR) and all 4 custom boot modes
        self.assertIn("function readBootSplashConfig()", splash)
        self.assertIn("file:///data/enginex/ui/boot-splash-config.qml", splash)
        self.assertIn("http://127.0.0.1:8080/v1/enginex/theme", splash)
        self.assertIn('EngineX_BootMode_cyber', splash)
        self.assertIn('EngineX_BootMode_vinyl', splash)
        self.assertIn('EngineX_BootMode_minimal', splash)
        self.assertIn("AnimatedImage {", splash)
        self.assertIn("id: customSplashAnim", splash)
        self.assertIn("fillMode: Image.PreserveAspectCrop", splash)
        self.assertIn("cache: false", splash)
        self.assertIn("RotationAnimator on rotation", splash)
        self.assertIn("SequentialAnimation on height", splash)
        self.assertIn("SequentialAnimation on x", splash)
        self.assertIn("EngineX OS", splash)
        self.assertIn("PRIME 4+ · JC11S", splash)
        self.assertIn("EngineX OS · PRIME 4+", splash)
        self.assertIn("visible: splashscreen.showStockSplash", splash)

    def test_embedded_main_skin_wallpaper_preview_and_keyboard_style_guards(self):
        # Properties and safe EngineOS.UI.Style guards in SERVICES_MAIN
        for tok in (
            'property string scUiTheme: "stock"',
            'property string scBootAnim: "stock"',
            "property bool scStageLinqRelay: false",
            "property int scThemeRev: 0",
            "property int scBootPreviewSeq: -1",
            'property string scWallpaperUrl: ""',
            "property int scWallpaperOpacity: 72",
            "property int scWallpaperFocalX: 50",
            "property int scWallpaperFocalY: 50",
            "property int scWallpaperScale: 100",
            'typeof Style === "undefined" || !Style',
            'typeof Style.resetTheme === "function"',
            "(k in Style)",
            "http://127.0.0.1:8080/v1/enginex/theme",
            "activeFauxOpacityColor: true",
            "waveformRGBLowColor: true",
        ):
            self.assertIn(tok, bp.SERVICES_MAIN)

        for preset in PRESET_IDS:
            self.assertIn(f'"{preset}":', bp.SERVICES_MAIN)

        # DreamSkin continuous artwork layer behind UI (z: -999, never captures touch) + safe-area vignette scrim
        self.assertIn("id: scCustomWallpaperLayer", bp.CUSTOM_WALLPAPER_LAYER)
        self.assertIn("id: scCustomWallpaper", bp.CUSTOM_WALLPAPER_LAYER)
        self.assertIn("z: -999", bp.CUSTOM_WALLPAPER_LAYER)
        self.assertIn("enabled: false", bp.CUSTOM_WALLPAPER_LAYER)
        self.assertIn('visible: root.scActiveDreamSkinArt !== ""', bp.CUSTOM_WALLPAPER_LAYER)
        self.assertIn("id: scCustomWallpaperScrim", bp.CUSTOM_WALLPAPER_LAYER)

        # Live boot animation preview overlay (3.5s timer + tap-to-dismiss)
        self.assertIn("id: scBootPreviewTimer", bp.SERVICES_MAIN)
        self.assertIn("interval: 3500", bp.SERVICES_MAIN)
        self.assertIn("id: scBootPreviewOverlay", bp.BOOT_PREVIEW_OVERLAY)
        self.assertIn("onClicked: root.scDismissBootPreview()", bp.BOOT_PREVIEW_OVERLAY)
        self.assertIn("AnimatedImage {", bp.BOOT_PREVIEW_OVERLAY)

        # Chinese IME keyboard follows EngineOS.UI.Style with safe fallbacks
        self.assertIn('typeof Style !== "undefined" && Style && Style.active01Color ? Style.active01Color : "#00b0ff"', bp.KEYBOARD_QML_BODY)
        self.assertIn('Style.surface01Color ? Style.surface01Color : "#121519"', bp.KEYBOARD_QML_BODY)
        self.assertIn('Style.keyboardAlphanumericColor ? Style.keyboardAlphanumericColor : "#262b33"', bp.KEYBOARD_QML_BODY)

        old_root = bp.ROOT
        try:
            bp.ROOT = "Skins/Embedded/"
            ed = bp.edits(False)
        finally:
            bp.ROOT = old_root
        kbd_edits = "\n".join(new for _, new in ed["Skins/Embedded/Items/Keyboard.qml"])
        self.assertIn("import EngineOS.UI.Style 1.0", kbd_edits)

    def test_device_settings_entries_and_four_language_i18n(self):
        # Verify DeviceTabContent.qml rows and ordering
        self.assertIn('objectName: "EngineX_UiTheme"', bp.THEME_BOOT_ENTRIES)
        self.assertIn('text: "UI Skin"', bp.THEME_BOOT_ENTRIES)
        self.assertIn('root.scCall("uiTheme=" + ids[index])', bp.THEME_BOOT_ENTRIES)
        self.assertIn('objectName: "EngineX_BootAnim"', bp.THEME_BOOT_ENTRIES)
        self.assertIn('text: "Boot Animation"', bp.THEME_BOOT_ENTRIES)
        self.assertIn('root.scCall("bootAnim=" + ids[index])', bp.THEME_BOOT_ENTRIES)
        self.assertIn('objectName: "EngineX_StageLinqRelay"', bp.THEME_BOOT_ENTRIES)
        self.assertIn('text: "StageLinQ Bridge"', bp.THEME_BOOT_ENTRIES)
        self.assertIn("checkedExternally: !!root.scStageLinqRelay", bp.THEME_BOOT_ENTRIES)
        self.assertIn('root.scCall("stageLinqRelay=" + (root.scStageLinqRelay ? 0 : 1))', bp.THEME_BOOT_ENTRIES)

        old_root = bp.ROOT
        try:
            bp.ROOT = "Skins/Embedded/"
            dev_edits = bp.edits(False)["Skins/Embedded/Views/ControlCenter/Tabs/Preferences/DeviceTabContent.qml"]
        finally:
            bp.ROOT = old_root
        dev_joined = "\n".join(new for _, new in dev_edits)
        self.assertLess(dev_joined.index('objectName: "EngineX_ImeFuzzy"'), dev_joined.index('objectName: "EngineX_UiTheme"'))
        self.assertLess(dev_joined.index('objectName: "EngineX_UiTheme"'), dev_joined.index('objectName: "EngineX_BootAnim"'))
        self.assertLess(dev_joined.index('objectName: "EngineX_BootAnim"'), dev_joined.index('objectName: "EngineX_StageLinqRelay"'))
        self.assertLess(dev_joined.index('objectName: "EngineX_StageLinqRelay"'), dev_joined.index('text: "Pad LED Brightness"'))

        # Verify all 4 languages in load_dict() and encoded_dicts() with zero collisions
        rows = bp.load_dict()
        required_keys = (
            "UI Skin", "Stock", "Gothic Void", "Cyber Booth", "Aurora Nebula",
            "Sakura Midnight", "Custom",
            "Boot Animation", "Cyber Pulse", "Vinyl Spin", "Minimal Dark",
            "StageLinQ Bridge", "Boot Animation Preview", "Tap to dismiss",
        )
        for en in required_keys:
            self.assertIn(en, rows, f"missing i18n entry for {en!r}")
            for lang in ("zh-Hans", "zh-Hant", "es"):
                val = rows[en][lang]
                self.assertTrue(val and val.strip(), f"empty translation for {en!r} ({lang})")
                if val != en:
                    self.assertNotIn(val, rows, f"i18n collision: {en!r} ({lang})={val!r} shadows another key")
        dicts = bp.encoded_dicts(rows)
        for lang in bp.LANGUAGES:
            parsed = json.loads(dicts[lang])
            for en in required_keys:
                want = en if lang == "en" else rows[en][lang]
                self.assertEqual(parsed[en], want, (lang, en))


@unittest.skipUnless(shutil.which("node"), "Node is required for JS runtime verification")
class ThemeBootAnimRuntimeTest(unittest.TestCase):
    def test_skin_engine_presets_custom_wallpaper_and_boot_preview_js(self):
        fns = [
            extract_service_function(n)
            for n in (
                "scSameItems", "scFxMsApply", "scFxMsInteger", "scNormalizeUiTheme",
                "scReadLocalText", "scApplyUiTheme", "scApplyThemePayload",
                "scLoadLocalCustomTheme", "scFetchCustomTheme", "scBootstrapUiTheme",
                "scTriggerBootPreview", "scDismissBootPreview",
                "scApplyQuery", "scApply", "scParseSettingsConf",
            )
        ]
        style_keys_js = extract_service_obj("scStyleColorKeys")
        palettes_js = extract_service_obj("scUiThemePalettes")
        art_files_js = extract_service_obj("scDreamSkinArtFiles")

        script = f"""
const assert = require('node:assert/strict');
const vm = require('vm');

const noop = new Proxy(function() {{}}, {{ get: () => noop, apply: () => noop }});
const VERIFIED_KEYS = {json.dumps(sorted(VERIFIED_STYLE_KEYS))};
const PRESETS = {json.dumps(list(PRESET_IDS))};

let resetCalls = 0;
let styleWrites = {{}};
let throwOnKey = "";
const Style = {{
    resetTheme() {{
        resetCalls++;
        styleWrites = {{}};
    }},
}};
for (const k of VERIFIED_KEYS) {{
    Object.defineProperty(Style, k, {{
        enumerable: true,
        configurable: true,
        get() {{ return styleWrites[k] || "#000000"; }},
        set(v) {{
            if (k === throwOnKey) throw new Error("simulated setter failure");
            styleWrites[k] = v;
        }},
    }});
}}

const localFiles = {{}};
const httpRequests = [];
class XMLHttpRequest {{
    open(method, url, asyncFlag) {{
        this.method = method;
        this.url = url;
        this.asyncFlag = asyncFlag;
        this.readyState = 1;
        this.status = 0;
        this.responseText = "";
        this.aborted = false;
    }}
    abort() {{ this.aborted = true; }}
    send() {{
        if (this.url.startsWith("file://")) {{
            this.readyState = 4;
            if (this.url in localFiles) {{
                this.status = 200;
                this.responseText = localFiles[this.url];
            }} else {{
                this.status = 404;
                this.responseText = "";
            }}
            if (typeof this.onreadystatechange === "function") this.onreadystatechange();
            return;
        }}
        httpRequests.push(this);
    }}
}}

let previewTimerRestarts = 0;
let previewTimerStops = 0;
const state = {{
    Style, XMLHttpRequest,
    scUiTheme: "stock", scBootAnim: "stock", scStageLinqRelay: false,
    scThemeRev: 0, scBootPreviewSeq: -1, scBootPreviewSynced: false,
    scWallpaperUrl: "", scWallpaperPresetArt: "", scWallpaperOpacity: 72,
    scWallpaperFocalX: 50, scWallpaperFocalY: 50, scWallpaperScale: 100,
    scCustomThemeColors: {{}}, scThemeXhr: null, scThemeReqSeq: 0,
    scBootPreviewVisible: false, scBootPreviewCustomUrl: "",
    scBootPreviewTimer: {{
        restart() {{ previewTimerRestarts++; }},
        stop() {{ previewTimerStops++; }},
    }},
    scImeMode: "native", scImeFuzzy: true,
    scFanMode: "auto", scPerfProfile: "balanced", scGitHubMirror: "auto", scAutoGc: true,
    scLedBrightness: 100, scLedBrightnessSaved: 100, scUIScale: 100,
    scCueCountdown: true, scDriveProtect: true, scBpmDecimals: 2, scTracklistWaveform: true,
    scRbLibraryView: "folders", scReverseJogLeft: false, scReverseJogRight: false, scSdHighSpeed: false,
    scBeatJumpPads: false, scRollHideTriplets: false, scPadModeSlots: ["Default","Default","Default","Default"],
    scPadModeSlotAll: ["Default","CUES","LOOPS","AUTO","ROLL","SLICER","FIXED","SAMPLER","STEMS","BEAT_JUMP"],
    scColorFxSlot: "all", scColorFxSlots: ["stock","stock","stock","stock"], scCfxLastStyle: "dub_echo",
    scShadowDebug: false, scSources: [], scLoggedIn: [], scFeaturesOff: [],
    scHasStemsEq: false, scStemsEqApplied: false, scUiLoaded: false, scLastGoodTimeZone: "",
    scFxTimeMode: "beats", scFxTimeMs: 500, scFxMsWanted: -1, scSearchFields: ["song", "artist"],
    Object, Number, String, Array, Math, JSON, RegExp, parseInt, isNaN, decodeURIComponent,
    Planck: {{ getProperty: () => ({{ translator: {{ index: 0 }} }}) }}, Config: noop,
}};
state.root = state;
const ctx = new Proxy(state, {{
    has: () => true,
    get: (o, k) => k in o ? o[k] : noop,
    set: (o, k, v) => {{ o[k] = v; return true; }},
}});
vm.createContext(ctx);
state.scStyleColorKeys = vm.runInContext("(" + {json.dumps(style_keys_js)} + ")", ctx);
state.scUiThemePalettes = vm.runInContext("(" + {json.dumps(palettes_js)} + ")", ctx);
state.scDreamSkinArtFiles = vm.runInContext("(" + {json.dumps(art_files_js)} + ")", ctx);
for (const src of {json.dumps(fns)}) vm.runInContext(src, ctx);

// 1. All 4 built-in DreamSkin presets reset first, use transparent base01Color + smoked-glass surface01Color
const hexRe = /^#([0-9a-fA-F]{{6}}|[0-9a-fA-F]{{8}})$/;
for (const preset of PRESETS) {{
    const before = resetCalls;
    state.scUiTheme = preset;
    state.scApplyUiTheme();
    assert.equal(resetCalls, before + 1, "resetTheme must run before " + preset);
    assert.equal(styleWrites.base01Color, "#00000000", preset + " must use transparent base01Color for continuous artwork");
    assert.equal(styleWrites.surface01Color.length, 9, preset + " must use #AARRGGBB smoked-glass surface01Color");
    const written = Object.keys(styleWrites);
    assert.ok(written.length >= 25, preset + " should set full smoked-glass palette");
    for (const k of written) {{
        assert.ok(VERIFIED_KEYS.includes(k), preset + " wrote unverified key " + k);
        assert.match(styleWrites[k], hexRe, preset + " invalid hex for " + k);
    }}
}}

// 2. Switching back to stock ONLY resets theme and sets zero overrides
const beforeStock = resetCalls;
state.scUiTheme = "stock";
state.scApplyUiTheme();
assert.equal(resetCalls, beforeStock + 1);
assert.deepEqual(styleWrites, {{}});

// 3. Custom theme filters unverified keys, rejects bad hex, survives throwing setter
state.scUiTheme = "custom";
state.scCustomThemeColors = {{
    base01Color: "#00000000",
    active01Color: "#ff00aa",
    font02Color: "#ffffffcc",
    resetTheme: "#111111",
    evilProp: "#222222",
    surface01Color: "not-a-color",
    surface02Color: "#102030",
}};
throwOnKey = "surface02Color";
state.scApplyUiTheme();
throwOnKey = "";
assert.equal(styleWrites.base01Color, "#00000000");
assert.equal(styleWrites.active01Color, "#ff00aa");
assert.equal(styleWrites.font02Color, "#ffffffcc");
assert.equal(styleWrites.surface01Color, undefined);
assert.equal(styleWrites.evilProp, undefined);
assert.equal(typeof Style.resetTheme, "function");

// 4. Optimistic scApplyQuery (including legacy alias cyber-neon -> cyber-booth)
state.scApplyQuery("uiTheme=cyber-neon&bootAnim=vinyl&stageLinqRelay=1");
assert.equal(state.scUiTheme, "cyber-booth");
assert.equal(state.scBootAnim, "vinyl");
assert.equal(state.scStageLinqRelay, true);
assert.equal(styleWrites.active01Color, "#00e5ff");
// Bogus values rejected
state.scApplyQuery("uiTheme=bogus&bootAnim=nope&stageLinqRelay=0");
assert.equal(state.scUiTheme, "cyber-booth");
assert.equal(state.scBootAnim, "vinyl");
assert.equal(state.scStageLinqRelay, false);

// 5. scApply: bootPreviewSeq MUST NOT trigger on initial sync (even when > 0), MUST trigger on increment
state.scBootPreviewSeq = -1;
state.scBootPreviewSynced = false;
state.scBootPreviewVisible = false;
previewTimerRestarts = 0;
state.scApply({{ uiTheme: "custom", bootAnim: "custom", stageLinqRelay: true, themeRev: 1, bootPreviewSeq: 5 }});
assert.equal(state.scUiTheme, "custom");
assert.equal(state.scBootAnim, "custom");
assert.equal(state.scStageLinqRelay, true);
assert.equal(state.scThemeRev, 1);
assert.equal(state.scBootPreviewSeq, 5);
assert.equal(state.scBootPreviewVisible, false, "must NOT preview on initial sync");
assert.equal(previewTimerRestarts, 0);

// themeRev bump triggered GET /v1/enginex/theme -> respond with custom colors + wallpaper + focal framing
assert.ok(httpRequests.length >= 1);
const themeReq = httpRequests[httpRequests.length - 1];
assert.equal(themeReq.method, "GET");
assert.equal(themeReq.url, "http://127.0.0.1:8080/v1/enginex/theme");
themeReq.readyState = 4;
themeReq.status = 200;
themeReq.responseText = JSON.stringify({{
    uiTheme: "custom",
    customTheme: {{ colors: {{ base01Color: "#00000000", active01Color: "#00ff88" }}, wallpaperOpacity: 60, focalX: 30, focalY: 70, wallpaperScale: 120 }},
    wallpaper: {{ present: true, file: "wallpaper.jpg", opacity: 60, focalX: 30, focalY: 70, scale: 120 }},
    bootSplash: {{ present: true, file: "boot-splash.webp" }},
}});
themeReq.onreadystatechange();
assert.equal(styleWrites.base01Color, "#00000000");
assert.equal(styleWrites.active01Color, "#00ff88");
assert.equal(state.scWallpaperUrl, "file:///data/enginex/ui/wallpaper.jpg");
assert.equal(state.scWallpaperOpacity, 60);
assert.equal(state.scWallpaperFocalX, 30);
assert.equal(state.scWallpaperFocalY, 70);
assert.equal(state.scWallpaperScale, 120);

// Unchanged bootPreviewSeq does NOT trigger preview
state.scApply({{ bootPreviewSeq: 5 }});
assert.equal(state.scBootPreviewVisible, false);
assert.equal(previewTimerRestarts, 0);

// Subsequent increment DOES trigger preview and refreshes bootSplash via loopback HTTP /v1/enginex/theme
state.scApply({{ bootPreviewSeq: 6 }});
assert.equal(state.scBootPreviewVisible, true);
assert.equal(previewTimerRestarts, 1);
const prevReq = httpRequests[httpRequests.length - 1];
assert.equal(prevReq.url, "http://127.0.0.1:8080/v1/enginex/theme");
prevReq.readyState = 4;
prevReq.status = 200;
prevReq.responseText = JSON.stringify({{ bootAnim: "custom", bootSplash: {{ present: true, file: "boot-splash.gif" }} }});
prevReq.onreadystatechange();
assert.equal(state.scBootPreviewCustomUrl, "file:///data/enginex/ui/boot-splash.gif");

// Tap-to-dismiss stops timer and hides overlay
state.scDismissBootPreview();
assert.equal(state.scBootPreviewVisible, false);
assert.equal(previewTimerStops, 1);

// Downward reset (daemon restart) does NOT trigger spurious preview, then next bump does
state.scApply({{ bootPreviewSeq: 0 }});
assert.equal(state.scBootPreviewVisible, false);
state.scApply({{ bootPreviewSeq: 1 }});
assert.equal(state.scBootPreviewVisible, true);
state.scDismissBootPreview();

// Path traversal in wallpaper payload rejected
state.scApplyThemePayload({{ colors: {{}}, wallpaperFile: "../etc/passwd", wallpaperOpacity: 150 }});
assert.equal(state.scWallpaperUrl, "");
assert.equal(state.scWallpaperOpacity, 90);

// 6. scParseSettingsConf parses ui_theme (and normalizes legacy aliases), boot_anim, stagelinq_relay & resets defaults
state.scParseSettingsConf("ui_theme=emerald-pulse\\nboot_anim=cyber\\nstagelinq_relay=1\\n");
assert.equal(state.scUiTheme, "aurora-nebula");
assert.equal(state.scBootAnim, "cyber");
assert.equal(state.scStageLinqRelay, true);
assert.equal(styleWrites.active01Color, "#38e8d5");

state.scParseSettingsConf("ui_theme=invalid\\nboot_anim=invalid\\nstagelinq_relay=0\\n");
assert.equal(state.scUiTheme, "stock");
assert.equal(state.scBootAnim, "stock");
assert.equal(state.scStageLinqRelay, false);
assert.deepEqual(styleWrites, {{}});

// 7. Cold-start bootstrap fetches live loopback HTTP /v1/enginex/theme (no Qt6-blocked file:// XHR)
state.scBootstrapUiTheme();
const bootReq = httpRequests[httpRequests.length - 1];
assert.equal(bootReq.method, "GET");
assert.equal(bootReq.url, "http://127.0.0.1:8080/v1/enginex/theme");
bootReq.readyState = 4;
bootReq.status = 200;
bootReq.responseText = JSON.stringify({{
    uiTheme: "custom",
    bootAnim: "minimal",
    stageLinqRelay: true,
    customTheme: {{
        colors: {{ base01Color: "#00000000", active01Color: "#ffaa00", focus01Color: "#b338280e" }},
        wallpaperFile: "wallpaper.png",
        wallpaperOpacity: 75,
    }},
}});
bootReq.onreadystatechange();
assert.equal(state.scUiTheme, "custom");
assert.equal(state.scBootAnim, "minimal");
assert.equal(state.scStageLinqRelay, true);
assert.equal(state.scWallpaperUrl, "file:///data/enginex/ui/wallpaper.png");
assert.equal(state.scWallpaperOpacity, 75);
assert.equal(styleWrites.active01Color, "#ffaa00");
assert.equal(styleWrites.focus01Color, "#b338280e");

console.log("THEME_BOOTANIM_JS_PASS");
"""
        r = subprocess.run(["node", "-e", script], capture_output=True, text=True, timeout=30)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("THEME_BOOTANIM_JS_PASS", r.stdout)

    def test_splash_screen_read_boot_config_js(self):
        # Never block the Qt GUI thread with synchronous XMLHttpRequest anywhere in build_packs.py
        self.assertNotRegex(BUILD_PACKS.read_text(encoding="utf-8"), r"\.open\([^\n]*, false\)")
        splash = apply_splash_edits()
        # Never issue Qt6-blocked file:// XMLHttpRequest in SplashScreen.qml
        self.assertNotIn('open("GET", "file://', splash)
        m_apply = re.search(r"        function applyBootConfig\(mode, splashFile\) \{[\s\S]*?\n        \}", splash)
        m_cfg = re.search(r"        function readBootSplashConfig\(\) \{[\s\S]*?\n        \}", splash)
        self.assertIsNotNone(m_apply)
        self.assertIsNotNone(m_cfg)

        script = f"""
const assert = require('node:assert/strict');
const vm = require('vm');
let localObj = null;
let httpResp = null;
let shouldThrow = false;
const Component = {{ Ready: 1, Error: 3 }};
const Qt = {{
    createComponent(url) {{
        assert.equal(url, "file:///data/enginex/ui/boot-splash-config.qml");
        if (!localObj) return {{ status: Component.Error }};
        return {{ status: Component.Ready, createObject() {{ return localObj; }} }};
    }}
}};
class XMLHttpRequest {{
    open(m, u) {{ this.url = u; this.readyState = 1; }}
    send() {{
        if (shouldThrow) throw new Error("io fail");
        this.readyState = 4;
        if (httpResp !== null) {{
            this.status = 200;
            this.responseText = httpResp;
        }} else {{
            this.status = 404;
            this.responseText = "";
        }}
        if (typeof this.onreadystatechange === "function") this.onreadystatechange();
    }}
}}
const ctx = {{ bootAnim: "stock", customSplashUrl: "", Qt, Component, XMLHttpRequest, JSON, String }};
vm.createContext(ctx);
vm.runInContext({json.dumps(m_apply.group(0))}, ctx);
vm.runInContext({json.dumps(m_cfg.group(0))}, ctx);

// Missing config & offline HTTP -> stock
ctx.readBootSplashConfig();
assert.equal(ctx.bootAnim, "stock");
assert.equal(ctx.customSplashUrl, "");

// 0ms local boot-splash-config.qml works even before stream-sync HTTP responds
localObj = {{ bootAnim: "cyber", customSplashFile: "", destroy() {{}} }};
ctx.readBootSplashConfig();
assert.equal(ctx.bootAnim, "cyber");
assert.equal(ctx.customSplashUrl, "");

// Custom GIF splash via boot-splash-config.qml
localObj = {{ bootAnim: "custom", customSplashFile: "boot-splash.gif", destroy() {{}} }};
ctx.readBootSplashConfig();
assert.equal(ctx.bootAnim, "custom");
assert.equal(ctx.customSplashUrl, "file:///data/enginex/ui/boot-splash.gif");

// Path traversal blocked -> safe fallback to stock
localObj = {{ bootAnim: "custom", customSplashFile: "../../etc/shadow", destroy() {{}} }};
ctx.readBootSplashConfig();
assert.equal(ctx.bootAnim, "stock");
assert.equal(ctx.customSplashUrl, "");

// Loopback HTTP response updates bootAnim & customSplashUrl cleanly
localObj = null;
httpResp = JSON.stringify({{ bootAnim: "custom", bootSplash: {{ present: true, file: "boot-splash.webp" }} }});
ctx.readBootSplashConfig();
assert.equal(ctx.bootAnim, "custom");
assert.equal(ctx.customSplashUrl, "file:///data/enginex/ui/boot-splash.webp");

// Malformed JSON / XHR error leaves safe state
ctx.bootAnim = "stock";
ctx.customSplashUrl = "";
httpResp = "{{bad json";
ctx.readBootSplashConfig();
assert.equal(ctx.bootAnim, "stock");
shouldThrow = true;
ctx.readBootSplashConfig();
assert.equal(ctx.bootAnim, "stock");

console.log("SPLASH_CONFIG_JS_PASS");
"""
        r = subprocess.run(["node", "-e", script], capture_output=True, text=True, timeout=30)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("SPLASH_CONFIG_JS_PASS", r.stdout)


class ThemeBootAnimReal540BuildTest(unittest.TestCase):
    def test_build_all_four_language_packs_against_540_qrc(self):
        qrc = legacy.qrc_dir("5.4.0")
        if not qrc.is_dir():
            self.skipTest(f"{qrc} not found (set ENGINEX_LAB to 5.4.0 QRC)")

        # Verify stock EmbeddedMain.qml passes verify_boot_ready_loader cleanly
        stock_main = (qrc / "Skins/Embedded/EmbeddedMain.qml").read_text(encoding="utf-8")
        bp.verify_boot_ready_loader(stock_main)

        with tempfile.TemporaryDirectory(prefix="theme-bootanim-540-") as td:
            out = Path(td) / "packs"
            r = subprocess.run(
                [sys.executable, str(BUILD_PACKS), "--qrc", str(qrc), "--out", str(out)],
                capture_output=True,
                text=True,
                timeout=120,
            )
            self.assertEqual(r.returncode, 0, r.stdout + r.stderr)

            expected_labels = {
                "en": ("UI Skin", "Boot Animation", "StageLinQ Bridge"),
                "zh-Hans": ("界面皮肤", "开机动画", "StageLinQ 桥接"),
                "zh-Hant": ("介面皮膚", "開機動畫", "StageLinQ 橋接"),
                "es": ("Tema de interfaz", "Animación de inicio", "Puente StageLinQ"),
            }

            for lang in bp.LANGUAGES:
                with self.subTest(lang=lang):
                    emb_dir = out / lang / "Skins/Embedded"

                    # 1. EmbeddedMain.qml
                    main_text = (emb_dir / "EmbeddedMain.qml").read_text(encoding="utf-8")
                    check_balanced_delimiters(main_text, f"{lang}/EmbeddedMain.qml")
                    self.assertEqual(main_text.count("import EngineOS.UI.Style 1.0"), 1)
                    self.assertIn('objectName: "SplashScreenLoader"', main_text)
                    self.assertIn("/v1/enginex/boot/ready", main_text)
                    self.assertIn('property string scUiTheme: "stock"', main_text)
                    self.assertIn('property string scBootAnim: "stock"', main_text)
                    self.assertIn("property bool scStageLinqRelay: false", main_text)
                    self.assertIn("id: scCustomWallpaper", main_text)
                    self.assertIn("id: scBootPreviewOverlay", main_text)
                    self.assertIn("function scApplyUiTheme()", main_text)

                    # 2. SplashScreen.qml (#175 + custom animated modes)
                    splash_text = (emb_dir / "Items/SplashScreen.qml").read_text(encoding="utf-8")
                    check_balanced_delimiters(splash_text, f"{lang}/SplashScreen.qml")
                    self.assertIn("anchors.fill: parent\n\t\t\tsource:", splash_text)
                    self.assertIn("id: overlay\n\t\t\tanchors.fill: parent\n", splash_text)
                    self.assertIn("id: customSplashAnim", splash_text)
                    self.assertIn("function readBootSplashConfig()", splash_text)
                    self.assertIn("SplashScreenWithAcknowledgement {}", splash_text)

                    # 3. Keyboard.qml (harmonized with EngineOS.UI.Style)
                    kbd_text = (emb_dir / "Items/Keyboard.qml").read_text(encoding="utf-8")
                    check_balanced_delimiters(kbd_text, f"{lang}/Keyboard.qml")
                    self.assertIn("import EngineOS.UI.Style 1.0", kbd_text)
                    self.assertIn("skinAccent", kbd_text)

                    # 4. DeviceTabContent.qml (3 new settings translated across all 4 languages)
                    dev_text = (
                        emb_dir / "Views/ControlCenter/Tabs/Preferences/DeviceTabContent.qml"
                    ).read_text(encoding="utf-8")
                    check_balanced_delimiters(dev_text, f"{lang}/DeviceTabContent.qml")
                    self.assertIn('objectName: "EngineX_UiTheme"', dev_text)
                    self.assertIn('objectName: "EngineX_BootAnim"', dev_text)
                    self.assertIn('objectName: "EngineX_StageLinqRelay"', dev_text)
                    for lbl in expected_labels[lang]:
                        self.assertIn(lbl, dev_text, (lang, lbl))

            for preset in PRESET_IDS:
                self.assertTrue((out / "icons/dreamskins" / f"{preset}.jpg").is_file(), f"missing bundled dreamskin art for {preset}")


if __name__ == "__main__":
    unittest.main()
