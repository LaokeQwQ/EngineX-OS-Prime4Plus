/*
 * EngineX OS — what a turntable's input lacks, and why (#333)
 *
 * SC LIVE 4 has a switch "MIC 2 / AUX" on its back. For the unit's programs it is a message: all four converter channels arrive whatever it says.
 * Whether it has a second contact that cuts the wire of the other input as well, no program can tell; but the sound can. When an input that was
 * loud goes silent in the moment the switch moves, or comes alive in that moment, the switch cuts it; when it is loud although the switch stands
 * at the other one, it does not. Until then a deck whose input is silent says what the DJ can do about it, and never what is not known.
 *
 * On every unit with a turntable on two microphone sockets: when only one of the two arrives, the record is not read, and the reason is a cable.
 *
 * Off the audio thread; the DVS worker feeds it block by block. No I/O in here.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#ifndef ENGINEX_DVS_MISSING_H
#define ENGINEX_DVS_MISSING_H

#include <stdint.h>
#include <string.h>

enum { DVS_REAR_NONE = 0, DVS_REAR_MIC2 = 1, DVS_REAR_AUX = 2 }; /* where the switch stands; none: a unit without one */

enum { /* dvs_ipc_hdr.missing */
    DVS_MISSING_NOTHING = 0,
    DVS_MISSING_AUX,     /* silent, and the switch stands at MIC 2: perhaps it is that, perhaps the record stands */
    DVS_MISSING_AUX_CUT, /* the same, and it is known that the switch cuts AUX */
    DVS_MISSING_SWITCH,  /* MIC 1 arrives and MIC 2 does not, and the switch stands at AUX */
    DVS_MISSING_ONE,     /* the switch lets through only one of AUX and MIC 2: one turntable at a time */
    DVS_MISSING_MIC1,    /* one of the two sockets is silent, and no switch is the reason: a cable */
    DVS_MISSING_MIC2,
    DVS_MISSING_KINDS
};

enum { DVS_IN_MIC1 = 0, DVS_IN_MIC2 = 1, DVS_IN_AUX = 2 };
enum { DVS_AUX_AT_MIC2 = 1, DVS_MIC2_AT_AUX = 2 }; /* bits of cut and through: AUX with the switch at MIC 2, MIC 2 with the switch at AUX */

#define DVS_MISSING_LOUD 256u  /* 16-bit steps: a quiet cartridge gives more, */
#define DVS_MISSING_QUIET 64u  /* and an open microphone socket less */
#define DVS_MISSING_SURE 1024u /* what is remembered for good needs more: hum on a socket that is cut off is no record */

struct dvs_missing {
    uint32_t left;             /* samples until this quarter of a second is over */
    uint16_t now[3], last[3];  /* the greatest sample of each input in it, and in the one before */
    uint16_t before[3];        /* in the last whole one before the switch moved; 65535: it has not moved yet */
    uint8_t loud[3], quiet[3]; /* so many quarters in a row */
    uint8_t sure;              /* quarters in a row that the input the switch does not stand at was that loud */
    uint8_t rear, since;       /* where the switch stands, and the quarters since it moved */
    uint8_t cut, through;      /* what is known about it. The hook keeps these two over a restart */
};

/* At the start, and when DVS is off: what is known stays. */
static inline void dvs_missing_rest(struct dvs_missing *m) {
    const uint8_t cut = m->cut, through = m->through;
    memset(m, 0, sizeof *m);
    memset(m->last, 0xff, sizeof m->last); /* nothing heard yet: a switch that moves now tells nothing */
    m->cut = cut;
    m->through = through;
}

/* An input that was heard although the switch stands at the other one is a proof. One that was not is none: a record may have stopped in that moment. */
static inline void dvs_missing_learn(struct dvs_missing *m, uint8_t bit, int cuts) {
    if (!cuts) { m->through |= bit; m->cut &= (uint8_t)~bit; }
    else if (!(m->through & bit)) m->cut |= bit;
}

