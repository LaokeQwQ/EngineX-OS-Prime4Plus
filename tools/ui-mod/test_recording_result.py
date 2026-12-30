#!/usr/bin/env python3
"""A result already on the screen must not keep saying a failed take was saved."""

import json
import os
import re
import shutil
import subprocess
import unittest
from pathlib import Path

from test_dual_column import LAB, block_after, pack_module

REL = "Skins/Embedded/Views/RecordingView/RecordingView.qml"
QRC = Path(os.environ.get("ENGINEX_QRC") or LAB / "5.4.0/qrc")
HEAD = "function scRefreshResult()"

NODE = r"""
const assert = require('node:assert/strict')
const [source, title, cases, checks] = JSON.parse(process.argv[1])
const make = new Function('Planck', 'Qt', 'RecordingViewStateController', 'recordingView', 'pRecordingDevices', 'titleCode', source)
const states = {DriveSelect: 1, Ready: 2, Recording: 3, Paused: 4, Stopped: 5,
    FilenamePrompt: 7, Result: 8, Blocked: 9, Normalising: 10, OK: 6, CancelNormalization: 11}
for (const [name, start, events, expected] of cases) {
    const controller = {state: states[start], error: '', canceled: false,
        errorMessage() { return this.error }, wasNormalisationCanceled() { return this.canceled },
        processEvent(event) { assert.ok(event === states.OK || event === states.CancelNormalization) }}
    const view = {shown: false, visible: false}, later = []
    const device = {translator: {string: '/media/REC'}}
    const page = make({recordingViewController: controller},
        {resolvedUrl: x => x, callLater: fn => later.push(fn)}, states, view, device, title)
    let result = controller.state === states.Result ? page.result() : undefined
    while (later.length) later.shift()()
    for (const [signal, error, canceled, state, path] of events) {
        if (signal === 'OK' || signal === 'CancelNormalization') {
            if (path !== undefined) device.translator.string = path
            page.fire(signal); continue
        }
        const before = controller.state
        controller.error = error; controller.canceled = canceled; controller.state = states[state]
        if (path !== undefined) device.translator.string = path
        if (before !== controller.state) page.stateChanged()
        if (!result && controller.state === states.Result) {
            result = page.result()
            while (later.length) later.shift()()
        }
        view.shown = view.visible = true
        if (result && result.events[signal]) result.events[signal]()
    }
    const got = result.read()
    if (checks) assert.deepEqual(got, expected, name)
    else console.log(JSON.stringify([name, got]))
}
"""


def result_js(text):
    dialog = text.split("id: resultComponent", 1)[1].split("id: resultTimer", 1)[0]

    def binding(name):
        return re.search(r"\b" + name + r":\s*([^\n]+)", dialog)[1]

    patched = HEAD in dialog
    j = []
    if patched:
        for head in ('function scCurrentDevice()', 'function scTrackState()', 'function fireEvent(event)'):
            j.append(head + block_after(text, head))
        j.extend(('let scPrevRecState = -1, scSaveCommitted = false, scNotSaved = false, scSaveDevice = ""',
                  'let recState = Planck.recordingViewController.state',
                  'recordingView.scTrackState = scTrackState',
                  'Object.defineProperty(recordingView, "scNotSaved", { get: () => scNotSaved })',
                  'scTrackState()'))
    j.append('return {stateChanged() {' + ('recState = Planck.recordingViewController.state; scTrackState()' if patched else '') + '}, fire(name) {'
             + ('fireEvent(RecordingViewStateController[name])' if patched else '') + '}, result() {')
    j.extend(('let errorMessage = ' + binding('errorMessage'),
              'let wasCanceled = ' + binding('wasCanceled'), 'const events = {}'))
    if patched:
        j.extend(('const scNotSavedText = ' + binding('scNotSavedText'),
                  HEAD + block_after(dialog, HEAD), 'const scRecordingResult = {scRefreshResult}'))
        for name in ('RecordingFailed', 'NormalisationFailed', 'NormalisationCanceled', 'StateChanged',
                     'IsProcessingEventChanged', 'ShownChanged', 'VisibleChanged'):
            j.append(f'events.{name} = () => ' + block_after(dialog, f'function on{name}()'))
        j.append(block_after(dialog, 'Component.onCompleted:'))
    j.extend(('return {events, read() {', 'const success = ' + binding('success'),
              'return [success, eval(titleCode), ' + binding('message') + ', ' + binding('iconUrl') + ']}}}}'))
    return '\n'.join(j), block_after(dialog, 'title:')


