import Carbon.HIToolbox
import Foundation
import Testing
@testable import DockmoorFrames

@Suite("VNC keysym 与按键映射")
struct VNCInputTests {
    @Test("打印字符优先使用系统布局字符，非 ASCII 使用 Unicode keysym")
    func printableCharacters() {
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_ANSI_A), characters: "a") == 0x61)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_ANSI_A), characters: "A") == 0x41)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_ANSI_1), characters: "!") == 0x21)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_Space), characters: " ") == 0x20)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_ANSI_A), characters: "中") == 0x0100_4E2D)
        // 控制组合键 / 抬起事件没有可打印字符时回退到 US 键码表。
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_ANSI_C), characters: "\u{03}") == 0x63)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_ANSI_A), characters: nil) == 0x61)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_Space), characters: nil) == 0x20)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: 0xFFFF) == nil)
    }

    @Test("控制键、方向键、功能键、修饰键与数字键盘使用固定 keysym")
    func specialKeys() {
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_Return)) == 0xFF0D)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_Tab)) == 0xFF09)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_Delete)) == 0xFF08)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_Escape)) == 0xFF1B)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_ForwardDelete)) == 0xFFFF)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_LeftArrow)) == 0xFF51)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_UpArrow)) == 0xFF52)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_RightArrow)) == 0xFF53)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_DownArrow)) == 0xFF54)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_Home)) == 0xFF50)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_End)) == 0xFF57)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_PageUp)) == 0xFF55)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_PageDown)) == 0xFF56)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_Shift)) == 0xFFE1)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_RightShift)) == 0xFFE2)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_Control)) == 0xFFE3)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_RightControl)) == 0xFFE4)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_Option)) == 0xFFE9)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_RightOption)) == 0xFFEA)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_Command)) == 0xFFEB)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_RightCommand)) == 0xFFEC)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_CapsLock)) == 0xFFE5)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_F1)) == 0xFFBE)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_F12)) == 0xFFC9)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_ANSI_Keypad0)) == 0xFFB0)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_ANSI_Keypad9)) == 0xFFB9)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_ANSI_KeypadEnter)) == 0xFF8D)
        #expect(VNCKeyMapper.keysym(forMacKeyCode: UInt16(kVK_ANSI_KeypadPlus)) == 0xFFAB)
    }
}
