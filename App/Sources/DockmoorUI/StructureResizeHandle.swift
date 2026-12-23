import AppKit
import SwiftUI

/// 1px 结构线分隔条（AppKit 命中区）。
///
/// 视觉上只绘制 1px 竖线（居中），但命中区域宽 9px 且带左右调整光标，
/// 可在不占用布局空间的情况下拖动调整相邻列宽。
public struct StructureResizeHandle: NSViewRepresentable {
    public let color: ThemeColor
    public let onDrag: (CGFloat) -> Void
    /// 拖动结束（mouseUp）回调；用于把最终宽度持久化到设置。
    public let onEnd: (() -> Void)?

    public init(
        color: ThemeColor,
        onDrag: @escaping (CGFloat) -> Void,
        onEnd: (() -> Void)? = nil
    ) {
        self.color = color
        self.onDrag = onDrag
        self.onEnd = onEnd
    }

    public func makeNSView(context: Context) -> HandleView {
        let view = HandleView()
        view.color = color.nsColor
        view.onDrag = onDrag
        view.onEnd = onEnd
        return view
    }

    public func updateNSView(_ nsView: HandleView, context: Context) {
        nsView.color = color.nsColor
        nsView.onDrag = onDrag
        nsView.onEnd = onEnd
        nsView.needsDisplay = true
    }

    /// 接收鼠标拖动并回调窗口坐标下的水平增量。
    @MainActor
    public final class HandleView: NSView {
        var color: NSColor = .clear
        var onDrag: ((CGFloat) -> Void)?
        var onEnd: (() -> Void)?
        private var lastWindowX: CGFloat?

        public override var isOpaque: Bool { false }

        public override func acceptsFirstMouse(for event: NSEvent?) -> Bool {
            true
        }

        public override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            window?.invalidateCursorRects(for: self)
        }

        public override func setFrameSize(_ newSize: NSSize) {
            super.setFrameSize(newSize)
            window?.invalidateCursorRects(for: self)
        }

        public override func resetCursorRects() {
            addCursorRect(bounds, cursor: .resizeLeftRight)
        }

        public override func draw(_ dirtyRect: NSRect) {
            super.draw(dirtyRect)
            color.setFill()
            let lineWidth = LayoutMetrics.structureLineWidth
            let line = NSRect(
                x: (bounds.midX - lineWidth / 2).rounded(),
                y: bounds.minY,
                width: lineWidth,
                height: bounds.height
            )
            line.fill()
        }

        public override func mouseDown(with event: NSEvent) {
            lastWindowX = event.locationInWindow.x
        }

        public override func mouseDragged(with event: NSEvent) {
            let x = event.locationInWindow.x
            if let last = lastWindowX {
                onDrag?(x - last)
            }
            lastWindowX = x
        }

        public override func mouseUp(with event: NSEvent) {
            let wasDragging = lastWindowX != nil
            lastWindowX = nil
            if wasDragging {
                onEnd?()
            }
        }
    }
}