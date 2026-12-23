#include "frame_ring.h"

#include <errno.h>
#include <inttypes.h>
#include <limits.h>
#include <pthread.h>
#include <rfb/rfbclient.h>
#include <stdarg.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

#define DKM_HELPER_VERSION "0.2.0"
#define DKM_HELPER_PROTOCOL 1
#define DKM_INPUT_LINE_MAX 4096
#define DKM_SECRET_MAX 1024
#define DKM_CONNECT_WAIT_SECONDS 15
#define DKM_INPUT_QUEUE_MAX 64
#define DKM_INPUT_WAIT_SECONDS 2

typedef struct {
    const char *ring_dir;
    uint32_t width;
    uint32_t height;
    uint32_t slots;
    bool show_version;
    bool self_test;
} dkm_options;

typedef struct {
    char host[64];
    uint16_t port;
} dkm_connect_request;

typedef enum {
    DKM_CONN_IDLE = 0,
    DKM_CONN_CONNECTING,
    DKM_CONN_CONNECTED,
    DKM_CONN_FAILED,
} dkm_conn_state;

typedef struct {
    long id;
    int kind; /* 1 = key, 2 = pointer */
    uint32_t keysym;
    bool down;
    int x;
    int y;
    int button_mask;
} dkm_input_item;

static dkm_frame_ring g_ring = {.fd = -1};

/* VNC 密码只通过启动时 fd 3（2 字节大端长度 + 原始字节）传入，
 * 不进入 argv/env/文件/日志/控制 JSON；连接结束后在 cleanup_all 中清零。 */
static char g_secret[DKM_SECRET_MAX + 1];
static size_t g_secret_len = 0;
static bool g_secret_loaded = false;

/* 连接生命周期与输入队列。连接线程拥有 rfbClient / frameBuffer；
 * 主线程只通过 g_conn_mu 读取状态、入队输入并等待结果。 */
static pthread_mutex_t g_conn_mu = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t g_conn_cond = PTHREAD_COND_INITIALIZER;
static dkm_conn_state g_conn_state = DKM_CONN_IDLE;
static bool g_conn_used = false;
static bool g_conn_stop = false;
static bool g_conn_thread_started = false;
static bool g_conn_thread_joined = false;
static pthread_t g_conn_thread;
static char g_conn_error_code[64];
static char g_conn_error_message[512];
static uint32_t g_conn_width = 0;
static uint32_t g_conn_height = 0;
static char g_conn_security[32];
static char g_conn_server_name[256];

static dkm_input_item g_input_queue[DKM_INPUT_QUEUE_MAX];
static size_t g_input_head = 0;
static size_t g_input_tail = 0;
static size_t g_input_count = 0;
static bool g_input_waiting = false;
static long g_input_wait_id = 0;
static bool g_input_processed = false;
static bool g_input_ok = false;
static char g_input_error[128];

/* 帧发布与输入转发仅连接线程访问（ring 锁用于防御未来并发）。 */
static pthread_mutex_t g_ring_mu = PTHREAD_MUTEX_INITIALIZER;
static bool g_dirty_valid = false;
static uint32_t g_dirty_x = 0;
static uint32_t g_dirty_y = 0;
static uint32_t g_dirty_w = 0;
static uint32_t g_dirty_h = 0;
static uint64_t g_frame_sequence = 0;
static bool g_first_frame = true;
static bool g_password_missing = false;

/* LibVNCClient 日志只保留最后一条，用于连接失败诊断（绝不包含密码）。 */
static pthread_mutex_t g_log_mu = PTHREAD_MUTEX_INITIALIZER;
static char g_last_log[256];

static void set_error(char *err, size_t err_size, const char *fmt, ...) {
    if (err == NULL || err_size == 0) {
        return;
    }
    va_list args;
    va_start(args, fmt);
    (void)vsnprintf(err, err_size, fmt, args);
    va_end(args);
}

static void json_print_string(FILE *out, const char *value) {
    fputc('"', out);
    for (const unsigned char *p = (const unsigned char *)(value != NULL ? value : ""); *p != '\0';
         p++) {
        switch (*p) {
            case '"':
                fputs("\\\"", out);
                break;
            case '\\':
                fputs("\\\\", out);
                break;
            case '\b':
                fputs("\\b", out);
                break;
            case '\f':
                fputs("\\f", out);
                break;
            case '\n':
                fputs("\\n", out);
                break;
            case '\r':
                fputs("\\r", out);
                break;
            case '\t':
                fputs("\\t", out);
                break;
            default:
                if (*p < 0x20) {
                    fprintf(out, "\\u%04x", (unsigned int)*p);
                } else {
                    fputc((int)*p, out);
                }
                break;
        }
    }
    fputc('"', out);
}

static const char *libvnc_version_string(void) {
    return LIBVNCSERVER_VERSION;
}

static void add_seconds(struct timespec *deadline, long seconds) {
    (void)clock_gettime(CLOCK_REALTIME, deadline);
    deadline->tv_sec += seconds;
}

static void vnc_log(const char *format, ...) {
    if (format == NULL) {
        return;
    }
    char buf[512];
    va_list args;
    va_start(args, format);
    (void)vsnprintf(buf, sizeof(buf), format, args);
    va_end(args);
    size_t len = strlen(buf);
    while (len > 0 && (buf[len - 1] == '\n' || buf[len - 1] == '\r')) {
        buf[--len] = '\0';
    }
    pthread_mutex_lock(&g_log_mu);
    (void)snprintf(g_last_log, sizeof(g_last_log), "%s", buf);
    pthread_mutex_unlock(&g_log_mu);
}

static void clear_last_log(void) {
    pthread_mutex_lock(&g_log_mu);
    g_last_log[0] = '\0';
    pthread_mutex_unlock(&g_log_mu);
}

