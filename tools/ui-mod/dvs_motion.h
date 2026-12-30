/*
 * EngineX OS — platter motion from a timecode carrier, on the audio thread (#333, #506)
 *
 * Every timecode record is a steady tone whose left and right channels are a quarter turn apart, so the angle of
 * (left, right) turns once per carrier cycle: forwards with the record, backwards against it. dvs_motion_sample()
 * follows that angle sample by sample and returns how far the record moved, in carrier cycles. It knows nothing about
 * the bits on the record; which record it is (carrier frequency, direction) and where the needle stands comes from
 * enginex-dvsd. Original EngineX code, no xwax/Mixxx in here.
 *
 *   high-pass (rumble, hum, offset) -> angle -> step since the last sample -> mean over one carrier cycle at playing
 *   speed (cancels everything the bits, uneven channels and cartridge angle add) -> second-order tracker
 *
 * The tracker is position-locked: its output adds up to exactly the measured turn, so a scratch loses no groove and a
 * steady record runs at its true speed; only quick changes are rounded off, by about DVS_MOTION_HZ.
 *
 * The second generation of Traktor's records (2500 Hz, the CD 3000 Hz) says its bits with the middle of the tone: both channels move to one side and back, by half of the tone as a
 * rule and by more than all of it at times (measured on a real one, #506). An angle around a middle that stands still misses one turn in eight there, and the deck wavers by 9 %.
 * But the way from one moment to the next has no middle: it points a quarter turn ahead of the place halfway between the two. So on these records the angle is that of the
 * difference between now and a little earlier, about a quarter of a turn of the tone: a single sample when a hand spins the record, 128 when it creeps. Where the record is turned
 * round, that difference shrinks to nothing and comes out on the other side: half a turn, which the record did not make, and which no record makes in a sample.
 *
 * A record that is spun back by hand turns up to fifteen times as fast as it plays, and the tone of a Traktor record (2000 and
 * 2500 Hz) is then more than a sound input can carry (#333). Just above half the sampling rate it is heard mirrored, turning the
 * other way: no hand turns a record round within a sample, so it is taken for what it is. Above that it is gone, and the
 * record goes on at the speed it had until its tone is back. It was faster than that in between; by how much follows from how fast
 * it slows down now, and is made up for while it still spins.
 *
 * A real needle gives up sooner. Its tip has a weight, and from about 8 kHz on it hops (a film of a PRIME 4+, #333): a few milliseconds in the air,
 * where the arm thumps or hisses, a moment in a groove, perhaps in another one. No hand slows a record down within a millisecond: where the tone
 * leaps like that the needle has left it, and the record goes on at the speed it had, until it is heard again and that speed is one it can have by
 * then. Every moment in a groove says how fast it is. A tone that is even for a while is the record again, whatever it does. Nothing for a whole
 * second: the needle was lifted.
 *
 * A record that a hand holds and a needle in the air sound the same: like nothing. How the tone went tells them apart. Under a hand, or when the motor is off, it
 * gets slower first and quieter for that; a needle that is lifted from a turning record takes it away in full flight. So where the tone had lost its speed by the time it
 * faded, the record rests with the needle still in its groove: whoever wants to know where it is when it starts again knows it already. Its next movement is its
 * start (dvs_motion_watch).
 *
 * The capture tap pushes one value per captured sample into a queue and Engine's scratch code takes one per sample it
 * renders. A deck that comes back to its record a moment after the record started plays what it missed five times as fast:
 * the platter stands where the record stands again. Audio-thread safe: no allocation, lock, wait, I/O or libc call.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#ifndef ENGINEX_DVS_MOTION_H
#define ENGINEX_DVS_MOTION_H

#include <stdint.h>

#define DVS_MOTION_BOX 128u          /* longest mean: 96 kHz / 1000 Hz */
#define DVS_MOTION_QUEUE 8192u       /* power of two */
#define DVS_MOTION_LATE (DVS_MOTION_QUEUE - 1024u) /* 160 ms: how late a deck may come back and still catch up */
#define DVS_MOTION_REST 4096u        /* a record this long without a movement stood still */
#define DVS_MOTION_CATCH_UP 5.0
#ifndef DVS_MOTION_HZ
#define DVS_MOTION_HZ 60.0f          /* tracker bandwidth */
#endif
#define DVS_MOTION_HIGHPASS_HZ 80.0f
#define DVS_MOTION_FLOOR 64.0f       /* quietest carrier followed, in 16-bit sample steps */
#define DVS_MOTION_REL 0.025f        /* and as a part of the record's own level: a record this slow stands still */
#define DVS_MOTION_SPIN_HZ 5200.0f   /* a hand spins it: from here on the needle may hop, */
#define DVS_MOTION_SPIN_BACK 1.2f    /* backwards from this speed on: nothing but a hand turns it that way */
#define DVS_MOTION_LOOK 2000u        /* so often in a second its speed is looked at then */
#define DVS_MOTION_LEAP 1200.0f      /* times the speed in a second: more than any hand can */
#define DVS_MOTION_CATCH 260.0f      /* and this it can: it grabs a record that spins */
#define DVS_MOTION_EDGE 0.38f        /* turns a sample, 17 kHz: a tone that goes here may stay away with the needle in the groove. */
#define DVS_MOTION_HOP_MS 40u        /* Below that it is back sooner, or somebody holds the record: the deck runs out after this long, */
#define DVS_MOTION_OUT 0.06f         /* s, in so much time */
#define DVS_MOTION_EVEN_MS 25u       /* a tone as even as a record's for so long is the record, */
#define DVS_MOTION_CREEP 0.2f        /* from this speed on; an arm that thumps is slower. */
#define DVS_MOTION_TURNED 2.5f       /* And the other way round up to this: a tone that is heard mirrored seems to be faster */
#define DVS_MOTION_FAST 0.3f         /* turns a sample, 13 kHz: from here on the tone may go out of hearing with the needle in the groove */
#define DVS_MOTION_TOP 0.6f          /* and no input carries more than this */
#define DVS_MOTION_ROUGH 0.17f       /* how far the steps lie from their mean: 0.25 in noise, 0.1 at the most in a record's tone */
#define DVS_MOTION_BLIND_MS 1000u    /* so long a spin may be out of hearing; then the needle was lifted */
#define DVS_MOTION_SLOWS 0.04f       /* s: how fast a record gains or loses speed is seen over this long */
#define DVS_MOTION_MORE 0.75f        /* it was never faster in the middle of it than this much more, as a mean */
#define DVS_MOTION_PAY 0.5f          /* what is made up for, as a part of the speed: in a spin nobody hears it */
#define DVS_MOTION_PAID 0.1f         /* turns a sample: slower than this the rest is left alone */
#define DVS_MOTION_RESTS 0.25f       /* slower than this when it faded, */
#define DVS_MOTION_BRAKES 0.7f       /* or than this part of its speed a moment ago: it was stopped. The fastest hand leaves 0.6 of it, a needle that is lifted 0.83 and more */
#define DVS_MOTION_FADES 0.0625f     /* a quarter as loud as just now */
#ifndef DVS_MOTION_GOES
#define DVS_MOTION_GOES 0.12f        /* and as fast as this it starts. Hum, a platter that creeps, a table that is bumped stay below: test_dvs_rest.c has the numbers */
#endif
#define DVS_MOTION_VOICE 0.06f       /* and as loud, as a part of the record's own level: at that speed the tone is twice as loud, hum and rumble are not */
#define DVS_MOTION_ARM 128u          /* the longest way back for a record whose middle moves, samples; a power of two, and */
#define DVS_MOTION_PAST 256u         /* so many are kept: twice that */
#define DVS_MOTION_FAR 0.45f         /* turns of the tone: a way back that is longer than this is halved, */
#define DVS_MOTION_NEAR 0.11f        /* and one that is shorter is doubled: either way it is then twice as far from the next change */
#ifndef DVS_MOTION_PLAIN
#define DVS_MOTION_PLAIN 0.06f       /* slower than this the high-pass has taken the middle away, and the place itself is the better one: it needs no way to be seen.
                                      * From 0.07 on hum makes it lose waves on such a record */
