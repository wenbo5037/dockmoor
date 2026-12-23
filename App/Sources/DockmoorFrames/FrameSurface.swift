import AppKit
import CoreGraphics
import DockmoorUI
import Foundation

/// RDP/VNC 远程画面表面：维护 BGRA8888 离屏缓冲，按脏矩形增量更新，并生成可绘制图像。
///
/// 所有访问都在主线程（MainActor）进行；不感知 RPC、协议或进程。
@MainActor
public final class FrameSurface {
    /// 最大支持的远程画面尺寸（与 Go 内核 MaxWidth/MaxHeight 一致）。
    public static let maxFrameDimension: (width: Int, height: Int) = (7680, 4320)

    public private(set) var frameWidth: Int = 0
    public private(set) var frameHeight: Int = 0
    public private(set) var stride: Int = 0
    public private(set) var latestSequence: UInt64 = 0
    public private(set) var lastUpdateX: Int = 0
    public private(set) var lastUpdateY: Int = 0
    public private(set) var lastUpdateWidth: Int = 0
    public private(set) var lastUpdateHeight: Int = 0
    public private(set) var fullFrameApplied: Bool = false
    public private(set) var receivedUpdates: Int = 0
    public private(set) var rejectedUpdates: Int = 0

    /// RDP 输入事件回调（由上层转发给 Go 内核 / RDP helper）。
    public var onInput: ((RemoteInputEvent) -> Void)?
    /// VNC 输入事件回调（由上层转发给 Go 内核 VNC 会话）。
    public var onVNCInput: ((VNCInputEvent) -> Void)?
    /// 视图成为第一响应者时回调。
    public var onFocus: (() -> Void)?
    /// 画面未覆盖区域的背景色（来自 DockmoorUI 主题 token）。
    public var backgroundColor: NSColor = Theme.aurora.windowBackground.nsColor

    private var pixels = Data()
    private var cachedImage: CGImage?
    weak var canvasView: FrameCanvasView?
    weak var vncCanvasView: VNCFrameCanvasView?

    public init() {}

    /// 应用一次脏矩形更新。更新非法、越界或序号倒退时返回 false，且不修改现有画面。
    @discardableResult
    public func apply(_ update: RemoteFrameUpdate) -> Bool {
        guard update.frameWidth > 0, update.frameHeight > 0,
              update.frameWidth <= Self.maxFrameDimension.width,
              update.frameHeight <= Self.maxFrameDimension.height,
              update.stride == update.frameWidth * 4
        else {
            rejectedUpdates += 1
            return false
        }
        let fw = update.frameWidth
        let fh = update.frameHeight
        let x = update.x
        let y = update.y
        let w = update.width
        let h = update.height
        guard x >= 0, y >= 0, w > 0, h > 0, x <= fw - w, y <= fh - h else {
            rejectedUpdates += 1
            return false
        }
        let (rowBytes, overflowRow) = w.multipliedReportingOverflow(by: 4)
        let (expectedBytes, overflowBytes) = rowBytes.multipliedReportingOverflow(by: h)
        guard !overflowRow, !overflowBytes, update.pixels.count == expectedBytes else {
            rejectedUpdates += 1
            return false
        }
        let (newFrameBytes, overflowFrame) = update.stride.multipliedReportingOverflow(by: fh)
        guard !overflowFrame, newFrameBytes > 0 else {
            rejectedUpdates += 1
            return false
        }

        let sizeChanged = fw != frameWidth || fh != frameHeight || update.stride != stride
        if sizeChanged {
            pixels = Data(count: newFrameBytes)
            frameWidth = fw
            frameHeight = fh
            stride = update.stride
            latestSequence = 0
            cachedImage = nil
        }
        guard pixels.count == newFrameBytes else {
            rejectedUpdates += 1
            return false
        }
        if latestSequence != 0 && update.sequence <= latestSequence {
            rejectedUpdates += 1
            return false
        }

        let copied = update.pixels.withUnsafeBytes { srcRaw -> Bool in
            guard let src = srcRaw.bindMemory(to: UInt8.self).baseAddress else { return false }
            return pixels.withUnsafeMutableBytes { dstRaw -> Bool in
                guard let dst = dstRaw.bindMemory(to: UInt8.self).baseAddress else { return false }
                for row in 0..<h {
                    let srcOffset = row * rowBytes
                    let dstOffset = (y + row) * stride + x * 4
                    memcpy(dst + dstOffset, src + srcOffset, rowBytes)
                }
                return true
            }
        }
        guard copied else {
            rejectedUpdates += 1
            return false
        }

        latestSequence = update.sequence
        lastUpdateX = x
        lastUpdateY = y
        lastUpdateWidth = w
        lastUpdateHeight = h
        fullFrameApplied = update.fullFrame || (x == 0 && y == 0 && w == fw && h == fh)
        receivedUpdates += 1
        cachedImage = nil
        canvasView?.frameDidUpdate()
        vncCanvasView?.frameDidUpdate()
        return true
    }

