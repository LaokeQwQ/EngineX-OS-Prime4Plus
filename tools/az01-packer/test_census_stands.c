/* Sandbox tool test (ui-monkey-census.c): an object is read only while its private data points back at it. Build and run:
 *   gcc -O2 -Wall -Wextra -o /tmp/t tools/az01-packer/test_census_stands.c -ldl -lpthread && /tmp/t */
#include "ui-monkey-census.c"
#include <assert.h>
#include <sys/mman.h>

int main(void) {
    uintptr_t private_data[2], object[2] = {0, (uintptr_t)private_data};
    private_data[1] = (uintptr_t)object;
    assert(stands((uintptr_t)object));
    private_data[1] = (uintptr_t)private_data; /* the block now belongs to something else */
    assert(!stands((uintptr_t)object));
    object[1] = 16; /* and points nowhere */
    assert(!stands((uintptr_t)object));
    void *gone = mmap(NULL, 4096, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(gone != MAP_FAILED && !munmap(gone, 4096));
    assert(!stands((uintptr_t)gone));
    puts("census stands: PASS");
    return 0;
}