#endif
#ifndef DVS_MOTION_UNSURE
#define DVS_MOTION_UNSURE 0.1f       /* steps as uneven as this say nothing about the speed: noise makes 0.25 */
#endif
#define DVS_MOTION_ROUND 0.12f       /* turns a sample: up to this speed a record may be turned round, and half a turn in a sample is that */
#define DVS_DEGREES_PER_SECOND 200.0f /* 33 1/3 rpm */

struct dvs_motion_coef {
    unsigned rate, box;
    int carrier, swims;              /* swims: the middle of its tone moves */
    float highpass, sharp, power, decay, alpha, beta, per_box, per_look, rough, slow, spin, back, leap, catches, creep, turned, out, rests, usual, goes, plain;
    unsigned blind, slows, evens, hop, look;
};

struct dvs_motion {
    float in[2], out[2], sharp[2];   /* high-pass state; and of the sharper one that keeps the thumps of the arm out while the needle hops */
    float power, ref;                /* carrier power now, and the highest heard lately */
    float phase;                     /* last angle, in turns */
    float past[DVS_MOTION_PAST][2];  /* of a record that swims: its last samples, */
    unsigned now, arm, round, quick; /* where the next one goes, how far back it is compared (0: not at all, it is slow), so many half turns in a row were left out, and for so
                                      * many samples it has asked for another way back */
    float box[DVS_MOTION_BOX], sum, fresh;
    unsigned at;
    float speed, lag;                /* tracker: turns per sample, and turns still owed */
    int moving;
    float rough, held, slow;         /* how uneven the steps are, the last speed they were even at, and that speed DVS_MOTION_SLOWS ago */
    unsigned blind;                  /* samples since a spinning record went out of hearing; 0 = it is heard */
    uint32_t left;                   /* how often it was not heard again, for the needle had gone */
    unsigned gone, after;            /* how long it was out of hearing the last time, and the samples since then that are still to come */
    float went;                      /* how far the deck went meanwhile, */
    unsigned heard; float hears;     /* and since it is heard again: samples, turns. A needle that hops is lost again soon: then it is all one spin */
    float from, back, rise, owed;    /* the speed when it went and when it came back, how fast it rose; turns that are still to be made up for */
    float part, last, older, oldest; /* the steps since the last look; the mean step at that look and at the two before, */
    unsigned parts, good;            /* and one bit for each of the last looks: was it a record's, and as fast as at the look before? */
    float runs, ran, climbs;         /* out of hearing: as fast as this the deck goes on, so far it went, and how fast it rose before */
    unsigned even;                   /* samples in a row that sounded like a record */
    int sure, rests;                 /* since it was last silent it did so for a while; and when it was silent last, it had been stopped with the needle in its groove */
    int fades, stops;                /* it is fading; and it had lost its speed when that began */
    float usual, went_by;            /* its power and its speed lately; that one goes on where a needle hops */
    float loud;                      /* and this was the record's power before */
    /* Is this a turning record, at any speed, or something else with a level? A record turns one way for a while; music
     * goes to and fro, and a mono signal only jumps by half a turn. */
    float bit, net, all;             /* movement in 32 samples; in 256, with its sign and without */
    unsigned ticks;
    int run, way;                    /* samples in a row that turned one way */
    uint32_t turned;                 /* counts up every 256 samples while it has turned one way for 23 ms; read off-RT */
};

