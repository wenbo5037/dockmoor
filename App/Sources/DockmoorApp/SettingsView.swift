import AppKit
import DockmoorUI
import SwiftUI
import UniformTypeIdentifiers

/// 只读色板条目（固定项页展示核心色板用，不绑定任何控件）。
private struct ReadOnlyPaletteSwatch: Identifiable {
    let name: String
    let hex: String
    let color: Color
    var id: String { name }
}

/// 设置窗口根视图：主题从环境里的设置 / 主题目录动态解析（切换主题后设置页同步换色）。
struct SettingsRootView: View {
    @Environment(SettingsStore.self) private var settings
    @Environment(ThemeCatalog.self) private var catalog

    var body: some View {
        SettingsView()
            .theme(catalog.theme(named: settings.settings.appearance.themeName))
            .preferredColorScheme(.dark)
    }
}

/// Dockmoor 设置窗口（阶段 B4–B5）：左侧分类，右侧表单。
///
/// 排版基线：页面左右边距 16、分组间距 20、组内行间距 8、分组标题 15、
/// 正文 13、说明 12、控件高 30–32、圆角 6–8、最小点击区 28。
/// 所有可调项修改后立即生效并写入 `settings.json`；SwiftTerm 不支持的行高 / 字距 / 连字
/// 不放置无效控件，只显示原因说明。
/// B5 增加「固定项」只读页（安全规则、核心色板、排版基线）与「恢复默认设置」。
struct SettingsView: View {
    @Environment(SettingsStore.self) private var store
    @Environment(ThemeCatalog.self) private var catalog
    @Environment(SettingsUIState.self) private var ui
    @Environment(\.theme) private var theme

    var body: some View {
        // 在 body 顶层读取两组设置，确保 @Observable 跟踪到任意字段变化并刷新表单。
        let appearance = store.settings.appearance
        let terminal = store.settings.terminal

        HStack(spacing: 0) {
            categorySidebar

            Rectangle()
                .fill(theme.panelBorder.color.opacity(0.55))
                .frame(width: LayoutMetrics.structureLineWidth)

            VStack(alignment: .leading, spacing: 0) {
                pageHeader(category: ui.selectedCategory)
                noticeArea
                Rectangle()
                    .fill(theme.panelBorder.color.opacity(0.45))
                    .frame(height: LayoutMetrics.structureLineWidth)
                ScrollView(.vertical, showsIndicators: true) {
                    VStack(alignment: .leading, spacing: 20) {
                        switch ui.selectedCategory {
                        case .appearance:
                            appearanceForm(appearance: appearance)
                        case .terminal:
                            terminalForm(terminal: terminal)
                        case .fixed:
                            fixedItemsForm()
                        case .connection, .general, .security:
                            EmptyView()
                        }
                    }
                    .padding(.horizontal, LayoutMetrics.spacingM)
                    .padding(.vertical, LayoutMetrics.spacingM)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(theme.windowBackground.color)
        }
        .frame(width: 800, height: 620)
        .background(theme.windowBackground.color)
    }

    // MARK: - 左侧分类

    private var categorySidebar: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            VStack(alignment: .leading, spacing: 4) {
                Text(verbatim: "Dockmoor")
                    .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
                    .foregroundStyle(theme.textPrimary.color)
                Text(verbatim: "设置")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
            }
            .padding(.horizontal, LayoutMetrics.spacingS)
            .padding(.top, LayoutMetrics.spacingM)

            VStack(spacing: LayoutMetrics.tabSpacing) {
                categoryRow(.appearance)
                categoryRow(.terminal)
                categoryRow(.fixed)
            }
            .padding(.horizontal, LayoutMetrics.spacingXS)

            Spacer(minLength: LayoutMetrics.spacingS)

            resetDefaultsButton
                .padding(.horizontal, LayoutMetrics.spacingXS)

            Text(verbatim: "连接、通用与安全设置\n将随对应功能阶段接入。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
                .lineSpacing(3)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.horizontal, LayoutMetrics.spacingS)
                .padding(.top, LayoutMetrics.spacingXS)
                .padding(.bottom, LayoutMetrics.spacingS)
        }
        .frame(width: 180, alignment: .leading)
        .frame(maxHeight: .infinity, alignment: .topLeading)
        .background(theme.sidebarBackground.color)
    }