static void format_error_with_log(char *out, size_t out_size, const char *fallback) {
    char log_copy[sizeof(g_last_log)];
    pthread_mutex_lock(&g_log_mu);
    (void)snprintf(log_copy, sizeof(log_copy), "%s", g_last_log);
    pthread_mutex_unlock(&g_log_mu);
    if (log_copy[0] != '\0') {
        (void)snprintf(out, out_size, "%s (%s)", fallback, log_copy);
    } else {
        (void)snprintf(out, out_size, "%s", fallback);
    }
}

static int read_secret_from_fd3(void) {
    unsigned char header[2];
    ssize_t n = 0;
    do {
        n = read(3, header, sizeof(header));
    } while (n < 0 && errno == EINTR);
    if (n < 0 && errno == EBADF) {
        /* 手工调试（未传递 fd 3）时按空密码处理；Go 内核总是显式传 secret 管道。 */
        g_secret[0] = '\0';
        g_secret_len = 0;
        g_secret_loaded = true;
        return 0;
    }
    if (n == 0) {
        g_secret[0] = '\0';
        g_secret_len = 0;
        g_secret_loaded = true;
        return 0;
    }
    if (n != (ssize_t)sizeof(header)) {
        return -1;
    }
    size_t len = ((size_t)header[0] << 8) | (size_t)header[1];
    if (len > DKM_SECRET_MAX) {
        return -1;
    }
    size_t got = 0;
    while (got < len) {
        ssize_t r = read(3, g_secret + got, len - got);
        if (r < 0) {
            if (errno == EINTR) {
                continue;
            }
            return -1;
        }
        if (r == 0) {
            return -1;
        }
        got += (size_t)r;
    }
    if (memchr(g_secret, '\0', len) != NULL) {
        return -1;
    }
    g_secret[len] = '\0';
    g_secret_len = len;
    g_secret_loaded = true;
    return 0;
}

static void clear_secret(void) {
    memset(g_secret, 0, sizeof(g_secret));
    g_secret_len = 0;
    g_secret_loaded = false;
}

static void send_startup_error(const char *code, const char *message) {
    fputs("{\"type\":\"error\",\"protocol\":", stdout);
    fprintf(stdout, "%d", DKM_HELPER_PROTOCOL);
    fputs(",\"ok\":false,\"code\":", stdout);
    json_print_string(stdout, code);
    fputs(",\"error\":", stdout);
    json_print_string(stdout, message);
    fputs("}\n", stdout);
    fflush(stdout);
    fprintf(stderr, "DockmoorVNCHelper: %s: %s\n", code, message);
}

static void send_reply(const char *type, long id, bool ok, const char *protocol_field) {
    fputs("{\"type\":", stdout);
    json_print_string(stdout, type);
    fprintf(stdout, ",\"id\":%ld,\"ok\":%s", id, ok ? "true" : "false");
    if (protocol_field != NULL) {
        fputs(",\"protocol\":", stdout);
        fputs(protocol_field, stdout);
    }
    fputs("}\n", stdout);
    fflush(stdout);
}

static void send_command_error(long id, const char *code, const char *message) {
    fputs("{\"type\":\"error\",\"id\":", stdout);
    fprintf(stdout, "%ld", id);
    fputs(",\"ok\":false,\"code\":", stdout);
    json_print_string(stdout, code);
    fputs(",\"error\":", stdout);
    json_print_string(stdout, message);
    fputs("}\n", stdout);
    fflush(stdout);
}

static void send_connected_reply(long id, uint32_t width, uint32_t height, const char *security,
                                 const char *server_name) {
    fputs("{\"type\":\"connected\",\"id\":", stdout);
    fprintf(stdout, "%ld", id);
    fputs(",\"ok\":true,\"width\":", stdout);
    fprintf(stdout, "%" PRIu32 ",\"height\":%" PRIu32, width, height);
    fputs(",\"security\":", stdout);
    json_print_string(stdout, security);
    fputs(",\"serverName\":", stdout);
    json_print_string(stdout, server_name);
    fputs("}\n", stdout);
    fflush(stdout);
}

static void send_hello(const dkm_frame_ring *ring) {
    const dkm_ring_header *header = ring->header;
    fputs("{\"type\":\"hello\",\"protocol\":", stdout);
    fprintf(stdout, "%d", DKM_HELPER_PROTOCOL);
    fputs(",\"helperVersion\":", stdout);
    json_print_string(stdout, DKM_HELPER_VERSION);
    fputs(",\"libvncVersion\":", stdout);
    json_print_string(stdout, libvnc_version_string());
    fprintf(stdout, ",\"pid\":%ld,\"ring\":{\"path\":", (long)getpid());
    json_print_string(stdout, ring->path);
    fprintf(stdout,
            ",\"version\":%" PRIu32 ",\"slots\":%" PRIu32 ",\"width\":%" PRIu32
            ",\"height\":%" PRIu32 ",\"stride\":%" PRIu32
            ",\"format\":\"bgra8888\",\"slotBytes\":%" PRIu64 ",\"totalBytes\":%" PRIu64 "}}\n",
            header->version, header->slot_count, header->width, header->height, header->stride,
            header->slot_bytes, header->total_bytes);
    fflush(stdout);
}

static bool json_get_string(const char *json, const char *key, char *out, size_t out_size) {
    if (out_size == 0) {
        return false;
    }
    char needle[96];
    int n = snprintf(needle, sizeof(needle), "\"%s\"", key);
    if (n < 0 || (size_t)n >= sizeof(needle)) {
        return false;
    }
    const char *p = strstr(json, needle);
    if (p == NULL) {
        return false;
    }
    p += (size_t)n;
    while (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n') {
        p++;
    }
    if (*p != ':') {
        return false;
    }
    p++;
    while (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n') {
        p++;
    }
    if (*p != '"') {
        return false;
    }
    p++;
    size_t i = 0;
    while (*p != '\0' && *p != '"') {
        if (*p == '\\') {
            p++;
            if (*p == '\0') {
                return false;
            }
            /* 控制协议只包含 ASCII 命令/简单字段；不接受转义后的复杂内容。 */
            if (*p == 'n' || *p == 'r' || *p == 't' || *p == 'b' || *p == 'f' || *p == 'u') {
                return false;
            }
        }
        if (i + 1 >= out_size) {
            return false;
        }
        out[i++] = *p++;
    }
    if (*p != '"') {
        return false;
    }
    out[i] = '\0';
    return true;
}

