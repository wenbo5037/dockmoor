import CoreGraphics
import Observation

/// 主窗口骨架的布局状态（纯 UI 状态，不持久化颜色或连接信息）。
///
/// 阶段 B2 先支持侧边栏宽度拖动（220–340，默认 260）与右侧面板折叠；
/// 后续 B4 再把用户可调项持久化到本地 JSON。
@MainActor
@Observable
public final class WorkspaceLayout {
    /// 侧边栏当前宽度（点）；取值范围 `sidebarMinWidth...sidebarMaxWidth`。
    public var sidebarWidth: CGFloat

    /// 右侧面板是否展开。
    public var isRightPanelVisible: Bool

    /// 右侧面板固定宽度（点）。
    public let rightPanelWidth: CGFloat

    public init(
        sidebarWidth: CGFloat = LayoutMetrics.sidebarDefaultWidth,
        isRightPanelVisible: Bool = true,
        rightPanelWidth: CGFloat = LayoutMetrics.rightPanelDefaultWidth
    ) {
        self.sidebarWidth = Self.clampSidebarWidth(sidebarWidth)
        self.isRightPanelVisible = isRightPanelVisible
        self.rightPanelWidth = rightPanelWidth
    }

    /// 按拖动增量调整侧边栏宽度，并夹取到允许范围。
    public func resizeSidebar(by deltaX: CGFloat) {
        sidebarWidth = Self.clampSidebarWidth(sidebarWidth + deltaX)
    }

    /// 直接设置侧边栏宽度（来自设置页或持久化设置），并夹取到允许范围。
    public func setSidebarWidth(_ width: CGFloat) {
        let clamped = Self.clampSidebarWidth(width)
        if sidebarWidth != clamped {
            sidebarWidth = clamped
        }
    }

    /// 折叠 / 展开右侧面板。
    public func toggleRightPanel() {
        isRightPanelVisible.toggle()
    }

    private static func clampSidebarWidth(_ width: CGFloat) -> CGFloat {
        min(max(width, LayoutMetrics.sidebarMinWidth), LayoutMetrics.sidebarMaxWidth)
    }
}