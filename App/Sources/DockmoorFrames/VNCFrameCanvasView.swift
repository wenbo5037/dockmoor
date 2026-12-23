import AppKit
import Carbon.HIToolbox
import DockmoorUI
import SwiftUI

/// VNC 画面视图：捕获键鼠输入并转换为 X11 keysym / RFB 指针按钮掩码。
@MainActor
public final class VNCFrameCanvasView: NSView {
    public let surface: FrameSurface
    private var trackingArea: NSTrackingArea?
    private var modifierDown: [UInt16: Bool] = [:]
    private var keySymDown: [UInt16: UInt32] = [:]
    private var buttonMask: UInt8 = 0

    public init(surface: FrameSurface) {
        self.surface = surface
        super.init(frame: .zero)
        surface.attachVNC(self)
        wantsLayer = true
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) {
        fatalError("VNCFrameCanvasView is created programmatically")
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

    // MARK: - 指针

    private func remotePoint(for event: NSEvent) -> (x: Int, y: Int)? {
        let point = convert(event.locationInWindow, from: nil)
        return surface.remotePoint(viewPoint: point, viewSize: bounds.size)
    }

    private func sendPointer(event: NSEvent, mask: UInt8? = nil) {
        guard let point = remotePoint(for: event) else { return }
        let activeMask = mask ?? buttonMask
        surface.onVNCInput?(.pointer(buttonMask: activeMask & 0x1F, x: point.x, y: point.y))
    }

    private func setButton(_ bit: UInt8, down: Bool, event: NSEvent) {
        if down {
            buttonMask |= bit
        } else {
            buttonMask &= ~bit
        }
        sendPointer(event: event)
    }

    public override func mouseMoved(with event: NSEvent) {
        sendPointer(event: event)
    }

    public override func mouseDragged(with event: NSEvent) {
        sendPointer(event: event)
    }

    public override func rightMouseDragged(with event: NSEvent) {
        sendPointer(event: event)
    }

    public override func otherMouseDragged(with event: NSEvent) {
        sendPointer(event: event)
    }

    public override func mouseDown(with event: NSEvent) {
        window?.makeFirstResponder(self)
        setButton(0x01, down: true, event: event)
    }

    public override func mouseUp(with event: NSEvent) {
        setButton(0x01, down: false, event: event)
    }

    public override func rightMouseDown(with event: NSEvent) {
        window?.makeFirstResponder(self)
        setButton(0x04, down: true, event: event)
    }

    public override func rightMouseUp(with event: NSEvent) {
        setButton(0x04, down: false, event: event)
    }

    public override func otherMouseDown(with event: NSEvent) {
        window?.makeFirstResponder(self)
        setButton(0x02, down: true, event: event)
    }

    public override func otherMouseUp(with event: NSEvent) {
        setButton(0x02, down: false, event: event)
    }

    // MARK: - 键盘

    public override func keyDown(with event: NSEvent) {
        guard let keysym = VNCKeyMapper.keysym(
            forMacKeyCode: event.keyCode,
            characters: event.characters
        ) else {
            super.keyDown(with: event)
            return
        }
        keySymDown[event.keyCode] = keysym
        surface.onVNCInput?(.key(keysym: keysym, down: true))
    }

    public override func keyUp(with event: NSEvent) {
        let keysym = keySymDown.removeValue(forKey: event.keyCode)
            ?? VNCKeyMapper.keysym(forMacKeyCode: event.keyCode, characters: nil)
        guard let keysym else {
            super.keyUp(with: event)
            return
        }
        surface.onVNCInput?(.key(keysym: keysym, down: false))
    }

    public override func flagsChanged(with event: NSEvent) {
        guard let keysym = VNCKeyMapper.specialKeysym(forMacKeyCode: event.keyCode) else {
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
        surface.onVNCInput?(.key(keysym: keysym, down: isDown))
    }
}

/// SwiftUI 包装：把 VNC 画面视图嵌入 SwiftUI 视图树。
@MainActor
public struct DockmoorVNCFrameView: NSViewRepresentable {
    public let surface: FrameSurface

    public init(surface: FrameSurface) {
        self.surface = surface
    }

    public func makeNSView(context: Context) -> VNCFrameCanvasView {
        VNCFrameCanvasView(surface: surface)
    }

    public func updateNSView(_ nsView: VNCFrameCanvasView, context: Context) {
        nsView.needsDisplay = true
    }
}