static bool json_get_int(const char *json, const char *key, long *out) {
    char needle[96];
    int n = snprintf(needle, sizeof(needle), "\"%s\"", key);
    if (n < 0 || (size_t)n >= sizeof(needle)) {
        return false;
    }
    const char *p = strstr(json, needle);
    if (p == NULL) {
        return false;
    }
    p += (size_t)n;
    while (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n') {
        p++;
    }
    if (*p != ':') {
        return false;
    }
    p++;
    while (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n') {
        p++;
    }
    if (*p != '-' && (*p < '0' || *p > '9')) {
        return false;
    }
    errno = 0;
    char *end = NULL;
    long value = strtol(p, &end, 10);
    if (errno != 0 || end == p) {
        return false;
    }
    if (*end != '\0' && *end != ',' && *end != '}' && *end != ' ' && *end != '\t' &&
        *end != '\r' && *end != '\n') {
        return false;
    }
    *out = value;
    return true;
}

static bool json_get_bool(const char *json, const char *key, bool *out) {
    char needle[96];
    int n = snprintf(needle, sizeof(needle), "\"%s\"", key);
    if (n < 0 || (size_t)n >= sizeof(needle)) {
        return false;
    }
    const char *p = strstr(json, needle);
    if (p == NULL) {
        return false;
    }
    p += (size_t)n;
    while (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n') {
        p++;
    }
    if (*p != ':') {
        return false;
    }
    p++;
    while (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n') {
        p++;
    }
    if (strncmp(p, "true", 4) == 0) {
        *out = true;
        return true;
    }
    if (strncmp(p, "false", 5) == 0) {
        *out = false;
        return true;
    }
    return false;
}

static bool parse_u32(const char *text, uint32_t *out) {
    if (text == NULL || *text == '\0' || *text == '-') {
        return false;
    }
    errno = 0;
    char *end = NULL;
    unsigned long value = strtoul(text, &end, 10);
    if (errno != 0 || end == text || *end != '\0' || value > UINT32_MAX) {
        return false;
    }
    *out = (uint32_t)value;
    return true;
}

static int parse_options(int argc, char **argv, dkm_options *opts, char *err, size_t err_size) {
    memset(opts, 0, sizeof(*opts));
    opts->width = DKM_RING_DEFAULT_WIDTH;
    opts->height = DKM_RING_DEFAULT_HEIGHT;
    opts->slots = DKM_RING_DEFAULT_SLOTS;
    opts->ring_dir = getenv("TMPDIR");
    if (opts->ring_dir == NULL || opts->ring_dir[0] == '\0') {
        opts->ring_dir = "/tmp";
    }

    for (int i = 1; i < argc; i++) {
        const char *arg = argv[i];
        if (strcmp(arg, "--version") == 0) {
            opts->show_version = true;
        } else if (strcmp(arg, "--self-test") == 0) {
            opts->self_test = true;
        } else if (strcmp(arg, "--ring-dir") == 0) {
            if (++i >= argc) {
                set_error(err, err_size, "--ring-dir requires a value");
                return -1;
            }
            opts->ring_dir = argv[i];
        } else if (strcmp(arg, "--width") == 0) {
            if (++i >= argc || !parse_u32(argv[i], &opts->width)) {
                set_error(err, err_size, "--width requires an unsigned integer");
                return -1;
            }
        } else if (strcmp(arg, "--height") == 0) {
            if (++i >= argc || !parse_u32(argv[i], &opts->height)) {
                set_error(err, err_size, "--height requires an unsigned integer");
                return -1;
            }
        } else if (strcmp(arg, "--slots") == 0) {
            if (++i >= argc || !parse_u32(argv[i], &opts->slots)) {
                set_error(err, err_size, "--slots requires an unsigned integer");
                return -1;
            }
        } else {
            set_error(err, err_size, "unknown argument: %s", arg);
            return -1;
        }
    }
    return 0;
}

static void stop_connection_thread(void) {
    pthread_t thread;
    bool join = false;
    pthread_mutex_lock(&g_conn_mu);
    g_conn_stop = true;
    pthread_cond_broadcast(&g_conn_cond);
    if (g_conn_thread_started && !g_conn_thread_joined) {
        thread = g_conn_thread;
        join = true;
    }
    pthread_mutex_unlock(&g_conn_mu);
    if (join) {
        (void)pthread_join(thread, NULL);
        pthread_mutex_lock(&g_conn_mu);
        g_conn_thread_joined = true;
        pthread_mutex_unlock(&g_conn_mu);
    }
}

static void cleanup_all(void) {
    stop_connection_thread();
    dkm_frame_ring_destroy(&g_ring);
    clear_secret();
}

