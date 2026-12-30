//go:build ignore

/* Only for the headless AZ04 gate. The headless Qt platform makes no
 * modeset and owns no panel to hand back to the splash service. */
#include <stdio.h>

int drmDropMaster(int fd)
{
    fprintf(stderr, "gate: headless display release on fd %d\n", fd);
    return 0;
}
