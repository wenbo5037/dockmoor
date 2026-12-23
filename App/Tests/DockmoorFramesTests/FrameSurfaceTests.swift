import AppKit
import Carbon.HIToolbox
import CoreGraphics
import Foundation
import Testing
@testable import DockmoorFrames

@Suite("DockmoorFrames 画面显示与输入映射")
struct FrameSurfaceTests {
    @Test("等比缩放居中计算 aspect-fit 矩形")
    func fittedRect() {
        let rect = FrameGeometry.fittedRect(
            frameWidth: 1920,
            frameHeight: 1080,
            viewSize: CGSize(width: 1000, height: 1000)
        )
        #expect(abs(rect.width - 1000) < 0.001)
        #expect(abs(rect.height - 562.5) < 0.001)
        #expect(abs(rect.minX - 0) < 0.001)
        #expect(abs(rect.minY - 218.75) < 0.001)

        let wide = FrameGeometry.fittedRect(
            frameWidth: 100,
            frameHeight: 100,
            viewSize: CGSize(width: 400, height: 200)
        )
        #expect(wide == CGRect(x: 100, y: 0, width: 200, height: 200))
        #expect(FrameGeometry.fittedRect(frameWidth: 0, frameHeight: 100, viewSize: CGSize(width: 10, height: 10)) == .zero)
    }

