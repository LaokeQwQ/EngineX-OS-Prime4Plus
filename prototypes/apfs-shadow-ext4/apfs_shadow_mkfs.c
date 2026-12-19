/* apfs_shadow_mkfs: craft a file in an ext4 image whose data blocks point at EXTERNAL device blocks
 * (the APFS stick region of a dm-linear concat), using libext2fs so fragmented files get a real
 * ext4 extent tree instead of the <=4 inline extents a debugfs hack is limited to.
 *
 * Build:  cc -O2 -o apfs_shadow_mkfs apfs_shadow_mkfs.c -lext2fs -lcom_err
 * Usage:  apfs_shadow_mkfs <ext4.img> <filename> <size_bytes> <meta_blocks> <data_end_block>  (mappings on stdin: "<lblk> <dblk> <len>")
 *   lblk = logical block in the file, dblk = device block in the assembled dm-linear device, len = run length.
 *   meta_blocks = size of the front metadata region in fs blocks; every block >= meta_blocks lives on the
 *   external (APFS) device, so it is marked in-use first — otherwise libext2fs could allocate an extent-tree
 *   node there, which the kernel would then read from the APFS image (I/O error).
 * The ext4 image must already be mke2fs'd to the full assembled-device size.
 */
#include <ext2fs/ext2fs.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static void die(const char *what, errcode_t e) {
    fprintf(stderr, "apfs_shadow_mkfs: %s: %s\n", what, e ? error_message(e) : "failed");
    exit(1);
}

int main(int argc, char **argv) {
    if (argc != 6) { fprintf(stderr, "usage: %s <ext4.img> <name> <size_bytes> <meta_blocks> <data_end_block>\n", argv[0]); return 2; }
    const char *img = argv[1], *name = argv[2];
    unsigned long long size = strtoull(argv[3], NULL, 10);
    blk64_t meta_blocks = strtoull(argv[4], NULL, 10);
    blk64_t data_end = strtoull(argv[5], NULL, 10); /* first block after the external (APFS) region */

    ext2_filsys fs;
    errcode_t e = ext2fs_open(img, EXT2_FLAG_RW, 0, 0, unix_io_manager, &fs);
    if (e) die("open", e);
    e = ext2fs_read_bitmaps(fs);
    if (e) die("read_bitmaps", e);

    /* reserve the external (APFS) region so extent-tree nodes are only ever allocated in the front
       metadata region, which physically lives in meta.img and is mapped from it by dm-linear */
    for (blk64_t b = meta_blocks; b < ext2fs_blocks_count(fs->super); b++)
        ext2fs_mark_block_bitmap2(fs->block_map, b);
    ext2fs_mark_bb_dirty(fs);

    ext2_ino_t ino;
    e = ext2fs_new_inode(fs, EXT2_ROOT_INO, 0100644, 0, &ino);
    if (e) die("new_inode", e);

    struct ext2_inode inode;
    memset(&inode, 0, sizeof(inode));
    inode.i_mode = LINUX_S_IFREG | 0644;
    inode.i_links_count = 1;
    inode.i_flags |= EXT4_EXTENTS_FL;           /* extent-mapped */
    e = ext2fs_write_new_inode(fs, ino, &inode);
    if (e) die("write_new_inode", e);

    ext2_extent_handle_t h;
    e = ext2fs_extent_open2(fs, ino, &inode, &h);
    if (e) die("extent_open2", e);

    /* feed mappings; the library coalesces contiguous blocks into runs and spills to an extent tree */
    unsigned long long lblk, dblk, len, mapped = 0;
    unsigned long long file_blocks = (size + fs->blocksize - 1) / fs->blocksize;
    if (data_end > ext2fs_blocks_count(fs->super) || meta_blocks > data_end) {
        /* the kernel rejects an extent past the end of the file system ("invalid extent entries") */
        fprintf(stderr, "apfs_shadow_mkfs: external region %llu..%llu does not fit the file system (%llu blocks)\n",
                (unsigned long long)meta_blocks, (unsigned long long)data_end,
                (unsigned long long)ext2fs_blocks_count(fs->super));
        return 1;
    }
    while (scanf("%llu %llu %llu", &lblk, &dblk, &len) == 3) {
        if (!len || len > file_blocks || lblk > file_blocks - len ||
            dblk < meta_blocks || len > data_end || dblk > data_end - len) {
            fprintf(stderr, "apfs_shadow_mkfs: mapping %llu %llu %llu out of bounds\n", lblk, dblk, len);
            return 1;
        }
        for (unsigned long long i = 0; i < len; i++) {
            e = ext2fs_extent_set_bmap(h, lblk + i, (blk64_t)(dblk + i), 0);
            if (e) die("extent_set_bmap", e);
            mapped++;
        }
    }
    ext2fs_extent_free(h);

    /* set_bmap rewrote i_block/i_blocks on disk; reload, then stamp size and link it in */
    e = ext2fs_read_inode(fs, ino, &inode);
    if (e) die("read_inode", e);
    inode.i_mode = LINUX_S_IFREG | 0644;
    inode.i_links_count = 1;
    e = ext2fs_inode_size_set(fs, &inode, size);
    if (e) die("inode_size_set", e);
    e = ext2fs_write_inode(fs, ino, &inode);
    if (e) die("write_inode", e);

    e = ext2fs_link(fs, EXT2_ROOT_INO, name, ino, EXT2_FT_REG_FILE);
    if (e == EXT2_ET_DIR_NO_SPACE) {
        if ((e = ext2fs_expand_dir(fs, EXT2_ROOT_INO)) == 0)
            e = ext2fs_link(fs, EXT2_ROOT_INO, name, ino, EXT2_FT_REG_FILE);
    }
    if (e) die("link", e);
    ext2fs_inode_alloc_stats2(fs, ino, +1, 0);

    e = ext2fs_close(fs);
    if (e) die("close", e);
    fprintf(stderr, "apfs_shadow_mkfs: %s -> inode %u, %llu blocks mapped\n", name, ino, mapped);
    return 0;
}
