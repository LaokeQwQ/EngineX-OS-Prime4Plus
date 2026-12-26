#!/usr/bin/env python3
"""Recording slow-USB UI feedback and Power-Off watchdog escape tests.

Verifies:
1. RecordingQuitHandler.qml patches cleanly against stock 5.4.0 QML, preserves normal
   healthy-USB Save/Clear flow (watchdog never triggers once state leaves Recording/Paused),
   and resolves after the 15 s watchdog if Stop hangs on a slow/wedged USB so Power Off is
   never permanently trapped on the Recording screen.
2. RecMainView.qml patches cleanly against stock 5.4.0 QML, displays immediate "STOPPING..."
   feedback, blocks duplicate Stop/Pause clicks while stopping, resets immediately on healthy
   transitions, and switches to "SLOW DRIVE..." after 10 s without touching /Engine/Mixer/Recorder/Abort.
"""

from __future__ import annotations

import importlib.util
import json
import os
import re
import shutil
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("ui_mod_build_packs_rec", ROOT / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(bp)

QH_REL = "Skins/Embedded/Items/MessageBoxes/Utility/RecordingQuitHandler.qml"
RM_REL = "Skins/Embedded/Views/RecordingView/RecMainView.qml"

_EDITS = bp.edits(dev=False)

QH_STOCK = """import QtQuick 2.0
import QtQml 2.7
import Planck 1.0
import StateMap 1.0

// Manages the behaviour of the recording view when the user decides to power
// off or reboot the player. AIRDJ-8548 has the story.
Item {
    id: handler
    readonly property bool recordingNeedsHandling: {
        if (!priv.controller) {
            return false
        }
        return (
            priv.controller.state !== RecordingViewStateController.DriveSelect &&
            priv.controller.state !== RecordingViewStateController.Ready &&
            priv.controller.state !== RecordingViewStateController.Result
        )
    }

    // Fired when the user either saved or cleared the recording.
    signal resolved()
    onResolved: {
        priv.enableListeners = false
        if (priv.pShowRecordingView) {
            priv.pShowRecordingView.translator.state = false
        }
    }

    function handleQuit() {
        if (!recordingNeedsHandling) {
            resolved()
        } else {
            priv.enableListeners = true
            priv.processQuit()
        }
    }

    Item {
        id: priv
        readonly property QObjProperty pShowRecordingView: Planck.getProperty("/GUI/RecordingView")
        readonly property var controller: Planck.recordingViewController
        property bool enableListeners: false

        function processQuit() {
            pShowRecordingView.translator.state = true
            if (controller.state !== RecordingViewStateController.Normalising) {
                controller.processEvent(RecordingViewStateController.Stop)
            }
        }

        Connections {
            enabled: priv.enableListeners
            target: priv.controller
            function onStateChanged() {
                if (priv.controller.state === RecordingViewStateController.DriveSelect ||
                    priv.controller.state === RecordingViewStateController.Ready ||
                    priv.controller.state === RecordingViewStateController.Result) {
                    handler.resolved()
                }
            }
        }

        Connections {
            enabled: priv.enableListeners
            target: priv.pShowRecordingView.translator
            function onStateChanged() {
                if (!priv.pShowRecordingView.translator.state) {
                    priv.enableListeners = false
                }
            }
        }
    }
}
"""

RM_STOCK = """    readonly property string kStart: "START"
    readonly property string kStop: "STOP"
    readonly property string kResume: "RESUME"
    readonly property string kPause: "PAUSE"
    readonly property string kSave: "SAVE AS..."
    readonly property string kClear: "CLEAR"
    readonly property bool isBlockedByStreaming: pBlockedByStreaming && pBlockedByStreaming.translator
        ? pBlockedByStreaming.translator.state
        : false
    signal buttonClicked(int action)
        NucleusButton {
            id: leftButton
            width: 350
            height: 260
            onClicked: buttonClicked(leftButton.action)
            visible: title !== ""

            property int action
        }

        NucleusButton {
            id: rightButton
            width: 360
            height: 260
            onClicked: buttonClicked(rightButton.action)
            visible: title !== ""

            property int action
        }
            PropertyChanges {
                target: leftButton
                title: kPause
                iconUrl: Qt.resolvedUrl("img/icon_pause.png")
                action: RecordingViewStateController.Pause
            }
            PropertyChanges {
                target: rightButton
                title: kStop
                iconUrl: kStopIconUrl
                action: RecordingViewStateController.Stop
                visible: true
            }
            PropertyChanges {
                target: leftButton
                title: kResume
                iconUrl: kStartIconUrl
                action: RecordingViewStateController.Resume
            }
            PropertyChanges {
                target: rightButton
                title: kStop
                iconUrl: kStopIconUrl
                action: RecordingViewStateController.Stop
                visible: true
            }
"""


def apply_all(rel: str, text: str) -> str:
    for old, new in _EDITS[rel]:
        text = bp.patch(text, old, new, rel)
    return text


def extract_function(text: str, name: str) -> str:
    m = re.search(rf"function\s+{re.escape(name)}\s*\([^)]*\)\s*\{{", text)
    assert m is not None, f"missing function {name}"
    i = m.end() - 1
    depth = 0
    while i < len(text):
        if text[i] == "{":
            depth += 1
        elif text[i] == "}":
            depth -= 1
            if depth == 0:
                return text[m.start() : i + 1]
        i += 1
    raise AssertionError(f"unterminated function {name}")


def run_node(js: str):
    r = subprocess.run(["node", "-e", js], capture_output=True, text=True, timeout=30)
    if r.returncode:
        raise AssertionError(r.stderr)
    return json.loads(r.stdout)


@unittest.skipUnless(shutil.which("node"), "node runs the patched QML JavaScript")
class RecordingQuitHandlerBehaviorTest(unittest.TestCase):
    def _eval(self, body: str):
        patched = apply_all(QH_REL, QH_STOCK)
        fns = "\n".join(
            extract_function(patched, name)
            for name in ("scIsRecordingOrPaused", "scOnStopWatchdogTimeout", "scSyncStopWatchdog", "processQuit")
        )
        harness = f"""
const RecordingViewStateController = {{
    DriveSelect: 0, Ready: 1, Recording: 2, Paused: 3, Stopped: 4,
    FilenamePrompt: 5, ClearPrompt: 6, Result: 7, Normalising: 8, Stop: 100
}};
let enableListeners = false;
let scStopTimedOut = false;
let watchdogRunning = false;
let resolvedCount = 0;
let events = [];
const pShowRecordingView = {{ translator: {{ state: false }} }};
const scStopWatchdog = {{
    restart() {{ watchdogRunning = true }},
    stop() {{ watchdogRunning = false }},
}};
let syncTransition = null;
const controller = {{
    state: RecordingViewStateController.Recording,
    processEvent(ev) {{
        events.push(ev);
        if (syncTransition !== null) {{
            this.state = syncTransition;
            scSyncStopWatchdog();
        }}
    }},
}};
const handler = {{
    resolved() {{
        resolvedCount++;
        scStopWatchdog.stop();
        enableListeners = false;
        pShowRecordingView.translator.state = false;
    }},
}};
function recordingNeedsHandling() {{
    if (!controller || scStopTimedOut) return false;
    return controller.state !== RecordingViewStateController.DriveSelect &&
           controller.state !== RecordingViewStateController.Ready &&
           controller.state !== RecordingViewStateController.Result;
}}
{fns}
{body}
"""
        return run_node(harness)

    def test_stuck_recording_resolves_on_watchdog_timeout(self):
        got = self._eval("""
            enableListeners = true;
            processQuit();
            const afterProcess = { needs: recordingNeedsHandling(), watchdogRunning, events: [...events], resolvedCount };
            scOnStopWatchdogTimeout();
            console.log(JSON.stringify({
                afterProcess,
                resolvedCount,
                scStopTimedOut,
                watchdogRunning,
                viewOpen: pShowRecordingView.translator.state,
                needsAfterTimeout: recordingNeedsHandling(),
            }));
        """)
        self.assertTrue(got["afterProcess"]["watchdogRunning"])
        self.assertEqual(got["afterProcess"]["events"], [100])
        self.assertEqual(got["resolvedCount"], 1)
        self.assertTrue(got["scStopTimedOut"])
        self.assertFalse(got["watchdogRunning"])
        self.assertFalse(got["viewOpen"])
        self.assertFalse(got["needsAfterTimeout"])

    def test_healthy_usb_stop_cancels_watchdog_and_keeps_save_prompt(self):
        got = self._eval("""
            syncTransition = RecordingViewStateController.Stopped;
            enableListeners = true;
            processQuit();
            scOnStopWatchdogTimeout(); // even if timer somehow fired, Stopped is NOT Recording/Paused
            console.log(JSON.stringify({
                state: controller.state,
                watchdogRunning,
                resolvedCount,
                scStopTimedOut,
                needsHandling: recordingNeedsHandling(),
            }));
        """)
        self.assertEqual(got["state"], 4)
        self.assertFalse(got["watchdogRunning"])
        self.assertEqual(got["resolvedCount"], 0)
        self.assertFalse(got["scStopTimedOut"])
        self.assertTrue(got["needsHandling"])

    def test_recovery_after_timeout_clears_timed_out_flag(self):
        got = self._eval("""
            enableListeners = true;
            processQuit();
            scOnStopWatchdogTimeout();
            const timedOut = scStopTimedOut;
            controller.state = RecordingViewStateController.Ready;
            scSyncStopWatchdog();
            console.log(JSON.stringify({ timedOut, clearedAfterReady: scStopTimedOut }));
        """)
        self.assertTrue(got["timedOut"])
        self.assertFalse(got["clearedAfterReady"])


@unittest.skipUnless(shutil.which("node"), "node runs the patched QML JavaScript")
class RecMainViewFeedbackTest(unittest.TestCase):
    def _eval(self, body: str):
        patched = apply_all(RM_REL, RM_STOCK)
        fns = "\n".join(
            extract_function(patched, name)
            for name in ("scIsRecordingOrPaused", "scSyncStoppingState", "scHandleRightButtonClick", "scOnStopFeedbackTimeout")
        )
        harness = f"""
const RecordingViewStateController = {{
    Ready: 1, Recording: 2, Paused: 3, Stopped: 4, Stop: 100, Save: 101
}};
let recState = RecordingViewStateController.Recording;
let scStopping = false;
let scStopStalled = false;
let timerRunning = false;
let clicks = [];
let abortTriggered = false;
let syncNextState = null;
const rightButton = {{ action: RecordingViewStateController.Stop }};
const scStopFeedbackTimer = {{
    restart() {{ timerRunning = true }},
    stop() {{ timerRunning = false }},
}};
const Planck = {{
    getProperty(path) {{
        if (path === "/Engine/Mixer/Recorder/Abort") {{
            return {{ translator: {{ set state(v) {{ abortTriggered = v }}, get state() {{ return abortTriggered }} }} }};
        }}
        return null;
    }},
}};
function buttonClicked(action) {{
    clicks.push(action);
    if (syncNextState !== null) {{
        recState = syncNextState;
    }}
}}
{fns}
{body}
"""
        return run_node(harness)

    def test_stop_shows_feedback_blocks_duplicates_and_marks_slow_drive_on_stall(self):
        got = self._eval("""
            scHandleRightButtonClick();
            scHandleRightButtonClick(); // duplicate click must be ignored while stopping
            const duringStop = { scStopping, scStopStalled, timerRunning, clicks: [...clicks], abortTriggered };
            scOnStopFeedbackTimeout();
            const onStall = { scStopping, scStopStalled, abortTriggered };
            recState = RecordingViewStateController.Stopped;
            scSyncStoppingState();
            console.log(JSON.stringify({
                duringStop,
                onStall,
                afterStopped: { scStopping, scStopStalled, timerRunning },
            }));
        """)
        self.assertEqual(got["duringStop"], {
            "scStopping": True, "scStopStalled": False, "timerRunning": True,
            "clicks": [100], "abortTriggered": False,
        })
        self.assertEqual(got["onStall"], {
            "scStopping": True, "scStopStalled": True, "abortTriggered": False,
        })
        self.assertEqual(got["afterStopped"], {
            "scStopping": False, "scStopStalled": False, "timerRunning": False,
        })

    def test_healthy_stop_clears_feedback_immediately(self):
        got = self._eval("""
            syncNextState = RecordingViewStateController.Stopped;
            scHandleRightButtonClick();
            console.log(JSON.stringify({ scStopping, scStopStalled, timerRunning, clicks, abortTriggered }));
        """)
        self.assertEqual(got, {
            "scStopping": False, "scStopStalled": False, "timerRunning": False,
            "clicks": [100], "abortTriggered": False,
        })


class RecordingQMLPatchIntegrityTest(unittest.TestCase):
    def test_balanced_delimiters(self):
        for rel, stock in ((QH_REL, QH_STOCK), (RM_REL, RM_STOCK)):
            text = apply_all(rel, stock)
            for a, b in ("{}", "()"):
                self.assertEqual(text.count(a) - text.count(b), stock.count(a) - stock.count(b), rel)

    def test_watchdog_interval_and_no_abort_property_write(self):
        qh = apply_all(QH_REL, QH_STOCK)
        rm = apply_all(RM_REL, RM_STOCK)
        self.assertIn("interval: 15000", qh)
        self.assertNotIn("/Engine/Mixer/Recorder/Abort", rm)

    @unittest.skipUnless(os.environ.get("ENGINEX_QRC"), "ENGINEX_QRC=<5.4.0 qrc root> checks stock anchors")
    def test_stock_540_qrc_anchors_are_unique(self):
        qrc = Path(os.environ["ENGINEX_QRC"])
        for rel in (QH_REL, RM_REL):
            real = (qrc / rel).read_text()
            for old, _ in _EDITS[rel]:
                self.assertEqual(real.count(old), 1, f"{rel}: anchor not unique")
            patched = apply_all(rel, real)
            for a, b in ("{}", "()"):
                self.assertEqual(patched.count(a) - patched.count(b), real.count(a) - real.count(b), rel)


if __name__ == "__main__":
    unittest.main()
