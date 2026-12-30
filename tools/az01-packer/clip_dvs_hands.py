"""Sandbox only, never shipped: how the two records of the film "two turntables on one SC LIVE 4" move.

One curve per record. clip_scenes.py makes the control signal of it (tools/dvs/gen_record.c), and the film draws the turntables from the same
curve, so a drawn record cannot do anything else than the one the unit hears. Times are seconds after both records begin; places are seconds.
"""
import numpy as np

RATE = 44100
ONE, TWO = 124.0, 121.0            # BPM of "Slow Tide" (Deck 1) and of its remix (Deck 2)
BEAT, BAR = 60 / ONE, 240 / ONE    # the film counts in Deck 1's beats
MATCH = ONE / TWO                  # the pitch at which Deck 2 runs with Deck 1
START = 10.0                       # Track start: the song begins this far into the record


def glide(speed, at, to, seconds):
    """From sample time `at` on, the speed goes to `to` within `seconds`, softly."""
    t = np.arange(len(speed)) / RATE
    x = np.clip((t - at) / seconds, 0, 1)
    x = x * x * (3 - 2 * x)
    i = min(len(speed) - 1, int(round(at * RATE)))
    speed[i:] = speed[i] + (to - speed[i]) * x[i:]


def stroke(speed, at, points):
    """A hand on the record: points (beats after `at`, seconds of record away from where it was at `at`), each stroke soft at both ends."""
    for (b0, x0), (b1, x1) in zip(points, points[1:]):
        i, j = int(round((at + b0 * BEAT) * RATE)), int(round((at + b1 * BEAT) * RATE))
        if j > len(speed):
            break
        way = x0 + (x1 - x0) * (0.5 - 0.5 * np.cos(np.pi * np.arange(j - i + 1) / (j - i)))
        speed[i:j] = np.diff(way) * RATE


def travel(speed):
    """How far the record has turned, in seconds of it, at the beginning of every sample."""
    return np.concatenate([[0.0], np.cumsum(speed)[:-1]]) / RATE


class Record:
    """speed: what the platter's record does, always; down: when the needle comes down; place: where the needle is then, seconds into the record;
    hands: [(from, to)] while a hand is on it; pitch: the pitch slider, 1 = in the middle."""

    def __init__(self, speed, down, place, hands=(), pitch=None):
        self.speed, self.down, self.place, self.hands = speed, down, place, list(hands)
        self.pitch = np.ones(len(speed)) if pitch is None else pitch
        self.way = travel(speed)

    def signal(self):
        """For gen_record: the speed, and no number while the needle is up."""
        out = self.speed.copy()
        out[:int(round(self.down * RATE))] = np.nan
        return out

    def way_at(self, t):
        if np.ndim(t) == 0:                                 # the film asks for one moment at a time
            x = min(max(0.0, float(t) * RATE), len(self.way) - 1.0)
            i = min(int(x), len(self.way) - 2)
            return self.way[i] + (self.way[i + 1] - self.way[i]) * (x - i)
        return np.interp(t, np.arange(len(self.way)) / RATE, self.way)

    def song(self, t):
        """Where the song is without SLIP: the record's place less the lead-in."""
        return self.place - START + self.way_at(t) - self.way_at(self.down)


LEAD = 0.30  # the needle is down this long before the first beat: a unit has to recognise the record


