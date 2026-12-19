// No rootfs, sockets or SQL needed:
// gcc -std=gnu11 -O2 -Wall -Wextra -Werror -Wno-unused-function -pthread tools/ui-mod/test_rekordbox_clock.c -o clock-test
#define _GNU_SOURCE
#include <assert.h>
#include <time.h>
static time_t wall_offset;
#define time(p) (time(p) + wall_offset)
#include "rekordbox_stage.h"
#undef time

int main(void) {
    // Correcting the wall clock must not lengthen a failed Link probe's
    // negative cache. Age the entry on either implementation without a sleep.
    const char *net_clock = "net://abc123/USB/Engine Library/Database2/m.db";
    int net_context;
    sc_rbs_conn_mark_bad(&net_context, net_clock);
    pthread_mutex_lock(&sc_rbs_mu);
    struct sc_rbs_conn *conn = sc_rbs_conn_of(&net_context, net_clock);
    assert(conn->known == -1);
    wall_offset = -3600;
    conn->checked -= sc_rbs_recheck;
    assert(sc_rbs_conn_of(&net_context, net_clock)->known == 0);
    wall_offset = 0;
    memset(conn, 0, sizeof *conn);
    pthread_mutex_unlock(&sc_rbs_mu);

    puts("rekordbox: connection retry survives a one-hour wall-clock correction");
    return 0;
}