static int run_self_test(const dkm_options *opts) {
    rfbClient *client = rfbGetClient(8, 3, 4);
    if (client == NULL) {
        fprintf(stderr, "DockmoorVNCHelper self-test: LibVNCClient init failed\n");
        return 1;
    }
    client->connectTimeout = 10000;
    client->readTimeout = 10000;
    rfbClientCleanup(client);

    char err[256] = {0};
    if (dkm_frame_ring_create(&g_ring, opts->ring_dir, 320, 200, 3, err, sizeof(err)) != 0) {
        fprintf(stderr, "DockmoorVNCHelper self-test: ring create failed: %s\n", err);
        cleanup_all();
        return 1;
    }
    const dkm_ring_header *header = g_ring.header;
    if (header->magic != DKM_RING_MAGIC || header->version != DKM_RING_VERSION ||
        header->slot_count != 3 || header->width != 320 || header->height != 200 ||
        header->stride != 320 * 4 || header->slot_bytes != 320ull * 200ull * 4ull ||
        header->total_bytes != g_ring.mapping_size) {
        fprintf(stderr, "DockmoorVNCHelper self-test: ring header validation failed\n");
        cleanup_all();
        return 1;
    }
    g_ring.slots[0].state = DKM_RING_SLOT_WRITING;
    g_ring.slots[0].dirty_x = 3;
    g_ring.slots[0].dirty_y = 5;
    g_ring.slots[0].dirty_width = 7;
    g_ring.slots[0].dirty_height = 9;
    unsigned char *pixels = (unsigned char *)g_ring.mapping + DKM_RING_DATA_OFFSET;
    pixels[0] = 0x11;
    pixels[1] = 0x22;
    pixels[2] = 0x33;
    pixels[3] = 0x44;
    if (g_ring.slots[0].dirty_width != 7 || pixels[3] != 0x44) {
        fprintf(stderr, "DockmoorVNCHelper self-test: ring mapping write failed\n");
        cleanup_all();
        return 1;
    }
    char path_copy[PATH_MAX];
    (void)snprintf(path_copy, sizeof(path_copy), "%s", g_ring.path);
    cleanup_all();
    if (access(path_copy, F_OK) == 0) {
        fprintf(stderr, "DockmoorVNCHelper self-test: ring file was not unlinked\n");
        return 1;
    }
    printf("DockmoorVNCHelper %s self-test ok (LibVNCServer %s, protocol %d)\n",
           DKM_HELPER_VERSION, libvnc_version_string(), DKM_HELPER_PROTOCOL);
    return 0;
}

static int read_line(char *line, size_t line_size) {
    if (fgets(line, (int)line_size, stdin) == NULL) {
        return 0; /* EOF */
    }
    size_t len = strlen(line);
    if (len == line_size - 1 && line[len - 1] != '\n') {
        send_command_error(0, "line_too_long", "control message exceeds line limit");
        return -1;
    }
    while (len > 0 && (line[len - 1] == '\n' || line[len - 1] == '\r')) {
        line[--len] = '\0';
    }
    return 1;
}

static char *vnc_get_password(rfbClient *client) {
    (void)client;
    if (g_secret_len == 0) {
        g_password_missing = true;
        char *empty = (char *)malloc(1);
        if (empty != NULL) {
            empty[0] = '\0';
        }
        return empty;
    }
    char *copy = (char *)malloc(g_secret_len + 1);
    if (copy == NULL) {
        return NULL;
    }
    memcpy(copy, g_secret, g_secret_len);
    copy[g_secret_len] = '\0';
    return copy;
}

static rfbBool vnc_malloc_frame_buffer(rfbClient *client) {
    if (client == NULL || g_ring.header == NULL) {
        return FALSE;
    }
    const dkm_ring_header *header = g_ring.header;
    if (client->width <= 0 || client->height <= 0 ||
        (uint32_t)client->width != header->width || (uint32_t)client->height != header->height) {
        return FALSE;
    }
    size_t bytes = (size_t)header->slot_bytes;
    unsigned char *buffer = (unsigned char *)calloc(1, bytes);
    if (buffer == NULL) {
        return FALSE;
    }
    if (client->frameBuffer != NULL) {
        free(client->frameBuffer);
    }
    client->frameBuffer = buffer;
    return TRUE;
}

static void vnc_note_dirty(int x, int y, int w, int h) {
    if (g_ring.header == NULL || w <= 0 || h <= 0) {
        return;
    }
    const dkm_ring_header *header = g_ring.header;
    int right = x + w;
    int bottom = y + h;
    if (right <= 0 || bottom <= 0 || x >= (int)header->width || y >= (int)header->height) {
        return;
    }
    if (x < 0) {
        x = 0;
    }
    if (y < 0) {
        y = 0;
    }
    if (right > (int)header->width) {
        right = (int)header->width;
    }
    if (bottom > (int)header->height) {
        bottom = (int)header->height;
    }
    if (right <= x || bottom <= y) {
        return;
    }
    uint32_t ux = (uint32_t)x;
    uint32_t uy = (uint32_t)y;
    uint32_t uw = (uint32_t)(right - x);
    uint32_t uh = (uint32_t)(bottom - y);
    if (!g_dirty_valid) {
        g_dirty_x = ux;
        g_dirty_y = uy;
        g_dirty_w = uw;
        g_dirty_h = uh;
        g_dirty_valid = true;
        return;
    }
    uint32_t x1 = g_dirty_x < ux ? g_dirty_x : ux;
    uint32_t y1 = g_dirty_y < uy ? g_dirty_y : uy;
    uint32_t x2 = g_dirty_x + g_dirty_w > ux + uw ? g_dirty_x + g_dirty_w : ux + uw;
    uint32_t y2 = g_dirty_y + g_dirty_h > uy + uh ? g_dirty_y + g_dirty_h : uy + uh;
    g_dirty_x = x1;
    g_dirty_y = y1;
    g_dirty_w = x2 - x1;
    g_dirty_h = y2 - y1;
}

static void vnc_got_frame_update(rfbClient *client, int x, int y, int w, int h) {
    (void)client;
    vnc_note_dirty(x, y, w, h);
}

static void vnc_finished_frame_update(rfbClient *client) {
    if (client == NULL || client->frameBuffer == NULL || g_ring.header == NULL) {
        return;
    }
    const dkm_ring_header *header = g_ring.header;
    if (!g_dirty_valid) {
        return;
    }
    uint32_t dx = 0;
    uint32_t dy = 0;
    uint32_t dw = header->width;
    uint32_t dh = header->height;
    if (!g_first_frame && g_dirty_valid) {
        dx = g_dirty_x;
        dy = g_dirty_y;
        dw = g_dirty_w;
        dh = g_dirty_h;
    }

    bool published = false;
    pthread_mutex_lock(&g_ring_mu);
    if (dkm_frame_ring_publish(&g_ring, client->frameBuffer, dx, dy, dw, dh,
                               &g_frame_sequence)) {
        g_first_frame = false;
        g_dirty_valid = false;
        published = true;
    }
    pthread_mutex_unlock(&g_ring_mu);
    if (published) {
        /* 每次发布后继续请求增量更新，否则服务器不会主动推送后续脏区域。 */
        (void)SendFramebufferUpdateRequest(client, 0, 0,
                                           (int)header->width, (int)header->height, TRUE);
    }
}

