#!/usr/bin/env python3
"""Regression test for #424: Mixstream Beat FX Amount default and persistence across effect changes.

On Mixstream models (NH08/NH08S/NH10, Config.audio.fx.hasNHFx), there is no physical
Wet/Dry knob; Engine initializes each effect's Amount variantParameter to 0.0 and
replaces it with a fresh 0.0 instance whenever Beat FX Type changes.
"""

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
import packs_once

LAB = Path(legacy.LAB)
SPEC = importlib.util.spec_from_file_location("ui_mod_build_packs_424", BUILD_PACKS)
bp = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(bp)


def _extract_js_block(text: str, marker: str, start: int = 0) -> str:
    marker_at = text.index(marker, start)
    brace_at = text.index("{", marker_at)
    depth = 0
    quote = None
    escaped = False
    for index in range(brace_at, len(text)):
        ch = text[index]
        if quote:
            if escaped:
                escaped = False
            elif ch == "\\":
                escaped = True
            elif ch == quote:
                quote = None
            continue
        if ch in "'\"`":
            quote = ch
        elif ch == "{":
            depth += 1
        elif ch == "}":
            depth -= 1
            if depth == 0:
                return text[brace_at : index + 1]
    raise AssertionError(f"unclosed QML JavaScript block: {marker}")


def _extract_function(text: str, name: str, start: int = 0) -> str:
    at = text.index(f"function {name}(", start)
    return text[at : text.index("{", at)] + _extract_js_block(text, f"function {name}(", at)


def _extract_binding(text: str, name: str) -> str:
    lines = text.split("\n")
    pat = re.compile(r"^(\s*)(?:readonly\s+)?(?:property\s+[\w<>.]+\s+)?" + re.escape(name) + r":\s*(.*)$")
    for i, line in enumerate(lines):
        m = pat.match(line)
        if not m:
            continue
        indent, expr = len(m.group(1)), [m.group(2).strip()]
        for nxt in lines[i + 1 :]:
            s = nxt.strip()
            more = expr[-1].endswith(("&&", "||", "?", ":", "+", "(", "[", ",")) or s.startswith(
                ("?", ":", "&&", "||", ".", ")", "]")
            )
            if s and (len(nxt) - len(nxt.lstrip()) > indent or more):
                expr.append(s)
            else:
                break
        return " ".join(expr).rstrip(";").rstrip()
    raise AssertionError(f"no binding {name}")


