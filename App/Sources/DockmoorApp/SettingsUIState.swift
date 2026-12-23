import DockmoorUI
import Observation

/// 设置窗口的纯 UI 状态（不持久化；由 AppDelegate 常驻持有，避免使用 SwiftUI `@State`）。
///
/// 当前环境只有 Command Line Tools，Swift 工具链缺少 SwiftUIMacros，`@State` 不可用。
@MainActor
@Observable
final class SettingsUIState {
    /// 当前选中的设置分类（默认外观）。
    var selectedCategory: SettingsCategory = .appearance
    /// 字体族列表是否展开。
    var isFontPickerExpanded = false
    /// 字体族搜索关键词。
    var fontSearchText = ""
    /// 主题导入 / 导出等操作的结果提示；nil 表示不显示。
    var noticeText: String?
    /// 提示是否为错误（错误用 error 色，成功用 success 色）。
    var noticeIsError = false

    func showNotice(_ text: String, isError: Bool = false) {
        noticeText = text
        noticeIsError = isError
    }

    func clearNotice() {
        noticeText = nil
        noticeIsError = false
    }
}
