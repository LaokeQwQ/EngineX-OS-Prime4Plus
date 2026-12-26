#!/usr/bin/env python3
"""clip-clock.c, the film camera's clock (clip-recorder.sh): every clock and every timed wait of a program runs at the rate in the page, and the
picture and the sound are written at that clock. Needs a C compiler; also runs the armhf build where the host can (python3 -m unittest)."""
import os
import platform
import shutil
import struct
import subprocess
import tempfile
import threading
import time
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
WAITS = r"""
#include <errno.h>
#include <poll.h>
#include <pthread.h>
#include <semaphore.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/epoll.h>
#include <sys/select.h>
#include <sys/time.h>
#include <sys/timerfd.h>
#include <time.h>
#include <unistd.h>
static volatile sig_atomic_t rang;
static void ring(int s) { (void)s; rang = 1; }
extern unsigned eglSwapBuffers(void *, void *);
extern long snd_pcm_writei(void *, const void *, unsigned long);
static double mono(void) { struct timespec t; clock_gettime(CLOCK_MONOTONIC, &t); return t.tv_sec + t.tv_nsec / 1e9; }
static struct timespec in(clockid_t c, double s) {
    struct timespec t; clock_gettime(c, &t);
    long long n = t.tv_nsec + (long long)(s * 1e9); t.tv_sec += n / 1000000000; t.tv_nsec = n % 1000000000; return t;
}
#define SAY(name, code) do { double a = mono(); int ok = (code); printf("%s %d %.4f\n", name, ok, mono() - a); fflush(stdout); } while (0)
int main(int argc, char **argv) {
    const double s = atof(argv[1]);
    struct timespec d = {(time_t)s, (long)((s - (time_t)s) * 1e9)}, at;
    if (argc > 2) { /* the camera */
        static int32_t pcm[441 * 8];
        for (int i = 0; i < 441 * 8; i++) pcm[i] = (i % 8 + 1) << 24;
        if (argc > 3) { /* 400 pictures that cost work */
            for (int i = 0; i < 400; i++) { for (clock_t end = clock() + CLOCKS_PER_SEC * 6 / 1000; clock() < end;) {} eglSwapBuffers(0, 0); }
            return 0;
        }
        for (int i = 0; i < 30; i++) { if (i == 10) usleep(50000); snd_pcm_writei((void *)1, pcm, 441); eglSwapBuffers(0, 0); }
        return 0;
    }
    pthread_mutex_t m = PTHREAD_MUTEX_INITIALIZER; pthread_cond_t c = PTHREAD_COND_INITIALIZER, cm; pthread_condattr_t ca; sem_t sem;
    pthread_condattr_init(&ca); pthread_condattr_setclock(&ca, CLOCK_MONOTONIC); pthread_cond_init(&cm, &ca); sem_init(&sem, 0, 0);
    pthread_mutex_lock(&m);
    struct pollfd none = {-1, 0, 0}; struct epoll_event ev; int ep = epoll_create1(0);
    struct timeval tv = {(time_t)s, (suseconds_t)((s - (time_t)s) * 1e6)}, tv0 = tv;
    SAY("nanosleep", nanosleep(&d, NULL) == 0);
    SAY("usleep", usleep((unsigned)(s * 1e6)) == 0);
    SAY("clock_nanosleep", (at = in(CLOCK_MONOTONIC, s), clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &at, NULL) == 0));
    SAY("poll", poll(&none, 1, (int)(s * 1000)) == 0);
    SAY("ppoll", ppoll(&none, 1, &d, NULL) == 0);
    SAY("select", select(0, NULL, NULL, NULL, &tv) == 0);
    SAY("epoll", epoll_wait(ep, &ev, 1, (int)(s * 1000)) == 0);
    SAY("cond", (at = in(CLOCK_REALTIME, s), pthread_cond_timedwait(&c, &m, &at) == ETIMEDOUT));
    SAY("cond monotonic", (at = in(CLOCK_MONOTONIC, s), pthread_cond_timedwait(&cm, &m, &at) == ETIMEDOUT));
    SAY("cond clock", (at = in(CLOCK_MONOTONIC, s), pthread_cond_clockwait(&c, &m, CLOCK_MONOTONIC, &at) == ETIMEDOUT));
    SAY("sem", (at = in(CLOCK_REALTIME, s), sem_timedwait(&sem, &at) == -1 && errno == ETIMEDOUT));
    int tf = timerfd_create(CLOCK_MONOTONIC, 0); struct itimerspec ts = {{0, 0}, d}; uint64_t turns;
    SAY("timerfd", timerfd_settime(tf, 0, &ts, NULL) == 0 && read(tf, &turns, 8) == 8);
    struct itimerval alarm = {{0, 0}, tv0}; signal(SIGALRM, ring);
    SAY("setitimer", (setitimer(ITIMER_REAL, &alarm, NULL), pause(), rang));
    SAY("poll now", poll(&none, 1, 0) == 0);
    struct timeval now; gettimeofday(&now, NULL); struct timespec rt; clock_gettime(CLOCK_REALTIME, &rt);
    printf("date %d %.4f\n", (int)llabs((long long)time(NULL) - rt.tv_sec) <= 1 && llabs((long long)now.tv_sec - rt.tv_sec) <= 1, 0.0);
    return 0;
}
"""
SCREEN = r"""
#include <string.h>
static int n;
unsigned eglSwapBuffers(void *d, void *s) { (void)d; (void)s; n++; return 1; }
unsigned eglQuerySurface(void *d, void *s, int what, int *v) { (void)d; (void)s; *v = what == 0x3057 ? 4 : 2; return 1; }
void glReadPixels(int x, int y, int w, int h, unsigned f, unsigned t, void *p) { (void)x; (void)y; (void)f; (void)t; memset(p, n, (unsigned)(w * h * 4)); }
long snd_pcm_writei(void *p, const void *d, unsigned long f) { (void)p; (void)d; return (long)f; }
"""


