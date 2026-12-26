/* The official microphone echo of PRIME 4 G2 and SYSTEM ONE on the beat of the song (#547).
 *
 * That echo is Engine's ordinary one: its delay counts in beats of a tempo. Slow, Med and Fast are 2, 1 and 1/2 beats, but nobody ever tells the
 * microphone's echo a tempo, so it stays at the 120 BPM it was made with. Here its delay gets the lead deck's tempo and the part of a beat that was
 * chosen, in the numbers Engine itself keeps for them and worked out as Engine does. Engine makes the echo as always, and reaches a new time by its own
 * cross-fade of 18 ms, so nothing clicks. With an official speed chosen nothing is written.
 *
 * For the audio callback, once a block: no allocation, no lock, no libm. */
#ifndef SC_MIC_ECHO_BEAT_H
#define SC_MIC_ECHO_BEAT_H

#include <stddef.h>
#include <stdint.h>

#define SC_MEB_OWN_BPM 120.0f /* the tempo Engine makes every echo with */

/* Engine's delay line, 64 bit. */
struct sc_meb_ring { uint64_t room; };
struct sc_meb_delay {
    const struct sc_meb_ring *ring;
    float rate;
    int32_t now, before, want; /* samples; `now` follows `want` by a cross-fade */
    float ms;                  /* `want` as a time */
    char other[132];
    float bpm, beats;
};
#if UINTPTR_MAX == UINT64_MAX
_Static_assert(offsetof(struct sc_meb_delay, rate) == 8 && offsetof(struct sc_meb_delay, want) == 20 && offsetof(struct sc_meb_delay, ms) == 24 &&
               offsetof(struct sc_meb_delay, bpm) == 160 && offsetof(struct sc_meb_delay, beats) == 164, "Engine's delay line");
#endif

/* Before Engine makes a block: beats is the chosen part of a beat, 0 for the official speeds, bpm the lead deck's tempo, 0 while nobody knows it; official the part of a beat the official speed stands for.
 * The echo itself tells whether it still has numbers of ours: Engine never changes its tempo, and its part of a beat is always the official one. */
static inline void sc_meb_block(struct sc_meb_delay *d, float beats, float bpm, float official) {
    if (!(beats > 0.0f && bpm > 0.0f)) {
        if (d->bpm == SC_MEB_OWN_BPM && d->beats == official) return;
        beats = official; /* back to what Engine has without us */
        bpm = SC_MEB_OWN_BPM;
    }
    float ms = beats * 60000.0f / bpm;
    /* rate * seconds + 1/2 in one rounding, as Engine's own fused multiply-add gives it */
    int32_t want = (int32_t)(float)((double)d->rate * (double)(ms * 0.001f) + 0.5);
    while (d->ring && want > 0 && (uint64_t)want >= d->ring->room) { /* longer than Engine's memory: half the time is on the beat as well */
        beats *= 0.5f;
        ms *= 0.5f;
        want /= 2;
    }
    if (d->want == want && d->bpm == bpm && d->beats == beats) return;
    d->bpm = bpm;
    d->beats = beats;
    d->ms = ms;
    d->want = want;
}

#endif
