import AppKit
import Foundation
import SwiftUI

/// 主题中的单个 sRGB 颜色（8 位通道 + alpha）。
///
/// 以纯值类型保存色值，不绑定具体 UI 框架；SwiftUI、AppKit 与 SwiftTerm
/// 都从同一份 token 转换得到各自需要的颜色类型。
public struct ThemeColor: Equatable, Hashable, Sendable {
    public let red: UInt8
    public let green: UInt8
    public let blue: UInt8
    public let alpha: Double

    public init(red: UInt8, green: UInt8, blue: UInt8, alpha: Double = 1.0) {
        self.red = red
        self.green = green
        self.blue = blue
        self.alpha = alpha
    }

    /// 由 0xRRGGBB 十六进制字面量构造。
    public init(hex: UInt32, alpha: Double = 1.0) {
        self.red = UInt8((hex >> 16) & 0xFF)
        self.green = UInt8((hex >> 8) & 0xFF)
        self.blue = UInt8(hex & 0xFF)
        self.alpha = alpha
    }

    /// 解析 `#rrggbb` 或 `#rrggbbaa`（大小写均可，允许首尾空白）；格式不合法返回 nil。
    public init?(hexString: String) {
        let trimmed = hexString.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.hasPrefix("#") else { return nil }
        let digits = String(trimmed.dropFirst())
        guard digits.count == 6 || digits.count == 8 else { return nil }
        guard let value = UInt64(digits, radix: 16) else { return nil }
        if digits.count == 6 {
            self.init(
                red: UInt8((value >> 16) & 0xFF),
                green: UInt8((value >> 8) & 0xFF),
                blue: UInt8(value & 0xFF),
                alpha: 1.0
            )
        } else {
            self.init(
                red: UInt8((value >> 24) & 0xFF),
                green: UInt8((value >> 16) & 0xFF),
                blue: UInt8((value >> 8) & 0xFF),
                alpha: Double(value & 0xFF) / 255.0
            )
        }
    }

    /// 小写 `#rrggbb` 形式（不含 alpha），用于调试与设置页展示。
    public var hexString: String {
        String(format: "#%02x%02x%02x", red, green, blue)
    }

    /// 用于主题 JSON 的十六进制形式：alpha 不透明时为 `#rrggbb`，否则为 `#rrggbbaa`。
    public var hexStringWithAlpha: String {
        if alpha >= 0.999 {
            return hexString
        }
        let alphaByte = UInt8((min(max(alpha, 0), 1) * 255.0).rounded())
        return String(format: "#%02x%02x%02x%02x", red, green, blue, alphaByte)
    }

    /// SwiftUI 颜色。
    public var color: Color {
        Color(
            .sRGB,
            red: Double(red) / 255.0,
            green: Double(green) / 255.0,
            blue: Double(blue) / 255.0,
            opacity: alpha
        )
    }

    /// AppKit 颜色（供 SwiftTerm 等 AppKit 视图使用）。
    public var nsColor: NSColor {
        NSColor(
            srgbRed: CGFloat(red) / 255.0,
            green: CGFloat(green) / 255.0,
            blue: CGFloat(blue) / 255.0,
            alpha: CGFloat(alpha)
        )
    }

    /// 16 位通道值（0...65535），供 SwiftTerm 等使用 16 位颜色的库。
    public var red16: UInt16 { UInt16(red) * 257 }
    public var green16: UInt16 { UInt16(green) * 257 }
    public var blue16: UInt16 { UInt16(blue) * 257 }
}