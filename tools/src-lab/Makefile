# src-lab (#464). Build output goes to $(OUT), never into the tree.
#
#   make test          native tests, block budget enforced
#   make asan          tests under ASan + UBSan
#   make test-armhf    armhf NEON build under qemu-arm (no timing); on the
#                      aarch64 build host run the armhf binary natively instead
#   make test-arm64    aarch64 NEON build under qemu-aarch64 (no timing)
#   make bench         CPU / memory CSV for this machine
#   make report        measurements, plots and report/REPORT.md (needs numpy, matplotlib)

OUT     ?= /tmp/src-lab-build
CC      ?= gcc
CFLAGS  ?= -std=c11 -O2 -Wall -Wextra -Werror
WRAP     = -Wl,--wrap=malloc,--wrap=calloc,--wrap=realloc,--wrap=free,--wrap=posix_memalign
ARMHF_CC ?= arm-linux-gnueabihf-gcc
ARM64_CC ?= aarch64-linux-gnu-gcc
ARMHF_FLAGS = -march=armv7-a -mfpu=neon -mfloat-abi=hard
HERE    := $(dir $(abspath $(lastword $(MAKEFILE_LIST))))
SRC      = $(HERE)src_lab.c
HDR      = $(HERE)src_lab.h $(HERE)src_lab_rt.h
SECONDS ?= 10
BENCH_HOST ?= $(shell uname -m) host, $(CC) -O2

.PHONY: all test asan test-armhf test-arm64 bench report clean
all: $(OUT)/src_cli $(OUT)/src_bench $(OUT)/test_src_lab

$(OUT):
	mkdir -p $(OUT)

$(OUT)/src_cli: $(HERE)src_cli.c $(SRC) $(HDR) | $(OUT)
	$(CC) $(CFLAGS) -o $@ $(HERE)src_cli.c $(SRC) -lm

$(OUT)/src_bench: $(HERE)src_bench.c $(SRC) $(HDR) | $(OUT)
	$(CC) $(CFLAGS) -o $@ $(HERE)src_bench.c $(SRC) -lm

$(OUT)/test_src_lab: $(HERE)test_src_lab.c $(SRC) $(HDR) | $(OUT)
	$(CC) $(CFLAGS) $(WRAP) -o $@ $(HERE)test_src_lab.c $(SRC) -lm

$(OUT)/test_src_lab_asan: $(HERE)test_src_lab.c $(SRC) $(HDR) | $(OUT)
	$(CC) -std=c11 -O1 -g -Wall -Wextra -Werror -fsanitize=address,undefined \
	  -fno-sanitize-recover=all $(WRAP) -o $@ $(HERE)test_src_lab.c $(SRC) -lm

$(OUT)/test_src_lab_armhf: $(HERE)test_src_lab.c $(SRC) $(HDR) | $(OUT)
	$(ARMHF_CC) $(CFLAGS) $(ARMHF_FLAGS) -static $(WRAP) -o $@ $(HERE)test_src_lab.c $(SRC) -lm

$(OUT)/test_src_lab_arm64: $(HERE)test_src_lab.c $(SRC) $(HDR) | $(OUT)
	$(ARM64_CC) $(CFLAGS) -static $(WRAP) -o $@ $(HERE)test_src_lab.c $(SRC) -lm

$(OUT)/src_bench_armhf: $(HERE)src_bench.c $(SRC) $(HDR) | $(OUT)
	$(ARMHF_CC) $(CFLAGS) $(ARMHF_FLAGS) -static -o $@ $(HERE)src_bench.c $(SRC) -lm

test: $(OUT)/test_src_lab
	$(OUT)/test_src_lab

# ASan slows the loop ~5x; the block budget is enforced only in `make test`.
asan: $(OUT)/test_src_lab_asan
	$(OUT)/test_src_lab_asan --no-timing

test-armhf: $(OUT)/test_src_lab_armhf
	qemu-arm $(OUT)/test_src_lab_armhf --no-timing

test-arm64: $(OUT)/test_src_lab_arm64
	qemu-aarch64 $(OUT)/test_src_lab_arm64 --no-timing

bench: $(OUT)/src_bench
	$(OUT)/src_bench $(SECONDS)

report: $(OUT)/src_cli $(OUT)/src_bench
	$(OUT)/src_bench $(SECONDS) > $(OUT)/bench.csv
	python3 -I $(HERE)measure.py --cli $(OUT)/src_cli --bench $(OUT)/bench.csv \
	  --bench-host "$(BENCH_HOST)" --out $(HERE)report

clean:
	rm -rf $(OUT)