class ClipClock(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp(prefix="clip-clock-")
        self.addCleanup(shutil.rmtree, self.dir)

    def build(self, cc):
        d = self.dir
        for name, text in (("waits.c", WAITS), ("screen.c", SCREEN)):
            with open(d + "/" + name, "w") as f:
                f.write(text)
        subprocess.run([cc, "-O2", "-Wall", "-Wextra", "-Werror", "-shared", "-fPIC", "-o", d + "/clock.so", HERE + "/clip-clock.c", "-ldl"], check=True)
        subprocess.run([cc, "-O2", "-shared", "-fPIC", "-o", d + "/libscreen.so", d + "/screen.c"], check=True)
        subprocess.run([cc, "-O2", "-D_GNU_SOURCE", "-o", d + "/waits", d + "/waits.c", "-L" + d, "-lscreen", "-lpthread", "-Wl,-rpath," + d], check=True)

    def page(self, slow, rec=0):
        real = time.monotonic_ns()
        with open(self.dir + "/page", "wb") as f:
            f.write(struct.pack("<4I3q", 0, 100, int(100 * slow), rec, real, real, time.time_ns() - real).ljust(4096, b"\0"))

    def run_waits(self, *args):
        env = dict(os.environ, LD_PRELOAD=self.dir + "/clock.so", CLIP_CLOCK=self.dir + "/page", CLIP_VIDEO=self.dir + "/video", CLIP_AUDIO=self.dir + "/audio",
                   CLIP_LOG=self.dir + "/log", CLIP_CHANNELS="8", SBX_CLOCK_HZ="44100")
        t = time.monotonic()
        out = subprocess.run([self.dir + "/waits", *args], env=env, stdout=subprocess.PIPE, text=True, check=True).stdout
        return {" ".join(x[:-2]): (int(x[-2]), float(x[-1])) for x in (line.split() for line in out.splitlines())}, time.monotonic() - t

    def check(self, cc):
        self.build(cc)
        self.page(4)
        waits, real = self.run_waits("0.05")
        for name, (ok, shown) in waits.items():
            self.assertEqual(ok, 1, name)
            if name not in ("poll now", "date"):
                self.assertTrue(0.049 <= shown < 0.09, "%s took %.3f s of the film's time" % (name, shown))
        self.assertGreater(real, 13 * 0.05 * 4 * 0.98)  # and four times that of ours

    def test_native(self):
        self.check("gcc")

    @unittest.skipUnless(platform.machine() == "aarch64" and shutil.which("arm-linux-gnueabihf-gcc"), "needs an ARM host with the armhf compiler")
    def test_armhf(self):
        self.check("arm-linux-gnueabihf-gcc")

    def test_waits_end_with_the_new_rate(self):
        self.build("gcc")
        self.page(1000)  # 0.05 s would take 50 s

        def faster():
            time.sleep(0.5)
            with open(self.dir + "/page", "r+b") as f:
                f.seek(8)
                f.write(struct.pack("<I", 100))
        threading.Thread(target=faster).start()
        _, real = self.run_waits("0.05")
        self.assertLess(real, 6)

    def test_the_camera_finds_its_speed(self):
        """Pictures that take 6 ms of the host's time each, at a rate that gives them 3.3 ms: after the first ones the time is slow enough for all."""
        self.build("gcc")
        self.page(0.2, rec=1)
        self.run_waits("0", "film", "work")
        with open(self.dir + "/page", "rb") as f:
            _, num, den, rec = struct.unpack("<4I", f.read(16))
        self.assertEqual((num, rec), (100, 1))
        self.assertGreater(den, 35)  # 0.35: 5.8 ms and more for a sixtieth
        with open(self.dir + "/log") as f:
            late = [int(line.split()[3]) for line in f if "late refresh" in line]
        self.assertLess(len([k for k in late if k > late[0] + 200]), 5, late)

    def test_camera(self):
        """30 pictures and 0.3 s of sound: one picture for every sixtieth of a second, the pause of 50 ms filled with the last one, and the sound as it was played."""
        self.build("gcc")
        self.page(10, rec=1)
        self.run_waits("0", "film")
        def content(name):
            with open(self.dir + "/" + name, "rb") as f:
                return f.read()
        video = content("video")
        self.assertEqual(len(video) % 32, 0)
        pictures = [video[i] for i in range(0, len(video), 32)]
        self.assertEqual(sorted(set(pictures)), list(range(30)))  # none lost
        self.assertEqual(pictures, sorted(pictures))
        self.assertTrue(2 <= pictures.count(9) - 1 <= 4, pictures)  # shown until the late one came
        self.assertLess(len(pictures), 40)
        sound = struct.unpack("<%dh" % (30 * 441 * 2), content("audio"))
        self.assertEqual(set(sound[0::2]), {256})
        self.assertEqual(set(sound[1::2]), {512})
        self.assertIn(b"VIDEO late refresh", content("log"))


if __name__ == "__main__":
    unittest.main()