@unittest.skipUnless((QRC / REL).is_file() and shutil.which('node'), 'requires the 5.4.0 QRC and Node')
class RecordingResultTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.stock = (QRC / REL).read_text(encoding='utf-8')
        bp = pack_module('5.4.0')
        bp.ROOT = 'Skins/Embedded/'
        cls.bp = bp
        cls.page = cls.stock
        for old, new in bp.edits(False).get(REL, ()):
            cls.page = bp.patch(cls.page, old, new, REL)

    def run_cases(self, page, cases, checks=True):
        src, title = result_js(page)
        r = subprocess.run(['node', '-e', NODE, json.dumps([src, title, cases, checks])],
                           capture_output=True, text=True, timeout=15)
        self.assertEqual(r.returncode, 0, r.stderr)
        return r.stdout

    def test_late_error_cancellation_and_success(self):
        good = [True, 'Success', 'Your recording was saved to the destination', 'img/icon_large_success.png']

        def failed(error, title='Error'):
            return [False, title, error, 'img/icon_large_error.png']

        write_error = 'Error when writing to device.'
        fallback = 'Recording was not saved.'
        lost = ['StateChanged', '', False, 'Result', '']
        landed = ['StateChanged', '', False, 'Result']
        normalise = ['StateChanged', '', False, 'Normalising']
        late_error = ['RecordingFailed', write_error, False, 'Result']
        yank = ['stick pulled', 'Recording', [lost], failed(fallback)]
        late = ['late recorder error', 'Recording', [lost, late_error], failed(write_error)]
        baseline = self.run_cases(self.stock, [yank, late], checks=False)
        self.assertEqual([json.loads(line) for line in baseline.splitlines()], [[yank[0], good], [late[0], good]])
        page = self.stock if os.environ.get('ENGINEX_RECORD_RESULT_STOCK') else self.page
        low = 'Recording has stopped because destination drive is low on space. Recording saved as "take.wav".'
        self.run_cases(page, [
            yank, late,
            ['paused take pulled', 'Paused', [lost], failed(fallback)],
            ['stopped take pulled', 'Stopped', [lost], failed(fallback)],
            ['filename prompt pulled before OK', 'FilenamePrompt', [lost], failed(fallback)],
            ['normalisation drive pulled', 'FilenamePrompt', [['OK'], normalise, lost], failed(fallback)],
            ['low-space partial save', 'Recording', [['StateChanged', low, False, 'Result']], failed(low)],
            ['successful save', 'FilenamePrompt', [['OK'], landed], good],
            ['successful normalisation', 'FilenamePrompt', [['OK'], normalise, landed], good],
            ['late normalisation error', 'Normalising', [landed,
              ['NormalisationFailed', 'Could not normalise.', False, 'Result']], failed('Could not normalise.')],
            ['normalisation canceled', 'Normalising',
             [['NormalisationCanceled', '', True, 'Result']], good],
            ['normalisation canceled with a message', 'Normalising',
             [['NormalisationCanceled', 'Stopped.', True, 'Result']], failed('Stopped.', 'Info')],
            ['yank after a prior canceled normalisation', 'Recording',
             [['StateChanged', '', True, 'Result', '']], failed(fallback)],
            ['cancel clears destination with official error', 'FilenamePrompt', [['OK'], normalise,
             ['CancelNormalization'], ['NormalisationCanceled', 'Recording normalization canceled.', True, 'Result', '']],
             failed('Recording normalization canceled.', 'Info')],
            ['cancel clears destination with no official error', 'FilenamePrompt', [['OK'], normalise,
             ['CancelNormalization'], ['NormalisationCanceled', '', True, 'Result', '']], good],
            ['first look at an existing result', 'Result', [], good],
            ['unknown transition before result', 'FilenamePrompt',
             [['StateChanged', '', False, 'Blocked'], landed], good],
            ['empty destination at OK is not proof', 'FilenamePrompt',
             [['OK', '', False, 'FilenamePrompt', ''], normalise, landed], good],
            ['no device at OK is not proof', 'FilenamePrompt',
             [['OK', '', False, 'FilenamePrompt', 'NO DEVICE'], normalise, landed], good],
            ['late error seen when Record opens', 'Recording', [lost,
              ['ShownChanged', write_error, False, 'Result']], failed(write_error)],
            ['error still shown on reopen', 'Recording', [lost, late_error,
              ['ShownChanged', write_error, False, 'Result']], failed(write_error)],
            ['leaving Result preserves the outgoing error', 'Recording', [lost, late_error,
              ['StateChanged', '', False, 'DriveSelect']], failed(write_error)],
        ])

    def test_not_saved_text_is_translated(self):
        english = 'Recording was not saved.'
        row = self.bp.load_dict()[english]
        for lang in ('zh-Hans', 'zh-Hant', 'es'):
            with self.subTest(lang=lang):
                self.assertNotEqual(row[lang], english)
                page = self.bp.translate(self.page, {english: row[lang]}, set())
                self.assertRegex(page, r'scNotSavedText:\s*' + re.escape(json.dumps(row[lang], ensure_ascii=False)))
                self.assertNotIn(english, page)


if __name__ == '__main__':
    unittest.main()
