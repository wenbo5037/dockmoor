import CoreGraphics
import Foundation

/// 远程画面的一次脏矩形更新（BGRA8888）。
///
/// `pixels` 仅包含 `[x, x+width) × [y, y+height)` 的紧凑像素数据，行跨度固定为 `width * 4`。
/// 大帧不经过 JSON/base64；该结构将在 RPC 层以二进制帧或共享内存转发。
public struct RemoteFrameUpdate: Sendable, Equatable {
    public let frameWidth: Int
    public let frameHeight: Int
    public let stride: Int
    public let sequence: UInt64
    public let x: Int
    public let y: Int
    public let width: Int
    public let height: Int
    public let fullFrame: Bool
    public let timestampNs: UInt64
    public let pixels: Data

    public init(
        frameWidth: Int,
        frameHeight: Int,
        stride: Int,
        sequence: UInt64,
        x: Int,
        y: Int,
        width: Int,
        height: Int,
        fullFrame: Bool,
        timestampNs: UInt64,
        pixels: Data
    ) {
        self.frameWidth = frameWidth
        self.frameHeight = frameHeight
        self.stride = stride
        self.sequence = sequence
        self.x = x
        self.y = y
        self.width = width
        self.height = height
        self.fullFrame = fullFrame
        self.timestampNs = timestampNs
        self.pixels = pixels
    }
}

/// 远程鼠标动作；字符串值与 Go 内核 `rdp.MouseAction` 及 helper 控制命令一致。
public enum RemoteMouseAction: String, Sendable, Equatable, CaseIterable {
    case move
    case leftDown = "left_down"
    case leftUp = "left_up"
    case rightDown = "right_down"
    case rightUp = "right_up"
    case middleDown = "middle_down"
    case middleUp = "middle_up"
    case wheel
}

/// 转发给 Go 内核 / RDP helper 的输入事件。
public enum RemoteInputEvent: Sendable, Equatable {
    case key(scancode: UInt8, extended: Bool, down: Bool)
    case unicode(codepoint: UInt16, down: Bool)
    case mouse(action: RemoteMouseAction, x: Int, y: Int, wheelDelta: Int)
}

/// 画面缩放与鼠标坐标映射（纯函数，便于单元测试）。
public enum FrameGeometry {
    /// 等比缩放并居中（aspect-fit）后的内容矩形，坐标使用视图坐标系（原点左下角）。
    public static func fittedRect(
        frameWidth: Int,
        frameHeight: Int,
        viewSize: CGSize
    ) -> CGRect {
        guard frameWidth > 0, frameHeight > 0, viewSize.width > 0, viewSize.height > 0 else {
            return .zero
        }
        let fw = CGFloat(frameWidth)
        let fh = CGFloat(frameHeight)
        let scale = min(viewSize.width / fw, viewSize.height / fh)
        let width = fw * scale
        let height = fh * scale
        let x = (viewSize.width - width) / 2
        let y = (viewSize.height - height) / 2
        return CGRect(x: x, y: y, width: width, height: height)
    }

    /// 把视图坐标（左下原点）映射为远程像素坐标（左上原点），超出画面时夹紧到边缘。
    /// 无有效画面尺寸或视图尺寸时返回 nil。
    public static func remotePoint(
        viewPoint: CGPoint,
        viewSize: CGSize,
        frameWidth: Int,
        frameHeight: Int
    ) -> (x: Int, y: Int)? {
        guard frameWidth > 0, frameHeight > 0, viewSize.width > 0, viewSize.height > 0 else {
            return nil
        }
        let rect = fittedRect(frameWidth: frameWidth, frameHeight: frameHeight, viewSize: viewSize)
        guard rect.width > 0, rect.height > 0 else { return nil }
        let nx = min(max((viewPoint.x - rect.minX) / rect.width, 0), 1)
        let nyFromBottom = min(max((viewPoint.y - rect.minY) / rect.height, 0), 1)
        let ny = 1 - nyFromBottom
        let x = min(frameWidth - 1, max(0, Int(nx * CGFloat(frameWidth))))
        let y = min(frameHeight - 1, max(0, Int(ny * CGFloat(frameHeight))))
        return (x, y)
    }
}
