import AppKit
import Carbon.HIToolbox
import DockmoorUI
import SwiftUI

/// AppKit 画面视图：负责键盘/鼠标捕获并通过 `FrameSurface.onInput` 转发。
@MainActor
public final class FrameCanvasView: NSView {
    public let surface: FrameSurface
    private var trackingArea: NSTrackingArea?
    private var modifierDown: [UInt16: Bool] = [:]
    private var wheelRemainder: CGFloat = 0

    public init(surface: FrameSurface) {
        self.surface = surface
        super.init(frame: .zero)
        surface.attach(self)
        wantsLayer = true
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) {
        fatalError("FrameCanvasView is created programmatically")
    }

    public override var acceptsFirstResponder: Bool { true }
    public override var isOpaque: Bool { true }

    public override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }

    public override func becomeFirstResponder() -> Bool {
        let accepted = super.becomeFirstResponder()
        if accepted {
            surface.onFocus?()
        }
        return accepted
    }

    public override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        window?.acceptsMouseMovedEvents = true
    }

    public override func updateTrackingAreas() {
        super.updateTrackingAreas()
        if let trackingArea {
            removeTrackingArea(trackingArea)
        }
        let area = NSTrackingArea(
            rect: bounds,
            options: [.activeInKeyWindow, .mouseMoved, .mouseEnteredAndExited, .inVisibleRect],
            owner: self,
            userInfo: nil
        )
        addTrackingArea(area)
        trackingArea = area
    }

    public override func layout() {
        super.layout()
        needsDisplay = true
    }

    public override func draw(_ dirtyRect: NSRect) {
        guard let context = NSGraphicsContext.current?.cgContext else { return }
        surface.draw(in: bounds, context: context)
    }

    func frameDidUpdate() {
        needsDisplay = true
    }

    // MARK: - 鼠标

    private func remotePoint(for event: NSEvent) -> (x: Int, y: Int)? {
        let point = convert(event.locationInWindow, from: nil)
        return surface.remotePoint(viewPoint: point, viewSize: bounds.size)
    }

    private func forwardMouse(_ action: RemoteMouseAction, event: NSEvent, wheelDelta: Int = 0) {
        guard let point = remotePoint(for: event) else { return }
        surface.onInput?(.mouse(action: action, x: point.x, y: point.y, wheelDelta: wheelDelta))
    }

    public override func mouseMoved(with event: NSEvent) {
        forwardMouse(.move, event: event)
    }

    public override func mouseDragged(with event: NSEvent) {
        forwardMouse(.move, event: event)
    }

    public override func rightMouseDragged(with event: NSEvent) {
        forwardMouse(.move, event: event)
    }

    public override func otherMouseDragged(with event: NSEvent) {
        forwardMouse(.move, event: event)
    }

    public override func mouseDown(with event: NSEvent) {
        window?.makeFirstResponder(self)
        forwardMouse(.leftDown, event: event)
    }

    public override func mouseUp(with event: NSEvent) {
        forwardMouse(.leftUp, event: event)
    }

    public override func rightMouseDown(with event: NSEvent) {
        window?.makeFirstResponder(self)
        forwardMouse(.rightDown, event: event)
    }

    public override func rightMouseUp(with event: NSEvent) {
        forwardMouse(.rightUp, event: event)
    }

    public override func otherMouseDown(with event: NSEvent) {
        window?.makeFirstResponder(self)
        forwardMouse(.middleDown, event: event)
    }

    public override func otherMouseUp(with event: NSEvent) {
        forwardMouse(.middleUp, event: event)
    }

    public override func scrollWheel(with event: NSEvent) {
        guard let point = remotePoint(for: event) else { return }
        let delta = event.scrollingDeltaY
        if abs(delta) < 0.0001 { return }
        var steps = 0
        if event.hasPreciseScrollingDeltas {
            wheelRemainder += delta
            steps = Int(wheelRemainder / 10.0)
            if steps != 0 {
                wheelRemainder -= CGFloat(steps) * 10.0
            }
        } else {
            steps = Int(delta.rounded())
        }
        guard steps != 0 else { return }
        let clamped = max(-4, min(4, steps))
        surface.onInput?(.mouse(action: .wheel, x: point.x, y: point.y, wheelDelta: clamped))
    }

    // MARK: - 键盘

    public override func keyDown(with event: NSEvent) {
        if let input = FrameKeyMapper.keyEvent(forMacKeyCode: event.keyCode, down: true) {
            surface.onInput?(input)
            return
        }
        if let characters = event.characters, !characters.isEmpty,
           let scalar = characters.unicodeScalars.first,
           scalar.value > 0, scalar.value <= 0xFFFF
        {
            let code = UInt16(scalar.value)
            if !(0xD800...0xDFFF).contains(code) {
                surface.onInput?(.unicode(codepoint: code, down: true))
                surface.onInput?(.unicode(codepoint: code, down: false))
                return
            }
        }
        super.keyDown(with: event)
    }

    public override func keyUp(with event: NSEvent) {
        if let input = FrameKeyMapper.keyEvent(forMacKeyCode: event.keyCode, down: false) {
            surface.onInput?(input)
            return
        }
        super.keyUp(with: event)
    }

    public override func flagsChanged(with event: NSEvent) {
        guard let mapping = FrameKeyMapper.mapping(forMacKeyCode: event.keyCode) else {
            super.flagsChanged(with: event)
            return
        }
        let isDown: Bool
        switch Int(event.keyCode) {
        case kVK_Shift, kVK_RightShift:
            isDown = event.modifierFlags.contains(.shift)
        case kVK_Control, kVK_RightControl:
            isDown = event.modifierFlags.contains(.control)
        case kVK_Option, kVK_RightOption:
            isDown = event.modifierFlags.contains(.option)
        case kVK_Command, kVK_RightCommand:
            isDown = event.modifierFlags.contains(.command)
        case kVK_CapsLock:
            isDown = event.modifierFlags.contains(.capsLock)
        default:
            super.flagsChanged(with: event)
            return
        }
        let wasDown = modifierDown[event.keyCode] ?? false
        guard wasDown != isDown else { return }
        modifierDown[event.keyCode] = isDown
        surface.onInput?(.key(scancode: mapping.scancode, extended: mapping.extended, down: isDown))
    }
}

/// SwiftUI 包装：把 `FrameSurface` 嵌入 SwiftUI 视图树。
@MainActor
public struct DockmoorFrameView: NSViewRepresentable {
    public let surface: FrameSurface

    public init(surface: FrameSurface) {
        self.surface = surface
    }

    public func makeNSView(context: Context) -> FrameCanvasView {
        FrameCanvasView(surface: surface)
    }

    public func updateNSView(_ nsView: FrameCanvasView, context: Context) {
        nsView.needsDisplay = true
    }
}
