/*
 * mudi-diag-helper: the modem's own call, as its diagnostic messages tell it.
 *
 * When the modem carries a call itself, two facts about its audio are only
 * told in debug messages of the voice services: which codec the call got,
 * and where the vocoder's 20 ms frames lie in time. The firmware library
 * libdiag.so delivers those messages; it has no headers. This helper turns
 * the two message groups on, hands every message whose id the daemon asked
 * for to stdout as a JSON line, and turns the groups off again when it
 * stops. What an id means is the daemon's business: the ids differ between
 * modem firmwares.
 *
 * usage: mudi-diag-helper watch ID...
 *        mudi-diag-helper check
 *
 *   ID   id of a message to report, hexadecimal, up to 32 of them
 *
 * Events, one JSON object per line on stdout:
 *
 *   {"v":1,"event":"library"}          the library loads and has the functions
 *   {"v":1,"event":"ready"}            the message groups are on
 *   {"v":1,"event":"message","id":"0x...","args":[N,...]}
 *   {"v":1,"event":"drained"}          the answer to a "drain" line
 *   {"v":1,"event":"error","stage":"NAME","code":N}
 *   {"v":1,"event":"exiting","code":N} the last line
 *
 * Lines on stdin: "drain" makes the modem send what it has buffered (it
 * holds messages back for seconds otherwise). The end of stdin, SIGTERM,
 * SIGINT or SIGHUP stop the helper: a daemon that dies closes the stdin of
 * its helper, so the message groups do not stay on.
 *
 * Exit status: 0 stopped on request ("check": the library can be used),
 * 1 a step failed, 2 usage.
 */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <errno.h>
#include <pthread.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <stdarg.h>
#include <unistd.h>

#define LIBRARY "libdiag.so.1"
#define MAX_IDS 32
#define MAX_FRAME 8192
#define ACK_TIMEOUT_S 5

#define SSID_GRAPH 8500 /* the graph services: silenced, they flood */
#define SSID_VOICE 17
#define VOICE_LEVELS 6
#define LOG_ITEMS 0x88b /* size of the audio log group, all turned off */

#define MODE_USB 1 /* the mode the router runs in */
#define MODE_CALLBACK 6

typedef int (*diag_cb)(unsigned char *, int, void *);

static int (*lsm_init)(void *);
static int (*lsm_deinit)(void);
static void (*register_callback)(diag_cb, void *);
static int (*switch_logging)(int, void *);
static int (*send_data)(int, unsigned char *, int);
static int (*drain_now)(unsigned char);

static uint32_t ids[MAX_IDS];
static int nids;

static pthread_mutex_t out_lock = PTHREAD_MUTEX_INITIALIZER;
static pthread_mutex_t ack_lock = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t ack_cond; /* on CLOCK_MONOTONIC, set up in main */
static unsigned char ack_want[600];
static int ack_len, ack_got;

static volatile sig_atomic_t stop_signal;
static FILE *out; /* the events; stdout itself goes to stderr, the libraries print there */

static void emit(const char *fmt, ...) __attribute__((format(printf, 1, 2)));
static void emit(const char *fmt, ...)
{
	va_list ap;
	pthread_mutex_lock(&out_lock);
	fputs("{\"v\":1,", out);
	va_start(ap, fmt);
	vfprintf(out, fmt, ap);
	va_end(ap);
	fputs("}\n", out);
	fflush(out);
	pthread_mutex_unlock(&out_lock);
}

static void fail(const char *stage, int code)
{
	emit("\"event\":\"error\",\"stage\":\"%s\",\"code\":%d", stage, code);
}

static uint16_t crc16(const unsigned char *p, int n)
{
	uint16_t v = 0xffff;
	while (n--) {
		v ^= *p++;
		for (int i = 0; i < 8; i++)
			v = (v >> 1) ^ ((v & 1) ? 0x8408 : 0);
	}
	return v ^ 0xffff;
}

static uint32_t le32(const unsigned char *p)
{
	return p[0] | p[1] << 8 | p[2] << 16 | (uint32_t)p[3] << 24;
}