    private func categoryRow(_ category: SettingsCategory) -> some View {
        let selected = ui.selectedCategory == category
        return Button {
            ui.selectedCategory = category
            ui.clearNotice()
        } label: {
            HStack(spacing: LayoutMetrics.spacingXS) {
                RoundedRectangle(cornerRadius: 1)
                    .fill(selected ? theme.focusBorder.color : Color.clear)
                    .frame(width: 2, height: 16)
                Text(verbatim: category.title)
                    .font(.system(size: LayoutMetrics.fontSizeBody, weight: selected ? .medium : .regular))
                    .foregroundStyle(selected ? theme.listSelectionForeground.color : theme.sidebarForeground.color)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, LayoutMetrics.spacingXS)
            .frame(height: 34)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                selected ? theme.listSelectionBackground.color : Color.clear,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    private var resetDefaultsButton: some View {
        Button {
            confirmResetToDefaults()
        } label: {
            Text(verbatim: "恢复默认设置…")
                .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                .foregroundStyle(theme.textPrimary.color)
                .frame(maxWidth: .infinity, minHeight: LayoutMetrics.toolbarButtonHeight)
                .background(
                    theme.panelBackground.color,
                    in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        .strokeBorder(theme.inputBorder.color.opacity(0.8), lineWidth: LayoutMetrics.borderWidth)
                )
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help("恢复外观与终端的全部默认设置（不删除已导入的自定义主题）")
    }

    private func confirmResetToDefaults() {
        let alert = NSAlert()
        alert.messageText = "恢复默认设置？"
        alert.informativeText = "外观与终端将恢复默认值并立即生效；已导入的自定义主题文件 themes.json 不会被删除。"
        alert.addButton(withTitle: "恢复默认")
        alert.addButton(withTitle: "取消")
        guard alert.runModal() == .alertFirstButtonReturn else { return }
        store.resetToDefaults()
        ui.isFontPickerExpanded = false
        ui.fontSearchText = ""
        if let error = store.lastError {
            ui.showNotice(error, isError: true)
        } else {
            ui.showNotice("已恢复默认设置并写入 settings.json。")
        }
    }

    // MARK: - 页头与提示

    private func pageHeader(category: SettingsCategory) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: LayoutMetrics.spacingM) {
            VStack(alignment: .leading, spacing: 4) {
                Text(verbatim: category.title)
                    .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
                    .foregroundStyle(theme.textPrimary.color)
                Text(verbatim: categoryDescription(category))
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
            Text(verbatim: category == .fixed ? "只读 · 不可修改" : "修改立即生效并自动保存")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
                .lineLimit(1)
        }
        .padding(.horizontal, LayoutMetrics.spacingM)
        .padding(.top, LayoutMetrics.spacingM)
        .padding(.bottom, LayoutMetrics.spacingS)
    }

    private func categoryDescription(_ category: SettingsCategory) -> String {
        switch category {
        case .appearance:
            return "主题、字体、光标与布局；外观配置写入 settings.json，自定义主题写入 themes.json。"
        case .terminal:
            return "回滚缓冲区与终端行为；修改立即作用于已打开的终端并写入 settings.json。"
        case .fixed:
            return "安全规则、Dockmoor Aurora 核心色板与排版基线固定项，仅只读展示，不提供关闭开关或编辑控件。"
        case .connection:
            return "SSH config、超时、心跳与转发设置将随 SSH 阶段接入。"
        case .general:
            return "启动恢复、关闭确认与日志保留将随对应阶段接入。"
        case .security:
            return "日志查看、主机指纹与 Keychain 管理将随安全阶段接入。"
        }
    }

    @ViewBuilder
    private var noticeArea: some View {
        if let notice = ui.noticeText {
            HStack(alignment: .top, spacing: LayoutMetrics.spacingXS) {
                Text(verbatim: notice)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(ui.noticeIsError ? theme.error.color : theme.success.color)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: LayoutMetrics.spacingXS)
                Button {
                    ui.clearNotice()
                } label: {
                    Image(systemName: "xmark")
                        .font(.system(size: 10, weight: .medium))
                        .foregroundStyle(theme.textSecondary.color)
                        .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("关闭提示")
            }
            .padding(.horizontal, LayoutMetrics.spacingS)
            .padding(.vertical, LayoutMetrics.spacingXS)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                theme.panelBackground.color,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
            .overlay(
                RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    .strokeBorder(
                        (ui.noticeIsError ? theme.error : theme.success).color.opacity(0.6),
                        lineWidth: LayoutMetrics.borderWidth
                    )
            )
            .padding(.horizontal, LayoutMetrics.spacingM)
            .padding(.bottom, LayoutMetrics.spacingS)
        } else if let error = store.lastError {
            Text(verbatim: error)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.error.color)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.horizontal, LayoutMetrics.spacingM)
                .padding(.bottom, LayoutMetrics.spacingS)
        }
    }

    // MARK: - 复用组件