static void mark_disconnected_locked(const char *code, const char *message) {
    g_conn_state = DKM_CONN_FAILED;
    (void)snprintf(g_conn_error_code, sizeof(g_conn_error_code), "%s",
                   code != NULL && code[0] != '\0' ? code : "disconnected");
    (void)snprintf(g_conn_error_message, sizeof(g_conn_error_message), "%s",
                   message != NULL && message[0] != '\0' ? message : "VNC connection closed");
    if (g_input_waiting) {
        g_input_processed = true;
        g_input_ok = false;
        (void)snprintf(g_input_error, sizeof(g_input_error), "%s", g_conn_error_message);
    }
    pthread_cond_broadcast(&g_conn_cond);
}

static bool process_pending_inputs(rfbClient *client) {
    for (;;) {
        dkm_input_item item;
        bool have = false;
        pthread_mutex_lock(&g_conn_mu);
        if (g_input_count > 0) {
            item = g_input_queue[g_input_head];
            g_input_head = (g_input_head + 1) % DKM_INPUT_QUEUE_MAX;
            g_input_count--;
            have = true;
        }
        pthread_mutex_unlock(&g_conn_mu);
        if (!have) {
            return true;
        }
        rfbBool ok = FALSE;
        if (item.kind == 1) {
            ok = SendKeyEvent(client, item.keysym, item.down ? TRUE : FALSE);
        } else {
            ok = SendPointerEvent(client, item.x, item.y, item.button_mask);
        }
        pthread_mutex_lock(&g_conn_mu);
        if (g_input_waiting && g_input_wait_id == item.id) {
            g_input_processed = true;
            g_input_ok = ok ? true : false;
            if (!ok) {
                (void)snprintf(g_input_error, sizeof(g_input_error),
                               "failed to send VNC input to server");
            }
            pthread_cond_broadcast(&g_conn_cond);
        }
        pthread_mutex_unlock(&g_conn_mu);
        if (!ok) {
            return false;
        }
    }
}

static void set_connect_failure(char *code, size_t code_size, char *message, size_t message_size,
                                const char *fail_code, const char *fail_message) {
    (void)snprintf(code, code_size, "%s", fail_code);
    (void)snprintf(message, message_size, "%s", fail_message);
}