static inline void dvs_motion_coef_set(struct dvs_motion_coef *k, unsigned rate, int carrier) {
    if (rate < 8000u || rate > 192000u) rate = 44100u;
    unsigned hz = (unsigned)(carrier < 0 ? -carrier : carrier);
    if (hz < 500u || hz > 6000u) hz = 1000u;
    k->rate = rate;
    k->carrier = carrier;
    k->swims = hz == 2500u || hz == 3000u;
    k->box = (rate + hz / 2u) / hz;
    if (k->box > DVS_MOTION_BOX) k->box = DVS_MOTION_BOX;
    if (k->box < 1u) k->box = 1u;
    float dt = 1.0f / (float)rate, w = 6.2831853f * DVS_MOTION_HZ * dt;
    k->highpass = 1.0f - 6.2831853f * DVS_MOTION_HIGHPASS_HZ * dt;
    k->plain = DVS_MOTION_PLAIN * (float)hz * dt;
    k->sharp = 1.0f / (1.0f + 6.2831853f * (float)hz * dt); /* the tone at playing speed: a record that spins is above it */
    k->power = 1000.0f * dt;         /* 1 ms */
    k->decay = 1.0f - 0.1f * dt;     /* 10 s */
    k->alpha = 2.0f * w;
    k->beta = w * w;
    k->per_box = 1.0f / (float)k->box;
    k->rough = 700.0f * dt;          /* 1.4 ms */
    k->blind = rate / 1000u * DVS_MOTION_BLIND_MS;
    k->slow = dt / DVS_MOTION_SLOWS;
    k->slows = (unsigned)(2.0f * DVS_MOTION_SLOWS * (float)rate);
    k->spin = DVS_MOTION_SPIN_HZ * dt;
    k->back = DVS_MOTION_SPIN_BACK * (float)hz * dt;
    k->look = rate / DVS_MOTION_LOOK < k->box ? rate / DVS_MOTION_LOOK : k->box;
    k->per_look = 1.0f / (float)k->look;
    k->leap = DVS_MOTION_LEAP * (float)hz * dt * dt * (float)k->look;
    k->catches = DVS_MOTION_CATCH * (float)hz * dt * dt;
    k->creep = DVS_MOTION_CREEP * (float)hz * dt;
    k->turned = DVS_MOTION_TURNED * (float)hz * dt;
    k->rests = DVS_MOTION_RESTS * (float)hz * dt;
    k->usual = (float)k->look * dt / DVS_MOTION_SLOWS;
    k->goes = DVS_MOTION_GOES * (float)hz * dt;
    k->evens = rate / 1000u * DVS_MOTION_EVEN_MS;
    k->hop = rate / 1000u * DVS_MOTION_HOP_MS;
    k->out = 1.0f - dt / DVS_MOTION_OUT;
}