    @Test("视图坐标映射到远程像素并处理上下翻转与黑边")
    func remotePointMapping() {
        let viewSize = CGSize(width: 1000, height: 1000)
        // 内容矩形 y = 218.75 .. 781.25
        let center = FrameGeometry.remotePoint(
            viewPoint: CGPoint(x: 500, y: 500), viewSize: viewSize, frameWidth: 1920, frameHeight: 1080
        )
        #expect(center?.x == 960)
        #expect(center?.y == 540)

        let topLeft = FrameGeometry.remotePoint(
            viewPoint: CGPoint(x: 0, y: 781.25), viewSize: viewSize, frameWidth: 1920, frameHeight: 1080
        )
        #expect(topLeft?.x == 0)
        #expect(topLeft?.y == 0)

        let bottomRight = FrameGeometry.remotePoint(
            viewPoint: CGPoint(x: 1000, y: 218.75), viewSize: viewSize, frameWidth: 1920, frameHeight: 1080
        )
        #expect(bottomRight?.x == 1919)
        #expect(bottomRight?.y == 1079)

        // 点在下方黑边内：夹紧到画面底边。
        let letterbox = FrameGeometry.remotePoint(
            viewPoint: CGPoint(x: 10, y: 10), viewSize: viewSize, frameWidth: 1920, frameHeight: 1080
        )
        #expect(letterbox?.y == 1079)
        #expect(FrameGeometry.remotePoint(
            viewPoint: .zero, viewSize: viewSize, frameWidth: 0, frameHeight: 1080
        ) == nil)
    }

    @Test("按键映射覆盖常用键、修饰键与扩展键")
    func keyMapping() {
        #expect(FrameKeyMapper.mapping(forMacKeyCode: UInt16(kVK_ANSI_A)) == RemoteKeyMapping(scancode: 0x1E))
        #expect(FrameKeyMapper.mapping(forMacKeyCode: UInt16(kVK_Return)) == RemoteKeyMapping(scancode: 0x1C))
        #expect(FrameKeyMapper.mapping(forMacKeyCode: UInt16(kVK_UpArrow)) == RemoteKeyMapping(scancode: 0x48, extended: true))
        #expect(FrameKeyMapper.mapping(forMacKeyCode: UInt16(kVK_RightControl)) == RemoteKeyMapping(scancode: 0x1D, extended: true))
        #expect(FrameKeyMapper.mapping(forMacKeyCode: UInt16(kVK_F1)) == RemoteKeyMapping(scancode: 0x3B))
        #expect(FrameKeyMapper.mapping(forMacKeyCode: UInt16(kVK_F12)) == RemoteKeyMapping(scancode: 0x58))
        #expect(FrameKeyMapper.mapping(forMacKeyCode: UInt16(kVK_Command)) == RemoteKeyMapping(scancode: 0x5B, extended: true))
        #expect(FrameKeyMapper.mapping(forMacKeyCode: 0xFFFF) == nil)
        #expect(FrameKeyMapper.keyEvent(forMacKeyCode: UInt16(kVK_Space), down: true) ==
            .key(scancode: 0x39, extended: false, down: true))
        #expect(FrameKeyMapper.keyEvent(forMacKeyCode: UInt16(kVK_Space), down: false) ==
            .key(scancode: 0x39, extended: false, down: false))
    }

    @MainActor
    @Test("离屏表面按脏矩形增量更新、拒绝非法更新并生成 CGImage")
    func surfaceApplyDirtyRect() {
        let surface = FrameSurface()
        #expect(surface.currentImage() == nil)

        // 4x2 全帧，每个像素 BGRA 不同：第 i 像素 = (i, i+1, i+2, 255)
        var full = Data()
        for i in 0..<8 {
            full.append(contentsOf: [UInt8(i), UInt8(i + 1), UInt8(i + 2), 255])
        }
        let first = RemoteFrameUpdate(
            frameWidth: 4, frameHeight: 2, stride: 16, sequence: 1,
            x: 0, y: 0, width: 4, height: 2, fullFrame: true, timestampNs: 10, pixels: full
        )
        #expect(surface.apply(first))
        #expect(surface.receivedUpdates == 1)
        #expect(surface.latestSequence == 1)
        #expect(surface.fullFrameApplied)
        #expect(surface.frameWidth == 4 && surface.frameHeight == 2 && surface.stride == 16)
        #expect(surface.pixelBytes(x: 3, y: 1)?.r == 9)

        // 脏矩形：(1,1) 2x1，写入 0xAA/0xBB...
        let dirtyPixels = Data([0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88])
        let dirty = RemoteFrameUpdate(
            frameWidth: 4, frameHeight: 2, stride: 16, sequence: 2,
            x: 1, y: 1, width: 2, height: 1, fullFrame: false, timestampNs: 20, pixels: dirtyPixels
        )
        #expect(surface.apply(dirty))
        #expect(surface.receivedUpdates == 2)
        #expect(surface.latestSequence == 2)
        #expect(!surface.fullFrameApplied)
        #expect(surface.lastUpdateX == 1 && surface.lastUpdateY == 1)
        #expect(surface.lastUpdateWidth == 2 && surface.lastUpdateHeight == 1)
        let p1 = surface.pixelBytes(x: 1, y: 1)
        #expect(p1?.b == 0x11 && p1?.g == 0x22 && p1?.r == 0x33 && p1?.a == 0x44)
        let p2 = surface.pixelBytes(x: 2, y: 1)
        #expect(p2?.b == 0x55 && p2?.g == 0x66 && p2?.r == 0x77 && p2?.a == 0x88)
        // 未被脏矩形覆盖的像素保持不变（第 4 个像素：3,0 -> 索引 3）。
        let untouched = surface.pixelBytes(x: 3, y: 0)
        #expect(untouched?.r == 5)

        // 序号倒退/重复、越界、像素长度错误、超大尺寸全部拒绝。
        #expect(!surface.apply(dirty))
        let outOfBounds = RemoteFrameUpdate(
            frameWidth: 4, frameHeight: 2, stride: 16, sequence: 3,
            x: 3, y: 0, width: 2, height: 1, fullFrame: false, timestampNs: 30, pixels: dirtyPixels
        )
        #expect(!surface.apply(outOfBounds))
        let wrongLength = RemoteFrameUpdate(
            frameWidth: 4, frameHeight: 2, stride: 16, sequence: 4,
            x: 0, y: 0, width: 1, height: 1, fullFrame: false, timestampNs: 40, pixels: Data([1, 2, 3])
        )
        #expect(!surface.apply(wrongLength))
        let badStride = RemoteFrameUpdate(
            frameWidth: 4, frameHeight: 2, stride: 12, sequence: 5,
            x: 0, y: 0, width: 1, height: 1, fullFrame: false, timestampNs: 50, pixels: Data([1, 2, 3, 4])
        )
        #expect(!surface.apply(badStride))
        let oversized = RemoteFrameUpdate(
            frameWidth: 8000, frameHeight: 2, stride: 32000, sequence: 6,
            x: 0, y: 0, width: 1, height: 1, fullFrame: false, timestampNs: 60, pixels: Data([1, 2, 3, 4])
        )
        #expect(!surface.apply(oversized))
        #expect(surface.rejectedUpdates == 5)
        #expect(surface.latestSequence == 2)

        let image = surface.currentImage()
        #expect(image?.width == 4)
        #expect(image?.height == 2)
    }

    @MainActor
    @Test("reset 清空旧画面与序号，允许同尺寸新会话从 seq=1 重新开始")
    func surfaceReset() {
        let surface = FrameSurface()
        let pixels = Data(repeating: 0x7F, count: 4 * 2 * 4)
        let old = RemoteFrameUpdate(
            frameWidth: 4, frameHeight: 2, stride: 16, sequence: 9,
            x: 0, y: 0, width: 4, height: 2, fullFrame: true, timestampNs: 1, pixels: pixels
        )
        #expect(surface.apply(old))
        #expect(surface.currentImage() != nil)
        #expect(surface.latestSequence == 9)

        surface.reset()
        #expect(surface.frameWidth == 0 && surface.frameHeight == 0 && surface.stride == 0)
        #expect(surface.latestSequence == 0)
        #expect(surface.currentImage() == nil)
        #expect(surface.pixelBytes(x: 0, y: 0) == nil)
        #expect(surface.receivedUpdates == 0 && surface.rejectedUpdates == 0)

        // 同尺寸新会话首帧 seq=1 必须被接受（否则重连后画面会卡住）。
        let fresh = RemoteFrameUpdate(
            frameWidth: 4, frameHeight: 2, stride: 16, sequence: 1,
            x: 0, y: 0, width: 4, height: 2, fullFrame: true, timestampNs: 2, pixels: pixels
        )
        #expect(surface.apply(fresh))
        #expect(surface.latestSequence == 1)
        #expect(surface.currentImage() != nil)
    }

    @MainActor
    @Test("绘制到 CGContext 时保留黑边背景并按 aspect-fit 缩放")
    func surfaceDrawScaling() {
        let surface = FrameSurface()
        surface.backgroundColor = NSColor(srgbRed: 1, green: 0, blue: 1, alpha: 1)
        // 1x1 全白像素（B=255,G=255,R=255,A=0，验证忽略 alpha）。
        let white = RemoteFrameUpdate(
            frameWidth: 1, frameHeight: 1, stride: 4, sequence: 1,
            x: 0, y: 0, width: 1, height: 1, fullFrame: true, timestampNs: 1,
            pixels: Data([255, 255, 255, 0])
        )
        #expect(surface.apply(white))

        let width = 20
        let height = 10
        guard let context = CGContext(
            data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: width * 4,
            space: CGColorSpaceCreateDeviceRGB(),
            bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
        ) else {
            Issue.record("failed to create CGContext")
            return
        }
        surface.draw(in: CGRect(x: 0, y: 0, width: width, height: height), context: context)
        guard let image = context.makeImage(),
              let data = image.dataProvider?.data,
              let bytes = CFDataGetBytePtr(data)
        else {
            Issue.record("failed to read rendered bitmap")
            return
        }
        // 1:1 画面在 20x10 视图中居中为 10x10：左侧 (2,5) 是品红背景，中心 (10,5) 是白色。
        let bgOffset = (5 * width + 2) * 4
        #expect(bytes[bgOffset] == 255 && bytes[bgOffset + 1] == 0 && bytes[bgOffset + 2] == 255)
        let centerOffset = (5 * width + 10) * 4
        #expect(bytes[centerOffset] == 255 && bytes[centerOffset + 1] == 255 && bytes[centerOffset + 2] == 255)
    }
    @MainActor
    @Test("画面视图转发键盘按下/抬起、Unicode 回退与修饰键")
    func canvasKeyForwarding() throws {
        let surface = FrameSurface()
        let view = FrameCanvasView(surface: surface)
        var events: [RemoteInputEvent] = []
        surface.onInput = { events.append($0) }

        let keyDown = try #require(NSEvent.keyEvent(
            with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: 0,
            context: nil, characters: "a", charactersIgnoringModifiers: "a", isARepeat: false,
            keyCode: UInt16(kVK_ANSI_A)
        ))
        view.keyDown(with: keyDown)
        let keyUp = try #require(NSEvent.keyEvent(
            with: .keyUp, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: 0,
            context: nil, characters: "a", charactersIgnoringModifiers: "a", isARepeat: false,
            keyCode: UInt16(kVK_ANSI_A)
        ))
        view.keyUp(with: keyUp)
        #expect(events == [
            .key(scancode: 0x1E, extended: false, down: true),
            .key(scancode: 0x1E, extended: false, down: false),
        ])

        // 未映射按键走 Unicode 回退（按下/抬起立即成对发送）。
        events.removeAll()
        let unicodeKey = try #require(NSEvent.keyEvent(
            with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: 0,
            context: nil, characters: "é", charactersIgnoringModifiers: "é", isARepeat: false,
            keyCode: 0xFFFF
        ))
        view.keyDown(with: unicodeKey)
        #expect(events == [
            .unicode(codepoint: 0x00E9, down: true),
            .unicode(codepoint: 0x00E9, down: false),
        ])

        // 修饰键通过 flagsChanged 转发，且状态不变时不重复发送。
        events.removeAll()
        let shiftDown = try #require(NSEvent.keyEvent(
            with: .flagsChanged, location: .zero, modifierFlags: [.shift], timestamp: 0,
            windowNumber: 0, context: nil, characters: "", charactersIgnoringModifiers: "",
            isARepeat: false, keyCode: UInt16(kVK_Shift)
        ))
        view.flagsChanged(with: shiftDown)
        view.flagsChanged(with: shiftDown)
        #expect(events == [.key(scancode: 0x2A, extended: false, down: true)])
        let shiftUp = try #require(NSEvent.keyEvent(
            with: .flagsChanged, location: .zero, modifierFlags: [], timestamp: 1,
            windowNumber: 0, context: nil, characters: "", charactersIgnoringModifiers: "",
            isARepeat: false, keyCode: UInt16(kVK_Shift)
        ))
        view.flagsChanged(with: shiftUp)
        #expect(events.last == .key(scancode: 0x2A, extended: false, down: false))
    }
}