static void *connection_worker(void *arg) {
    dkm_connect_request *req = (dkm_connect_request *)arg;
    rfbClient *client = NULL;
    bool connected = false;
    bool stopped = false;
    char fail_code[64] = {0};
    char fail_message[512] = {0};
    char disconnect_message[512] = {0};
    char detail[512] = {0};

    g_password_missing = false;
    g_dirty_valid = false;
    g_first_frame = true;
    g_frame_sequence = 0;
    clear_last_log();

    static const uint32_t allowed_auth[] = {rfbSecTypeNone, rfbSecTypeVncAuth};
    client = rfbGetClient(8, 3, 4);
    if (client == NULL) {
        set_connect_failure(fail_code, sizeof(fail_code), fail_message, sizeof(fail_message),
                            "init_failed", "LibVNCClient initialization failed");
        goto finish;
    }
    rfbClientLog = vnc_log;
    rfbClientErr = vnc_log;
    rfbEnableClientLogging = TRUE;

    client->connectTimeout = 5;
    client->readTimeout = 5;
    client->appData.shareDesktop = TRUE;
    client->appData.viewOnly = FALSE;
    client->appData.encodingsString = "raw";
    client->format.bitsPerPixel = 32;
    client->format.depth = 24;
    client->format.bigEndian = 0;
    client->format.trueColour = 1;
    client->format.redMax = 255;
    client->format.greenMax = 255;
    client->format.blueMax = 255;
    client->format.redShift = 16;
    client->format.greenShift = 8;
    client->format.blueShift = 0;
    client->GetPassword = vnc_get_password;
    client->MallocFrameBuffer = vnc_malloc_frame_buffer;
    client->GotFrameBufferUpdate = vnc_got_frame_update;
    client->FinishedFrameBufferUpdate = vnc_finished_frame_update;
    SetClientAuthSchemes(client, allowed_auth, (int)(sizeof(allowed_auth) / sizeof(allowed_auth[0])));

    if (!ConnectToRFBServer(client, req->host, req->port)) {
        format_error_with_log(detail, sizeof(detail), "unable to connect to VNC server");
        set_connect_failure(fail_code, sizeof(fail_code), fail_message, sizeof(fail_message),
                            "connection_failed", detail);
        goto finish;
    }
    clear_last_log();
    if (!InitialiseRFBConnection(client)) {
        if (g_password_missing) {
            set_connect_failure(fail_code, sizeof(fail_code), fail_message, sizeof(fail_message),
                                "password_required", "VNC server requires a password");
        } else if (client->authScheme == rfbSecTypeVncAuth) {
            format_error_with_log(detail, sizeof(detail), "VNC authentication failed");
            set_connect_failure(fail_code, sizeof(fail_code), fail_message, sizeof(fail_message),
                                "authentication_failed", detail);
        } else if (client->authScheme != 0 && client->authScheme != rfbSecTypeNone) {
            format_error_with_log(detail, sizeof(detail),
                                  "VNC server offered an unsupported security type");
            set_connect_failure(fail_code, sizeof(fail_code), fail_message, sizeof(fail_message),
                                "unsupported_security", detail);
        } else {
            format_error_with_log(detail, sizeof(detail), "VNC handshake failed");
            char auth_code[64];
            (void)snprintf(auth_code, sizeof(auth_code), "%s",
                           client->major == 0 ? "protocol_failed" : "authentication_failed");
            set_connect_failure(fail_code, sizeof(fail_code), fail_message, sizeof(fail_message),
                                auth_code, detail);
        }
        goto finish;
    }

    int server_width = (int)client->si.framebufferWidth;
    int server_height = (int)client->si.framebufferHeight;
    if (server_width <= 0 || server_height <= 0) {
        server_width = client->width;
        server_height = client->height;
    }
    if (g_ring.header == NULL || server_width <= 0 || server_height <= 0 ||
        (uint32_t)server_width != g_ring.header->width ||
        (uint32_t)server_height != g_ring.header->height) {
        (void)snprintf(detail, sizeof(detail),
                       "VNC server framebuffer %dx%d does not match helper ring %ux%u",
                       server_width, server_height, g_ring.header != NULL ? g_ring.header->width : 0u,
                       g_ring.header != NULL ? g_ring.header->height : 0u);
        set_connect_failure(fail_code, sizeof(fail_code), fail_message, sizeof(fail_message),
                            "resolution_mismatch", detail);
        goto finish;
    }
    client->width = server_width;
    client->height = server_height;

    if (!client->MallocFrameBuffer(client) || client->frameBuffer == NULL) {
        set_connect_failure(fail_code, sizeof(fail_code), fail_message, sizeof(fail_message),
                            "framebuffer_failed", "failed to allocate VNC framebuffer");
        goto finish;
    }
    clear_last_log();
    if (!SetFormatAndEncodings(client)) {
        format_error_with_log(detail, sizeof(detail), "failed to negotiate VNC pixel format");
        set_connect_failure(fail_code, sizeof(fail_code), fail_message, sizeof(fail_message),
                            "protocol_failed", detail);
        goto finish;
    }
    if (client->authScheme != rfbSecTypeNone && client->authScheme != rfbSecTypeVncAuth) {
        set_connect_failure(fail_code, sizeof(fail_code), fail_message, sizeof(fail_message),
                            "unsupported_security", "VNC server negotiated an unsupported security type");
        goto finish;
    }
    client->readTimeout = 0;
    if (!SendFramebufferUpdateRequest(client, 0, 0, server_width, server_height, FALSE)) {
        format_error_with_log(detail, sizeof(detail), "failed to request initial VNC framebuffer");
        set_connect_failure(fail_code, sizeof(fail_code), fail_message, sizeof(fail_message),
                            "protocol_failed", detail);
        goto finish;
    }

    pthread_mutex_lock(&g_conn_mu);
    if (g_conn_stop) {
        pthread_mutex_unlock(&g_conn_mu);
        set_connect_failure(fail_code, sizeof(fail_code), fail_message, sizeof(fail_message),
                            "connect_cancelled", "VNC connection cancelled");
        goto finish;
    }
    g_conn_state = DKM_CONN_CONNECTED;
    g_conn_width = (uint32_t)server_width;
    g_conn_height = (uint32_t)server_height;
    (void)snprintf(g_conn_security, sizeof(g_conn_security), "%s",
                   client->authScheme == rfbSecTypeNone ? "none" : "vnc-auth");
    (void)snprintf(g_conn_server_name, sizeof(g_conn_server_name), "%s",
                   client->desktopName != NULL ? client->desktopName : "");
    g_conn_error_code[0] = '\0';
    g_conn_error_message[0] = '\0';
    pthread_cond_broadcast(&g_conn_cond);
    pthread_mutex_unlock(&g_conn_mu);
    connected = true;

    for (;;) {
        pthread_mutex_lock(&g_conn_mu);
        bool stop = g_conn_stop;
        pthread_mutex_unlock(&g_conn_mu);
        if (stop) {
            stopped = true;
            break;
        }
        if (!process_pending_inputs(client)) {
            (void)snprintf(disconnect_message, sizeof(disconnect_message),
                           "failed to send VNC input to server");
            break;
        }
        int wait_result = WaitForMessage(client, 20000);
        if (wait_result < 0) {
            format_error_with_log(detail, sizeof(detail), "VNC connection lost");
            (void)snprintf(disconnect_message, sizeof(disconnect_message), "%s", detail);
            break;
        }
        if (wait_result > 0) {
            if (!HandleRFBServerMessage(client)) {
                if (g_ring.header == NULL || client->width != (int)g_ring.header->width ||
                    client->height != (int)g_ring.header->height) {
                    (void)snprintf(disconnect_message, sizeof(disconnect_message),
                                   "VNC server changed framebuffer size; reconnect required");
                } else {
                    format_error_with_log(detail, sizeof(detail),
                                          "VNC server closed the connection");
                    (void)snprintf(disconnect_message, sizeof(disconnect_message), "%s", detail);
                }
                break;
            }
            if (g_ring.header == NULL || client->width != (int)g_ring.header->width ||
                client->height != (int)g_ring.header->height) {
                (void)snprintf(disconnect_message, sizeof(disconnect_message),
                               "VNC server changed framebuffer size; reconnect required");
                break;
            }
        }
    }

    pthread_mutex_lock(&g_conn_mu);
    if (g_conn_state == DKM_CONN_CONNECTED) {
        mark_disconnected_locked("disconnected",
                                 stopped ? "VNC connection stopped"
                                         : (disconnect_message[0] != '\0'
                                                ? disconnect_message
                                                : "VNC connection closed"));
    }
    pthread_mutex_unlock(&g_conn_mu);

finish:
    if (client != NULL) {
        if (client->frameBuffer != NULL) {
            free(client->frameBuffer);
            client->frameBuffer = NULL;
        }
        rfbClientCleanup(client);
    }
    if (!connected) {
        pthread_mutex_lock(&g_conn_mu);
        if (g_conn_state == DKM_CONN_CONNECTING) {
            mark_disconnected_locked(fail_code[0] != '\0' ? fail_code : "connection_failed",
                                     fail_message[0] != '\0' ? fail_message
                                                             : "VNC connection failed");
        }
        pthread_mutex_unlock(&g_conn_mu);
    }
    free(req);
    return NULL;
}