/* One whole packet from the modem, checksum already taken off. */
static void packet(const unsigned char *p, int n)
{
	pthread_mutex_lock(&ack_lock);
	if (ack_len && !ack_got && n >= ack_len && !memcmp(p, ack_want, ack_len)) {
		ack_got = 1;
		pthread_cond_broadcast(&ack_cond);
	}
	pthread_mutex_unlock(&ack_lock);

	/* A debug message in the compact form: argument width and count in
	 * byte 2, the message id at 12, the arguments from 18. */
	if (n < 18 || p[0] != 0x99)
		return;
	int width = p[2] >> 4, count = p[2] & 15;
	if (width < 1 || width > 8 || 18 + width * count > n)
		return;
	uint32_t id = le32(p + 12);
	int known = 0;
	for (int i = 0; i < nids; i++)
		known |= ids[i] == id;
	if (!known)
		return;
	char args[16 * 24], *a = args;
	*a = 0;
	for (int i = 0; i < count; i++) {
		uint64_t v = 0;
		for (int b = width - 1; b >= 0; b--)
			v = v << 8 | p[18 + i * width + b];
		a += sprintf(a, "%s%llu", i ? "," : "", (unsigned long long)v);
	}
	emit("\"event\":\"message\",\"id\":\"0x%x\",\"args\":[%s]", id, args);
}

/* The library hands over a byte stream: packets end with 0x7e, 0x7d escapes
 * the next byte, the last two bytes are a checksum. */
static int on_data(unsigned char *data, int len, void *ctx)
{
	static unsigned char frame[MAX_FRAME];
	static int n, escape, overflow;
	(void)ctx;
	for (int i = 0; i < len; i++) {
		unsigned char c = data[i];
		if (c == 0x7e) {
			if (!overflow && !escape && n >= 3 &&
			    crc16(frame, n - 2) == (frame[n - 2] | frame[n - 1] << 8))
				packet(frame, n - 2);
			n = escape = overflow = 0;
			continue;
		}
		if (c == 0x7d && !escape) {
			escape = 1;
			continue;
		}
		if (escape) {
			c ^= 0x20;
			escape = 0;
		}
		if (n < MAX_FRAME)
			frame[n++] = c;
		else
			overflow = 1;
	}
	return 0;
}

/* Send a request and wait for the packet that starts with want. */
static int request(unsigned char *req, int len, const unsigned char *want, int want_len)
{
	struct timespec until;
	int ok;
	pthread_mutex_lock(&ack_lock);
	memcpy(ack_want, want, want_len);
	ack_len = want_len;
	ack_got = 0;
	pthread_mutex_unlock(&ack_lock);
	if (send_data(0, req, len) < 0)
		return -1;
	clock_gettime(CLOCK_MONOTONIC, &until); /* a step of the wall clock (NTP) is no timeout */
	until.tv_sec += ACK_TIMEOUT_S;
	pthread_mutex_lock(&ack_lock);
	while (!ack_got && !pthread_cond_timedwait(&ack_cond, &ack_lock, &until))
		;
	ok = ack_got;
	ack_len = 0;
	pthread_mutex_unlock(&ack_lock);
	return ok ? 0 : -1;
}

static void put16(unsigned char *p, unsigned v) { p[0] = v; p[1] = v >> 8; }
static void put32(unsigned char *p, uint32_t v) { put16(p, v); put16(p + 2, v >> 16); }

/* Levels of one message group; the modem answers with the same header, a
 * status byte of 1 and the levels. */
static int group(unsigned ssid, uint32_t levels)
{
	unsigned char req[12] = {0x7d, 4}, want[12];
	put16(req + 2, ssid);
	put16(req + 4, ssid);
	put32(req + 8, levels);
	memcpy(want, req, 6);
	want[6] = 1;
	want[7] = 0;
	put32(want + 8, levels);
	return request(req, sizeof req, want, sizeof want);
}

static int all_groups_off(void)
{
	unsigned char req[8] = {0x7d, 5};
	return send_data(0, req, sizeof req) < 0 ? -1 : 0;
}

static int logs_off(void)
{
	static unsigned char req[16 + (LOG_ITEMS + 7) / 8];
	unsigned char want[20];
	memset(req, 0, sizeof req);
	put32(req, 0x73);
	put32(req + 4, 3);
	put32(req + 8, 1);
	put32(req + 12, LOG_ITEMS);
	put32(want, 0x73);
	put32(want + 4, 3);
	put32(want + 8, 0);
	put32(want + 12, 1);
	put32(want + 16, LOG_ITEMS);
	return request(req, sizeof req, want, sizeof want);
}