class MixstreamFxAmountTest(unittest.TestCase):
    def test_fx_selector_and_main_patches_present(self):
        self.assertIn("scSyncMixFxAmount", bp.FX_SELECTOR)
        self.assertIn('["NH08", "NH08S", "NH10"].indexOf(scBoard) >= 0', bp.FX_SELECTOR)
        self.assertIn("Config.audio.fx.hasNHFx", bp.FX_SELECTOR)
        self.assertIn("!Config.audio.fx.hasDJFx", bp.FX_SELECTOR)

        main_edits = dict(bp.edits(False))[bp.ROOT + "EmbeddedMain.qml"]
        combined = "\n".join(new for _, new in main_edits)
        self.assertIn("readonly property bool scMixFxAmountEnabled:", combined)
        self.assertIn('["NH08", "NH08S", "NH10"].indexOf(scBoard) >= 0', combined)
        self.assertIn("property real scMixFxAmount: 0.5", combined)
        self.assertIn("function scSyncMixFxAmount()", combined)
        self.assertIn("if (!scMixFxAmountEnabled) return", combined)
        self.assertIn("onVariantParametersChanged()", combined)
        self.assertIn("onValueChanged()", combined)
        self.assertIn("scMixFxAmountUpdating", combined)

    @unittest.skipUnless(shutil.which("node"), "node required")
    def test_non_mixstream_boards_never_write_amount_even_with_has_nh_fx(self):
        fn_register = _extract_function(bp.FX_SELECTOR, "scFxRegister")
        fn_sync = _extract_function(bp.SERVICES_MAIN, "scSyncMixFxAmount")
        fn_on_param_val = _extract_js_block(
            bp.SERVICES_MAIN,
            "function onValueChanged()",
            bp.SERVICES_MAIN.index("target: root.scMixFxAmountParam"),
        )
        enabled_expr = _extract_binding(bp.SERVICES_MAIN, "scMixFxAmountEnabled")
        is_ms_expr = _extract_binding(bp.SERVICES_MAIN, "scIsMixstream")

        script = f"""
const assert = require('node:assert/strict');

function makeParam(label, initial, touchable = true) {{
    let val = initial;
    let writes = 0;
    const listeners = [];
    return {{
        label,
        isTouchable: touchable,
        get writes() {{ return writes; }},
        get value() {{ return val; }},
        set value(v) {{
            writes++;
            val = v;
            for (const fn of listeners) fn();
        }},
        setUserValue(v) {{
            val = v;
            for (const fn of listeners) fn();
        }},
        connect(fn) {{ listeners.push(fn); }},
    }};
}}

function makeHarness(board, cfg) {{
    globalThis.Config = cfg;
    const fx1 = {{ variantParameters: [] }};
    globalThis.PlanckGUI = {{ views: {{ embeddedDJFx: {{ fx1 }} }} }};
    let syncCalls = 0;
    const root = {{
        scBoard: board,
        scUiLoaded: true,
        scMixFxAmount: 0.5,
        scMixFxAmountInit: false,
        scMixFxUnit: null,
        scMixFxAmountParam: null,
        scMixFxAmountUpdating: false,
    }};
    Object.defineProperty(root, 'scIsMixstream', {{
        get() {{ return Boolean(eval('with (root) {{ (' + {json.dumps(is_ms_expr)} + ') }}')); }},
    }});
    Object.defineProperty(root, 'scMixFxAmountEnabled', {{
        get() {{ return Boolean(eval('with (root) {{ (' + {json.dumps(enabled_expr)} + ') }}')); }},
    }});
    const syncFn = new Function('root', 'PlanckGUI', 'Config',
        'with (root) {{ return (' + {json.dumps(fn_sync)}.replace(/^function\\s+\\w+/, 'function') + '); }}');
    root.scSyncMixFxAmount = () => {{ syncCalls++; return syncFn(root, PlanckGUI, Config)(); }};
    const onValueChanged = new Function('root',
        'return (function () ' + {json.dumps(fn_on_param_val)} + ')');
    const regFn = new Function('Config', 'root', 'scFxController', 'djFxView',
        'return (' + {json.dumps(fn_register)}.replace(/^function\\s+\\w+/, 'function') + ')');
    return {{
        root,
        fx1,
        get syncCalls() {{ return syncCalls; }},
        register() {{ regFn(Config, root, null, null)(); }},
        onValueChanged() {{ onValueChanged(root)(); }},
    }};
}}

// Non-Mixstream boards must never write Amount even if hasNHFx is true and DJFx flags are false.
for (const board of ['JC11', 'JP21', 'JP07', 'JC16', 'JP24', 'RMZ2']) {{
    const h = makeHarness(board, {{
        device: {{ name: board, hasDJFxContinuousKnobs: false }},
        audio: {{ fx: {{ hasNHFx: true, hasDJFx: false, sendEffectSlots: 0 }} }},
    }});
    const amt = makeParam('Amount', 0.0, true);
    h.fx1.variantParameters = [amt];
    assert.equal(h.root.scIsMixstream, true, board + ' anomalous hasNHFx alone makes scIsMixstream true');
    assert.equal(h.root.scMixFxAmountEnabled, false, board + ' must be blocked by board allowlist');
    h.register();
    assert.equal(h.syncCalls, 0, board + ' scFxRegister must not call scSyncMixFxAmount');
    h.root.scSyncMixFxAmount();
    assert.equal(h.root.scMixFxUnit, null, board + ' must not bind scMixFxUnit');
    assert.equal(h.root.scMixFxAmountParam, null, board + ' must not bind scMixFxAmountParam');
    assert.equal(amt.writes, 0, board + ' must never write FX Amount');
    assert.equal(amt.value, 0.0, board + ' Amount must stay 0.0');
}}

// Mixstream boards still initialize 0.0 -> 0.5 and persist across effect switches.
for (const board of ['NH08', 'NH08S', 'NH10']) {{
    const h = makeHarness(board, {{
        device: {{ name: board, hasDJFxContinuousKnobs: false }},
        audio: {{ fx: {{ hasNHFx: true, hasDJFx: false, sendEffectSlots: 0 }} }},
    }});
    assert.equal(h.root.scMixFxAmountEnabled, true, board + ' must enable Mixstream Amount sync');
    const p1 = makeParam('Amount', 0.0, true);
    h.fx1.variantParameters = [p1];
    h.register();
    assert.equal(h.syncCalls, 1, board + ' scFxRegister triggers initial sync');
    assert.equal(p1.value, 0.5, board + ' initializes Amount to 0.5');
    assert.equal(p1.writes, 1);
    p1.connect(() => h.onValueChanged());
    p1.setUserValue(0.65);
    assert.equal(h.root.scMixFxAmount, 0.65);
    const p2 = makeParam('Amount', 0.0, true);
    h.fx1.variantParameters = [p2];
    h.root.scSyncMixFxAmount();
    assert.equal(p2.value, 0.65, board + ' restores 0.65 across effect switch');
}}
console.log('OK');
"""
        proc = subprocess.run(["node", "-e", script], capture_output=True, text=True)
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        self.assertIn("OK", proc.stdout)

    def test_540_pack_contains_mixstream_fx_amount_sync(self):
        qrc = LAB / "5.4.0/qrc"
        if not qrc.is_dir():
            self.skipTest(f"{qrc} not found (run on a host with 5.4.0 qrc)")
        with tempfile.TemporaryDirectory(prefix="mixstream-fx-amount-") as tmp:
            out = Path(tmp) / "packs"
            r = packs_once.run(
                [sys.executable, str(BUILD_PACKS), "--qrc", str(qrc), "--out", str(out)],
                capture_output=True,
                text=True,
            )
            self.assertEqual(r.returncode, 0, r.stderr)
            main = (out / "en" / bp.ROOT / "EmbeddedMain.qml").read_text(encoding="utf-8")
            self.assertIn("property real scMixFxAmount: 0.5", main)
            self.assertIn("function scSyncMixFxAmount()", main)
            djfx = (out / "en" / bp.ROOT / "Views/MainView/Fx/DJFx.qml").read_text(encoding="utf-8")
            self.assertIn("scSyncMixFxAmount", djfx)


if __name__ == "__main__":
    unittest.main()
