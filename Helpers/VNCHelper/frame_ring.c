#include "frame_ring.h"

#include <errno.h>
#include <fcntl.h>
#include <stdarg.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <time.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>

#if defined(__BYTE_ORDER__) && defined(__ORDER_LITTLE_ENDIAN__) && \
    __BYTE_ORDER__ != __ORDER_LITTLE_ENDIAN__
#error "Dockmoor VNC frame ring v1 requires a little-endian target"
#endif

_Static_assert(sizeof(dkm_ring_header) == DKM_RING_HEADER_SIZE, "ring header size");
_Static_assert(sizeof(dkm_slot_meta) == DKM_RING_SLOT_META_SIZE, "slot meta size");
_Static_assert(offsetof(dkm_ring_header, slot_bytes) == 40, "slot_bytes offset");
_Static_assert(offsetof(dkm_ring_header, total_bytes) == 48, "total_bytes offset");
_Static_assert(offsetof(dkm_ring_header, flags) == 56, "flags offset");
_Static_assert(offsetof(dkm_slot_meta, sequence) == 8, "sequence offset");
_Static_assert(offsetof(dkm_slot_meta, dirty_x) == 16, "dirty_x offset");
_Static_assert(offsetof(dkm_slot_meta, timestamp_ns) == 32, "timestamp_ns offset");

static void set_error(char *err, size_t err_size, const char *fmt, ...) {
    if (err == NULL || err_size == 0) {
        return;
    }
    va_list args;
    va_start(args, fmt);
    (void)vsnprintf(err, err_size, fmt, args);
    va_end(args);
}

void dkm_frame_ring_destroy(dkm_frame_ring *ring) {
    if (ring == NULL) {
        return;
    }
    if (ring->mapping != NULL && ring->mapping != MAP_FAILED) {
        (void)munmap(ring->mapping, ring->mapping_size);
    }
    ring->mapping = NULL;
    ring->mapping_size = 0;
    if (ring->fd >= 0) {
        (void)close(ring->fd);
        ring->fd = -1;
    }
    if (ring->path[0] != '\0') {
        (void)unlink(ring->path);
        ring->path[0] = '\0';
    }
    ring->header = NULL;
    ring->slots = NULL;
}

