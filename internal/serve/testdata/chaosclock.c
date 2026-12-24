#define _GNU_SOURCE
#include <fcntl.h>
#include <stdint.h>
#include <sys/mman.h>
#include <sys/syscall.h>
#include <sys/time.h>
#include <time.h>
#include <unistd.h>

static volatile int64_t *shared;

static int64_t real_ns(void) {
  struct timespec t;
  syscall(SYS_clock_gettime, CLOCK_REALTIME, &t);
  return (int64_t)t.tv_sec * 1000000000 + t.tv_nsec;
}

static int64_t shown_ns(void) {
  if (!shared) {
    int file = open("/chaos/clock", O_RDONLY);
    if (file < 0) return real_ns();
    void *found = mmap(0, 4096, PROT_READ, MAP_SHARED, file, 0);
    close(file);
    if (found == MAP_FAILED) return real_ns();
    shared = found;
  }
  for (;;) {
    int64_t version = __atomic_load_n(&shared[0], __ATOMIC_SEQ_CST);
    int64_t real0 = __atomic_load_n(&shared[1], __ATOMIC_SEQ_CST);
    int64_t mono0 = __atomic_load_n(&shared[2], __ATOMIC_SEQ_CST);
    int64_t base = __atomic_load_n(&shared[3], __ATOMIC_SEQ_CST);
    int64_t speed = __atomic_load_n(&shared[4], __ATOMIC_SEQ_CST);
    if (version % 2 || version != __atomic_load_n(&shared[0], __ATOMIC_SEQ_CST)) continue;
    return base + mono0 + (real_ns() - real0) * speed;
  }
}

int clock_gettime(clockid_t id, struct timespec *t) {
  if (id != CLOCK_REALTIME && id != CLOCK_REALTIME_COARSE) return syscall(SYS_clock_gettime, id, t);
  int64_t now = shown_ns();
  t->tv_sec = now / 1000000000;
  t->tv_nsec = now % 1000000000;
  return 0;
}

int gettimeofday(struct timeval *restrict t, void *restrict zone) {
  int64_t now = shown_ns();
  t->tv_sec = now / 1000000000;
  t->tv_usec = now % 1000000000 / 1000;
  return 0;
}

time_t time(time_t *out) {
  time_t now = shown_ns() / 1000000000;
  if (out) *out = now;
  return now;
}