static bool enqueue_input(const dkm_input_item *item, char *code, size_t code_size,
                         char *message, size_t message_size) {
    pthread_mutex_lock(&g_conn_mu);
    if (g_conn_state != DKM_CONN_CONNECTED) {
        const char *saved_code = g_conn_error_code[0] != '\0' ? g_conn_error_code : "not_connected";
        const char *saved_message = g_conn_error_message[0] != '\0' ? g_conn_error_message
                                                                     : "VNC connection is not active";
        set_error(code, code_size, "%s", saved_code);
        set_error(message, message_size, "%s", saved_message);
        pthread_mutex_unlock(&g_conn_mu);
        return false;
    }
    if (g_input_count >= DKM_INPUT_QUEUE_MAX) {
        set_error(code, code_size, "%s", "input_queue_full");
        set_error(message, message_size, "%s", "VNC input queue is full");
        pthread_mutex_unlock(&g_conn_mu);
        return false;
    }
    g_input_queue[g_input_tail] = *item;
    g_input_tail = (g_input_tail + 1) % DKM_INPUT_QUEUE_MAX;
    g_input_count++;
    g_input_waiting = true;
    g_input_wait_id = item->id;
    g_input_processed = false;
    g_input_ok = false;
    g_input_error[0] = '\0';
    pthread_cond_broadcast(&g_conn_cond);

    struct timespec deadline;
    add_seconds(&deadline, DKM_INPUT_WAIT_SECONDS);
    int rc = 0;
    while (!g_input_processed && rc == 0) {
        rc = pthread_cond_timedwait(&g_conn_cond, &g_conn_mu, &deadline);
    }
    bool processed = g_input_processed && g_input_wait_id == item->id;
    bool ok = g_input_ok;
    char error_copy[sizeof(g_input_error)];
    (void)snprintf(error_copy, sizeof(error_copy), "%s", g_input_error);
    if (processed) {
        g_input_waiting = false;
    } else {
        g_input_waiting = false;
        g_input_processed = false;
    }
    pthread_mutex_unlock(&g_conn_mu);

    if (!processed) {
        set_error(code, code_size, "%s", "input_timeout");
        set_error(message, message_size, "%s", "VNC input timed out");
        return false;
    }
    if (!ok) {
        set_error(code, code_size, "%s", "input_failed");
        set_error(message, message_size, "%s",
                  error_copy[0] != '\0' ? error_copy : "VNC input failed");
        return false;
    }
    return true;
}

