/*
 * vnc_test_server.c — H2 验证用的本机 LibVNCServer 测试服务器。
 *
 * 仅绑定 127.0.0.1，提供真实 RFB 3.8 协议：可选 VNCAuth 密码认证、Raw 编码、
 * 320x200 等指定分辨率、周期性更新 80x60 起点的 20x20 区域，并把收到的键鼠事件写入事件文件。
 * 仅用于 Dockmoor VNC helper 的自动化验证，不随 App 分发。
 */
#include <arpa/inet.h>
#include <errno.h>
#include <rfb/rfb.h>
#include <stdarg.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

static FILE *g_events = NULL;

static void log_event(const char *fmt, ...) {
    if (g_events == NULL) {
        return;
    }
    va_list args;
    va_start(args, fmt);
    (void)vfprintf(g_events, fmt, args);
    va_end(args);
    (void)fputc('\n', g_events);
    (void)fflush(g_events);
}

static void on_key(rfbBool down, rfbKeySym key, rfbClientPtr cl) {
    (void)cl;
    log_event("key %s %u", down ? "down" : "up", (unsigned int)key);
}

static void on_pointer(int mask, int x, int y, rfbClientPtr cl) {
    (void)cl;
    log_event("pointer %d %d %d", mask, x, y);
}

static void fill_base(uint32_t *pixels, int width, int height) {
    for (int y = 0; y < height; y++) {
        for (int x = 0; x < width; x++) {
            uint32_t r = (uint32_t)(x & 0xFF);
            uint32_t g = (uint32_t)(y & 0xFF);
            uint32_t b = 64u;
            pixels[y * width + x] = (r << 16) | (g << 8) | b;
        }
    }
}

static void fill_block(uint32_t *pixels, int width, int height, int bx, int by, int bw, int bh,
                       uint32_t color) {
    for (int y = by; y < by + bh && y < height; y++) {
        if (y < 0) {
            continue;
        }
        for (int x = bx; x < bx + bw && x < width; x++) {
            if (x < 0) {
                continue;
            }
            pixels[y * width + x] = color;
        }
    }
}

int main(int argc, char **argv) {
    int port = 5900;
    int width = 320;
    int height = 200;
    const char *events_path = NULL;
    const char *ready_path = NULL;
    const char *password = NULL;

    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "--port") == 0 && i + 1 < argc) {
            port = atoi(argv[++i]);
        } else if (strcmp(argv[i], "--width") == 0 && i + 1 < argc) {
            width = atoi(argv[++i]);
        } else if (strcmp(argv[i], "--height") == 0 && i + 1 < argc) {
            height = atoi(argv[++i]);
        } else if (strcmp(argv[i], "--password") == 0 && i + 1 < argc) {
            password = argv[++i];
        } else if (strcmp(argv[i], "--events-file") == 0 && i + 1 < argc) {
            events_path = argv[++i];
        } else if (strcmp(argv[i], "--ready-file") == 0 && i + 1 < argc) {
            ready_path = argv[++i];
        } else {
            fprintf(stderr, "vnc_test_server: unknown argument %s\n", argv[i]);
            return 2;
        }
    }
    if (port < 1 || port > 65535 || width < 16 || width > 4096 || height < 16 || height > 4096) {
        fprintf(stderr, "vnc_test_server: invalid port/width/height\n");
        return 2;
    }
    if (events_path != NULL) {
        g_events = fopen(events_path, "w");
        if (g_events == NULL) {
            fprintf(stderr, "vnc_test_server: open events file: %s\n", strerror(errno));
            return 1;
        }
    }
    if (password != NULL && strlen(password) > 127) {
        fprintf(stderr, "vnc_test_server: password too long\n");
        return 2;
    }

    int dummy_argc = 1;
    char *dummy_argv[] = {(char *)"DockmoorVNCtestServer", NULL};
    rfbScreenInfoPtr screen =
        rfbGetScreen(&dummy_argc, dummy_argv, width, height, 8, 3, 4);
    if (screen == NULL) {
        fprintf(stderr, "vnc_test_server: rfbGetScreen failed\n");
        return 1;
    }
    screen->port = port;
    screen->listenInterface = htonl(INADDR_LOOPBACK);
    screen->ipv6port = port;
    screen->listen6Interface = (char *)"::1";
    screen->alwaysShared = TRUE;
    screen->desktopName = "Dockmoor VNC Test Server";
    screen->serverFormat.bitsPerPixel = 32;
    screen->serverFormat.depth = 24;
    screen->serverFormat.bigEndian = 0;
    screen->serverFormat.trueColour = 1;
    screen->serverFormat.redMax = 255;
    screen->serverFormat.greenMax = 255;
    screen->serverFormat.blueMax = 255;
    screen->serverFormat.redShift = 16;
    screen->serverFormat.greenShift = 8;
    screen->serverFormat.blueShift = 0;
    screen->kbdAddEvent = on_key;
    screen->ptrAddEvent = on_pointer;

    static char *passwords[2] = {NULL, NULL};
    if (password != NULL) {
        static char password_buffer[128];
        (void)snprintf(password_buffer, sizeof(password_buffer), "%s", password);
        passwords[0] = password_buffer;
        screen->authPasswdData = passwords;
        screen->passwordCheck = rfbCheckPasswordByList;
    }

    size_t pixels_count = (size_t)width * (size_t)height;
    uint32_t *pixels = (uint32_t *)calloc(pixels_count, sizeof(uint32_t));
    if (pixels == NULL) {
        fprintf(stderr, "vnc_test_server: allocate framebuffer failed\n");
        return 1;
    }
    fill_base(pixels, width, height);
    screen->frameBuffer = (char *)pixels;
    rfbInitServer(screen);

    if (ready_path != NULL) {
        FILE *ready = fopen(ready_path, "w");
        if (ready != NULL) {
            fputs("ready\n", ready);
            (void)fflush(ready);
            (void)fclose(ready);
        }
    }

    /* LibVNCServer 0.9.15 的 rfbProcessEvents 单线程手动循环在本机不处理新连接，
     * 改用其后台事件线程；主线程每 80ms 更新 80x60 起点的 20x20 区域并标记为脏。 */
    rfbRunEventLoop(screen, 5000, TRUE);

    bool toggled = false;
    for (;;) {
        (void)usleep(80000);
        toggled = !toggled;
        /* 亮红 / 亮绿交替，便于客户端断言 (80,60) 像素发生变化；避开左上角光标软绘制区域。 */
        fill_block(pixels, width, height, 80, 60, 20, 20,
                   toggled ? 0x00FF0000u : 0x0000FF00u);
        rfbMarkRectAsModified(screen, 80, 60, 100, 80);
    }
    return 0;
}