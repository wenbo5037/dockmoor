import AppKit
import Carbon.HIToolbox
import Foundation

/// 转发给 Go 内核 VNC 会话的输入事件（与 `FrameVNCInput` 负载语义对齐）。
public enum VNCInputEvent: Sendable, Equatable {
    /// 键盘事件：`keysym` 为 X11 keysym，不能为 0。
    case key(keysym: UInt32, down: Bool)
    /// 指针事件：`buttonMask` 使用低 5 位（bit0 左键、bit1 中键、bit2 右键）。
    case pointer(buttonMask: UInt8, x: Int, y: Int)
}

/// macOS 虚拟键码与字符 → X11 keysym 映射（纯函数）。
///
/// VNC/RFB 传输 keysym 而不是 PC 扫描码；打印字符优先使用系统布局产生的字符
/// （ASCII 直接作为 keysym，非 ASCII 使用 `0x01000000 | Unicode` 形式），
/// 控制键、方向键、功能键与修饰键使用固定 keysym。
public enum VNCKeyMapper {
    public static let unicodeKeysymBase: UInt32 = 0x0100_0000

    /// 不依赖字符事件的控制键 / 功能键 / 修饰键映射。
    public static func specialKeysym(forMacKeyCode keyCode: UInt16) -> UInt32? {
        switch Int(keyCode) {
        case kVK_Return: return 0xFF0D
        case kVK_Tab: return 0xFF09
        case kVK_Delete: return 0xFF08
        case kVK_Escape: return 0xFF1B
        case kVK_ForwardDelete: return 0xFFFF
        case kVK_LeftArrow: return 0xFF51
        case kVK_UpArrow: return 0xFF52
        case kVK_RightArrow: return 0xFF53
        case kVK_DownArrow: return 0xFF54
        case kVK_Home: return 0xFF50
        case kVK_End: return 0xFF57
        case kVK_PageUp: return 0xFF55
        case kVK_PageDown: return 0xFF56
        case kVK_Help: return 0xFF63

        case kVK_Shift: return 0xFFE1
        case kVK_RightShift: return 0xFFE2
        case kVK_Control: return 0xFFE3
        case kVK_RightControl: return 0xFFE4
        case kVK_Option: return 0xFFE9
        case kVK_RightOption: return 0xFFEA
        case kVK_Command: return 0xFFEB
        case kVK_RightCommand: return 0xFFEC
        case kVK_CapsLock: return 0xFFE5

        case kVK_F1: return 0xFFBE
        case kVK_F2: return 0xFFBF
        case kVK_F3: return 0xFFC0
        case kVK_F4: return 0xFFC1
        case kVK_F5: return 0xFFC2
        case kVK_F6: return 0xFFC3
        case kVK_F7: return 0xFFC4
        case kVK_F8: return 0xFFC5
        case kVK_F9: return 0xFFC6
        case kVK_F10: return 0xFFC7
        case kVK_F11: return 0xFFC8
        case kVK_F12: return 0xFFC9

        case kVK_ANSI_KeypadEnter: return 0xFF8D
        case kVK_ANSI_KeypadDecimal: return 0xFFAE
        case kVK_ANSI_KeypadMultiply: return 0xFFAA
        case kVK_ANSI_KeypadPlus: return 0xFFAB
        case kVK_ANSI_KeypadClear: return 0xFF9C
        case kVK_ANSI_KeypadDivide: return 0xFFAF
        case kVK_ANSI_KeypadMinus: return 0xFFAD
        case kVK_ANSI_KeypadEquals: return 0xFFBD
        case kVK_ANSI_Keypad0: return 0xFFB0
        case kVK_ANSI_Keypad1: return 0xFFB1
        case kVK_ANSI_Keypad2: return 0xFFB2
        case kVK_ANSI_Keypad3: return 0xFFB3
        case kVK_ANSI_Keypad4: return 0xFFB4
        case kVK_ANSI_Keypad5: return 0xFFB5
        case kVK_ANSI_Keypad6: return 0xFFB6
        case kVK_ANSI_Keypad7: return 0xFFB7
        case kVK_ANSI_Keypad8: return 0xFFB8
        case kVK_ANSI_Keypad9: return 0xFFB9
        default: return nil
        }
    }

