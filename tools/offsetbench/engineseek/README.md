# engine-seek

Seeks the way Engine's stock read path does (`avformat_seek_file`, `AVSEEK_FLAG_ANY`, then `avcodec_flush_buffers`),
decodes 8192 samples and prints the timestamp libavformat reports. `seek_check.py` aligns each chunk against the linear
decode (exact sample match after the decoder's warm-up) to find seek-dependent timeline shifts.

Build on an ARM build host against the stock Engine FFmpeg 4.4.3 libraries and matching headers (not part of this repo;
the offset-engine work used helper H2's extracted runtime):

```sh
arm-linux-gnueabihf-gcc -I<headers> -O2 -marm -mfloat-abi=hard -mfpu=vfpv3-d16 -o engine-seek engine-seek.c \
  -L<runtime> -Wl,-rpath-link,<runtime> -l:libavformat.so.58 -l:libavcodec.so.58 -l:libavutil.so.56 -l:libswresample.so.3
```

Result on kit K1 (2026-12-06): every class lands on a frame boundary with an exact timestamp (0 samples error) except
M4As whose iTunSMPB (in a udta after the trak) disagrees with the edit list: after any seek the audio is
SMPB - elst samples (1088 in the test) off the linear timeline.