def mix():
    """The set: needle, needle, pitch, scratch, SLIP and a hand that holds. Deck 1's first beat is second T1; the bars count from there."""
    seconds, T1 = 32.0, 1.6
    at = lambda bar, beat=0.0: T1 + bar * BAR + beat * BEAT
    n = int(seconds * RATE)
    one = Record(np.ones(n), T1 - LEAD, 0)
    one.place = START + 7.7419 - LEAD                       # bar 5 of the song: four bars later the bass comes in, eight later the chords
    # Deck 2: down two bars later at its own 121, then the slider goes up to 124.
    pitch = np.ones(n)
    glide(pitch, at(3), MATCH, 1.5 * BEAT)
    speed = pitch.copy()
    # It came down on the beat and has fallen behind since: the fingers push the record on until beat lies on beat.
    p0, p1 = at(3, .5), at(3, 1.75)
    i, j = int(p0 * RATE), int(p1 * RATE)
    behind = (at(6) - at(2)) * MATCH - np.sum(speed[int(at(2) * RATE):int(at(6) * RATE)]) / RATE
    speed[i:j] += behind / (p1 - p0) * (1 - np.cos(2 * np.pi * np.arange(j - i) / (j - i)))
    SCRATCH, HOLD, BACK = at(6), at(10), at(12)
    # The scratch: on the first beat of the bar, two bars long, and it lets go on the one.
    pts = [(0, 0.0), (.45, .30), (1, -.02), (1.5, .30), (2, 0), (2.25, .20), (2.5, 0), (2.75, .20), (3, 0), (3.5, .34), (4, -.02),
           (4.25, .18), (4.5, 0), (4.75, .18), (5, 0), (5.33, .22), (5.67, 0), (6, .22), (6.33, 0), (6.8, .36), (7.4, -.034)]
    i, j = int(SCRATCH * RATE), int(at(8) * RATE)
    speed[i:j] = 0.0
    stroke(speed, SCRATCH, pts)
    up = 0.06                                               # let go: the slipmat takes it along
    k = int((at(8) - up / 2 - 0.034 / MATCH) * RATE)
    speed[k:j] = MATCH * np.minimum(1, np.arange(j - k) / RATE / up)
    # The hand that holds it, SLIP on. It lets go a little before the bar: the song is back about a tenth of a second after the record runs again.
    let_go = BACK - 0.30
    a, b = int(HOLD * RATE), int(let_go * RATE)
    speed[a:b] = MATCH * np.maximum(0, 1 - np.arange(b - a) / RATE / 0.07)
    speed[b:b + int(up * RATE)] = MATCH * np.arange(int(up * RATE)) / RATE / up
    two = Record(speed, at(2) - LEAD, 0, [(p0, p1), (SCRATCH, k / RATE), (HOLD, let_go)], pitch)
    # Its place: with SLIP the hold costs nothing, so bar 12 is the song's second main part, 63.471 s.
    free = speed.copy()
    free[a:b + int(up * RATE)] = MATCH
    two.place = START + 63.471 - (np.interp(BACK, np.arange(n) / RATE, travel(free)) - two.way_at(two.down))
    marks = dict(first=T1, second=at(2), pitch=at(3), together=at(4), scratch=SCRATCH, run=at(8), slip=at(9), hold=HOLD, let_go=let_go, back=BACK, end=at(15))
    return one, two, marks


def first_beat():
    """Deck 2 plays its break; Deck 1 reaches the drop, a hand draws it back to the drop's first beat, holds it for four beats and lets go."""
    seconds, T1 = 20.0, 0.4 + LEAD + 2 * BEAT               # T1: the drop comes by for the first time
    n = int(seconds * RATE)
    at = lambda beat: T1 + beat * BEAT
    GO = at(6)
    speed = np.ones(n)
    a, up = int(at(.75) * RATE), 0.06
    start = 0.75 * BEAT
    aim = -0.040                                            # just before the beat, so that all of it is there
    speed[a:int(GO * RATE)] = 0.0
    stroke(speed, at(.75), [(0, 0.0), (.18, .05), (1.1, aim - start)])
    k = int((GO - up / 2 + aim) * RATE)
    speed[k:int(GO * RATE)] = np.minimum(1, np.arange(int(GO * RATE) - k) / RATE / up)
    one = Record(speed, 0.4, START + 139.355 - (T1 - 0.4), [(at(.75), k / RATE)])
    two = Record(np.full(n, MATCH), 0.4, 0, [], np.full(n, MATCH))
    two.place = START + 95.207 + 8 * 240 / TWO - (GO - 0.4) * MATCH   # bar 9 of the break at the moment the drop comes
    marks = dict(first=T1, hold=at(.75), still=at(1.85), count=at(2), let_go=k / RATE, go=GO, end=GO + 7.4 * BAR)
    return one, two, marks


if __name__ == "__main__":
    for f in (mix, first_beat):
        one, two, m = f()
        print(f.__name__, {k: round(float(v), 3) for k, v in m.items()})
        for name, r in (("one", one), ("two", two)):
            print(" ", name, "down %.3f at %.3f" % (r.down, r.place), "speeds %.2f..%.2f" % (r.speed.min(), r.speed.max()),
                  {k: round(float(r.song(v)), 3) for k, v in m.items() if v < len(r.speed) / RATE})