    /// 当前画面（完整帧尺寸）对应的 CGImage；无画面时返回 nil。
    public func currentImage() -> CGImage? {
        guard frameWidth > 0, frameHeight > 0, stride == frameWidth * 4,
              pixels.count == stride * frameHeight else {
            return nil
        }
        if let cachedImage {
            return cachedImage
        }
        guard let provider = CGDataProvider(data: pixels as CFData) else {
            return nil
        }
        let bitmapInfo = CGBitmapInfo(
            rawValue: CGImageAlphaInfo.noneSkipFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue
        )
        guard let image = CGImage(
            width: frameWidth,
            height: frameHeight,
            bitsPerComponent: 8,
            bitsPerPixel: 32,
            bytesPerRow: stride,
            space: CGColorSpaceCreateDeviceRGB(),
            bitmapInfo: bitmapInfo,
            provider: provider,
            decode: nil,
            shouldInterpolate: false,
            intent: .defaultIntent
        ) else {
            return nil
        }
        cachedImage = image
        return image
    }

    /// 清空画面与序号状态，用于同一窗格重新连接 RDP 会话。
    /// 新会话的帧序号会从 1 重新开始，必须清空旧序列，否则新帧会被当作倒退更新拒绝。
    public func reset() {
        pixels = Data()
        frameWidth = 0
        frameHeight = 0
        stride = 0
        latestSequence = 0
        cachedImage = nil
        lastUpdateX = 0
        lastUpdateY = 0
        lastUpdateWidth = 0
        lastUpdateHeight = 0
        fullFrameApplied = false
        receivedUpdates = 0
        rejectedUpdates = 0
        canvasView?.frameDidUpdate()
        vncCanvasView?.frameDidUpdate()
    }

    /// 把画面等比缩放居中绘制到 CGContext（视图坐标系原点左下角）。
    public func draw(in bounds: CGRect, context: CGContext) {
        context.saveGState()
        context.setFillColor(backgroundColor.cgColor)
        context.fill(bounds)
        if let image = currentImage() {
            let rect = FrameGeometry.fittedRect(
                frameWidth: frameWidth,
                frameHeight: frameHeight,
                viewSize: bounds.size
            )
            if rect.width > 0, rect.height > 0 {
                context.interpolationQuality = .medium
                context.draw(image, in: rect.offsetBy(dx: bounds.minX, dy: bounds.minY))
            }
        }
        context.restoreGState()
    }

    /// 把视图坐标映射为远程像素坐标，用于鼠标转发。
    public func remotePoint(viewPoint: CGPoint, viewSize: CGSize) -> (x: Int, y: Int)? {
        FrameGeometry.remotePoint(
            viewPoint: viewPoint,
            viewSize: viewSize,
            frameWidth: frameWidth,
            frameHeight: frameHeight
        )
    }

    /// 读取某个远程像素的 BGRA 分量（测试与调试用）。
    public func pixelBytes(x: Int, y: Int) -> (b: UInt8, g: UInt8, r: UInt8, a: UInt8)? {
        guard x >= 0, y >= 0, x < frameWidth, y < frameHeight, stride > 0 else { return nil }
        let offset = y * stride + x * 4
        guard offset >= 0, offset + 4 <= pixels.count else { return nil }
        return pixels.withUnsafeBytes { raw in
            let bytes = raw.bindMemory(to: UInt8.self)
            return (bytes[offset], bytes[offset + 1], bytes[offset + 2], bytes[offset + 3])
        }
    }

    func attach(_ view: FrameCanvasView) {
        canvasView = view
    }

    func attachVNC(_ view: VNCFrameCanvasView) {
        vncCanvasView = view
    }

    /// 让画面视图成为窗口第一响应者（切换标签、点击分屏后恢复键盘焦点）。
    public func focus() {
        if let view = canvasView {
            view.window?.makeFirstResponder(view)
        } else if let view = vncCanvasView {
            view.window?.makeFirstResponder(view)
        }
    }
}