static int load(void)
{
	void *lib = dlopen(LIBRARY, RTLD_NOW | RTLD_GLOBAL);
	if (!lib) {
		fail("library_load", 0);
		return -1;
	}
	lsm_init = dlsym(lib, "Diag_LSM_Init");
	lsm_deinit = dlsym(lib, "Diag_LSM_DeInit");
	register_callback = dlsym(lib, "diag_register_callback");
	switch_logging = dlsym(lib, "diag_switch_logging");
	send_data = dlsym(lib, "diag_callback_send_data");
	drain_now = dlsym(lib, "diag_peripheral_buffering_drain_immediate");
	if (!lsm_init || !lsm_deinit || !register_callback || !switch_logging || !send_data || !drain_now) {
		fail("library_symbol", 0);
		return -1;
	}
	int *console = dlsym(lib, "diag_disable_console");
	if (console)
		*console = 1;
	emit("\"event\":\"library\"");
	return 0;
}

static void on_signal(int sig) { stop_signal = sig; }

static void *stdin_loop(void *arg)
{
	char line[64];
	(void)arg;
	while (fgets(line, sizeof line, stdin)) {
		if (!strncmp(line, "drain", 5)) {
			if (drain_now(0) == 1)
				emit("\"event\":\"drained\"");
			else
				fail("drain", 0);
		}
	}
	if (!stop_signal)
		stop_signal = -1; /* the end of stdin */
	return NULL;
}

int main(int argc, char **argv)
{
	int code = 1, on = 0;
	out = stdout;
	if (argc == 2 && !strcmp(argv[1], "check"))
		return load() ? 1 : 0;
	if (argc < 3 || strcmp(argv[1], "watch") || argc - 2 > MAX_IDS) {
		fprintf(stderr, "usage: mudi-diag-helper watch ID... | check\n");
		return 2;
	}
	for (int i = 2; i < argc; i++) {
		char *end;
		errno = 0;
		unsigned long v = strtoul(argv[i], &end, 16);
		if (errno || *end || !*argv[i] || v > 0xffffffffUL) {
			fprintf(stderr, "mudi-diag-helper: bad message id %s\n", argv[i]);
			return 2;
		}
		ids[nids++] = v;
	}
	pthread_condattr_t ca;
	if (pthread_condattr_init(&ca) || pthread_condattr_setclock(&ca, CLOCK_MONOTONIC) ||
	    pthread_cond_init(&ack_cond, &ca))
		return 1;
	pthread_condattr_destroy(&ca);
	/* The libraries print to stdout; the events need a stream of their own. */
	int events = dup(STDOUT_FILENO);
	if (events < 0 || dup2(STDERR_FILENO, STDOUT_FILENO) < 0 || !(out = fdopen(events, "w")))
		return 1;

	struct sigaction sa = {.sa_handler = on_signal};
	sigaction(SIGTERM, &sa, NULL);
	sigaction(SIGINT, &sa, NULL);
	sigaction(SIGHUP, &sa, NULL);
	signal(SIGPIPE, SIG_IGN);

	if (load())
		goto out;
	if (!lsm_init(NULL)) {
		fail("Diag_LSM_Init", 0);
		goto out;
	}
	register_callback(on_data, NULL);
	switch_logging(MODE_CALLBACK, NULL);
	on = 1;
	unsigned char events_off[2] = {0x60, 0};
	if (all_groups_off() || send_data(0, events_off, 2) < 0) {
		fail("quiet", 0);
		goto out;
	}
	if (group(SSID_GRAPH, 0) || logs_off() || group(SSID_VOICE, VOICE_LEVELS)) {
		fail("groups", 0);
		goto out;
	}
	emit("\"event\":\"ready\"");

	pthread_t reader;
	if (pthread_create(&reader, NULL, stdin_loop, NULL)) {
		fail("setup", errno);
		goto out;
	}
	while (!stop_signal)
		usleep(50000);
	code = 0;
out:
	if (on) {
		unsigned char logs_reset[8] = {0x73};
		if (group(SSID_VOICE, 0) || group(SSID_GRAPH, 0)) {
			fail("groups_off", 0);
			code = 1;
		}
		send_data(0, logs_reset, sizeof logs_reset);
		all_groups_off();
		switch_logging(MODE_USB, NULL);
		lsm_deinit();
	}
	emit("\"event\":\"exiting\",\"code\":%d", code);
	/* Not exit(): the stdin thread may sit in fgets holding the lock of
	 * stdin, and exit() flushes stdin too, so a stop by a signal would hang
	 * until stdin closes. The events are flushed already (emit). */
	_exit(code);
}