int main(int argc, char **argv) {
    setvbuf(stdout, NULL, _IOLBF, 0);
    setvbuf(stderr, NULL, _IOLBF, 0);

    dkm_options opts;
    char err[512] = {0};
    if (parse_options(argc, argv, &opts, err, sizeof(err)) != 0) {
        send_startup_error("invalid_args", err);
        return 2;
    }
    if (opts.show_version) {
        printf("DockmoorVNCHelper %s (protocol %d, LibVNCServer %s)\n", DKM_HELPER_VERSION,
               DKM_HELPER_PROTOCOL, libvnc_version_string());
        return 0;
    }
    if (opts.self_test) {
        return run_self_test(&opts);
    }

    if (read_secret_from_fd3() != 0) {
        send_startup_error("secret_channel_failed", "invalid secret frame on fd 3");
        return 1;
    }
    if (dkm_frame_ring_create(&g_ring, opts.ring_dir, opts.width, opts.height, opts.slots, err,
                              sizeof(err)) != 0) {
        send_startup_error("ring_create_failed", err);
        cleanup_all();
        return 1;
    }

    send_hello(&g_ring);

    bool initialized = false;
    char line[DKM_INPUT_LINE_MAX];
    for (;;) {
        int read_result = read_line(line, sizeof(line));
        if (read_result == 0) {
            cleanup_all();
            return 0;
        }
        if (read_result < 0) {
            cleanup_all();
            return 1;
        }

        char command[32];
        if (!json_get_string(line, "cmd", command, sizeof(command))) {
            send_command_error(0, "bad_command", "missing cmd field");
            continue;
        }
        long id = 0;
        (void)json_get_int(line, "id", &id);

        if (strcmp(command, "init") == 0) {
            long protocol = -1;
            if (initialized) {
                send_command_error(id, "already_initialized", "helper already initialized");
                continue;
            }
            if (!json_get_int(line, "protocol", &protocol) || protocol != DKM_HELPER_PROTOCOL) {
                send_command_error(id, "protocol_mismatch", "unsupported protocol version");
                cleanup_all();
                return 1;
            }
            initialized = true;
            send_reply("ready", id, true, "1");
        } else if (strcmp(command, "ping") == 0) {
            if (!initialized) {
                send_command_error(id, "not_initialized", "helper is not initialized");
                continue;
            }
            pthread_mutex_lock(&g_conn_mu);
            bool failed = g_conn_state == DKM_CONN_FAILED;
            char code[sizeof(g_conn_error_code)];
            char message[sizeof(g_conn_error_message)];
            (void)snprintf(code, sizeof(code), "%s",
                           g_conn_error_code[0] != '\0' ? g_conn_error_code : "disconnected");
            (void)snprintf(message, sizeof(message), "%s",
                           g_conn_error_message[0] != '\0' ? g_conn_error_message
                                                            : "VNC connection is not active");
            pthread_mutex_unlock(&g_conn_mu);
            if (failed) {
                send_command_error(id, code, message);
                continue;
            }
            send_reply("pong", id, true, NULL);
        } else if (strcmp(command, "shutdown") == 0) {
            send_reply("bye", id, true, NULL);
            cleanup_all();
            return 0;
        } else if (strcmp(command, "connect") == 0) {
            if (!initialized) {
                send_command_error(id, "not_initialized", "helper is not initialized");
                continue;
            }
            char host[64] = {0};
            long port_value = 0;
            if (!json_get_string(line, "host", host, sizeof(host)) ||
                !json_get_int(line, "port", &port_value) || port_value < 1 ||
                port_value > 65535) {
                send_command_error(id, "invalid_connect_request",
                                   "connect requires host and port (1..65535)");
                continue;
            }
            if (strcmp(host, "127.0.0.1") != 0) {
                send_command_error(id, "invalid_target",
                                   "VNC helper only connects to 127.0.0.1 loopback forwarded ports");
                continue;
            }
            dkm_connect_request *req = (dkm_connect_request *)calloc(1, sizeof(*req));
            if (req == NULL) {
                send_command_error(id, "out_of_memory", "failed to allocate connect request");
                continue;
            }
            (void)snprintf(req->host, sizeof(req->host), "%s", host);
            req->port = (uint16_t)port_value;

            pthread_mutex_lock(&g_conn_mu);
            if (g_conn_used) {
                pthread_mutex_unlock(&g_conn_mu);
                free(req);
                send_command_error(id, "connect_already_started",
                                   "helper only supports one VNC connection attempt");
                continue;
            }
            g_conn_used = true;
            g_conn_stop = false;
            g_conn_state = DKM_CONN_CONNECTING;
            g_conn_error_code[0] = '\0';
            g_conn_error_message[0] = '\0';
            g_input_head = 0;
            g_input_tail = 0;
            g_input_count = 0;
            g_input_waiting = false;
            g_input_processed = false;
            int create_result = pthread_create(&g_conn_thread, NULL, connection_worker, req);
            if (create_result != 0) {
                g_conn_state = DKM_CONN_FAILED;
                (void)snprintf(g_conn_error_code, sizeof(g_conn_error_code), "%s", "thread_failed");
                (void)snprintf(g_conn_error_message, sizeof(g_conn_error_message), "%s",
                               "failed to start VNC connection thread");
                pthread_cond_broadcast(&g_conn_cond);
                pthread_mutex_unlock(&g_conn_mu);
                free(req);
                send_command_error(id, "thread_failed", "failed to start VNC connection thread");
                continue;
            }
            g_conn_thread_started = true;
            g_conn_thread_joined = false;

            struct timespec deadline;
            add_seconds(&deadline, DKM_CONNECT_WAIT_SECONDS);
            int wait_result = 0;
            while (g_conn_state == DKM_CONN_CONNECTING && wait_result == 0) {
                wait_result = pthread_cond_timedwait(&g_conn_cond, &g_conn_mu, &deadline);
            }
            if (g_conn_state == DKM_CONN_CONNECTED) {
                uint32_t width = g_conn_width;
                uint32_t height = g_conn_height;
                char security[sizeof(g_conn_security)];
                char server_name[sizeof(g_conn_server_name)];
                (void)snprintf(security, sizeof(security), "%s", g_conn_security);
                (void)snprintf(server_name, sizeof(server_name), "%s", g_conn_server_name);
                pthread_mutex_unlock(&g_conn_mu);
                send_connected_reply(id, width, height, security, server_name);
            } else if (g_conn_state == DKM_CONN_FAILED) {
                char code[sizeof(g_conn_error_code)];
                char message[sizeof(g_conn_error_message)];
                (void)snprintf(code, sizeof(code), "%s",
                               g_conn_error_code[0] != '\0' ? g_conn_error_code : "connection_failed");
                (void)snprintf(message, sizeof(message), "%s",
                               g_conn_error_message[0] != '\0' ? g_conn_error_message
                                                                : "VNC connection failed");
                pthread_mutex_unlock(&g_conn_mu);
                send_command_error(id, code, message);
            } else {
                g_conn_stop = true;
                mark_disconnected_locked("connect_timeout", "VNC connection timed out");
                pthread_mutex_unlock(&g_conn_mu);
                send_command_error(id, "connect_timeout", "VNC connection timed out");
            }
        } else if (strcmp(command, "input_key") == 0) {
            if (!initialized) {
                send_command_error(id, "not_initialized", "helper is not initialized");
                continue;
            }
            long keysym = 0;
            bool down = false;
            if (!json_get_int(line, "keysym", &keysym) || keysym <= 0 ||
                keysym > (long)UINT32_MAX || !json_get_bool(line, "down", &down)) {
                send_command_error(id, "invalid_input_key",
                                   "input_key requires keysym and down");
                continue;
            }
            dkm_input_item item;
            memset(&item, 0, sizeof(item));
            item.id = id;
            item.kind = 1;
            item.keysym = (uint32_t)keysym;
            item.down = down;
            char input_code[64] = {0};
            char input_message[256] = {0};
            if (!enqueue_input(&item, input_code, sizeof(input_code), input_message,
                               sizeof(input_message))) {
                send_command_error(id, input_code, input_message);
                continue;
            }
            send_reply("input_ok", id, true, NULL);
        } else if (strcmp(command, "input_pointer") == 0) {
            if (!initialized) {
                send_command_error(id, "not_initialized", "helper is not initialized");
                continue;
            }
            long x = 0;
            long y = 0;
            long button_mask = 0;
            if (!json_get_int(line, "x", &x) || !json_get_int(line, "y", &y) ||
                !json_get_int(line, "buttonMask", &button_mask) || x < 0 || y < 0 ||
                button_mask < 0 || button_mask > 31 || g_ring.header == NULL ||
                x >= (long)g_ring.header->width || y >= (long)g_ring.header->height) {
                send_command_error(id, "invalid_input_pointer",
                                   "input_pointer requires in-bounds x, y and buttonMask (0..31)");
                continue;
            }
            dkm_input_item item;
            memset(&item, 0, sizeof(item));
            item.id = id;
            item.kind = 2;
            item.x = (int)x;
            item.y = (int)y;
            item.button_mask = (int)button_mask;
            char input_code[64] = {0};
            char input_message[256] = {0};
            if (!enqueue_input(&item, input_code, sizeof(input_code), input_message,
                               sizeof(input_message))) {
                send_command_error(id, input_code, input_message);
                continue;
            }
            send_reply("input_ok", id, true, NULL);
        } else {
            send_command_error(id, "unknown_command", "unsupported command");
        }
    }
}