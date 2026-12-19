#!/bin/sh
# Compile on the build host with LLVM 19, lld and a WASI libc sysroot.
set -eu
cd "$(dirname "$0")"
mkdir -p ../../pkg/webui/audio
clang --target=wasm32-wasi --sysroot="${SYSROOT:-/usr}" -std=c11 -Wall -Wextra -Werror -O3 -mexec-model=reactor \
    -Wl,--strip-all,--max-memory=134217728,--export=begin,--export=feed,--export=prepare,--export=render,--export=buffer \
    preview.c ../src-lab/src_lab.c -lm -o ../../pkg/webui/audio/preview.wasm