/* atan2(y, x) in turns, (-0.5, 0.5], within 2e-6. x and y must not both be 0. */
static inline float dvs_motion_turn(float y, float x) {
    float ax = x < 0.0f ? -x : x, ay = y < 0.0f ? -y : y;
    int steep = ay > ax;
    float q = steep ? ax / ay : ay / ax, s = q * q;
    float a = q * (0.15915133f + s * (-0.05293867f + s * (0.03080340f + s * (-0.01853087f + s * (0.00838004f + s * -0.00186549f)))));
    if (steep) a = 0.25f - a;
    if (x < 0.0f) a = 0.5f - a;
    return y < 0.0f ? -a : a;
}

static inline void dvs_motion_stand(struct dvs_motion *m) {
    for (unsigned i = 0u; i < DVS_MOTION_BOX; i++) *(volatile float *)&m->box[i] = 0.0f; /* volatile: never a memset call */
    m->sum = m->fresh = m->speed = m->lag = m->rough = m->held = m->slow = m->owed = m->part = m->last = m->older = m->oldest = 0.0f;
    m->at = m->blind = m->after = m->even = m->good = m->parts = 0u;
    m->moving = m->sure = m->fades = 0;
    m->usual = m->went_by = 0.0f;
    m->bit = m->net = m->all = 0.0f;
    m->ticks = 0u;
    m->run = 0;
    m->arm = m->round = m->quick = 0u;
}

/* Another input is another record: how the last one fell silent says nothing about it. */
static inline void dvs_motion_other(struct dvs_motion *m) {
    m->sure = m->rests = m->fades = m->stops = 0;
    m->usual = m->went_by = 0.0f;
}

static inline void dvs_motion_judge(struct dvs_motion *m, float d) {
    float size = d < 0.0f ? -d : d;
    if (size > 0.4f) m->all += size;
    else m->bit += d;
    if (++m->ticks & 31u) return;
    m->net += m->bit;
    m->all += m->bit < 0.0f ? -m->bit : m->bit;
    m->bit = 0.0f;
    if (m->ticks & 255u) return;
    float net = m->net < 0.0f ? -m->net : m->net;
    int way = m->net < 0.0f ? -1 : 1, good = m->all > 0.05f && net > 0.8f * m->all;
    m->run = !good ? 0 : way == m->way ? m->run + 256 : 256;
    m->way = way;
    m->net = m->all = 0.0f;
    if (m->run > 65536) m->run = 65536;
    if (m->run >= 1024) __atomic_store_n(&m->turned, m->turned + 1u, __ATOMIC_RELAXED);
}

/* Has it lost its speed? */
static inline int dvs_motion_stops(const struct dvs_motion_coef *k, const struct dvs_motion *m) {
    const float held = m->held < 0.0f ? -m->held : m->held;
    return held < k->rests || held < DVS_MOTION_BRAKES * m->went_by;
}

static inline int dvs_motion_spins(const struct dvs_motion_coef *k, float v) {
    const float on = k->carrier < 0 ? -v : v;
    return on > k->spin || on < -k->back;
}

/* As far back as the record needs a quarter of a turn or so. Another way back has another middle, and its angle is that of another moment: how far the record went from the
 * one to the other is owed to the deck, as every step is, and the next step is measured with the new one from both its ends. (Taken for a step it would look like another
 * speed, and that would ask for the next way back.) No hand doubles the speed of a record within a millisecond: what does is a needle that comes down or is lifted, or a hum in both
 * channels alike, which jumps by half a turn each time it passes zero. */