/* One captured block: the greatest sample of MIC 1, MIC 2 and AUX in it. */
static inline void dvs_missing_hear(struct dvs_missing *m, int rear, const uint16_t peak[3], uint32_t frames, unsigned rate) {
    if (rear != m->rear || !m->left) { /* the first block, or the switch moves: a new quarter begins, and what was in the one cut short counts for neither side */
        if (rear != m->rear) {
            const int moved = rear != DVS_REAR_NONE && m->rear != DVS_REAR_NONE;
            for (unsigned i = 0u; i < 3u; i++) {
                m->before[i] = moved ? m->last[i] : UINT16_MAX;
                m->loud[i] = m->quiet[i] = 0u;
            }
            m->sure = 0u;
            m->rear = (uint8_t)rear;
            m->since = 0u;
        }
        m->left = rate / 4u;
        memset(m->now, 0, sizeof m->now);
    }
    for (unsigned i = 0u; i < 3u; i++) if (peak[i] > m->now[i]) m->now[i] = peak[i];
    m->left = m->left > frames ? m->left - frames : 0u;
    if (m->left) return;
    memcpy(m->last, m->now, sizeof m->last);
    if (m->since < 255u) m->since++;
    if (m->since < 2u) return; /* the contacts still bounce in the first one */
    for (unsigned i = 0u; i < 3u; i++) {
        m->loud[i] = m->last[i] >= DVS_MISSING_LOUD ? (uint8_t)(m->loud[i] + (m->loud[i] < 255u)) : 0u;
        m->quiet[i] = m->last[i] < DVS_MISSING_QUIET ? (uint8_t)(m->quiet[i] + (m->quiet[i] < 255u)) : 0u;
    }
    if (m->rear == DVS_REAR_NONE) return;
    /* `other`: the input the switch does not stand at. */
    const unsigned other = m->rear == DVS_REAR_MIC2 ? DVS_IN_AUX : DVS_IN_MIC2, own = m->rear == DVS_REAR_MIC2 ? DVS_IN_MIC2 : DVS_IN_AUX;
    const uint8_t bit = m->rear == DVS_REAR_MIC2 ? DVS_AUX_AT_MIC2 : DVS_MIC2_AT_AUX, own_bit = (uint8_t)(bit ^ 3u);
    const int known = m->before[0] != UINT16_MAX;
    m->sure = m->last[other] >= DVS_MISSING_SURE ? (uint8_t)(m->sure + (m->sure < 255u)) : 0u;
    if (m->sure >= 2u) dvs_missing_learn(m, bit, 0);
    /* It was loud until the switch moved, and nothing has come since. For MIC 2 its other half, MIC 1, has to go on: then the record did not stop. */
    else if (known && m->since == 4u && m->quiet[other] == 3u && m->before[other] >= DVS_MISSING_LOUD && (other == DVS_IN_AUX || m->loud[DVS_IN_MIC1] == 3u))
        dvs_missing_learn(m, bit, 1);
    /* And the other way round: it was silent, and is loud from that moment on. */
    if (known && m->since == 3u && m->loud[own] == 2u && m->before[own] < DVS_MISSING_QUIET && (own == DVS_IN_AUX || m->before[DVS_IN_MIC1] >= DVS_MISSING_LOUD))
        dvs_missing_learn(m, own_bit, 1);
}

/* aux, mics: a deck with DVS on reads AUX, or the microphones. */
static inline int dvs_missing_what(struct dvs_missing *m, int aux, int mics) {
    const int aux_gone = aux && m->rear == DVS_REAR_MIC2 && m->quiet[DVS_IN_AUX] >= 4u && !(m->through & DVS_AUX_AT_MIC2);
    const int mic2_gone = mics && m->loud[DVS_IN_MIC1] >= 4u && m->quiet[DVS_IN_MIC2] >= 4u;
    const int mic1_gone = mics && m->loud[DVS_IN_MIC2] >= 4u && m->quiet[DVS_IN_MIC1] >= 4u;
    if (mic2_gone && m->rear == DVS_REAR_AUX && !(m->through & DVS_MIC2_AT_AUX)) {
        if (!(aux && (m->cut & DVS_AUX_AT_MIC2))) return DVS_MISSING_SWITCH;
        dvs_missing_learn(m, DVS_MIC2_AT_AUX, 1); /* both ways round: neither place of the switch has all four */
    }
    if (aux && mics && m->cut == (DVS_AUX_AT_MIC2 | DVS_MIC2_AT_AUX)) return DVS_MISSING_ONE;
    if (aux_gone) return m->cut & DVS_AUX_AT_MIC2 ? DVS_MISSING_AUX_CUT : DVS_MISSING_AUX;
    return mic2_gone ? DVS_MISSING_MIC2 : mic1_gone ? DVS_MISSING_MIC1 : DVS_MISSING_NOTHING;
}

#endif /* ENGINEX_DVS_MISSING_H */
