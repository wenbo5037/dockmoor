import Carbon.HIToolbox
import Foundation

/// 远程键盘映射结果（PC/AT Set 1 扫描码）。
public struct RemoteKeyMapping: Sendable, Equatable {
    public let scancode: UInt8
    public let extended: Bool

    public init(scancode: UInt8, extended: Bool = false) {
        self.scancode = scancode
        self.extended = extended
    }
}

/// macOS 虚拟键码 → PC/AT Set 1 扫描码映射（纯函数）。
public enum FrameKeyMapper {
    /// 返回按键对应的 RDP 扫描码；未支持的按键返回 nil。
    public static func mapping(forMacKeyCode keyCode: UInt16) -> RemoteKeyMapping? {
        switch Int(keyCode) {
        case kVK_ANSI_A: return RemoteKeyMapping(scancode: 0x1E)
        case kVK_ANSI_S: return RemoteKeyMapping(scancode: 0x1F)
        case kVK_ANSI_D: return RemoteKeyMapping(scancode: 0x20)
        case kVK_ANSI_F: return RemoteKeyMapping(scancode: 0x21)
        case kVK_ANSI_H: return RemoteKeyMapping(scancode: 0x23)
        case kVK_ANSI_G: return RemoteKeyMapping(scancode: 0x22)
        case kVK_ANSI_Z: return RemoteKeyMapping(scancode: 0x2C)
        case kVK_ANSI_X: return RemoteKeyMapping(scancode: 0x2D)
        case kVK_ANSI_C: return RemoteKeyMapping(scancode: 0x2E)
        case kVK_ANSI_V: return RemoteKeyMapping(scancode: 0x2F)
        case kVK_ANSI_B: return RemoteKeyMapping(scancode: 0x30)
        case kVK_ANSI_Q: return RemoteKeyMapping(scancode: 0x10)
        case kVK_ANSI_W: return RemoteKeyMapping(scancode: 0x11)
        case kVK_ANSI_E: return RemoteKeyMapping(scancode: 0x12)
        case kVK_ANSI_R: return RemoteKeyMapping(scancode: 0x13)
        case kVK_ANSI_Y: return RemoteKeyMapping(scancode: 0x15)
        case kVK_ANSI_T: return RemoteKeyMapping(scancode: 0x14)
        case kVK_ANSI_1: return RemoteKeyMapping(scancode: 0x02)
        case kVK_ANSI_2: return RemoteKeyMapping(scancode: 0x03)
        case kVK_ANSI_3: return RemoteKeyMapping(scancode: 0x04)
        case kVK_ANSI_4: return RemoteKeyMapping(scancode: 0x05)
        case kVK_ANSI_6: return RemoteKeyMapping(scancode: 0x07)
        case kVK_ANSI_5: return RemoteKeyMapping(scancode: 0x06)
        case kVK_ANSI_Equal: return RemoteKeyMapping(scancode: 0x0D)
        case kVK_ANSI_9: return RemoteKeyMapping(scancode: 0x0A)
        case kVK_ANSI_7: return RemoteKeyMapping(scancode: 0x08)
        case kVK_ANSI_Minus: return RemoteKeyMapping(scancode: 0x0C)
        case kVK_ANSI_8: return RemoteKeyMapping(scancode: 0x09)
        case kVK_ANSI_0: return RemoteKeyMapping(scancode: 0x0B)
        case kVK_ANSI_RightBracket: return RemoteKeyMapping(scancode: 0x1B)
        case kVK_ANSI_O: return RemoteKeyMapping(scancode: 0x18)
        case kVK_ANSI_U: return RemoteKeyMapping(scancode: 0x16)
        case kVK_ANSI_LeftBracket: return RemoteKeyMapping(scancode: 0x1A)
        case kVK_ANSI_I: return RemoteKeyMapping(scancode: 0x17)
        case kVK_ANSI_P: return RemoteKeyMapping(scancode: 0x19)
        case kVK_Return: return RemoteKeyMapping(scancode: 0x1C)
        case kVK_ANSI_L: return RemoteKeyMapping(scancode: 0x26)
        case kVK_ANSI_J: return RemoteKeyMapping(scancode: 0x24)
        case kVK_ANSI_Quote: return RemoteKeyMapping(scancode: 0x28)
        case kVK_ANSI_K: return RemoteKeyMapping(scancode: 0x25)
        case kVK_ANSI_Semicolon: return RemoteKeyMapping(scancode: 0x27)
        case kVK_ANSI_Backslash: return RemoteKeyMapping(scancode: 0x2B)
        case kVK_ANSI_Comma: return RemoteKeyMapping(scancode: 0x33)
        case kVK_ANSI_Slash: return RemoteKeyMapping(scancode: 0x35)
        case kVK_ANSI_N: return RemoteKeyMapping(scancode: 0x31)
        case kVK_ANSI_M: return RemoteKeyMapping(scancode: 0x32)
        case kVK_ANSI_Period: return RemoteKeyMapping(scancode: 0x34)
        case kVK_Tab: return RemoteKeyMapping(scancode: 0x0F)
        case kVK_Space: return RemoteKeyMapping(scancode: 0x39)
        case kVK_ANSI_Grave: return RemoteKeyMapping(scancode: 0x29)
        case kVK_Delete: return RemoteKeyMapping(scancode: 0x0E)
        case kVK_Escape: return RemoteKeyMapping(scancode: 0x01)
        case kVK_RightCommand: return RemoteKeyMapping(scancode: 0x5C, extended: true)
        case kVK_Command: return RemoteKeyMapping(scancode: 0x5B, extended: true)
        case kVK_Shift: return RemoteKeyMapping(scancode: 0x2A)
        case kVK_CapsLock: return RemoteKeyMapping(scancode: 0x3A)
        case kVK_Option: return RemoteKeyMapping(scancode: 0x38)
        case kVK_Control: return RemoteKeyMapping(scancode: 0x1D)
        case kVK_RightShift: return RemoteKeyMapping(scancode: 0x36)
        case kVK_RightOption: return RemoteKeyMapping(scancode: 0x38, extended: true)
        case kVK_RightControl: return RemoteKeyMapping(scancode: 0x1D, extended: true)
        case kVK_ANSI_KeypadDecimal: return RemoteKeyMapping(scancode: 0x53, extended: true)
        case kVK_ANSI_KeypadMultiply: return RemoteKeyMapping(scancode: 0x37)
        case kVK_ANSI_KeypadPlus: return RemoteKeyMapping(scancode: 0x4E)
        case kVK_ANSI_KeypadClear: return RemoteKeyMapping(scancode: 0x45)
        case kVK_ANSI_KeypadDivide: return RemoteKeyMapping(scancode: 0x35, extended: true)
        case kVK_ANSI_KeypadEnter: return RemoteKeyMapping(scancode: 0x1C, extended: true)
        case kVK_ANSI_KeypadMinus: return RemoteKeyMapping(scancode: 0x4A)
        case kVK_ANSI_KeypadEquals: return RemoteKeyMapping(scancode: 0x59)
        case kVK_ANSI_Keypad0: return RemoteKeyMapping(scancode: 0x52)
        case kVK_ANSI_Keypad1: return RemoteKeyMapping(scancode: 0x4F)
        case kVK_ANSI_Keypad2: return RemoteKeyMapping(scancode: 0x50)
        case kVK_ANSI_Keypad3: return RemoteKeyMapping(scancode: 0x51)
        case kVK_ANSI_Keypad4: return RemoteKeyMapping(scancode: 0x4B)
        case kVK_ANSI_Keypad5: return RemoteKeyMapping(scancode: 0x4C)
        case kVK_ANSI_Keypad6: return RemoteKeyMapping(scancode: 0x4D)
        case kVK_ANSI_Keypad7: return RemoteKeyMapping(scancode: 0x47)
        case kVK_ANSI_Keypad8: return RemoteKeyMapping(scancode: 0x48)
        case kVK_ANSI_Keypad9: return RemoteKeyMapping(scancode: 0x49)
        case kVK_F1: return RemoteKeyMapping(scancode: 0x3B)
        case kVK_F2: return RemoteKeyMapping(scancode: 0x3C)
        case kVK_F3: return RemoteKeyMapping(scancode: 0x3D)
        case kVK_F4: return RemoteKeyMapping(scancode: 0x3E)
        case kVK_F5: return RemoteKeyMapping(scancode: 0x3F)
        case kVK_F6: return RemoteKeyMapping(scancode: 0x40)
        case kVK_F7: return RemoteKeyMapping(scancode: 0x41)
        case kVK_F8: return RemoteKeyMapping(scancode: 0x42)
        case kVK_F9: return RemoteKeyMapping(scancode: 0x43)
        case kVK_F10: return RemoteKeyMapping(scancode: 0x44)
        case kVK_F11: return RemoteKeyMapping(scancode: 0x57)
        case kVK_F12: return RemoteKeyMapping(scancode: 0x58)
        case kVK_Home: return RemoteKeyMapping(scancode: 0x47, extended: true)
        case kVK_PageUp: return RemoteKeyMapping(scancode: 0x49, extended: true)
        case kVK_ForwardDelete: return RemoteKeyMapping(scancode: 0x53, extended: true)
        case kVK_End: return RemoteKeyMapping(scancode: 0x4F, extended: true)
        case kVK_PageDown: return RemoteKeyMapping(scancode: 0x51, extended: true)
        case kVK_LeftArrow: return RemoteKeyMapping(scancode: 0x4B, extended: true)
        case kVK_RightArrow: return RemoteKeyMapping(scancode: 0x4D, extended: true)
        case kVK_DownArrow: return RemoteKeyMapping(scancode: 0x50, extended: true)
        case kVK_UpArrow: return RemoteKeyMapping(scancode: 0x48, extended: true)
        default: return nil
        }
    }

    /// 生成按键事件；未映射的键返回 nil。
    public static func keyEvent(forMacKeyCode keyCode: UInt16, down: Bool) -> RemoteInputEvent? {
        guard let mapping = mapping(forMacKeyCode: keyCode) else { return nil }
        return .key(scancode: mapping.scancode, extended: mapping.extended, down: down)
    }
}