static inline void dvs_motion_arm(struct dvs_motion *m, const struct dvs_motion_coef *k, float mean) {
    if (m->rough > DVS_MOTION_UNSURE) return; /* noise, which seems to be fast: a shorter way back would hold still more of it */
    const float size = mean < 0.0f ? -mean : mean;
    unsigned arm = m->arm;
    if (size < (arm ? 0.7f : 1.4f) * k->plain) {
        arm = 0u;
    } else {
        if (!arm) arm = DVS_MOTION_ARM;
        while (arm > 1u && size * (float)arm > DVS_MOTION_FAR) arm >>= 1;
        if (size * (float)arm < DVS_MOTION_NEAR && arm < DVS_MOTION_ARM) arm <<= 1;
    }
    m->quick = arm != m->arm ? m->quick + 1u : m->quick ? m->quick - 1u : 0u; /* not in a row: on a slow record hum and noise say otherwise now and then */
    if (m->quick < 2u * k->box && !(arm && arm < m->arm)) return; /* a shorter one at once: over a whole turn of the tone there is no way at all */
    const unsigned at = m->now - 1u;
    const float *a = m->past[at & (DVS_MOTION_PAST - 1u)], *b = m->past[(at - arm) & (DVS_MOTION_PAST - 1u)], l = arm ? a[0] - b[0] : a[0], r = arm ? a[1] - b[1] : a[1];
    if (!(l * l + r * r > 1.0f)) return;
    const float phase = dvs_motion_turn(l, r);
    float owed = phase - m->phase;
    if (owed > 0.5f) owed -= 1.0f;
    else if (owed <= -0.5f) owed += 1.0f;
    if (owed > 0.25f) owed -= 0.5f;  /* it was turned round in between */
    else if (owed < -0.25f) owed += 0.5f;
    m->lag += owed;
    m->phase = phase;
    m->arm = arm;
    m->quick = 0u;
}

