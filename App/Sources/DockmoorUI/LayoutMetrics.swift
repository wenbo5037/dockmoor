import CoreGraphics

/// 固定的排版与尺寸基线（4pt 网格）。
///
/// 这些是主题规范里“固定项”对应的数值：主窗口、侧边栏、工具栏、标签栏、
/// 列表行高、控件高度、间距与字号等。UI 代码应引用这里的常量，不要散落魔法数字。
public enum LayoutMetrics {
    // MARK: 间距（4pt 网格：8 / 12 / 16 / 24）

    public static let spacingXS: CGFloat = 8
    public static let spacingS: CGFloat = 12
    public static let spacingM: CGFloat = 16
    public static let spacingL: CGFloat = 24

    // MARK: 主窗口

    public static let windowDefaultWidth: CGFloat = 1280
    public static let windowDefaultHeight: CGFloat = 800
    /// 主窗口外框最小宽度。
    public static let windowMinWidth: CGFloat = 1000
    /// 主窗口外框最小高度（含 macOS 标准标题栏 28pt）。
    public static let windowMinHeight: CGFloat = 640
    /// 内容区最小高度：外框 640 减去标准标题栏 28，使 SwiftUI 窗口外框正好可缩到 640。
    public static let windowMinContentHeight: CGFloat = windowMinHeight - 28

    // MARK: 侧边栏

    public static let sidebarDefaultWidth: CGFloat = 260
    public static let sidebarMinWidth: CGFloat = 220
    public static let sidebarMaxWidth: CGFloat = 340

    // MARK: 右侧面板

    public static let rightPanelDefaultWidth: CGFloat = 340
    public static let rightPanelMinWidth: CGFloat = 300
    public static let rightPanelMaxWidth: CGFloat = 520

    // MARK: 列表与输入

    /// 主机列表行高（J3：两行文字 + 协议徽标 + 快捷连接按钮）。
    public static let hostRowHeight: CGFloat = 56
    /// 搜索框高度。
    public static let searchFieldHeight: CGFloat = 32
    /// 列表项左右内边距。
    public static let listItemHorizontalPadding: CGFloat = 12

    // MARK: 栏位高度

    /// 顶部工具栏高度。
    public static let toolbarHeight: CGFloat = 44
    /// 标签栏高度。
    public static let tabBarHeight: CGFloat = 36
    /// 状态栏高度（固定）。
    public static let statusBarHeight: CGFloat = 24

    // MARK: 标签页

    public static let tabHorizontalPadding: CGFloat = 12
    public static let tabSpacing: CGFloat = 4

    // MARK: 内容区

    /// 终端容器内边距。
    public static let terminalInset: CGFloat = 12
    /// 面板内边距。
    public static let panelInset: CGFloat = 12
    /// 分屏 / 结构线宽度（1px，不做粗分隔条）。
    public static let structureLineWidth: CGFloat = 1
    /// 分隔条命中区域宽度（视觉仍是 1px 线）。
    public static let resizeHandleHitWidth: CGFloat = 9

    // MARK: 控件

    /// 按钮 / 输入框标准高度。
    public static let controlHeight: CGFloat = 32
    /// 工具栏按钮高度。
    public static let toolbarButtonHeight: CGFloat = 30
    /// 标准圆角。
    public static let cornerRadius: CGFloat = 6
    /// 边框宽度。
    public static let borderWidth: CGFloat = 1
    /// 焦点边框宽度。
    public static let focusBorderWidth: CGFloat = 2
    /// 最小点击区域（关闭按钮、图标按钮等）。
    public static let minHitTarget: CGFloat = 28

    // MARK: 字号

    /// UI 正文。
    public static let fontSizeBody: CGFloat = 13
    /// 次要文字。
    public static let fontSizeSecondary: CGFloat = 12
    /// 分组标题。
    public static let fontSizeGroupTitle: CGFloat = 15
}