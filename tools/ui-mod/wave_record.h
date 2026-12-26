// Sandboxes only (-DSC_WAVE_RECORD, tools/shadow-twin/check_shadow_waves.py): every large waveform Engine finishes goes to /tmp/waves/NNN.wave as
// it is drawn, with the moments its job began and ended, so that two loads or two players can be compared block by block. No release has it.
//
// "WAVE1", then six 32-bit numbers (peaks known when the job began, frames a block, channels, blocks, length of the path, 0), two 64-bit ones
// (wall clock in ms: began, ended), three floats (peaks), the path, and the blocks: three heights and three colours of 16 bits.
#ifndef SC_WAVE_RECORD_H
#define SC_WAVE_RECORD_H

static long long wave_record_ms(void) {
    struct timespec t;
    clock_gettime(CLOCK_REALTIME, &t);
    return (long long)t.tv_sec * 1000 + t.tv_nsec / 1000000;
}

static void wave_record(void *job, const uchar *builder) {
    static int count;
    char path[PATH_MAX] = "?", name[64], done[64];
    const struct oa_string *file = (const void *)((uchar *)job + WF_JOB_PATH_OFF);
    if (file->ptr && file->size > 0 && file->size < PATH_MAX / 3) utf16_to_utf8(file->ptr, (int)file->size, path, sizeof path);
    const int known = builder ? builder[WF_B_PEAKS_KNOWN] : 0;
    const int64_t began = wave_record_ms();
    wf_run_orig(job);
    const int64_t when[2] = {began, wave_record_ms()};
    if (!builder) return;
    fprintf(stderr, "wave record: %s: state %d, peaks known %d\n", path, wf_i32(builder, WF_BUILDER_STATE_OFF), known);
    const uchar *blocks;
    memcpy(&blocks, builder + WF_B_BLOCKS, sizeof blocks);
    const int32_t head[6] = {known, wf_i32(builder, WF_B_FRAMES), wf_i32(builder, WF_B_CHANNELS), wf_i32(builder, WF_B_COUNT), (int32_t)strlen(path), 0};
    if (!blocks || head[3] < 1) return;
    mkdir("/tmp/waves", 0755);
    snprintf(name, sizeof name, "/tmp/waves/%03d.part", __atomic_fetch_add(&count, 1, __ATOMIC_RELAXED));
    snprintf(done, sizeof done, "%.*s.wave", (int)(strlen(name) - 5), name);
    FILE *f = fopen(name, "wb");
    if (!f) return;
    fwrite("WAVE1", 1, 5, f), fwrite(head, 1, sizeof head, f), fwrite(when, 1, sizeof when, f), fwrite(builder + WF_B_PEAKS, 1, 12, f);
    fwrite(path, 1, strlen(path), f), fwrite(blocks, WF_BLOCK_BYTES, (size_t)head[3], f);
    if (!fclose(f)) rename(name, done);
}

#endif