/* One captured sample (16-bit steps). Returns the record's movement in carrier turns. */
static inline float dvs_motion_sample(struct dvs_motion *m, const struct dvs_motion_coef *k, float l, float r) {
    float yl = k->highpass * (m->out[0] + l - m->in[0]), yr = k->highpass * (m->out[1] + r - m->in[1]);
    float sl = k->sharp * (m->sharp[0] + yl - m->out[0]), sr = k->sharp * (m->sharp[1] + yr - m->out[1]);
    const float before[2] = {m->sharp[0], m->sharp[1]};
    m->in[0] = l; m->in[1] = r; m->out[0] = yl; m->out[1] = yr; m->sharp[0] = sl; m->sharp[1] = sr;
    m->power += k->power * (yl * yl + yr * yr - m->power);
    m->ref = m->power > m->ref ? m->power : m->ref * k->decay;
    float still = m->ref * (DVS_MOTION_REL * DVS_MOTION_REL);
    if (still < DVS_MOTION_FLOOR * DVS_MOTION_FLOOR) still = DVS_MOTION_FLOOR * DVS_MOTION_FLOOR;
    if (k->swims) {                  /* from here on it is the way, not the place */
        const unsigned at = m->now++ & (DVS_MOTION_PAST - 1u);
        m->past[at][0] = yl; m->past[at][1] = yr;
        if (m->arm) {
            const float *was = m->past[(at - m->arm) & (DVS_MOTION_PAST - 1u)];
            yl -= was[0]; yr -= was[1];
        }
        sl -= before[0]; sr -= before[1];
    }
    if (!m->moving) {
        if (!(m->power > 2.0f * still)) return 0.0f;
        m->moving = 1;
        m->phase = yl != 0.0f || yr != 0.0f ? dvs_motion_turn(yl, yr) : 0.0f; /* 0 / 0 would stay in the deck's speed for good */
        return 0.0f;
    }
    const int heard = m->power > still, fast = m->held > DVS_MOTION_FAST ? 1 : m->held < -DVS_MOTION_FAST ? -1 : 0;
    if (!heard && !m->blind && !fast) {
        if (m->sure) {               /* a click or a thump says nothing about it */
            m->rests = m->fades ? m->stops : dvs_motion_stops(k, m);
            m->loud = m->ref;
        }
        dvs_motion_stand(m);
        return 0.0f;
    }
    if (m->blind) { yl = sl; yr = sr; }
    float phase = yl * yl + yr * yr > 1.0f ? dvs_motion_turn(yl, yr) : m->phase, d = phase - m->phase;
    m->phase = phase;
    if (d > 0.5f) d -= 1.0f;
    else if (d <= -0.5f) d += 1.0f;
    if (fast) {                      /* the mirrored tone: it goes on where it was */
        if (d - m->held > 0.5f) d -= 1.0f;
        else if (d - m->held < -0.5f) d += 1.0f;
    }
    const float seen = d;            /* hum and a knock at the table make such half turns as well, one after the other, and hiss any: they are judged by what is seen */
    if (m->arm && !m->blind) {       /* turned round? A record that is far faster than it was taken for makes such steps one after the other */
        const float was = m->sum * k->per_box;
        const int half = was < DVS_MOTION_ROUND && was > -DVS_MOTION_ROUND ? d > 0.25f ? 1 : d < -0.25f ? -1 : 0 : 0;
        m->round = half ? m->round + 1u : 0u;
        if (half && m->round <= 4u) d -= 0.5f * (float)half;
    }
    if (heard && !m->blind) dvs_motion_judge(m, seen);
    if (m->at >= k->box) m->at = 0u;
    m->sum += d - m->box[m->at];
    m->box[m->at] = d;
    m->fresh += d;
    if (++m->at == k->box) {         /* start over from the exact sum once per turn: no rounding builds up */
        m->sum = m->fresh;
        m->fresh = 0.0f;
        m->at = 0u;
    }
    const float mean = m->sum * k->per_box, off = seen - mean;
    m->rough += k->rough * ((off < 0.0f ? -off : off) - m->rough);
    int lost = 0, steps = 0;
    float now = m->last;
    m->part += d;
    const int look = ++m->parts >= k->look;
    if (look) {
        now = m->part * k->per_look;
        m->part = 0.0f;
        m->parts = 0u;
        const float leap = now < m->last ? m->last - now : now - m->last;
        steps = leap > 0.7f * k->leap; /* what the bits and two channels of unlike size do to a record's steps comes to 0.6 at the most */
        /* A hand spun it until just now; noise is as fast at one look, but not at five. Or its needle has just hopped, and may do it again at any speed. */
        const int even = (m->good & 6u) == 6u;
        lost = !m->blind && leap > k->leap && (m->after ? m->held > k->creep || m->held < -k->creep : (m->good & 30u) == 30u && dvs_motion_spins(k, m->older) &&
                (!k->swims || dvs_motion_spins(k, m->oldest))); /* by its way, a needle that is just lifted is as fast by chance in one look */
        if (lost) {
            m->climbs = (m->held - m->slow) * k->slow;
            if (even) m->held = m->older; /* what has followed the needle for a moment is wrong already */
        }
        if (!m->fades && m->power < DVS_MOTION_FADES * m->usual) {
            m->fades = 1;
            m->stops = dvs_motion_stops(k, m);
        } else if (m->power > 4.0f * DVS_MOTION_FADES * m->usual) {
            m->fades = 0;
        }
        m->usual += k->usual * (m->power - m->usual);
        if (!m->fades) m->went_by += k->usual * ((m->held < 0.0f ? -m->held : m->held) - m->went_by);
        m->oldest = m->older;
        m->older = m->last;
        m->last = now;
        m->good = m->good << 1 | (unsigned)(leap <= k->leap && m->power > 2.0f * still && m->rough < 0.8f * DVS_MOTION_ROUGH);
    }
    if (!lost && !m->blind && (!heard || (fast && m->rough > DVS_MOTION_ROUGH))) {
        lost = 1;
        m->climbs = (m->held - m->slow) * k->slow;
    }
    m->even = steps || seen != d || !(m->power > 2.0f * still) || m->rough > 0.8f * DVS_MOTION_ROUGH ? 0u : m->even + (m->even < 65536u);
    if (m->even >= k->evens) m->sure = 1;
    if (lost || m->blind) {
        const int edge = m->held > DVS_MOTION_EDGE || m->held < -DVS_MOTION_EDGE, way = m->held < 0.0f ? -1 : 1;
        if (++m->blind == 1u) {
            m->runs = m->held;
            m->ran = 0.0f;
        }
        if (m->blind < k->blind) {
            const float size = now * (float)way, had = m->held * (float)way, more = k->leap + k->catches * (float)m->blind, less = k->leap + 0.08f * k->catches * (float)m->blind;
            /* The same spin: by its slipmat it has lost little; a hand can have caught it, but then its tone stays. */
            const int same = look && m->even >= k->look && size < DVS_MOTION_TOP && size < had + more &&
                             ((size > had - less && size > 0.6f * k->spin) || (size > had - more && size > 2.0f * k->creep && m->even >= 6u * k->look));
            if (!same && (m->even < k->evens || (now < k->creep && now > -k->creep) || size < -k->turned)) {
                if (!edge && m->blind > k->hop) m->runs *= k->out;
                m->ran += m->runs;
                return m->runs;
            }
            if (!m->after) {         /* it began with this */
                m->from = m->held;
                m->rise = m->climbs;
                m->gone = m->heard = 0u;
                m->went = m->hears = 0.0f;
            }
            if (!same) m->from = 0.0f; /* nobody knows what it did in between */
            m->gone += m->heard + m->blind;
            m->went += m->hears + m->ran;
            m->heard = 0u;
            m->hears = 0.0f;
            m->after = k->slows;
            m->speed = m->held = m->slow = m->back = m->last = m->older = m->oldest = now;
            m->good = 31u;
            m->lag = 0.0f;
            m->blind = 0u;
            return now;
        }
        m->left += (uint32_t)edge;
        m->rests = !edge;            /* a hand caught it while the needle hopped */
        m->loud = m->ref;
        dvs_motion_stand(m);
        return 0.0f;
    }
    if (k->swims) dvs_motion_arm(m, k, mean);
    float error = m->lag + mean - m->speed, step = m->speed + k->alpha * error;
    m->lag += mean - step;
    m->speed += k->beta * error;
    if (m->rough < 0.8f * DVS_MOTION_ROUGH) m->held += 0.6f * k->power * (m->speed - m->held);
    m->slow += k->slow * (m->held - m->slow);
    if (m->after) {
        m->heard++;
        m->hears += step;
    }
    if (m->after && --m->after == 0u) { /* it rose on evenly, and then slowed down as evenly as it does now */
        const float to = m->back < 0.0f ? -1.0f : 1.0f, out = (float)m->gone, most = DVS_MOTION_MORE * to * m->from, more = to * (m->back - m->from);
        const float fall = to * (m->slow - m->held) * k->slow * 1.16f, rise = to * m->rise; /* two times SLOWS later it is seen to 86 % */
        float mean = fall > 0.0f && rise > 0.0f ? 0.5f * ((fall * out + more) / (1.0f + fall / rise) + more) : 0.0f;
        mean = mean < 0.0f ? 0.0f : mean > most ? most : mean;
        m->owed = out * (to * m->from + mean) - to * m->went;
    }
    if (m->owed > 0.0f) {
        const float size = m->speed < 0.0f ? -m->speed : m->speed;
        float pay = DVS_MOTION_PAY * size;
        if (size < DVS_MOTION_PAID) pay = m->owed = 0.0f;
        if (pay > m->owed) pay = m->owed;
        m->owed -= pay;
        step += m->speed < 0.0f ? -pay : pay;
    }
    return step;
}