    /// US 布局虚拟键码到 keysym 的回退表（用于按键抬起或控制组合键没有可打印字符时）。
    public static func fallbackKeysym(forMacKeyCode keyCode: UInt16) -> UInt32? {
        switch Int(keyCode) {
        case kVK_ANSI_A: return 0x61
        case kVK_ANSI_S: return 0x73
        case kVK_ANSI_D: return 0x64
        case kVK_ANSI_F: return 0x66
        case kVK_ANSI_H: return 0x68
        case kVK_ANSI_G: return 0x67
        case kVK_ANSI_Z: return 0x7A
        case kVK_ANSI_X: return 0x78
        case kVK_ANSI_C: return 0x63
        case kVK_ANSI_V: return 0x76
        case kVK_ANSI_B: return 0x62
        case kVK_ANSI_Q: return 0x71
        case kVK_ANSI_W: return 0x77
        case kVK_ANSI_E: return 0x65
        case kVK_ANSI_R: return 0x72
        case kVK_ANSI_Y: return 0x79
        case kVK_ANSI_T: return 0x74
        case kVK_ANSI_1: return 0x31
        case kVK_ANSI_2: return 0x32
        case kVK_ANSI_3: return 0x33
        case kVK_ANSI_4: return 0x34
        case kVK_ANSI_6: return 0x36
        case kVK_ANSI_5: return 0x35
        case kVK_ANSI_Equal: return 0x3D
        case kVK_ANSI_9: return 0x39
        case kVK_ANSI_7: return 0x37
        case kVK_ANSI_Minus: return 0x2D
        case kVK_ANSI_8: return 0x38
        case kVK_ANSI_0: return 0x30
        case kVK_ANSI_RightBracket: return 0x5D
        case kVK_ANSI_O: return 0x6F
        case kVK_ANSI_U: return 0x75
        case kVK_ANSI_LeftBracket: return 0x5B
        case kVK_ANSI_I: return 0x69
        case kVK_ANSI_P: return 0x70
        case kVK_ANSI_L: return 0x6C
        case kVK_ANSI_J: return 0x6A
        case kVK_ANSI_Quote: return 0x27
        case kVK_ANSI_K: return 0x6B
        case kVK_ANSI_Semicolon: return 0x3B
        case kVK_ANSI_Backslash: return 0x5C
        case kVK_ANSI_Comma: return 0x2C
        case kVK_ANSI_Slash: return 0x2F
        case kVK_ANSI_N: return 0x6E
        case kVK_ANSI_M: return 0x6D
        case kVK_ANSI_Period: return 0x2E
        case kVK_Space: return 0x20
        case kVK_ANSI_Grave: return 0x60
        default: return nil
        }
    }

    /// 计算按键对应的 X11 keysym；无法映射时返回 nil。
    ///
    /// - Parameters:
    ///   - keyCode: macOS 虚拟键码。
    ///   - characters: `NSEvent.characters`（按键按下时包含 Shift 等修饰后的字符）。
    public static func keysym(forMacKeyCode keyCode: UInt16, characters: String? = nil) -> UInt32? {
        if let special = specialKeysym(forMacKeyCode: keyCode) {
            return special
        }
        if let scalar = characters?.unicodeScalars.first {
            let value = scalar.value
            if value >= 0x20 && value <= 0x7E {
                return value
            }
            if value >= 0xA0 && value <= 0x10FFFF && !(0xD800...0xDFFF).contains(value) {
                return unicodeKeysymBase | value
            }
        }
        return fallbackKeysym(forMacKeyCode: keyCode)
    }
}
