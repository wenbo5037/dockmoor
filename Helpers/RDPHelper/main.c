#include "frame_ring.h"

#include <errno.h>
#include <freerdp/error.h>
#include <freerdp/freerdp.h>
#include <freerdp/gdi/gdi.h>
#include <freerdp/input.h>
#include <freerdp/settings.h>
#include <inttypes.h>
#include <limits.h>
#include <pthread.h>
#include <stdbool.h>
#include <stdarg.h>
#include <stdio.h>
#include <limits.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>
#include <winpr/synch.h>
#include <winpr/wlog.h>

#define DKM_HELPER_VERSION "0.3.0"
#define DKM_HELPER_PROTOCOL 1
#define DKM_INPUT_LINE_MAX 4096
#define DKM_SECRET_MAX 1024
#define DKM_RDP_DEFAULT_WIDTH 1920
#define DKM_RDP_DEFAULT_HEIGHT 1080
#define DKM_RDP_DEFAULT_COLOR_DEPTH 32

/* FreeRDP 3.x 的 SelectedProtocol 常量未在公开头文件导出；值来自 MS-RDPBCGR。 */
#define DKM_PROTOCOL_RDP 0u
#define DKM_PROTOCOL_SSL 1u
#define DKM_PROTOCOL_HYBRID 2u
#define DKM_PROTOCOL_RDSTLS 4u
#define DKM_PROTOCOL_HYBRID_EX 8u

typedef struct {
    const char *ring_dir;
    uint32_t width;
    uint32_t height;
    uint32_t slots;
    bool show_version;
    bool self_test;
} dkm_options;

typedef struct {
    char host[256];
    char username[256];
    char domain[256];
    uint16_t port;
} dkm_connect_request;

static freerdp *g_freerdp = NULL;
static dkm_frame_ring g_ring = {.fd = -1};

/* 密码只通过启动时的 fd 3（2 字节大端长度 + 原始字节）传入，不进入 argv/env/日志/控制 JSON。 */
static char g_secret[DKM_SECRET_MAX + 1];
static size_t g_secret_len = 0;
static bool g_secret_loaded = false;
static char g_config_dir[PATH_MAX];

/* 控制输出由主线程与连接线程共享，统一加锁逐行写出。 */
static pthread_mutex_t g_output_mu = PTHREAD_MUTEX_INITIALIZER;

/* 连接线程与证书确认共享状态。 */
static pthread_mutex_t g_conn_mu = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t g_conn_cond = PTHREAD_COND_INITIALIZER;
static bool g_conn_used = false;
static bool g_conn_thread_started = false;
static pthread_t g_conn_thread;
static bool g_conn_cancel_requested = false;
static bool g_conn_cert_pending = false;
static bool g_conn_cert_has_decision = false;
static bool g_conn_cert_accept = false;
static uint64_t g_conn_cert_seq = 0;
static bool g_conn_active = false;
static bool g_conn_cert_rejected = false;

/* 帧缓冲发布与 FreeRDP 事件循环共享状态。 */
static pthread_mutex_t g_ring_mu = PTHREAD_MUTEX_INITIALIZER;
static pthread_mutex_t g_freerdp_mu = PTHREAD_MUTEX_INITIALIZER;
static pEndPaint g_gdi_end_paint = NULL;
static pBitmapUpdate g_gdi_bitmap_update = NULL;
static pSurfaceBits g_gdi_surface_bits = NULL;
static pSurfaceFrameBits g_gdi_surface_frame_bits = NULL;
static pSetBounds g_gdi_set_bounds = NULL;
static bool g_dirty_valid = false;
static uint32_t g_dirty_x = 0;
static uint32_t g_dirty_y = 0;
static uint32_t g_dirty_w = 0;
static uint32_t g_dirty_h = 0;
static uint64_t g_frame_sequence = 0;
static uint64_t g_frame_dropped = 0;
static uint32_t g_next_slot_hint = 0;
static bool g_frame_error_reported = false;

static void set_error(char *err, size_t err_size, const char *fmt, ...) {
    if (err == NULL || err_size == 0) {
        return;
    }
    va_list args;
    va_start(args, fmt);
    (void)vsnprintf(err, err_size, fmt, args);
    va_end(args);
}