/* One writer (capture) and one reader (the deck). */
struct dvs_motion_queue {
    float v[DVS_MOTION_QUEUE];
    uint32_t w, r;
    uint32_t still, begin;           /* writer: samples without a movement; where the record last started from rest, or 0 */
    uint32_t first;                  /* writer: how many of the first samples of a start are still to come, */
    float early;                     /* and the movement in them */
    double all;                      /* writer's: how far it ever moved, turns of its tone */
    int starts;                      /* writer: it has moved since, but not yet as a record that starts */
    uint32_t seen, looked;           /* writer: where the last look was, and the last one at that, and how far it had gone by then */
    float gone;
    uint32_t go;                     /* writer: `begin` of the last real start from rest. Atomic, as the next */
    uint32_t rests;                  /* writer: the record stands, with the needle in its groove */
    uint32_t ran;                    /* writer's: samples for which it ran since then, as fast and as loud as a start */
    int fresh, late;                 /* reader: the deck was off the record; it is catching up */
    float hold;                      /* reader: the last speed, for a block the capture has not delivered yet */
    double part;                     /* reader: how much of `hold` is still to be played, 0..1 */
    uint32_t spare, span;            /* reader: movement that was never needed in this half second */
};

static inline void dvs_motion_push(struct dvs_motion_queue *q, uint32_t *w, float v) {
    if (v == 0.0f) {
        if (q->still < DVS_MOTION_REST) q->still++;
    } else {
        if (q->still == DVS_MOTION_REST) {
            __atomic_store_n(&q->begin, *w ? *w : 1u, __ATOMIC_RELAXED);
            q->first = 128u;
            q->early = 0.0f;
            q->starts = 1;
            q->looked = *w;
            q->gone = 0.0f;
        }
        q->still = 0u;
    }
    /* A whole carrier turn within 3 ms is no start but a needle put down on a turning record: the follower seeks there. */
    if (q->first || q->starts) q->early += v;
    q->all += (double)v;
    if (q->first) {
        if (--q->first == 0u && (q->early > 1.0f || q->early < -1.0f)) {
            __atomic_store_n(&q->begin, 0u, __ATOMIC_RELAXED);
            q->starts = 0;
        }
    }
    q->v[(*w)++ & (DVS_MOTION_QUEUE - 1u)] = v;
}

