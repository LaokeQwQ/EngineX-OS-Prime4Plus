"""#507: the deck's check before Analyze Again / Delete (POST /v1/enginex/stems/requests/player) reads every Stems library
on every drive; with two large drives it took 95 to 105 s and the deck gave up after a fixed 15 s ("This track changed or
could not be checked"). The prepare timer now keeps waiting while that request to the deck's own server is still open, and
gives up when the request ended without an answer or after scRePrepareMax. Runs the generated QML in Node with the mocks of
test_stems_manager_qml.py.
"""
import re
import shutil
import unittest

from test_stems_manager_qml import run  # noqa: E402  (also puts tools/ui-mod on sys.path)
from test_stems_reanalyze_qml import bp  # noqa: E402


def prepare_timer_body(src):
    m = re.search(r"id: scRePrepareTimeout\n\t\tinterval: (\d+)\n\t\tonTriggered: \{\n(.*?)\n\t\t\}\n", src, re.S)
    assert m is not None, "missing scRePrepareTimeout timer"
    return int(m.group(1)), m.group(2)


@unittest.skipUnless(shutil.which("node"), "Node is required")
class PrepareWaitTest(unittest.TestCase):
    def js(self, body):
        interval, timer = prepare_timer_body(bp.SERVICES_MAIN)
        self.assertEqual(interval, 15000)  # each look stays 15 s; only the overall wait follows the request
        res = run(r"""
let restarts = 0, changed = [], aborted = 0;
scRePrepareTimeout.restart = () => { restarts++; };
root.scReChanged = (...a) => { changed.push(a); };
root.scRePrepareMax = 600000;
const fire = function() { TIMER };
root.scRePrepare = scRePrepare;
let now = 1000000;
Date.now = () => now;
""".replace("TIMER", timer) + body)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_a_slow_check_is_waited_for_and_then_acted_on(self):
        self.js(r"""
scReConfirm('42', true, scRePin('42'));
const x = root.scRePreparing && root.scRePreparing.xhr;
assert.ok(x, 'the open request is kept with the pending check');
x.abort = () => { aborted++; };
restarts = 0;
for (let i = 0; i < 7; i++) { now += 15000; fire(); }   // 105 s, as on the reporter's deck
assert.equal(restarts, 7);
assert.deepEqual(changed, []);
assert.ok(root.scRePreparing, 'still waiting for the check');
pendingPlayer.reply({...recalc(), id: 'player-7', status: 'running'});
assert.equal(root.scRePreparing, null);
assert.deepEqual(log, [['remove', '42']]);
assert.equal(aborted, 0);
""")

    def test_a_request_that_ended_without_an_answer_fails_at_the_next_look(self):
        self.js(r"""
scReConfirm('42', true, scRePin('42'));
const x = root.scRePreparing.xhr;
x.abort = () => { aborted++; };
x.readyState = 4;     // the server dropped it, and its end was not delivered as an answer
now += 15000; fire();
assert.equal(root.scRePreparing, null);
assert.equal(changed.length, 1);
assert.equal(aborted, 0);
assert.deepEqual(log, []);
""")

    def test_the_overall_bound_ends_the_wait_and_the_request(self):
        self.js(r"""
scReConfirm('42', false, scRePin('42'));
const x = root.scRePreparing.xhr;
x.abort = () => { aborted++; };
restarts = 0;
while (root.scRePreparing && restarts < 100) { now += 15000; fire(); }
assert.equal(root.scRePreparing, null);
assert.equal(restarts, 39);    // 40 looks of 15 s: the 40th is at the 10-minute bound
assert.equal(aborted, 1);
assert.equal(changed.length, 1);
pendingPlayer.reply({...del(), id: 'player-8', status: 'running'});   // a late answer starts nothing
assert.deepEqual(log, []);
""")


if __name__ == "__main__":
    unittest.main()