int dkm_frame_ring_create(dkm_frame_ring *ring, const char *dir,
                          uint32_t width, uint32_t height, uint32_t slots,
                          char *err, size_t err_size) {
    if (ring == NULL) {
        set_error(err, err_size, "ring is null");
        return -1;
    }
    memset(ring, 0, sizeof(*ring));
    ring->fd = -1;

    if (dir == NULL || dir[0] == '\0') {
        set_error(err, err_size, "ring directory is empty");
        return -1;
    }
    if (width == 0 || width > DKM_RING_MAX_WIDTH) {
        set_error(err, err_size, "width %u out of range 1..%u", width, DKM_RING_MAX_WIDTH);
        return -1;
    }
    if (height == 0 || height > DKM_RING_MAX_HEIGHT) {
        set_error(err, err_size, "height %u out of range 1..%u", height, DKM_RING_MAX_HEIGHT);
        return -1;
    }
    if (slots == 0 || slots > DKM_RING_MAX_SLOTS) {
        set_error(err, err_size, "slots %u out of range 1..%u", slots, DKM_RING_MAX_SLOTS);
        return -1;
    }

    uint64_t stride64 = (uint64_t)width * 4ull;
    uint64_t slot_bytes = stride64 * (uint64_t)height;
    uint64_t meta_end = (uint64_t)DKM_RING_META_OFFSET + (uint64_t)slots * DKM_RING_SLOT_META_SIZE;
    uint64_t total_bytes = (uint64_t)DKM_RING_DATA_OFFSET + (uint64_t)slots * slot_bytes;
    if (meta_end > DKM_RING_DATA_OFFSET || meta_end > DKM_RING_HEADER_SIZE) {
        set_error(err, err_size, "slot metadata exceeds header/data offset");
        return -1;
    }
    if (total_bytes > DKM_RING_MAX_BYTES) {
        set_error(err, err_size, "frame ring %llu bytes exceeds limit %llu",
                  (unsigned long long)total_bytes, (unsigned long long)DKM_RING_MAX_BYTES);
        return -1;
    }

    char tmpl[PATH_MAX];
    int n = snprintf(tmpl, sizeof(tmpl), "%s/dockmoor-vnc-ring-XXXXXX", dir);
    if (n < 0 || (size_t)n >= sizeof(tmpl)) {
        set_error(err, err_size, "ring path too long");
        return -1;
    }

    int fd = mkstemp(tmpl);
    if (fd < 0) {
        set_error(err, err_size, "mkstemp(%s): %s", dir, strerror(errno));
        return -1;
    }
    ring->fd = fd;
    (void)snprintf(ring->path, sizeof(ring->path), "%s", tmpl);
    (void)fcntl(fd, F_SETFD, FD_CLOEXEC);

    if (fchmod(fd, S_IRUSR | S_IWUSR) != 0) {
        set_error(err, err_size, "fchmod ring file: %s", strerror(errno));
        dkm_frame_ring_destroy(ring);
        return -1;
    }
    if (ftruncate(fd, (off_t)total_bytes) != 0) {
        set_error(err, err_size, "ftruncate ring file: %s", strerror(errno));
        dkm_frame_ring_destroy(ring);
        return -1;
    }

    void *mapping = mmap(NULL, (size_t)total_bytes, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
    if (mapping == MAP_FAILED) {
        set_error(err, err_size, "mmap ring file: %s", strerror(errno));
        dkm_frame_ring_destroy(ring);
        return -1;
    }
    ring->mapping = mapping;
    ring->mapping_size = (size_t)total_bytes;
    ring->header = (dkm_ring_header *)mapping;
    ring->slots = (dkm_slot_meta *)((unsigned char *)mapping + DKM_RING_META_OFFSET);

    dkm_ring_header *header = ring->header;
    memset(header, 0, DKM_RING_HEADER_SIZE);
    header->magic = DKM_RING_MAGIC;
    header->version = DKM_RING_VERSION;
    header->header_size = DKM_RING_HEADER_SIZE;
    header->slot_count = slots;
    header->width = width;
    header->height = height;
    header->stride = (uint32_t)stride64;
    header->format = DKM_RING_FORMAT_BGRA8888;
    header->meta_offset = DKM_RING_META_OFFSET;
    header->data_offset = DKM_RING_DATA_OFFSET;
    header->slot_bytes = slot_bytes;
    header->total_bytes = total_bytes;
    header->flags = 0;
    header->reserved0 = 0;

    for (uint32_t i = 0; i < slots; i++) {
        memset(&ring->slots[i], 0, sizeof(ring->slots[i]));
        ring->slots[i].state = DKM_RING_SLOT_FREE;
    }
    return 0;
}
int dkm_frame_ring_publish(dkm_frame_ring *ring, const unsigned char *frame,
                           uint32_t x, uint32_t y, uint32_t width, uint32_t height,
                           uint64_t *sequence) {
    if (ring == NULL || ring->header == NULL || ring->slots == NULL || ring->mapping == NULL ||
        frame == NULL || sequence == NULL) {
        return 0;
    }
    dkm_ring_header *header = ring->header;
    if (header->magic != DKM_RING_MAGIC || header->version != DKM_RING_VERSION) {
        return 0;
    }
    if (x >= header->width || y >= header->height) {
        return 0;
    }
    if (width == 0 || width > header->width - x) {
        width = header->width - x;
    }
    if (height == 0 || height > header->height - y) {
        height = header->height - y;
    }

    int slot = -1;
    for (uint32_t attempt = 0; attempt < header->slot_count; attempt++) {
        uint32_t expected = DKM_RING_SLOT_FREE;
        if (__atomic_compare_exchange_n(&ring->slots[attempt].state, &expected,
                                        DKM_RING_SLOT_WRITING, false, __ATOMIC_ACQUIRE,
                                        __ATOMIC_RELAXED)) {
            slot = (int)attempt;
            break;
        }
    }
    if (slot < 0) {
        return 0;
    }

    unsigned char *dst = (unsigned char *)ring->mapping + DKM_RING_DATA_OFFSET +
                         (uint64_t)slot * header->slot_bytes;
    memcpy(dst, frame, (size_t)header->slot_bytes);

    struct timespec ts;
    (void)clock_gettime(CLOCK_MONOTONIC, &ts);
    uint64_t timestamp_ns = (uint64_t)ts.tv_sec * 1000000000ull + (uint64_t)ts.tv_nsec;
    dkm_slot_meta *meta = &ring->slots[slot];
    meta->flags = 0;
    meta->sequence = ++(*sequence);
    meta->dirty_x = x;
    meta->dirty_y = y;
    meta->dirty_width = width;
    meta->dirty_height = height;
    meta->timestamp_ns = timestamp_ns;
    meta->reserved0 = 0;
    __atomic_store_n(&meta->state, DKM_RING_SLOT_READY, __ATOMIC_RELEASE);
    return 1;
}