/* Writer, after each block: does the record rest, and has it started? A deck that was let go of under a held record is taken back the moment it has (hook_scratch_fill);
 * what it moved until then is in the queue. Hum and rumble make the tone's angle jump, but they do not get anywhere: it has gone a whole carrier turn, a millisecond of
 * the song at the most, and in this block it is as fast and as loud as a start. */
static inline void dvs_motion_watch(struct dvs_motion_queue *q, const struct dvs_motion *m, const struct dvs_motion_coef *k, uint32_t w) {
    if (q->still == DVS_MOTION_REST) q->starts = 0;
    if (w != q->seen && (m->speed >= k->goes || m->speed <= -k->goes) && m->power > DVS_MOTION_VOICE * DVS_MOTION_VOICE * m->loud) q->ran += w - q->seen;
    q->seen = w;
    if (q->starts && !q->first) {
        const float way = q->early < 0.0f ? -1.0f : 1.0f, least = k->goes * (float)(w - q->looked);
        if (way * q->early >= 1.0f && way * (q->early - q->gone) >= least && way * m->speed >= k->goes &&
            m->power > DVS_MOTION_VOICE * DVS_MOTION_VOICE * m->loud) {
            q->starts = 0;
            __atomic_store_n(&q->go, __atomic_load_n(&q->begin, __ATOMIC_RELAXED), __ATOMIC_RELEASE);
        }
        q->looked = w;
        q->gone = q->early;
    }
    const uint32_t rests = m->rests && q->still == DVS_MOTION_REST;
    if (rests) q->ran = 0u;
    if (__atomic_load_n(&q->rests, __ATOMIC_RELAXED) != rests) __atomic_store_n(&q->rests, rests, __ATOMIC_RELEASE);
}

/* The deck is not on the record. */
static inline void dvs_motion_skip(struct dvs_motion_queue *q) {
    q->fresh = 1;
    q->hold = 0.0f;
    q->part = 0.0;
    q->spare = UINT32_MAX;
    q->span = 0u;
}

/* Writes n speeds in platter degrees per deck sample and returns their sum. scale: degrees per carrier turn, with sign.
 * The capture may run at another rate than the deck (48 kHz against 44.1 kHz): each deck sample takes its exact share of
 * the captured movement. */
/* The same, for a deck that was let go of within this very start and has it again: from where it stood in it, not with the present. */
static inline void dvs_motion_resume(struct dvs_motion_queue *q) {
    dvs_motion_skip(q);
    q->fresh = 2;
}
static inline double dvs_motion_take(struct dvs_motion_queue *q, double *out, uint32_t n, float scale,
                                     unsigned deck_rate, unsigned capture_rate) {
    double step = deck_rate && capture_rate && deck_rate != capture_rate ? (double)capture_rate / (double)deck_rate : 1.0;
    uint32_t r = q->r, have = __atomic_load_n(&q->w, __ATOMIC_ACQUIRE) - r;
    if (q->fresh || have > DVS_MOTION_LATE) { /* Engine asks only while the deck is held: it was off the record */
        /* The record started from rest just now: from its first movement on. Else with the present. */
        uint32_t begin = __atomic_load_n(&q->begin, __ATOMIC_RELAXED), since = r + have - begin;
        q->late = begin && since <= DVS_MOTION_LATE && ((int32_t)(begin - r) >= 0 || q->fresh == 2);
        uint32_t now = q->late ? since : (uint32_t)((double)n * step) + 1u;
        if (now > have) now = have;
        r += have - now;
        have = now;
        q->part = 0.0;
        q->fresh = 0;
    }
    double sum = 0.0;
    for (uint32_t i = 0u; i < n; i++) {
        double left = step, turn = 0.0;
        if (q->late) {
            if ((double)have > (double)(n - i) * step + 1.0) left *= DVS_MOTION_CATCH_UP;
            else q->late = 0;
        }
        while (left > q->part) {
            turn += (double)q->hold * q->part;
            left -= q->part;
            q->part = 1.0;
            if (have) {
                q->hold = q->v[r++ & (DVS_MOTION_QUEUE - 1u)];
                have--;
            }
        }
        turn = (turn + (double)q->hold * left) * (double)scale;
        q->part -= left;
        out[i] = turn;
        sum += turn;
    }
    /* What stayed unused through half a second is only delay: drop it. */
    if (have < q->spare) q->spare = have;
    if ((q->span += n) >= deck_rate / 2u) {
        if (q->spare != UINT32_MAX) r += q->spare;
        q->spare = UINT32_MAX;
        q->span = 0u;
    }
    __atomic_store_n(&q->r, r, __ATOMIC_RELAXED);
    return sum;
}

#endif /* ENGINEX_DVS_MOTION_H */