    private func settingsGroup<Content: View>(
        title: String,
        @ViewBuilder content: () -> Content
    ) -> some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
            Text(verbatim: title)
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .medium))
                .foregroundStyle(theme.textPrimary.color)
            VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
                content()
            }
            .padding(LayoutMetrics.spacingS)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                theme.panelBackground.color,
                in: RoundedRectangle(cornerRadius: 8)
            )
            .overlay(
                RoundedRectangle(cornerRadius: 8)
                    .strokeBorder(theme.panelBorder.color.opacity(0.55), lineWidth: LayoutMetrics.borderWidth)
            )
        }
    }

    private func settingRow<Control: View>(
        title: String,
        description: String,
        @ViewBuilder control: () -> Control
    ) -> some View {
        HStack(alignment: .center, spacing: LayoutMetrics.spacingM) {
            VStack(alignment: .leading, spacing: 4) {
                Text(verbatim: title)
                    .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                    .foregroundStyle(theme.textPrimary.color)
                Text(verbatim: description)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .lineSpacing(2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            control()
                .frame(minHeight: LayoutMetrics.minHitTarget)
        }
        .frame(minHeight: LayoutMetrics.controlHeight)
    }

    /// 库不支持的设置项：不放置任何无效控件，只显示原因说明。
    private func unsupportedRow(title: String, description: String) -> some View {
        settingRow(title: title, description: description) {
            Text(verbatim: "当前库不支持 · 已隐藏")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
                .frame(width: 184, alignment: .trailing)
        }
    }

    private func settingsButton(_ title: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(verbatim: title)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.buttonForeground.color)
                .padding(.horizontal, LayoutMetrics.spacingS)
                .frame(minWidth: LayoutMetrics.minHitTarget, minHeight: LayoutMetrics.toolbarButtonHeight)
                .background(
                    theme.buttonBackground.color,
                    in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        .strokeBorder(theme.panelBorder.color.opacity(0.7), lineWidth: LayoutMetrics.borderWidth)
                )
        }
        .buttonStyle(.plain)
    }

    private func sliderControl(
        _ binding: Binding<Double>,
        range: ClosedRange<Double>,
        step: Double,
        label: String,
        sliderWidth: CGFloat = 168
    ) -> some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Slider(value: binding, in: range, step: step)
                .tint(theme.focusBorder.color)
                .frame(width: sliderWidth)
            Text(verbatim: label)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .monospacedDigit()
                .foregroundStyle(theme.textPrimary.color)
                .frame(width: 84, alignment: .trailing)
                .lineLimit(1)
        }
        .frame(minHeight: LayoutMetrics.minHitTarget)
    }

    private func switchControl(_ binding: Binding<Bool>) -> some View {
        Toggle("", isOn: binding)
            .labelsHidden()
            .toggleStyle(.switch)
            .tint(theme.focusBorder.color)
            .frame(minWidth: 44, minHeight: LayoutMetrics.minHitTarget, alignment: .trailing)
    }

    private func textFieldStyle(_ content: some View) -> some View {
        content
            .textFieldStyle(.plain)
            .font(.system(size: LayoutMetrics.fontSizeBody))
            .foregroundStyle(theme.textPrimary.color)
            .padding(.horizontal, LayoutMetrics.spacingXS)
            .frame(height: LayoutMetrics.controlHeight)
            .background(
                theme.inputBackground.color,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
            .overlay(
                RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    .strokeBorder(theme.inputBorder.color, lineWidth: LayoutMetrics.borderWidth)
            )
    }

    // MARK: - Binding（手动构造，不使用 @State / @Binding 宏）

    private func appearanceBinding<T>(_ keyPath: WritableKeyPath<AppearanceSettings, T>) -> Binding<T> {
        Binding(
            get: { store.settings.appearance[keyPath: keyPath] },
            set: { newValue in
                store.updateAppearance { appearance in
                    appearance[keyPath: keyPath] = newValue
                }
            }
        )
    }

    private func terminalBinding<T>(_ keyPath: WritableKeyPath<TerminalSettings, T>) -> Binding<T> {
        Binding(
            get: { store.settings.terminal[keyPath: keyPath] },
            set: { newValue in
                store.updateTerminal { terminal in
                    terminal[keyPath: keyPath] = newValue
                }
            }
        )
    }

    private var themeNameBinding: Binding<String> {
        Binding(
            get: { catalog.theme(named: store.settings.appearance.themeName).name },
            set: { name in
                store.updateAppearance { $0.themeName = name }
            }
        )
    }

    private var chineseFallbackBinding: Binding<String> {
        Binding(
            get: { store.settings.appearance.terminalChineseFallbackFont },
            set: { family in
                store.updateAppearance { $0.terminalChineseFallbackFont = family }
            }
        )
    }

    private var scrollbackBinding: Binding<Double> {
        Binding(
            get: { Double(store.settings.terminal.scrollbackLines) },
            set: { newValue in
                store.updateTerminal { terminal in
                    terminal.scrollbackLines = Int(newValue.rounded())
                }
            }
        )
    }

    // MARK: - 外观表单

    private func appearanceForm(appearance: AppearanceSettings) -> some View {
        let resolvedFont = TerminalFontResolver.resolve(appearance)
        return VStack(alignment: .leading, spacing: 20) {
            themeGroup
            fontGroup(appearance: appearance, resolved: resolvedFont)
            cursorGroup
            layoutGroup(appearance: appearance)
        }
    }

    private var themeGroup: some View {
        settingsGroup(title: "主题") {
            settingRow(
                title: "主题",
                description: "当前外观主题，默认 Dockmoor Aurora。核心色板固定，只能切换或导入完整主题 JSON，不提供逐色修改。"
            ) {
                Picker("主题", selection: themeNameBinding) {
                    ForEach(catalog.themes, id: \.name) { item in
                        Text(verbatim: item.name).tag(item.name)
                    }
                }
                .labelsHidden()
                .pickerStyle(.menu)
                .frame(width: 230, alignment: .trailing)
            }

            settingRow(
                title: "导入 / 导出主题 JSON",
                description: "导出当前主题作为 JSON 模板；导入自定义主题后立即切换并保存到 themes.json，名称不能与内置主题相同。"
            ) {
                HStack(spacing: LayoutMetrics.spacingXS) {
                    settingsButton("导入主题…") { importTheme() }
                    settingsButton("导出主题…") { exportTheme() }
                }
            }
        }
    }

    private func fontGroup(appearance: AppearanceSettings, resolved: ResolvedTerminalFont) -> some View {
        settingsGroup(title: "字体") {
            fontFamilyBlock(appearance: appearance, resolved: resolved)

            settingRow(
                title: "字号",
                description: "终端字号，范围 10–24 pt，默认 14。"
            ) {
                sliderControl(
                    appearanceBinding(\.terminalFontSize),
                    range: SettingsLimits.fontSize,
                    step: 1,
                    label: "\(Int(appearance.terminalFontSize.rounded())) pt"
                )
            }

            settingRow(
                title: "字体粗细",
                description: "终端基础字重，默认常规；粗体 / 斜体等 SGR 属性仍由终端程序控制。"
            ) {
                Picker("字体粗细", selection: appearanceBinding(\.terminalFontWeight)) {
                    ForEach(TerminalFontWeight.allCases, id: \.self) { weight in
                        Text(verbatim: weight.title).tag(weight)
                    }
                }
                .labelsHidden()
                .pickerStyle(.menu)
                .frame(width: 220, alignment: .trailing)
            }

            settingRow(
                title: "中文字体回退",
                description: "终端字体缺少中文字形时使用的回退字体（CoreText cascade list），默认 PingFang SC。"
            ) {
                Picker("中文字体回退", selection: chineseFallbackBinding) {
                    ForEach(chineseFallbackOptions, id: \.self) { family in
                        Text(verbatim: family).tag(family)
                    }
                }
                .labelsHidden()
                .pickerStyle(.menu)
                .frame(width: 220, alignment: .trailing)
            }

            unsupportedRow(
                title: "行高",
                description: "默认 1.3；SwiftTerm 1.11.2 不提供行高 / 行距控制，本项已隐藏控件，避免出现无效开关。"
            )

            unsupportedRow(
                title: "字距",
                description: "默认 0.2；SwiftTerm 1.11.2 不提供字距 / kerning 控制，本项已隐藏控件，避免出现无效开关。"
            )

            unsupportedRow(
                title: "连字",
                description: "默认关闭；SwiftTerm 1.11.2 不支持控制连字，本项已隐藏，不放置无效开关。"
            )
        }
    }

    private func fontFamilyBlock(
        appearance: AppearanceSettings,
        resolved: ResolvedTerminalFont
    ) -> some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
            VStack(alignment: .leading, spacing: 4) {
                Text(verbatim: "终端字体族")
                    .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                    .foregroundStyle(theme.textPrimary.color)
                Text(verbatim: "默认：自动回退链（JetBrainsMono Nerd Font → JetBrainsMono Nerd Font Mono → JetBrains Mono NL → JetBrains Mono → 系统等宽字体）。可手动输入或从已安装等宽 / Nerd Font 中选择，修改立即生效。")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .lineSpacing(2)
                    .fixedSize(horizontal: false, vertical: true)
            }

            HStack(spacing: LayoutMetrics.spacingXS) {
                textFieldStyle(
                    TextField("自动（按默认回退链）", text: appearanceBinding(\.terminalFontFamily))
                )
                .frame(maxWidth: .infinity)

                settingsButton(ui.isFontPickerExpanded ? "收起字体列表" : "选择已安装字体…") {
                    ui.isFontPickerExpanded.toggle()
                }
            }

            if ui.isFontPickerExpanded {
                fontPickerList
            }

            VStack(alignment: .leading, spacing: 4) {
                Text(verbatim: "Dockmoor 泊坞 0123 {} [] ~/src")
                    .font(Font(resolved.font as CTFont))
                    .foregroundStyle(theme.terminalForeground.color)
                    .lineLimit(1)
                    .truncationMode(.tail)
                Text(verbatim: resolvedSummary(resolved))
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(LayoutMetrics.spacingS)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                theme.terminalBackground.color,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
            .overlay(
                RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    .strokeBorder(theme.panelBorder.color.opacity(0.7), lineWidth: LayoutMetrics.borderWidth)
            )
        }
    }

    private var fontPickerList: some View {
        let families = filteredMonospacedFamilies
        let total = TerminalFontResolver.monospacedFamilies.count
        return VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
            HStack(spacing: LayoutMetrics.spacingXS) {
                textFieldStyle(
                    TextField(
                        "搜索已安装等宽 / Nerd Font 字体…",
                        text: Binding(
                            get: { ui.fontSearchText },
                            set: { ui.fontSearchText = $0 }
                        )
                    )
                )
                .frame(maxWidth: .infinity)
                Text(verbatim: "\(families.count) / \(total)")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .monospacedDigit()
                    .foregroundStyle(theme.textSecondary.color)
                    .frame(width: 60, alignment: .trailing)
            }

            ScrollView(.vertical, showsIndicators: true) {
                VStack(spacing: 2) {
                    if families.isEmpty {
                        Text(verbatim: "没有匹配的等宽 / Nerd Font 字体")
                            .font(.system(size: LayoutMetrics.fontSizeSecondary))
                            .foregroundStyle(theme.textSecondary.color)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.horizontal, LayoutMetrics.spacingXS)
                            .frame(height: LayoutMetrics.minHitTarget)
                    } else {
                        ForEach(families, id: \.self) { family in
                            fontRow(family)
                        }
                    }
                }
                .padding(4)
            }
            .frame(height: 168)
            .background(
                theme.windowBackground.color,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
            .overlay(
                RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    .strokeBorder(theme.inputBorder.color.opacity(0.8), lineWidth: LayoutMetrics.borderWidth)
            )
        }
    }

    private var filteredMonospacedFamilies: [String] {
        let query = ui.fontSearchText.trimmingCharacters(in: .whitespacesAndNewlines)
        let all = TerminalFontResolver.monospacedFamilies
        guard !query.isEmpty else { return all }
        return all.filter { $0.localizedCaseInsensitiveContains(query) }
    }

    private func fontRow(_ family: String) -> some View {
        let selected = store.settings.appearance.terminalFontFamily
            .compare(family, options: .caseInsensitive) == .orderedSame
        return Button {
            store.updateAppearance { $0.terminalFontFamily = family }
        } label: {
            HStack(spacing: LayoutMetrics.spacingXS) {
                Text(verbatim: family)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(
                        selected ? theme.listSelectionForeground.color : theme.textPrimary.color
                    )
                    .lineLimit(1)
                Spacer(minLength: 0)
                if selected {
                    Text(verbatim: "当前")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.focusBorder.color)
                }
            }
            .padding(.horizontal, LayoutMetrics.spacingXS)
            .frame(height: LayoutMetrics.minHitTarget)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                selected ? theme.listSelectionBackground.color : Color.clear,
                in: RoundedRectangle(cornerRadius: 4)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(family)
    }

    private var chineseFallbackOptions: [String] {
        var options = TerminalFontResolver.chineseFallbackFamilies
        let current = store.settings.appearance.terminalChineseFallbackFont
        if !options.contains(where: { $0.caseInsensitiveCompare(current) == .orderedSame }) {
            options.insert(current, at: 0)
        }
        return options
    }

    private func resolvedSummary(_ resolved: ResolvedTerminalFont) -> String {
        var parts: [String] = []
        if resolved.requestedFamily.isEmpty {
            parts.append("自动选择：\(resolved.resolvedFamily)")
        } else if resolved.usedFallback {
            parts.append("未找到“\(resolved.requestedFamily)”，已回退到 \(resolved.resolvedFamily)")
        } else {
            parts.append("当前生效：\(resolved.resolvedFamily)")
        }
        parts.append("中文回退：\(resolved.resolvedChineseFallbackFamily)")
        parts.append(resolved.postScriptName)
        return parts.joined(separator: " · ")
    }

    private var cursorGroup: some View {
        settingsGroup(title: "光标") {
            settingRow(
                title: "光标样式",
                description: "终端光标形状：块状 / 竖线 / 下划线，默认块状。"
            ) {
                Picker("光标样式", selection: appearanceBinding(\.terminalCursorStyle)) {
                    ForEach(TerminalCursorStyle.allCases, id: \.self) { style in
                        Text(verbatim: style.title).tag(style)
                    }
                }
                .labelsHidden()
                .pickerStyle(.menu)
                .frame(width: 220, alignment: .trailing)
            }

            settingRow(
                title: "光标闪烁",
                description: "是否让光标闪烁（约 0.7 秒节拍），默认关闭。"
            ) {
                switchControl(appearanceBinding(\.terminalCursorBlinks))
            }
        }
    }

    private func layoutGroup(appearance: AppearanceSettings) -> some View {
        settingsGroup(title: "布局") {
            settingRow(
                title: "终端内边距",
                description: "终端内容与容器边缘的距离，范围 4–24 pt，默认 12。"
            ) {
                sliderControl(
                    appearanceBinding(\.terminalPadding),
                    range: SettingsLimits.terminalPadding,
                    step: 1,
                    label: "\(Int(appearance.terminalPadding.rounded())) pt"
                )
            }

            settingRow(
                title: "背景透明度",
                description: "终端背景不透明度，范围 20%–100%，默认 100%；数值越低越能透出窗口底色。"
            ) {
                sliderControl(
                    appearanceBinding(\.backgroundOpacity),
                    range: SettingsLimits.backgroundOpacity,
                    step: 0.05,
                    label: "\(Int((appearance.backgroundOpacity * 100).rounded()))%"
                )
            }

            settingRow(
                title: "侧边栏宽度",
                description: "侧边栏宽度，范围 220–340 pt，默认 260；与拖动侧边栏分隔条双向同步并持久化。"
            ) {
                sliderControl(
                    appearanceBinding(\.sidebarWidth),
                    range: SettingsLimits.sidebarWidth,
                    step: 4,
                    label: "\(Int(appearance.sidebarWidth.rounded())) pt"
                )
            }

            settingRow(
                title: "右侧面板宽度",
                description: "右侧面板（端口转发 / 文件）宽度，范围 300–520 pt，默认 340；与拖动面板分隔条双向同步并持久化。"
            ) {
                sliderControl(
                    appearanceBinding(\.rightPanelWidth),
                    range: SettingsLimits.rightPanelWidth,
                    step: 4,
                    label: "\(Int(appearance.rightPanelWidth.rounded())) pt"
                )
            }

            settingRow(
                title: "标签栏密度",
                description: "调整标签左右内边距与标签间距，仍受最小间距基线约束；默认标准。"
            ) {
                Picker("标签栏密度", selection: appearanceBinding(\.tabBarDensity)) {
                    ForEach(TabBarDensity.allCases, id: \.self) { density in
                        Text(verbatim: density.title).tag(density)
                    }
                }
                .labelsHidden()
                .pickerStyle(.menu)
                .frame(width: 220, alignment: .trailing)
            }
        }
    }

    // MARK: - 终端表单

    private func terminalForm(terminal: TerminalSettings) -> some View {
        VStack(alignment: .leading, spacing: 20) {
            settingsGroup(title: "回滚缓冲区") {
                settingRow(
                    title: "scrollback 行数",
                    description: "每个终端会话保留的历史行数，范围 100–100,000，默认 10,000；修改立即作用于已打开的终端。"
                ) {
                    sliderControl(
                        scrollbackBinding,
                        range: Double(SettingsLimits.scrollbackLines.lowerBound)...Double(SettingsLimits.scrollbackLines.upperBound),
                        step: 100,
                        label: "\(terminal.scrollbackLines.formatted()) 行",
                        sliderWidth: 152
                    )
                }

                settingRow(
                    title: "全局滚动缓冲内存估算",
                    description: memoryEstimateDescription(lines: terminal.scrollbackLines)
                ) {
                    Text(verbatim: "20 会话 ≈ \(ScrollbackMemoryEstimator.formattedMiB(bytes: ScrollbackMemoryEstimator.totalBytes(lines: terminal.scrollbackLines, sessions: ScrollbackMemoryEstimator.referenceSessionCount)))")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .monospacedDigit()
                        .foregroundStyle(
                            ScrollbackMemoryEstimator.exceedsBudget(lines: terminal.scrollbackLines)
                                ? theme.warning.color
                                : theme.textPrimary.color
                        )
                        .frame(width: 190, alignment: .trailing)
                }
            }

            settingsGroup(title: "终端行为") {
                settingRow(
                    title: "终端响铃",
                    description: "收到 BEL（响铃）控制字符时播放系统提示音，默认开启。"
                ) {
                    switchControl(terminalBinding(\.bellEnabled))
                }

                settingRow(
                    title: "复制时自动清除选区",
                    description: "使用“复制”后自动取消终端选区，默认开启。"
                ) {
                    switchControl(terminalBinding(\.copyClearsSelection))
                }

                settingRow(
                    title: "粘贴多行前确认",
                    description: "剪贴板包含多行文本时，粘贴前弹出确认框，默认开启。"
                ) {
                    switchControl(terminalBinding(\.confirmMultiLinePaste))
                }
            }
        }
    }

    private func memoryEstimateDescription(lines: Int) -> String {
        let perSession = ScrollbackMemoryEstimator.bytesPerSession(lines: lines)
        let budget = ScrollbackMemoryEstimator.formattedMiB(bytes: ScrollbackMemoryEstimator.globalBudgetBytes)
        let reference = ScrollbackMemoryEstimator.referenceSessionCount
        var text = "按每行 100 列 × 16 字节估算：单会话约 \(ScrollbackMemoryEstimator.formattedMiB(bytes: perSession))；全局预算 \(budget)（\(reference) 个会话）。修改立即生效并写入 settings.json。"
        if ScrollbackMemoryEstimator.exceedsBudget(lines: lines) {
            text += " 当前估算超过全局预算，后续阶段会提示并提供“缩减后台会话回滚”，不会静默丢弃历史。"
        }
        return text
    }

    // MARK: - 固定项（只读）

    private func fixedItemsForm() -> some View {
        VStack(alignment: .leading, spacing: 20) {
            securityFixedGroup
            corePaletteGroup
            ansiPaletteGroup
            layoutBaselineGroup
        }
    }

    private var securityFixedRules: [(title: String, detail: String)] {
        [
            ("主机指纹校验", "SSH 首次连接必须由用户确认主机指纹；known_hosts 中已存在的密钥发生变化时硬拒绝连接并明确提示。"),
            ("凭据与日志", "密码、私钥口令只存系统凭据库（macOS Keychain），不写入 SQLite、JSON 配置或日志；日志统一脱敏。"),
            ("本地 IPC 与文件权限", "应用数据、运行与日志目录 0700，文件与 socket 0600；Unix socket 仅当前用户可连接，并校验对端 UID。"),
            ("外部命令调用", "系统 ssh 等外部命令使用绝对路径 + 参数数组，禁止经过 shell 拼接；不修改用户 ~/.ssh/config。"),
            ("远程画面协议", "VNC 默认必须经 SSH 隧道，Helper 只连接 127.0.0.1 本地转发端口；RDP 使用 NLA + TLS 并确认证书指纹，禁止自动回退旧式安全层。"),
            ("Telnet 与 WebView", "Telnet 默认关闭，启用前必须警告且不保存密码；不内嵌 WebView / 浏览器，不提供降级。"),
            ("Helper 进程隔离", "RDP / VNC Helper 为独立进程，固定版本并用绝对路径启动；异常时只影响对应标签并由内核清理。"),
        ]
    }

    private var layoutBaselineRules: [(title: String, detail: String)] {
        [
            ("4pt 网格与间距", "全局间距使用 4pt 网格，常用 \(Int(LayoutMetrics.spacingXS)) / \(Int(LayoutMetrics.spacingS)) / \(Int(LayoutMetrics.spacingM)) / \(Int(LayoutMetrics.spacingL)) pt；任意两列之间至少 \(Int(LayoutMetrics.spacingXS))px，不出现紧贴边框的文字。"),
            ("最小点击区域", "关闭按钮、图标按钮等所有可点击控件至少 \(Int(LayoutMetrics.minHitTarget)) × \(Int(LayoutMetrics.minHitTarget)) pt。"),
            ("栏位高度", "顶部工具栏 \(Int(LayoutMetrics.toolbarHeight)) pt、标签栏 \(Int(LayoutMetrics.tabBarHeight)) pt、状态栏 \(Int(LayoutMetrics.statusBarHeight)) pt 固定不变。"),
            ("字体层级", "UI 正文 \(Int(LayoutMetrics.fontSizeBody)) pt、次要文字 \(Int(LayoutMetrics.fontSizeSecondary)) pt、分组标题 \(Int(LayoutMetrics.fontSizeGroupTitle)) pt；全局不使用斜体与纯白前景。"),
            ("控件与棱线", "按钮 / 输入框高度 \(Int(LayoutMetrics.toolbarButtonHeight))–\(Int(LayoutMetrics.controlHeight)) pt；圆角 \(Int(LayoutMetrics.cornerRadius))–8 pt；边框 \(Int(LayoutMetrics.borderWidth)) pt；焦点边框 \(Int(LayoutMetrics.focusBorderWidth)) pt；分屏结构线 \(Int(LayoutMetrics.structureLineWidth)) pt。"),
            ("窗口与列表基线", "主窗口默认 \(Int(LayoutMetrics.windowDefaultWidth)) × \(Int(LayoutMetrics.windowDefaultHeight))、最小 \(Int(LayoutMetrics.windowMinWidth)) × \(Int(LayoutMetrics.windowMinHeight))；主机列表行高 \(Int(LayoutMetrics.hostRowHeight)) pt；搜索框 \(Int(LayoutMetrics.searchFieldHeight)) pt；列表项左右内边距 \(Int(LayoutMetrics.listItemHorizontalPadding)) pt；标签左右内边距 \(Int(LayoutMetrics.tabHorizontalPadding)) pt、间距 \(Int(LayoutMetrics.tabSpacing)) pt（标签栏密度可调但受最小间距约束）。"),
        ]
    }

    private var securityFixedGroup: some View {
        settingsGroup(title: "安全固定项（不可关闭）") {
            Text(verbatim: "以下安全约定在所有阶段固定生效，不提供关闭开关；后续「安全」页只增加日志、主机指纹与 Keychain 管理操作。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .lineSpacing(2)
                .fixedSize(horizontal: false, vertical: true)
            ForEach(securityFixedRules, id: \.title) { rule in
                readOnlyRuleRow(title: rule.title, description: rule.detail)
            }
        }
    }

    private var layoutBaselineGroup: some View {
        settingsGroup(title: "排版与间距固定基线") {
            Text(verbatim: "以下布局基线与主题规范一致，不随可调项改变；可调项仅在其范围内调整，并受最小间距约束。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .lineSpacing(2)
                .fixedSize(horizontal: false, vertical: true)
            ForEach(layoutBaselineRules, id: \.title) { rule in
                readOnlyRuleRow(title: rule.title, description: rule.detail)
            }
        }
    }

    private func readOnlyRuleRow(title: String, description: String) -> some View {
        HStack(alignment: .top, spacing: LayoutMetrics.spacingM) {
            VStack(alignment: .leading, spacing: 4) {
                Text(verbatim: title)
                    .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                    .foregroundStyle(theme.textPrimary.color)
                Text(verbatim: description)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .lineSpacing(2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            Text(verbatim: "固定")
                .font(.system(size: 11, weight: .medium))
                .foregroundStyle(theme.textSecondary.color)
                .padding(.horizontal, LayoutMetrics.spacingXS)
                .frame(height: 22)
                .background(
                    theme.inputBackground.color,
                    in: RoundedRectangle(cornerRadius: 4)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: 4)
                        .strokeBorder(theme.inputBorder.color.opacity(0.7), lineWidth: LayoutMetrics.borderWidth)
                )
                .padding(.top, 1)
        }
    }

    private var auroraPaletteDocument: ThemeDocument {
        ThemeDocument(theme: .aurora)
    }

    private var paletteColumns: [GridItem] {
        [
            GridItem(.flexible(minimum: 200), spacing: LayoutMetrics.spacingS, alignment: .leading),
            GridItem(.flexible(minimum: 200), spacing: LayoutMetrics.spacingS, alignment: .leading),
        ]
    }

    private func paletteSwatches(names: [String], values: [String: String]) -> [ReadOnlyPaletteSwatch] {
        names.map { name in
            let hex = values[name] ?? ""
            return ReadOnlyPaletteSwatch(
                name: name,
                hex: hex,
                color: ThemeColor(hexString: hex)?.color ?? .clear
            )
        }
    }

    private func paletteGrid(_ swatches: [ReadOnlyPaletteSwatch]) -> some View {
        LazyVGrid(columns: paletteColumns, alignment: .leading, spacing: LayoutMetrics.spacingXS) {
            ForEach(swatches) { swatch in
                HStack(spacing: LayoutMetrics.spacingXS) {
                    RoundedRectangle(cornerRadius: 3)
                        .fill(swatch.color)
                        .frame(width: 16, height: 16)
                        .overlay(
                            RoundedRectangle(cornerRadius: 3)
                                .strokeBorder(theme.panelBorder.color.opacity(0.85), lineWidth: LayoutMetrics.borderWidth)
                        )
                    Text(verbatim: swatch.name)
                        .font(.system(size: 11, design: .monospaced))
                        .foregroundStyle(theme.textPrimary.color)
                        .lineLimit(1)
                        .truncationMode(.middle)
                    Spacer(minLength: 2)
                    Text(verbatim: swatch.hex)
                        .font(.system(size: 11, design: .monospaced))
                        .foregroundStyle(theme.textSecondary.color)
                        .lineLimit(1)
                }
                .frame(height: 22)
                .help("\(swatch.name) \(swatch.hex)")
            }
        }
    }

    private var corePaletteGroup: some View {
        let document = auroraPaletteDocument
        let swatches = paletteSwatches(names: ThemeDocument.colorTokenNames, values: document.colors)
        return settingsGroup(title: "核心色板 · 界面与终端（\(swatches.count) 项，只读）") {
            Text(verbatim: "内置 Dockmoor Aurora 的完整界面 / 终端颜色 token；核心色板固定，不提供逐色编辑，只能切换主题、导入导出完整主题 JSON 或调整背景透明度。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .lineSpacing(2)
                .fixedSize(horizontal: false, vertical: true)
            paletteGrid(swatches)
        }
    }

    private var ansiPaletteGroup: some View {
        let document = auroraPaletteDocument
        let swatches = paletteSwatches(names: ThemeDocument.ansiTokenNames, values: document.ansi)
        return settingsGroup(title: "终端 ANSI 16 色（只读）") {
            Text(verbatim: "内置 Dockmoor Aurora 的 16 个 ANSI 颜色，与 SwiftTerm 调色板索引 0–15 一一对应；随主题整体切换，不可单独修改。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .lineSpacing(2)
                .fixedSize(horizontal: false, vertical: true)
            paletteGrid(swatches)
        }
    }

    // MARK: - 主题导入 / 导出

    private func importTheme() {
        let panel = NSOpenPanel()
        panel.title = "导入主题 JSON"
        panel.message = "选择 Dockmoor 主题 JSON 文件（schemaVersion 1，包含全部 41 个颜色字段与 ANSI 16 色）"
        panel.allowedContentTypes = [.json]
        panel.allowsMultipleSelection = false
        panel.canChooseDirectories = false
        panel.canChooseFiles = true
        guard panel.runModal() == .OK, let url = panel.url else { return }
        do {
            let data = try Data(contentsOf: url)
            let imported = try catalog.importTheme(from: data)
            store.updateAppearance { $0.themeName = imported.name }
            ui.showNotice("已导入并切换到主题“\(imported.name)”，已保存到 themes.json。")
        } catch {
            ui.showNotice("导入失败：\(error.localizedDescription)", isError: true)
        }
    }

    private func exportTheme() {
        let selected = catalog.theme(named: store.settings.appearance.themeName)
        let panel = NSSavePanel()
        panel.title = "导出主题 JSON"
        panel.message = "导出主题“\(selected.name)”为 JSON 文档"
        panel.allowedContentTypes = [.json]
        panel.nameFieldStringValue = "\(selected.name).json"
        panel.canCreateDirectories = true
        guard panel.runModal() == .OK, let url = panel.url else { return }
        do {
            let data = try catalog.exportData(for: selected)
            try data.write(to: url, options: .atomic)
            ui.showNotice("已导出主题“\(selected.name)”到 \(url.path)。")
        } catch {
            ui.showNotice("导出失败：\(error.localizedDescription)", isError: true)
        }
    }
}