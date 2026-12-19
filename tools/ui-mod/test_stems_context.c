/* A new StemRender context can replace an unfreed one while a writer waits for
 * se_mu. Reproduce that interleaving without FFmpeg, the child or a socket.
 * cc -std=gnu11 -O2 -pthread tools/ui-mod/test_stems_context.c -ldl -o /tmp/se-context && /tmp/se-context */
#define _GNU_SOURCE
#include <assert.h>
#include <stddef.h>
#include <pthread.h>
static int handoff_lock(pthread_mutex_t *);
#define pthread_mutex_lock handoff_lock
#include "stems_encode.h"
#undef pthread_mutex_lock
static int se_allowed(void) { return 0; }

static int old, current, handoff;
static int64_t packet[16];
static int handoff_lock(pthread_mutex_t *mu) {
    int rc = pthread_mutex_lock(mu);
    assert(!rc && mu == &se_mu);
    if (handoff) {
        assert(st.ctx == &old);
        se_drop_state();
        st.mode = SE_SUB;
        st.rate = 48000;
        __atomic_store_n(&st.ctx, &current, __ATOMIC_RELEASE);
        handoff = 0;
    }
    return rc;
}
static int send_real(void *ctx, const void *frame) {
    assert(ctx == &old && !frame);
    return 17;
}
static int receive_real(void *ctx, void *pkt) {
    assert(ctx == &old && pkt == &packet);
    return 23;
}
static void free_real(void **ctx) { assert(*ctx == &old || *ctx == &current); *ctx = NULL; }
static void arm(void) {
    se_drop_state();
    st.mode = SE_WAIT;
    __atomic_store_n(&st.ctx, &old, __ATOMIC_RELEASE);
    handoff = 1;
}
static int intact(void) {
    return !handoff && st.ctx == &current && st.mode == SE_SUB && st.rate == 48000 && !st.sent_null;
}

int main(void) {
    (void)se_open2;
    arm();
    int send_ok = se_send_frame(&old, NULL, send_real) == 17 && intact();
    arm();
    int recv_ok = se_receive_packet(&old, &packet, receive_real) == 23 && intact();
    arm();
    void *ctx = &old;
    se_free_context(&ctx, free_real);
    int free_ok = !ctx && intact();
    fprintf(stderr, "replacement preserved: send=%d, receive=%d, free=%d\n", send_ok, recv_ok, free_ok);
    assert(send_ok && recv_ok && free_ok);
    /* The active writer still owns this state; only its own free should drop it. */
    assert(se_send_frame(&current, NULL, send_real) == 0 && st.sent_null);
    ctx = &current;
    se_free_context(&ctx, free_real);
    assert(!ctx && !st.ctx && !st.mode && st.conn_fd == -1);
    return 0;
}
