#!/bin/sh

# The unpacked SYSTEM ONE image can omit the mountpoint that the bootstrap
# harness bind-mounts for userdata. Keep the preparation idempotent so a
# private rootfs copy is safe to reuse.
sclive_prepare_rootfs_mounts() {
    rootfs=$1
    mkdir -p "$rootfs/data"
}
