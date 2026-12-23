#ifndef DOCKMOOR_VNC_FRAME_RING_H
#define DOCKMOOR_VNC_FRAME_RING_H

#include <limits.h>
#include <stddef.h>
#include <stdint.h>
#include <stdbool.h>

#ifdef __cplusplus
extern "C" {
#endif

/*
 * Dockmoor VNC 共享内存帧环（版本 1，小端布局）。
 *
 * 文件由 helper 在 --ring-dir 指定的目录中创建（0600），core 校验后 mmap
 * 同一文件；随后路径被 unlink，共享内存由双方映射/描述符维持。
 *
 * 布局：
 *   [0, 64)                      头部保留区（含 60 字节有效字段）
 *   [64, 64 + slots * 48)        槽位元数据
 *   [4096, 4096 + slots * slotBytes)  各槽位像素数据（BGRA8888，stride = width*4）
 */

#define DKM_RING_MAGIC 0x444B4D56u /* "DKMV"（小端） */
#define DKM_RING_VERSION 1u
#define DKM_RING_HEADER_SIZE 256u
#define DKM_RING_META_OFFSET 64u
#define DKM_RING_SLOT_META_SIZE 48u
#define DKM_RING_DATA_OFFSET 4096u
#define DKM_RING_FORMAT_BGRA8888 1u

#define DKM_RING_SLOT_FREE 0u
#define DKM_RING_SLOT_WRITING 1u
#define DKM_RING_SLOT_READY 2u

#define DKM_RING_DEFAULT_WIDTH 1920u
#define DKM_RING_DEFAULT_HEIGHT 1080u
#define DKM_RING_DEFAULT_SLOTS 3u

#define DKM_RING_MAX_WIDTH 7680u
#define DKM_RING_MAX_HEIGHT 4320u
#define DKM_RING_MAX_SLOTS 4u
#define DKM_RING_MAX_BYTES (512ull * 1024ull * 1024ull)

typedef struct {
    uint32_t magic;
    uint32_t version;
    uint32_t header_size;
    uint32_t slot_count;
    uint32_t width;
    uint32_t height;
    uint32_t stride;
    uint32_t format;
    uint32_t meta_offset;
    uint32_t data_offset;
    uint64_t slot_bytes;
    uint64_t total_bytes;
    uint32_t flags;
    uint32_t reserved0;
    uint64_t reserved[24];
} dkm_ring_header;

typedef struct {
    uint32_t state;
    uint32_t flags;
    uint64_t sequence;
    uint32_t dirty_x;
    uint32_t dirty_y;
    uint32_t dirty_width;
    uint32_t dirty_height;
    uint64_t timestamp_ns;
    uint64_t reserved0;
} dkm_slot_meta;

typedef struct {
    int fd;
    char path[PATH_MAX];
    void *mapping;
    size_t mapping_size;
    dkm_ring_header *header;
    dkm_slot_meta *slots;
} dkm_frame_ring;

/* 创建并映射帧环文件；成功返回 0，失败返回 -1 并把原因写入 err。 */
int dkm_frame_ring_create(dkm_frame_ring *ring, const char *dir,
                          uint32_t width, uint32_t height, uint32_t slots,
                          char *err, size_t err_size);

/* 解除映射、关闭文件并 unlink 路径（可安全重复调用）。 */
void dkm_frame_ring_destroy(dkm_frame_ring *ring);

/*
 * 发布一帧到空闲槽位：把完整 frame（width*height*4、BGRA8888）复制到新槽位，
 * 并记录本次实际变化的脏矩形 (x,y,w,h)；成功后 *sequence 递增并返回 1。
 * 没有空闲槽位或参数无效时返回 0，*sequence 不变。
 */
int dkm_frame_ring_publish(dkm_frame_ring *ring, const unsigned char *frame,
                           uint32_t x, uint32_t y, uint32_t width, uint32_t height,
                           uint64_t *sequence);

#ifdef __cplusplus
}
#endif

#endif /* DOCKMOOR_VNC_FRAME_RING_H */