static void json_print_string_locked(FILE *out, const char *value) {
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

static const char *freerdp_version_string(void) {
    const char *version = freerdp_get_version_string();
    return version != NULL ? version : "unknown";
}

static const char *safe_str(const char *value) {
    return value != NULL ? value : "";
}

static bool has_control_or_quote(const char *value) {
    for (const unsigned char *p = (const unsigned char *)value; *p != '\0'; p++) {
        if (*p < 0x20 || *p == 0x7f || *p == '"' || *p == '\\') {
            return true;
        }
    }
    return false;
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
}

static void send_startup_error(const char *code, const char *message) {
    pthread_mutex_lock(&g_output_mu);
    fputs("{\"type\":\"error\",\"protocol\":", stdout);
    fprintf(stdout, "%d", DKM_HELPER_PROTOCOL);
    fputs(",\"ok\":false,\"code\":", stdout);
    json_print_string_locked(stdout, code);
    fputs(",\"error\":", stdout);
    json_print_string_locked(stdout, message);
    fputs("}\n", stdout);
    fflush(stdout);
    pthread_mutex_unlock(&g_output_mu);
    fprintf(stderr, "DockmoorRDPHelper: %s: %s\n", code, message);
}

static void send_reply(const char *type, long id, bool ok, const char *protocol_field) {
    pthread_mutex_lock(&g_output_mu);
    fputs("{\"type\":", stdout);
    json_print_string_locked(stdout, type);
    fprintf(stdout, ",\"id\":%ld,\"ok\":%s", id, ok ? "true" : "false");
    if (protocol_field != NULL) {
        fputs(",\"protocol\":", stdout);
        fputs(protocol_field, stdout);
    }
    fputs("}\n", stdout);
    fflush(stdout);
    pthread_mutex_unlock(&g_output_mu);
}

static void send_command_error(long id, const char *code, const char *message) {
    pthread_mutex_lock(&g_output_mu);
    fputs("{\"type\":\"error\",\"id\":", stdout);
    fprintf(stdout, "%ld", id);
    fputs(",\"ok\":false,\"code\":", stdout);
    json_print_string_locked(stdout, code);
    fputs(",\"error\":", stdout);
    json_print_string_locked(stdout, message);
    fputs("}\n", stdout);
    fflush(stdout);
    pthread_mutex_unlock(&g_output_mu);
}

static void send_hello(const dkm_frame_ring *ring) {
    const dkm_ring_header *header = ring->header;
    pthread_mutex_lock(&g_output_mu);
    fputs("{\"type\":\"hello\",\"protocol\":", stdout);
    fprintf(stdout, "%d", DKM_HELPER_PROTOCOL);
    fputs(",\"helperVersion\":", stdout);
    json_print_string_locked(stdout, DKM_HELPER_VERSION);
    fputs(",\"freerdpVersion\":", stdout);
    json_print_string_locked(stdout, freerdp_version_string());
    fprintf(stdout, ",\"pid\":%ld,\"ring\":{\"path\":", (long)getpid());
    json_print_string_locked(stdout, ring->path);
    fprintf(stdout,
            ",\"version\":%" PRIu32 ",\"slots\":%" PRIu32 ",\"width\":%" PRIu32
            ",\"height\":%" PRIu32 ",\"stride\":%" PRIu32
            ",\"format\":\"bgra8888\",\"slotBytes\":%" PRIu64 ",\"totalBytes\":%" PRIu64 "}}\n",
            header->version, header->slot_count, header->width, header->height, header->stride,
            header->slot_bytes, header->total_bytes);
    fflush(stdout);
    pthread_mutex_unlock(&g_output_mu);
}

static void send_connected_event(const dkm_connect_request *req, uint32_t protocol,
                                 const char *security, uint32_t width, uint32_t height,
                                 uint32_t color_depth) {
    pthread_mutex_lock(&g_output_mu);
    fputs("{\"type\":\"connected\",\"host\":", stdout);
    json_print_string_locked(stdout, req->host);
    fprintf(stdout, ",\"port\":%u,\"protocol\":%" PRIu32 ",\"protocolName\":", req->port,
            protocol);
    json_print_string_locked(stdout, security);
    fprintf(stdout,
            ",\"width\":%" PRIu32 ",\"height\":%" PRIu32 ",\"colorDepth\":%" PRIu32 "}\n", width,
            height, color_depth);
    fflush(stdout);
    pthread_mutex_unlock(&g_output_mu);
}

static void send_connect_failed_event(const char *code, const char *message, uint32_t last_error,
                                      const char *last_error_name, const char *last_error_string,
                                      const char *last_error_category) {
    pthread_mutex_lock(&g_output_mu);
    fputs("{\"type\":\"connect_failed\",\"ok\":false,\"code\":", stdout);
    json_print_string_locked(stdout, code);
    fputs(",\"error\":", stdout);
    json_print_string_locked(stdout, message);
    fprintf(stdout, ",\"lastError\":%" PRIu32 ",\"lastErrorName\":", last_error);
    json_print_string_locked(stdout, last_error_name);
    fputs(",\"lastErrorString\":", stdout);
    json_print_string_locked(stdout, last_error_string);
    fputs(",\"lastErrorCategory\":", stdout);
    json_print_string_locked(stdout, last_error_category);
    fputs("}\n", stdout);
    fflush(stdout);
    pthread_mutex_unlock(&g_output_mu);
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

static BOOL set_bool_required(rdpSettings *settings, FreeRDP_Settings_Keys_Bool key, BOOL value,
                              const char *name, char *err, size_t err_size) {
    if (!freerdp_settings_set_bool(settings, key, value)) {
        set_error(err, err_size, "failed to set FreeRDP setting %s", name);
        return FALSE;
    }
    return TRUE;
}

static BOOL set_uint32_required(rdpSettings *settings, FreeRDP_Settings_Keys_UInt32 key,
                                UINT32 value, const char *name, char *err, size_t err_size) {
    if (!freerdp_settings_set_uint32(settings, key, value)) {
        set_error(err, err_size, "failed to set FreeRDP setting %s", name);
        return FALSE;
    }
    return TRUE;
}

static BOOL set_string_required(rdpSettings *settings, FreeRDP_Settings_Keys_String key,
                                const char *value, const char *name, char *err, size_t err_size) {
    if (!freerdp_settings_set_string(settings, key, value)) {
        set_error(err, err_size, "failed to set FreeRDP setting %s", name);
        return FALSE;
    }
    return TRUE;
}

static const char *protocol_security_name(uint32_t protocol) {
    switch (protocol) {
        case DKM_PROTOCOL_HYBRID:
        case DKM_PROTOCOL_HYBRID_EX:
            return "nla+tls";
        case DKM_PROTOCOL_SSL:
            return "tls";
        case DKM_PROTOCOL_RDP:
            return "rdp";
        case DKM_PROTOCOL_RDSTLS:
            return "rdstls";
        default:
            return "unknown";
    }
}

static bool configure_freerdp(const dkm_connect_request *req, char *err, size_t err_size) {
    if (g_freerdp == NULL || g_freerdp->context == NULL || g_freerdp->context->settings == NULL) {
        set_error(err, err_size, "FreeRDP context is not initialized");
        return false;
    }
    if (g_config_dir[0] == '\0') {
        set_error(err, err_size, "XDG_CONFIG_HOME is required to isolate FreeRDP configuration");
        return false;
    }
    if (!g_secret_loaded) {
        set_error(err, err_size, "password channel was not initialized");
        return false;
    }
    rdpSettings *s = g_freerdp->context->settings;

    if (!set_string_required(s, FreeRDP_ServerHostname, req->host, "ServerHostname", err, err_size) ||
        !set_uint32_required(s, FreeRDP_ServerPort, req->port, "ServerPort", err, err_size) ||
        !set_string_required(s, FreeRDP_Username, req->username, "Username", err, err_size) ||
        !set_string_required(s, FreeRDP_Password, g_secret, "Password", err, err_size) ||
        !set_string_required(s, FreeRDP_Domain, req->domain, "Domain", err, err_size) ||
        !set_string_required(s, FreeRDP_HomePath, g_config_dir, "HomePath", err, err_size) ||
        !set_string_required(s, FreeRDP_ConfigPath, g_config_dir, "ConfigPath", err, err_size) ||
        !set_uint32_required(s, FreeRDP_DesktopWidth, g_ring.header->width, "DesktopWidth", err,
                             err_size) ||
        !set_uint32_required(s, FreeRDP_DesktopHeight, g_ring.header->height, "DesktopHeight", err,
                             err_size) ||
        !set_uint32_required(s, FreeRDP_ColorDepth, DKM_RDP_DEFAULT_COLOR_DEPTH, "ColorDepth", err,
                             err_size) ||
        !set_uint32_required(s, FreeRDP_TcpConnectTimeout, 10000, "TcpConnectTimeout", err,
                             err_size)) {
        clear_secret();
        return false;
    }

    /* 只允许 NLA（优先）或 TLS；明文/弱加密的旧式 RDP Security 永远不参与协商。 */
    if (!set_bool_required(s, FreeRDP_NlaSecurity, TRUE, "NlaSecurity", err, err_size) ||
        !set_bool_required(s, FreeRDP_TlsSecurity, TRUE, "TlsSecurity", err, err_size) ||
        !set_bool_required(s, FreeRDP_RdpSecurity, FALSE, "RdpSecurity", err, err_size) ||
        !set_bool_required(s, FreeRDP_UseRdpSecurityLayer, FALSE, "UseRdpSecurityLayer", err,
                           err_size) ||
        !set_bool_required(s, FreeRDP_NegotiateSecurityLayer, TRUE, "NegotiateSecurityLayer", err,
                           err_size) ||
        !set_bool_required(s, FreeRDP_IgnoreCertificate, FALSE, "IgnoreCertificate", err,
                           err_size) ||
        !set_bool_required(s, FreeRDP_AutoAcceptCertificate, FALSE, "AutoAcceptCertificate", err,
                           err_size) ||
        !set_bool_required(s, FreeRDP_AutoDenyCertificate, FALSE, "AutoDenyCertificate", err,
                           err_size) ||
        !set_bool_required(s, FreeRDP_CertificateCallbackPreferPEM, FALSE,
                           "CertificateCallbackPreferPEM", err, err_size) ||
        !set_bool_required(s, FreeRDP_DeviceRedirection, FALSE, "DeviceRedirection", err,
                           err_size) ||
        !set_bool_required(s, FreeRDP_RedirectDrives, FALSE, "RedirectDrives", err, err_size) ||
        !set_bool_required(s, FreeRDP_RedirectPrinters, FALSE, "RedirectPrinters", err, err_size) ||
        !set_bool_required(s, FreeRDP_RedirectSerialPorts, FALSE, "RedirectSerialPorts", err,
                           err_size) ||
        !set_bool_required(s, FreeRDP_RedirectParallelPorts, FALSE, "RedirectParallelPorts", err,
                           err_size) ||
        !set_bool_required(s, FreeRDP_RedirectClipboard, FALSE, "RedirectClipboard", err,
                           err_size) ||
        !set_bool_required(s, FreeRDP_AudioPlayback, FALSE, "AudioPlayback", err, err_size) ||
        !set_bool_required(s, FreeRDP_AudioCapture, FALSE, "AudioCapture", err, err_size) ||
        !set_bool_required(s, FreeRDP_AutoReconnectionEnabled, FALSE, "AutoReconnectionEnabled",
                           err, err_size) ||
        !set_bool_required(s, FreeRDP_DesktopResize, FALSE, "DesktopResize", err, err_size) ||
        !set_bool_required(s, FreeRDP_DynamicResolutionUpdate, FALSE, "DynamicResolutionUpdate", err,
                           err_size) ||
        !set_bool_required(s, FreeRDP_SupportGraphicsPipeline, FALSE, "SupportGraphicsPipeline",
                           err, err_size) ||
        !set_bool_required(s, FreeRDP_RemoteFxCodec, FALSE, "RemoteFxCodec", err, err_size) ||
        !set_bool_required(s, FreeRDP_RemoteFxImageCodec, FALSE, "RemoteFxImageCodec", err,
                           err_size) ||
        !set_bool_required(s, FreeRDP_BitmapCacheEnabled, TRUE, "BitmapCacheEnabled", err,
                           err_size)) {
        clear_secret();
        return false;
    }

    clear_secret();
    return true;
}

static void print_certificate_event(uint64_t request_id, const char *host, uint16_t port,
                                    const char *common_name, const char *subject,
                                    const char *issuer, const char *fingerprint, uint32_t flags,
                                    bool changed, const char *old_subject, const char *old_issuer,
                                    const char *old_fingerprint) {
    pthread_mutex_lock(&g_output_mu);
    fprintf(stdout, "{\"type\":\"certificate\",\"requestId\":%" PRIu64 ",\"host\":", request_id);
    json_print_string_locked(stdout, host);
    fprintf(stdout, ",\"port\":%u,\"commonName\":", port);
    json_print_string_locked(stdout, common_name);
    fputs(",\"subject\":", stdout);
    json_print_string_locked(stdout, subject);
    fputs(",\"issuer\":", stdout);
    json_print_string_locked(stdout, issuer);
    fputs(",\"fingerprint\":", stdout);
    json_print_string_locked(stdout, fingerprint);
    fprintf(stdout, ",\"flags\":%" PRIu32 ",\"changed\":%s,\"hostMismatch\":%s,\"legacy\":%s",
            flags, changed ? "true" : "false",
            (flags & VERIFY_CERT_FLAG_MISMATCH) != 0 ? "true" : "false",
            (flags & VERIFY_CERT_FLAG_LEGACY) != 0 ? "true" : "false");
    fputs(",\"oldSubject\":", stdout);
    json_print_string_locked(stdout, old_subject);
    fputs(",\"oldIssuer\":", stdout);
    json_print_string_locked(stdout, old_issuer);
    fputs(",\"oldFingerprint\":", stdout);
    json_print_string_locked(stdout, old_fingerprint);
    fputs("}\n", stdout);
    fflush(stdout);
    pthread_mutex_unlock(&g_output_mu);
}

/*
 * 所有证书（新证书与变化证书）都必须经控制通道由上层确认。
 * 返回 2 表示仅本次会话接受、不写入 FreeRDP 的 known_hosts；用户拒绝或取消返回 0。
 */
static DWORD request_certificate_decision(const char *host, uint16_t port, const char *common_name,
                                          const char *subject, const char *issuer,
                                          const char *fingerprint, DWORD flags, bool changed,
                                          const char *old_subject, const char *old_issuer,
                                          const char *old_fingerprint) {
    pthread_mutex_lock(&g_conn_mu);
    g_conn_cert_seq++;
    uint64_t request_id = g_conn_cert_seq;
    g_conn_cert_pending = true;
    g_conn_cert_has_decision = false;
    g_conn_cert_accept = false;
    pthread_mutex_unlock(&g_conn_mu);

    print_certificate_event(request_id, safe_str(host), port, safe_str(common_name), safe_str(subject),
                            safe_str(issuer), safe_str(fingerprint), (uint32_t)flags, changed,
                            safe_str(old_subject), safe_str(old_issuer), safe_str(old_fingerprint));

    pthread_mutex_lock(&g_conn_mu);
    while (!g_conn_cert_has_decision && !g_conn_cancel_requested) {
        pthread_cond_wait(&g_conn_cond, &g_conn_mu);
    }
    bool accept = g_conn_cert_has_decision && g_conn_cert_accept;
    if (!accept && !g_conn_cancel_requested) {
        g_conn_cert_rejected = true;
    }
    g_conn_cert_pending = false;
    g_conn_cert_has_decision = false;
    pthread_mutex_unlock(&g_conn_mu);
    return accept ? 2u : 0u;
}

static DWORD verify_certificate_ex(freerdp *instance, const char *host, UINT16 port,
                                   const char *common_name, const char *subject, const char *issuer,
                                   const char *fingerprint, DWORD flags) {
    (void)instance;
    return request_certificate_decision(host, (uint16_t)port, common_name, subject, issuer,
                                        fingerprint, flags, false, NULL, NULL, NULL);
}

static DWORD verify_changed_certificate_ex(freerdp *instance, const char *host, UINT16 port,
                                           const char *common_name, const char *subject,
                                           const char *issuer, const char *new_fingerprint,
                                           const char *old_subject, const char *old_issuer,
                                           const char *old_fingerprint, DWORD flags) {
    (void)instance;
    return request_certificate_decision(host, (uint16_t)port, common_name, subject, issuer,
                                        new_fingerprint, flags, true, old_subject, old_issuer,
                                        old_fingerprint);
}

static void note_dirty_rect(int left, int top, int right, int bottom) {
    if (g_ring.header != NULL) {
        if (left < 0) left = 0;
        if (top < 0) top = 0;
        if (right > (int)g_ring.header->width) right = (int)g_ring.header->width;
        if (bottom > (int)g_ring.header->height) bottom = (int)g_ring.header->height;
    }
    if (right <= left || bottom <= top) {
        return;
    }
    if (!g_dirty_valid) {
        g_dirty_x = (uint32_t)left;
        g_dirty_y = (uint32_t)top;
        g_dirty_w = (uint32_t)(right - left);
        g_dirty_h = (uint32_t)(bottom - top);
        g_dirty_valid = true;
        return;
    }
    int cur_left = (int)g_dirty_x;
    int cur_top = (int)g_dirty_y;
    int cur_right = cur_left + (int)g_dirty_w;
    int cur_bottom = cur_top + (int)g_dirty_h;
    if (left < cur_left) cur_left = left;
    if (top < cur_top) cur_top = top;
    if (right > cur_right) cur_right = right;
    if (bottom > cur_bottom) cur_bottom = bottom;
    g_dirty_x = (uint32_t)cur_left;
    g_dirty_y = (uint32_t)cur_top;
    g_dirty_w = (uint32_t)(cur_right - cur_left);
    g_dirty_h = (uint32_t)(cur_bottom - cur_top);
}

static void note_dirty_command_box(uint32_t left, uint32_t top, uint32_t right, uint32_t bottom) {
    if (right < left || bottom < top) {
        return;
    }
    /* RDP 坐标矩形的 right/bottom 通常为闭区间。 */
    if (left > (uint32_t)INT_MAX - 1 || top > (uint32_t)INT_MAX - 1 ||
        right > (uint32_t)INT_MAX - 2 || bottom > (uint32_t)INT_MAX - 2) {
        return;
    }
    note_dirty_rect((int)left, (int)top, (int)right + 1, (int)bottom + 1);
}

static BOOL dkm_set_bounds(rdpContext *context, const rdpBounds *bounds) {
    if (bounds != NULL) {
        note_dirty_rect(bounds->left, bounds->top, bounds->right, bounds->bottom);
    }
    if (g_gdi_set_bounds != NULL) {
        return g_gdi_set_bounds(context, bounds);
    }
    return TRUE;
}

static BOOL dkm_bitmap_update(rdpContext *context, const BITMAP_UPDATE *bitmap) {
    if (bitmap != NULL && bitmap->rectangles != NULL) {
        for (UINT32 i = 0; i < bitmap->number; i++) {
            const BITMAP_DATA *r = &bitmap->rectangles[i];
            note_dirty_command_box(r->destLeft, r->destTop, r->destRight, r->destBottom);
        }
    }
    if (g_gdi_bitmap_update != NULL) {
        return g_gdi_bitmap_update(context, bitmap);
    }
    return TRUE;
}

static BOOL dkm_surface_bits(rdpContext *context, const SURFACE_BITS_COMMAND *cmd) {
    if (cmd != NULL) {
        note_dirty_command_box(cmd->destLeft, cmd->destTop, cmd->destRight, cmd->destBottom);
    }
    if (g_gdi_surface_bits != NULL) {
        return g_gdi_surface_bits(context, cmd);
    }
    return TRUE;
}

static BOOL dkm_surface_frame_bits(rdpContext *context, const SURFACE_BITS_COMMAND *cmd,
                                   BOOL first, BOOL last, UINT32 frameId) {
    if (cmd != NULL) {
        note_dirty_command_box(cmd->destLeft, cmd->destTop, cmd->destRight, cmd->destBottom);
    }
    if (g_gdi_surface_frame_bits != NULL) {
        return g_gdi_surface_frame_bits(context, cmd, first, last, frameId);
    }
    return TRUE;
}

static bool acquire_ring_slot(dkm_frame_ring *ring, uint32_t *slot_index) {
    if (ring == NULL || ring->header == NULL || ring->slots == NULL || slot_index == NULL) {
        return false;
    }
    uint32_t count = ring->header->slot_count;
    if (count == 0 || count > DKM_RING_MAX_SLOTS) {
        return false;
    }
    for (uint32_t i = 0; i < count; i++) {
        uint32_t idx = (g_next_slot_hint + i) % count;
        uint32_t expected = DKM_RING_SLOT_FREE;
        if (__atomic_compare_exchange_n(&ring->slots[idx].state, &expected, DKM_RING_SLOT_WRITING,
                                        false, __ATOMIC_ACQUIRE, __ATOMIC_RELAXED)) {
            g_next_slot_hint = (idx + 1u) % count;
            *slot_index = idx;
            return true;
        }
    }
    return false;
}

static void report_frame_error_once(const char *message) {
    if (g_frame_error_reported) {
        return;
    }
    g_frame_error_reported = true;
    fprintf(stderr, "DockmoorRDPHelper: framebuffer: %s\n", message);
}

static bool publish_framebuffer_rect(uint32_t dx, uint32_t dy, uint32_t dw, uint32_t dh) {
    if (g_freerdp == NULL || g_freerdp->context == NULL) {
        return false;
    }
    rdpContext *ctx = g_freerdp->context;
    rdpGdi *gdi = ctx->gdi;
    dkm_ring_header *header = g_ring.header;
    if (gdi == NULL || gdi->primary_buffer == NULL || header == NULL || g_ring.slots == NULL) {
        report_frame_error_once("GDI primary buffer is not available");
        return false;
    }
    if (gdi->width != (INT32)header->width || gdi->height != (INT32)header->height ||
        gdi->stride != header->stride) {
        report_frame_error_once("GDI framebuffer geometry does not match shared ring");
        return false;
    }
    if ((uint64_t)gdi->stride * (uint64_t)header->height != header->slot_bytes) {
        report_frame_error_once("GDI framebuffer size does not match shared ring slot size");
        return false;
    }
    if (dx >= header->width || dy >= header->height) {
        return false;
    }
    if (dw == 0 || dw > header->width - dx) {
        dw = header->width - dx;
    }
    if (dh == 0 || dh > header->height - dy) {
        dh = header->height - dy;
    }

    pthread_mutex_lock(&g_ring_mu);
    uint32_t slot = 0;
    if (!acquire_ring_slot(&g_ring, &slot)) {
        g_frame_dropped++;
        pthread_mutex_unlock(&g_ring_mu);
        return false;
    }

    unsigned char *dst = (unsigned char *)g_ring.mapping + DKM_RING_DATA_OFFSET +
                         (uint64_t)slot * header->slot_bytes;
    size_t frame_bytes = (size_t)header->slot_bytes;
    memcpy(dst, gdi->primary_buffer, frame_bytes);

    struct timespec ts;
    (void)clock_gettime(CLOCK_MONOTONIC, &ts);
    uint64_t timestamp_ns = (uint64_t)ts.tv_sec * 1000000000ull + (uint64_t)ts.tv_nsec;
    uint64_t sequence = ++g_frame_sequence;

    dkm_slot_meta *meta = &g_ring.slots[slot];
    meta->flags = 0;
    meta->sequence = sequence;
    meta->dirty_x = dx;
    meta->dirty_y = dy;
    meta->dirty_width = dw;
    meta->dirty_height = dh;
    meta->timestamp_ns = timestamp_ns;
    meta->reserved0 = 0;
    __atomic_store_n(&meta->state, DKM_RING_SLOT_READY, __ATOMIC_RELEASE);
    pthread_mutex_unlock(&g_ring_mu);
    return true;
}

static BOOL dkm_end_paint(rdpContext *context) {
    if (g_gdi_end_paint != NULL) {
        if (!g_gdi_end_paint(context)) {
            return FALSE;
        }
    }
    rdpGdi *gdi = context != NULL ? context->gdi : NULL;
    dkm_ring_header *header = g_ring.header;
    if (gdi == NULL || gdi->primary_buffer == NULL || header == NULL) {
        return TRUE;
    }

    uint32_t dx = 0, dy = 0, dw = header->width, dh = header->height;
    if (g_dirty_valid) {
        dx = g_dirty_x;
        dy = g_dirty_y;
        dw = g_dirty_w;
        dh = g_dirty_h;
    } else if (gdi->primary != NULL && gdi->primary->hdc != NULL &&
               gdi->primary->hdc->hwnd != NULL && gdi->primary->hdc->hwnd->invalid != NULL) {
        HGDI_RGN inv = gdi->primary->hdc->hwnd->invalid;
        if (!inv->null && inv->w > 0 && inv->h > 0 && inv->x >= 0 && inv->y >= 0) {
            dx = (uint32_t)inv->x;
            dy = (uint32_t)inv->y;
            dw = (uint32_t)inv->w;
            dh = (uint32_t)inv->h;
        }
    }
    if (g_dirty_valid) {
        g_dirty_valid = false;
        g_dirty_x = g_dirty_y = g_dirty_w = g_dirty_h = 0;
    }
    if (!publish_framebuffer_rect(dx, dy, dw, dh)) {
        /* 发布失败（通常是消费者太慢导致无空闲槽位）：保留脏区，下次合并后再发布。 */
        if (dx != 0 || dy != 0 || dw != header->width || dh != header->height) {
            note_dirty_rect((int)dx, (int)dy, (int)(dx + dw), (int)(dy + dh));
        }
    }
    return TRUE;
}

static int init_freerdp(char *err, size_t err_size) {
    if (g_freerdp != NULL) {
        return 0;
    }
    freerdp *instance = freerdp_new();
    if (instance == NULL) {
        set_error(err, err_size, "freerdp_new returned NULL");
        return -1;
    }
    if (!freerdp_context_new(instance)) {
        freerdp_free(instance);
        set_error(err, err_size, "freerdp_context_new failed");
        return -1;
    }
    if (instance->context == NULL || instance->context->settings == NULL) {
        freerdp_context_free(instance);
        freerdp_free(instance);
        set_error(err, err_size, "FreeRDP settings were not created");
        return -1;
    }
    instance->VerifyCertificateEx = verify_certificate_ex;
    instance->VerifyChangedCertificateEx = verify_changed_certificate_ex;
    g_freerdp = instance;
    return 0;
}

static bool init_gdi_framebuffer(char *err, size_t err_size) {
    if (g_freerdp == NULL || g_freerdp->context == NULL) {
        set_error(err, err_size, "FreeRDP context is not initialized");
        return false;
    }
    if (g_freerdp->context->gdi == NULL) {
        if (!gdi_init(g_freerdp, PIXEL_FORMAT_BGRA32) || g_freerdp->context->gdi == NULL ||
            g_freerdp->context->gdi->primary_buffer == NULL) {
            if (g_freerdp->context->gdi != NULL) {
                gdi_free(g_freerdp);
            }
            set_error(err, err_size, "gdi_init failed (offscreen framebuffer unavailable)");
            return false;
        }
    }
    rdpGdi *gdi = g_freerdp->context->gdi;
    if (g_ring.header != NULL &&
        (gdi->width != (INT32)g_ring.header->width ||
         gdi->height != (INT32)g_ring.header->height ||
         gdi->stride != g_ring.header->stride ||
         (uint64_t)gdi->stride * (uint64_t)gdi->height != g_ring.header->slot_bytes)) {
        set_error(err, err_size, "GDI framebuffer geometry does not match shared ring");
        return false;
    }
    rdpUpdate *update = g_freerdp->context->update;
    if (update != NULL) {
        g_gdi_end_paint = update->EndPaint;
        g_gdi_bitmap_update = update->BitmapUpdate;
        g_gdi_surface_bits = update->SurfaceBits;
        g_gdi_surface_frame_bits = update->SurfaceFrameBits;
        g_gdi_set_bounds = update->SetBounds;
        update->EndPaint = dkm_end_paint;
        update->BitmapUpdate = dkm_bitmap_update;
        update->SurfaceBits = dkm_surface_bits;
        update->SurfaceFrameBits = dkm_surface_frame_bits;
        update->SetBounds = dkm_set_bounds;
    }
    return true;
}

static void classify_connect_error(UINT32 last_error, char *code, size_t code_size,
                                   const char *name, const char *error_string,
                                   const char *category, const char *description) {
    const char *mapped = "connect_failed";
    switch (last_error) {
        case FREERDP_ERROR_TLS_CONNECT_FAILED:
            mapped = "tls_failed";
            break;
        case FREERDP_ERROR_SECURITY_NEGO_CONNECT_FAILED:
            mapped = "security_negotiation_failed";
            break;
        case FREERDP_ERROR_AUTHENTICATION_FAILED:
        case FREERDP_ERROR_CONNECT_LOGON_FAILURE:
        case FREERDP_ERROR_CONNECT_WRONG_PASSWORD:
        case FREERDP_ERROR_CONNECT_ACCESS_DENIED:
        case FREERDP_ERROR_CONNECT_NO_OR_MISSING_CREDENTIALS:
        case FREERDP_ERROR_CONNECT_ACCOUNT_DISABLED:
        case FREERDP_ERROR_CONNECT_ACCOUNT_LOCKED_OUT:
        case FREERDP_ERROR_CONNECT_ACCOUNT_EXPIRED:
        case FREERDP_ERROR_CONNECT_ACCOUNT_RESTRICTION:
        case FREERDP_ERROR_CONNECT_PASSWORD_EXPIRED:
        case FREERDP_ERROR_CONNECT_PASSWORD_CERTAINLY_EXPIRED:
        case FREERDP_ERROR_CONNECT_PASSWORD_MUST_CHANGE:
        case FREERDP_ERROR_CONNECT_LOGON_TYPE_NOT_GRANTED:
        case FREERDP_ERROR_INSUFFICIENT_PRIVILEGES:
            mapped = "authentication_failed";
            break;
        case FREERDP_ERROR_DNS_ERROR:
        case FREERDP_ERROR_DNS_NAME_NOT_FOUND:
            mapped = "dns_failed";
            break;
        case FREERDP_ERROR_CONNECT_FAILED:
        case FREERDP_ERROR_CONNECT_TRANSPORT_FAILED:
            mapped = "connection_failed";
            break;
        case FREERDP_ERROR_CONNECT_CANCELLED:
            mapped = "connect_cancelled";
            break;
        default:
            break;
    }
    (void)snprintf(code, code_size, "%s", mapped);
    (void)code;
    (void)name;
    (void)error_string;
    (void)category;
    (void)description;
}

static void *connect_worker(void *arg) {
    dkm_connect_request *req = (dkm_connect_request *)arg;
    char err[512] = {0};
    bool configured = configure_freerdp(req, err, sizeof(err));
    if (!configured) {
        pthread_mutex_lock(&g_conn_mu);
        bool cancelled = g_conn_cancel_requested;
        pthread_mutex_unlock(&g_conn_mu);
        if (!cancelled) {
            send_connect_failed_event("settings_failed", err, 0, "", err, "config");
        }
        free(req);
        return NULL;
    }

    if (freerdp_connect(g_freerdp)) {
        rdpSettings *s = g_freerdp->context->settings;
        UINT32 protocol = freerdp_settings_get_uint32(s, FreeRDP_SelectedProtocol);
        const char *security = protocol_security_name(protocol);
        bool allowed = protocol == DKM_PROTOCOL_SSL || protocol == DKM_PROTOCOL_HYBRID ||
                       protocol == DKM_PROTOCOL_HYBRID_EX;

        if (!allowed) {
            (void)freerdp_disconnect(g_freerdp);
            if (protocol == DKM_PROTOCOL_RDP) {
                send_connect_failed_event(
                    "insecure_security_rejected",
                    "server selected legacy RDP Security, which is disabled", 0, "", "", "");
            } else {
                char message[160];
                (void)snprintf(message, sizeof(message),
                               "server selected unsupported security protocol %" PRIu32, protocol);
                send_connect_failed_event("unsupported_security", message, 0, "", "", "");
            }
        } else {
            UINT32 width = freerdp_settings_get_uint32(s, FreeRDP_DesktopWidth);
            UINT32 height = freerdp_settings_get_uint32(s, FreeRDP_DesktopHeight);
            UINT32 color_depth = freerdp_settings_get_uint32(s, FreeRDP_ColorDepth);
            char gdi_err[256] = {0};
            if (!init_gdi_framebuffer(gdi_err, sizeof(gdi_err))) {
                (void)freerdp_disconnect(g_freerdp);
                pthread_mutex_lock(&g_conn_mu);
                bool cancelled = g_conn_cancel_requested;
                pthread_mutex_unlock(&g_conn_mu);
                if (!cancelled) {
                    send_connect_failed_event("framebuffer_failed", gdi_err, 0, "", "", "framebuffer");
                }
                free(req);
                return NULL;
            }
            pthread_mutex_lock(&g_conn_mu);
            bool cancelled = g_conn_cancel_requested;
            if (!cancelled) {
                g_conn_active = true;
            }
            pthread_mutex_unlock(&g_conn_mu);
            if (!cancelled) {
                send_connected_event(req, protocol, security, width, height, color_depth);
                if (g_ring.header != NULL) {
                    (void)publish_framebuffer_rect(0, 0, g_ring.header->width, g_ring.header->height);
                }
                bool disconnected = false;
                for (;;) {
                    pthread_mutex_lock(&g_conn_mu);
                    bool stop = g_conn_cancel_requested;
                    pthread_mutex_unlock(&g_conn_mu);
                    if (stop) {
                        break;
                    }
                    rdpContext *ctx = g_freerdp->context;
                    if (ctx == NULL) {
                        disconnected = true;
                        break;
                    }
                    HANDLE events[64];
                    pthread_mutex_lock(&g_freerdp_mu);
                    DWORD count = freerdp_get_event_handles(ctx, events, 64);
                    pthread_mutex_unlock(&g_freerdp_mu);
                    if (count == 0) {
                        disconnected = true;
                        break;
                    }
                    DWORD status = WaitForMultipleObjects(count, events, FALSE, 10);
                    if (status == WAIT_FAILED) {
                        disconnected = true;
                        break;
                    }
                    pthread_mutex_lock(&g_freerdp_mu);
                    BOOL ok = freerdp_check_event_handles(ctx);
                    pthread_mutex_unlock(&g_freerdp_mu);
                    if (!ok) {
                        disconnected = true;
                        break;
                    }
                }
                if (disconnected) {
                    pthread_mutex_lock(&g_freerdp_mu);
                    (void)freerdp_disconnect(g_freerdp);
                    pthread_mutex_unlock(&g_freerdp_mu);
                }
            }
            pthread_mutex_lock(&g_conn_mu);
            g_conn_active = false;
            pthread_mutex_unlock(&g_conn_mu);
        }
    } else {
        rdpContext *ctx = g_freerdp != NULL ? g_freerdp->context : NULL;
        UINT32 last_error = freerdp_get_last_error(ctx);
        const char *name = freerdp_get_last_error_name(last_error);
        const char *text = freerdp_get_last_error_string(last_error);
        const char *category = freerdp_get_last_error_category(last_error);
        const char *description = ctx != NULL ? ctx->errorDescription : NULL;
        if (last_error != 0 && description != NULL && description[0] != '\0') {
            /* ctx->errorDescription 已包含 FreeRDP 的扩展描述，直接使用，避免重复拼接。 */
        }
        char code[64];
        classify_connect_error(last_error, code, sizeof(code), safe_str(name), safe_str(text),
                               safe_str(category), safe_str(description));
        char message[768];
        pthread_mutex_lock(&g_conn_mu);
        bool cancelled = g_conn_cancel_requested;
        bool cert_rejected = g_conn_cert_rejected;
        pthread_mutex_unlock(&g_conn_mu);
        if (cert_rejected) {
            (void)snprintf(code, sizeof(code), "certificate_rejected");
            (void)snprintf(message, sizeof(message), "Server certificate was rejected by user");
        } else if (last_error == FREERDP_ERROR_SECURITY_NEGO_CONNECT_FAILED) {
            (void)snprintf(message, sizeof(message),
                           "RDP security negotiation failed: server only offered legacy RDP "
                           "Security or an unsupported scheme; NLA/TLS is required");
        } else if (description != NULL && description[0] != '\0') {
            (void)snprintf(message, sizeof(message), "%s", description);
        } else if (last_error != 0 && text != NULL && text[0] != '\0') {
            (void)snprintf(message, sizeof(message), "RDP connection failed: %s", text);
        } else if (last_error != 0) {
            (void)snprintf(message, sizeof(message), "RDP connection failed (error 0x%08" PRIx32 ")",
                           last_error);
        } else {
            (void)snprintf(message, sizeof(message),
                           "RDP connection failed: server unreachable or rejected the connection");
        }
        if (!cancelled) {
            send_connect_failed_event(code, message, last_error, safe_str(name), safe_str(text),
                                      safe_str(category));
        }
    }
    free(req);
    return NULL;
}

static void stop_connect_worker(void) {
    pthread_mutex_lock(&g_conn_mu);
    g_conn_cancel_requested = true;
    g_conn_cert_has_decision = false;
    g_conn_cert_pending = false;
    pthread_cond_broadcast(&g_conn_cond);
    bool started = g_conn_thread_started;
    bool active = g_conn_active;
    pthread_mutex_unlock(&g_conn_mu);

    if (started && !active && g_freerdp != NULL && g_freerdp->context != NULL) {
        freerdp_abort_connect_context(g_freerdp->context);
    }
    if (started) {
        (void)pthread_join(g_conn_thread, NULL);
        pthread_mutex_lock(&g_conn_mu);
        g_conn_thread_started = false;
        pthread_mutex_unlock(&g_conn_mu);
    }
    if (active && g_freerdp != NULL) {
        pthread_mutex_lock(&g_freerdp_mu);
        (void)freerdp_disconnect(g_freerdp);
        pthread_mutex_unlock(&g_freerdp_mu);
        pthread_mutex_lock(&g_conn_mu);
        g_conn_active = false;
        pthread_mutex_unlock(&g_conn_mu);
    }
}

static void cleanup_all(void) {
    stop_connect_worker();
    dkm_frame_ring_destroy(&g_ring);
    if (g_freerdp != NULL) {
        if (g_freerdp->context != NULL && g_freerdp->context->gdi != NULL) {
            gdi_free(g_freerdp);
        }
        freerdp_context_free(g_freerdp);
        freerdp_free(g_freerdp);
        g_freerdp = NULL;
    }
    clear_secret();
}

static int run_self_test(const dkm_options *opts) {
    char err[256] = {0};
    if (init_freerdp(err, sizeof(err)) != 0) {
        fprintf(stderr, "DockmoorRDPHelper self-test: FreeRDP init failed: %s\n", err);
        return 1;
    }
    if (dkm_frame_ring_create(&g_ring, opts->ring_dir, 320, 200, 3, err, sizeof(err)) != 0) {
        fprintf(stderr, "DockmoorRDPHelper self-test: ring create failed: %s\n", err);
        cleanup_all();
        return 1;
    }
    const dkm_ring_header *header = g_ring.header;
    if (header->magic != DKM_RING_MAGIC || header->version != DKM_RING_VERSION ||
        header->slot_count != 3 || header->width != 320 || header->height != 200 ||
        header->stride != 320 * 4 || header->slot_bytes != 320ull * 200ull * 4ull ||
        header->total_bytes != g_ring.mapping_size) {
        fprintf(stderr, "DockmoorRDPHelper self-test: ring header validation failed\n");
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
        fprintf(stderr, "DockmoorRDPHelper self-test: ring mapping write failed\n");
        cleanup_all();
        return 1;
    }
    char path_copy[PATH_MAX];
    (void)snprintf(path_copy, sizeof(path_copy), "%s", g_ring.path);
    cleanup_all();
    if (access(path_copy, F_OK) == 0) {
        fprintf(stderr, "DockmoorRDPHelper self-test: ring file was not unlinked\n");
        return 1;
    }
    printf("DockmoorRDPHelper %s self-test ok (FreeRDP %s, protocol %d)\n",
           DKM_HELPER_VERSION, freerdp_version_string(), DKM_HELPER_PROTOCOL);
    return 0;
}

static bool current_input_context(rdpContext **out_context) {
    if (out_context == NULL) {
        return false;
    }
    pthread_mutex_lock(&g_conn_mu);
    bool active = g_conn_active && !g_conn_cancel_requested;
    pthread_mutex_unlock(&g_conn_mu);
    if (!active || g_freerdp == NULL || g_freerdp->context == NULL ||
        g_freerdp->context->input == NULL) {
        return false;
    }
    *out_context = g_freerdp->context;
    return true;
}

static bool send_keyboard_input(uint8_t scancode, bool down, bool extended) {
    rdpContext *ctx = NULL;
    if (!current_input_context(&ctx)) {
        return false;
    }
    UINT16 flags = 0;
    if (!down) {
        flags |= KBD_FLAGS_RELEASE;
    }
    if (extended) {
        flags |= KBD_FLAGS_EXTENDED;
    }
    pthread_mutex_lock(&g_freerdp_mu);
    bool ok = false;
    if (!freerdp_shall_disconnect_context(ctx)) {
        ok = freerdp_input_send_keyboard_event(ctx->input, flags, scancode) ? true : false;
    }
    pthread_mutex_unlock(&g_freerdp_mu);
    return ok;
}

static bool send_unicode_input(uint16_t codepoint, bool down) {
    rdpContext *ctx = NULL;
    if (!current_input_context(&ctx)) {
        return false;
    }
    UINT16 flags = down ? 0 : KBD_FLAGS_RELEASE;
    pthread_mutex_lock(&g_freerdp_mu);
    bool ok = false;
    if (!freerdp_shall_disconnect_context(ctx)) {
        ok = freerdp_input_send_unicode_keyboard_event(ctx->input, flags, codepoint) ? true : false;
    }
    pthread_mutex_unlock(&g_freerdp_mu);
    return ok;
}

static bool mouse_action_flags(const char *action, int wheel_delta, UINT16 *flags) {
    if (action == NULL || flags == NULL) {
        return false;
    }
    if (strcmp(action, "move") == 0) {
        *flags = PTR_FLAGS_MOVE;
        return true;
    }
    if (strcmp(action, "left_down") == 0) {
        *flags = PTR_FLAGS_DOWN | PTR_FLAGS_BUTTON1;
        return true;
    }
    if (strcmp(action, "left_up") == 0) {
        *flags = PTR_FLAGS_BUTTON1;
        return true;
    }
    if (strcmp(action, "right_down") == 0) {
        *flags = PTR_FLAGS_DOWN | PTR_FLAGS_BUTTON2;
        return true;
    }
    if (strcmp(action, "right_up") == 0) {
        *flags = PTR_FLAGS_BUTTON2;
        return true;
    }
    if (strcmp(action, "middle_down") == 0) {
        *flags = PTR_FLAGS_DOWN | PTR_FLAGS_BUTTON3;
        return true;
    }
    if (strcmp(action, "middle_up") == 0) {
        *flags = PTR_FLAGS_BUTTON3;
        return true;
    }
    if (strcmp(action, "wheel") == 0) {
        if (wheel_delta == 0 || wheel_delta < -4 || wheel_delta > 4) {
            return false;
        }
        unsigned int magnitude = (unsigned int)(wheel_delta < 0 ? -wheel_delta : wheel_delta) * 120u;
        UINT16 wflags = PTR_FLAGS_WHEEL;
        if (wheel_delta < 0) {
            wflags |= PTR_FLAGS_WHEEL_NEGATIVE;
        }
        wflags |= (UINT16)(magnitude & WheelRotationMask);
        *flags = wflags;
        return true;
    }
    return false;
}

static bool send_mouse_input(const char *action, int wheel_delta, int x, int y) {
    UINT16 flags = 0;
    if (!mouse_action_flags(action, wheel_delta, &flags)) {
        return false;
    }
    if (x < 0 || y < 0 || g_ring.header == NULL || x >= (int)g_ring.header->width ||
        y >= (int)g_ring.header->height) {
        return false;
    }
    rdpContext *ctx = NULL;
    if (!current_input_context(&ctx)) {
        return false;
    }
    pthread_mutex_lock(&g_freerdp_mu);
    bool ok = false;
    if (!freerdp_shall_disconnect_context(ctx)) {
        ok = freerdp_input_send_mouse_event(ctx->input, flags, (UINT16)x, (UINT16)y) ? true : false;
    }
    pthread_mutex_unlock(&g_freerdp_mu);
    return ok;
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
        printf("DockmoorRDPHelper %s (protocol %d, FreeRDP %s)\n", DKM_HELPER_VERSION,
               DKM_HELPER_PROTOCOL, freerdp_version_string());
        return 0;
    }
    if (opts.self_test) {
        return run_self_test(&opts);
    }

    /* 降低 FreeRDP 自身日志噪音；连接失败信息通过 last_error 与 errorDescription 回传。 */
    WLog_SetLogLevel(WLog_GetRoot(), WLOG_ERROR);

    const char *config_env = getenv("XDG_CONFIG_HOME");
    if (config_env != NULL && config_env[0] != '\0') {
        if (config_env[0] != '/' || strlen(config_env) >= sizeof(g_config_dir) ||
            has_control_or_quote(config_env)) {
            send_startup_error("invalid_config", "XDG_CONFIG_HOME must be an absolute safe path");
            return 1;
        }
        (void)snprintf(g_config_dir, sizeof(g_config_dir), "%s", config_env);
    }

    if (read_secret_from_fd3() != 0) {
        send_startup_error("secret_channel_failed", "invalid secret frame on fd 3");
        return 1;
    }
    if (init_freerdp(err, sizeof(err)) != 0) {
        send_startup_error("freerdp_init_failed", err);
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
            send_reply("pong", id, true, NULL);
        } else if (strcmp(command, "shutdown") == 0) {
            stop_connect_worker();
            send_reply("bye", id, true, NULL);
            cleanup_all();
            return 0;
        } else if (strcmp(command, "connect") == 0) {
            if (!initialized) {
                send_command_error(id, "not_initialized", "helper is not initialized");
                continue;
            }
            dkm_connect_request *req = calloc(1, sizeof(*req));
            if (req == NULL) {
                send_command_error(id, "out_of_memory", "failed to allocate connect request");
                continue;
            }
            long port_value = 0;
            bool ok = json_get_string(line, "host", req->host, sizeof(req->host)) &&
                      json_get_string(line, "username", req->username, sizeof(req->username)) &&
                      json_get_int(line, "port", &port_value) && port_value >= 1 &&
                      port_value <= 65535;
            if (ok) {
                req->port = (uint16_t)port_value;
                if (!json_get_string(line, "domain", req->domain, sizeof(req->domain))) {
                    req->domain[0] = '\0';
                }
                if (req->host[0] == '\0' || req->username[0] == '\0' ||
                    has_control_or_quote(req->host) || has_control_or_quote(req->username) ||
                    has_control_or_quote(req->domain)) {
                    ok = false;
                }
            }
            if (!ok) {
                free(req);
                send_command_error(id, "invalid_connect_request",
                                   "connect requires valid host, port, username and domain");
                continue;
            }
            pthread_mutex_lock(&g_conn_mu);
            if (g_conn_used) {
                pthread_mutex_unlock(&g_conn_mu);
                free(req);
                send_command_error(id, "connect_already_started",
                                   "helper only supports one RDP connection attempt");
                continue;
            }
            g_conn_used = true;
            g_conn_cert_rejected = false;
            pthread_mutex_unlock(&g_conn_mu);
            send_reply("accepted", id, true, "1");
            pthread_mutex_lock(&g_conn_mu);
            g_conn_thread_started =
                pthread_create(&g_conn_thread, NULL, connect_worker, req) == 0;
            bool started = g_conn_thread_started;
            pthread_mutex_unlock(&g_conn_mu);
            if (!started) {
                free(req);
                send_connect_failed_event("thread_failed", "failed to start RDP connect thread", 0,
                                          "", "", "");
            }
        } else if (strcmp(command, "input_key") == 0) {
            if (!initialized) {
                send_command_error(id, "not_initialized", "helper is not initialized");
                continue;
            }
            long scancode = 0;
            bool down = false;
            bool extended = false;
            (void)json_get_bool(line, "extended", &extended);
            if (!json_get_int(line, "scancode", &scancode) || scancode <= 0 || scancode > 255 ||
                !json_get_bool(line, "down", &down)) {
                send_command_error(id, "invalid_input_key",
                                   "input_key requires scancode (1..255) and down");
                continue;
            }
            if (!send_keyboard_input((uint8_t)scancode, down, extended)) {
                send_command_error(id, "input_failed", "keyboard input requires an active connection");
                continue;
            }
            send_reply("input_ok", id, true, NULL);
        } else if (strcmp(command, "input_unicode") == 0) {
            if (!initialized) {
                send_command_error(id, "not_initialized", "helper is not initialized");
                continue;
            }
            long codepoint = 0;
            bool down = false;
            if (!json_get_int(line, "codepoint", &codepoint) || codepoint <= 0 ||
                codepoint > 65535 || (codepoint >= 0xD800 && codepoint <= 0xDFFF) ||
                !json_get_bool(line, "down", &down)) {
                send_command_error(id, "invalid_input_unicode",
                                   "input_unicode requires codepoint (1..65535) and down");
                continue;
            }
            if (!send_unicode_input((uint16_t)codepoint, down)) {
                send_command_error(id, "input_failed", "unicode input requires an active connection");
                continue;
            }
            send_reply("input_ok", id, true, NULL);
        } else if (strcmp(command, "input_mouse") == 0) {
            if (!initialized) {
                send_command_error(id, "not_initialized", "helper is not initialized");
                continue;
            }
            char action[32] = {0};
            long x = 0;
            long y = 0;
            long wheel_delta = 0;
            (void)json_get_int(line, "wheelDelta", &wheel_delta);
            if (!json_get_string(line, "action", action, sizeof(action)) ||
                !json_get_int(line, "x", &x) || !json_get_int(line, "y", &y) ||
                has_control_or_quote(action)) {
                send_command_error(id, "invalid_input_mouse",
                                   "input_mouse requires action, x and y");
                continue;
            }
            if (x < 0 || y < 0 || x > 65535 || y > 65535 ||
                !send_mouse_input(action, (int)wheel_delta, (int)x, (int)y)) {
                send_command_error(id, "input_failed",
                                   "mouse input failed or requires an active connection");
                continue;
            }
            send_reply("input_ok", id, true, NULL);
        } else if (strcmp(command, "cert_decision") == 0) {
            if (!initialized) {
                send_command_error(id, "not_initialized", "helper is not initialized");
                continue;
            }
            long request_id = 0;
            bool accept = false;
            if (!json_get_int(line, "requestId", &request_id) || request_id <= 0 ||
                !json_get_bool(line, "accept", &accept)) {
                send_command_error(id, "invalid_cert_decision",
                                   "cert_decision requires requestId and accept");
                continue;
            }
            pthread_mutex_lock(&g_conn_mu);
            bool matched = g_conn_cert_pending && (uint64_t)request_id == g_conn_cert_seq;
            if (matched) {
                g_conn_cert_accept = accept;
                g_conn_cert_has_decision = true;
                pthread_cond_broadcast(&g_conn_cond);
            }
            pthread_mutex_unlock(&g_conn_mu);
            if (!matched) {
                send_command_error(id, "stale_cert_decision",
                                   "no pending certificate request with that requestId");
            }
        } else {
            send_command_error(id, "unknown_command", "unknown command");
        }
    }
}
