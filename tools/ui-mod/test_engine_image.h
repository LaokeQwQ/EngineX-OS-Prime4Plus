/* For tests that run Engine's own code: a stock Engine 5.4.0 program is put into memory as the loader would do it, without starting it. What it takes
 * from other libraries is there if this test has them loaded. After "engine_ui_hook.c", for its table of programs. */
#ifndef TEST_ENGINE_IMAGE_H
#define TEST_ENGINE_IMAGE_H
#include <assert.h>
#include <dlfcn.h>
#include <elf.h>
#include <sys/mman.h>

#if defined(__aarch64__)
typedef Elf64_Ehdr Ehdr; typedef Elf64_Phdr Phdr; typedef Elf64_Dyn Dyn; typedef Elf64_Sym Sym; typedef Elf64_Rela Rel;
#define RSYM(i) ELF64_R_SYM(i)
#define RTYPE(i) ELF64_R_TYPE(i)
enum { DT_TABLE = DT_RELA, DT_TABLESZ = DT_RELASZ, R_BASE = R_AARCH64_RELATIVE, R_SLOT = R_AARCH64_GLOB_DAT, R_PLT = R_AARCH64_JUMP_SLOT, R_ABS = R_AARCH64_ABS64 };
#else
typedef Elf32_Ehdr Ehdr; typedef Elf32_Phdr Phdr; typedef Elf32_Dyn Dyn; typedef Elf32_Sym Sym; typedef Elf32_Rel Rel;
#define RSYM(i) ELF32_R_SYM(i)
#define RTYPE(i) ELF32_R_TYPE(i)
enum { DT_TABLE = DT_REL, DT_TABLESZ = DT_RELSZ, R_BASE = R_ARM_RELATIVE, R_SLOT = R_ARM_GLOB_DAT, R_PLT = R_ARM_JUMP_SLOT, R_ABS = R_ARM_ABS32 };
#endif

static uintptr_t load_engine(const char *path, const struct engine_build **found) {
    int fd = open(path, O_RDONLY);
    assert(fd >= 0);
    Ehdr eh;
    Phdr ph[16];
    assert(pread(fd, &eh, sizeof eh, 0) == sizeof eh && eh.e_phnum <= 16);
    assert(pread(fd, ph, eh.e_phnum * sizeof *ph, (off_t)eh.e_phoff) == (ssize_t)(eh.e_phnum * sizeof *ph));
    size_t size = 0;
    for (int i = 0; i < eh.e_phnum; i++) if (ph[i].p_type == PT_LOAD && ph[i].p_vaddr + ph[i].p_memsz > size) size = ph[i].p_vaddr + ph[i].p_memsz;
    char *img = mmap(NULL, size, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(img != MAP_FAILED);
    const Dyn *dyn = NULL;
    for (int i = 0; i < eh.e_phnum; i++) {
        if (ph[i].p_type == PT_DYNAMIC) dyn = (const Dyn *)(img + ph[i].p_vaddr);
        if (ph[i].p_type != PT_LOAD) continue;
        for (size_t at = 0; at < ph[i].p_filesz;) {
            ssize_t n = pread(fd, img + ph[i].p_vaddr + at, ph[i].p_filesz - at, (off_t)(ph[i].p_offset + at));
            assert(n > 0);
            at += (size_t)n;
        }
    }
    close(fd);
    *found = NULL;
    for (size_t i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++) if (memmem(img, 8192, engine_builds[i].id, 20)) *found = &engine_builds[i];
    assert(*found && dyn);
    const Sym *sym = NULL;
    const char *str = NULL, *rel[2] = {NULL, NULL};
    size_t len[2] = {0, 0};
    for (; dyn->d_tag; dyn++) {
        const char *p = img + dyn->d_un.d_ptr;
        if (dyn->d_tag == DT_SYMTAB) sym = (const Sym *)p;
        if (dyn->d_tag == DT_STRTAB) str = p;
        if (dyn->d_tag == DT_TABLE) rel[0] = p;
        if (dyn->d_tag == DT_TABLESZ) len[0] = dyn->d_un.d_val;
        if (dyn->d_tag == DT_JMPREL) rel[1] = p;
        if (dyn->d_tag == DT_PLTRELSZ) len[1] = dyn->d_un.d_val;
    }
    assert(sym && str && rel[0]);
    for (int t = 0; t < 2; t++)
        for (const Rel *r = (const Rel *)rel[t]; r && (const char *)r < rel[t] + len[t]; r++) {
            uintptr_t *at = (uintptr_t *)(img + r->r_offset);
#if defined(__aarch64__)
            if (RTYPE(r->r_info) == R_BASE) *at = (uintptr_t)img + (uintptr_t)r->r_addend;
#else
            if (RTYPE(r->r_info) == R_BASE) *at += (uintptr_t)img;
#endif
            else if (RTYPE(r->r_info) == R_SLOT || RTYPE(r->r_info) == R_PLT) *at = (uintptr_t)dlsym(RTLD_DEFAULT, str + sym[RSYM(r->r_info)].st_name);
            else if (RTYPE(r->r_info) == R_ABS && !sym[RSYM(r->r_info)].st_shndx) { /* a function of another library in a variable: 0 where this program does not have it */
                const uintptr_t v = (uintptr_t)dlsym(RTLD_DEFAULT, str + sym[RSYM(r->r_info)].st_name);
#if defined(__aarch64__)
                *at = v ? v + (uintptr_t)r->r_addend : 0;
#else
                *at = v ? v + *at : 0;
#endif
            }
        }
    for (int i = 0; i < eh.e_phnum; i++)
        if (ph[i].p_type == PT_LOAD && (ph[i].p_flags & PF_X)) {
            uintptr_t a = (uintptr_t)img + ph[i].p_vaddr, page = (uintptr_t)getpagesize(), from = a & ~(page - 1);
            assert(!mprotect((void *)from, a + ph[i].p_filesz - from, PROT_READ | PROT_EXEC));
            __builtin___clear_cache((char *)a, (char *)a + ph[i].p_filesz);
        }
    return (uintptr_t)img;
}

#endif
