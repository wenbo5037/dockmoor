import DockmoorRPC
import DockmoorUI
import SwiftUI

/// 一个串口会话的打开参数（会话期间固定）。
struct SerialSessionConfig: Equatable, Sendable {
    let port: String
    let baudRate: Int
    let dataBits: Int
    let parity: String
    let stopBits: String
    let flowControl: String

    var title: String {
        port.isEmpty ? "串口" : port
    }
}

/// 串口会话表单状态（由 TerminalSessionController 持有，避免使用 @State 宏）。
@MainActor
@Observable
final class SerialSessionDraft {
    static let commonBaudRates = [1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200, 230400, 460800, 921600]
    static let parityOptions = ["none", "odd", "even", "mark", "space"]
    static let stopBitsOptions = ["1", "1.5", "2"]
    static let flowControlOptions = ["none", "rtscts", "xonxoff"]

    var port = ""
    var baudRateText = "115200"
    var dataBits = 8
    var parity = "none"
    var stopBits = "1"
    var flowControl = "none"

    var discoveredPorts: [String] = []
    var isLoadingPorts = false
    var portsError: String?
    var errorMessage: String?

    var trimmedPort: String {
        port.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// 解析后的波特率；非法输入返回 nil。
    var parsedBaudRate: Int? {
        let text = baudRateText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty, let value = Int(text), value >= 1, value <= 4_000_000 else {
            return nil
        }
        return value
    }

    var portHasInvalidCharacters: Bool {
        trimmedPort.unicodeScalars.contains { $0.value < 0x20 || $0.value == 0x7F }
    }

    /// 选择器候选项：已发现端口；若当前手输路径不在列表中则置顶保留。
    var portChoices: [String] {
        var result = discoveredPorts
        let current = trimmedPort
        if !current.isEmpty, !result.contains(current) {
            result.insert(current, at: 0)
        }
        return result
    }

    var canSubmit: Bool {
        !trimmedPort.isEmpty && !portHasInvalidCharacters && parsedBaudRate != nil
    }

    var validationMessage: String? {
        if trimmedPort.isEmpty {
            return "请选择端口或输入串口设备路径。"
        }
        if portHasInvalidCharacters {
            return "串口设备路径包含无效字符。"
        }
        if parsedBaudRate == nil {
            return "波特率需为 1–4000000 的整数。"
        }
        return nil
    }

    func applyDiscoveredPorts(_ names: [String]) {
        discoveredPorts = names
        if trimmedPort.isEmpty, let first = names.first {
            port = first
        }
    }

    func makeConfig() -> SerialSessionConfig? {
        guard canSubmit, let baudRate = parsedBaudRate else {
            return nil
        }
        return SerialSessionConfig(
            port: trimmedPort,
            baudRate: baudRate,
            dataBits: dataBits,
            parity: parity,
            stopBits: stopBits,
            flowControl: flowControl
        )
    }
}

/// 串口会话面板（Sheet）：端口选择、参数设置、打开串口。
struct SerialSessionSheet: View {
    @Environment(CoreService.self) private var core
    @Environment(TerminalSessionController.self) private var terminal
    @Environment(\.theme) private var theme

    private var draft: SerialSessionDraft {
        terminal.serialDraft
    }

    var body: some View {
        DockmoorSheet(
            title: "打开串口会话",
            systemImage: "cable.connector",
            width: 560,
            height: 560,
            errorMessage: draft.errorMessage,
            closeDisabled: false,
            onClose: { terminal.dismissSerialSheet() }
        ) {
            portSection
            parametersSection
            hintSection
        } footer: {
            footerContent
        }
        .onAppear {
            draft.errorMessage = nil
            Task { @MainActor in
                await terminal.refreshSerialPorts(core: core)
            }
        }
    }

    // MARK: - 端口选择

    private var portSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            sectionTitle("端口")

            HStack(alignment: .bottom, spacing: LayoutMetrics.spacingS) {
                field("发现端口") {
                    if !draft.portChoices.isEmpty {
                        Picker(
                            "",
                            selection: Binding(
                                get: { draft.trimmedPort },
                                set: { newValue in
                                    draft.port = newValue
                                    draft.errorMessage = nil
                                }
                            )
                        ) {
                            ForEach(draft.portChoices, id: \.self) { name in
                                Text(verbatim: name).tag(name)
                            }
                        }
                        .labelsHidden()
                        .pickerStyle(.menu)
                        .disabled(draft.isLoadingPorts)
                        .serialFieldBackground(theme: theme)
                    } else {
                        Text(verbatim: draft.isLoadingPorts ? "正在枚举串口…" : "未发现串口，请手动输入设备路径")
                            .font(.system(size: LayoutMetrics.fontSizeSecondary))
                            .foregroundStyle(theme.textDisabled.color)
                            .serialFieldBackground(theme: theme)
                    }
                }

                Button {
                    Task { @MainActor in
                        await terminal.refreshSerialPorts(core: core)
                    }
                } label: {
                    HStack(spacing: 4) {
                        if draft.isLoadingPorts {
                            ProgressView()
                                .controlSize(.small)
                        } else {
                            Image(systemName: "arrow.clockwise")
                                .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                        }
                        Text(verbatim: "刷新")
                            .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    }
                    .foregroundStyle(theme.buttonForeground.color)
                    .padding(.horizontal, LayoutMetrics.spacingS)
                    .frame(height: LayoutMetrics.controlHeight)
                    .background(
                        theme.buttonBackground.color,
                        in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    )
                }
                .buttonStyle(.plain)
                .disabled(draft.isLoadingPorts || !core.isConnected)
                .help("重新枚举系统串口")
            }

            field("设备路径", required: true) {
                TextField(
                    "",
                    text: Binding(
                        get: { draft.port },
                        set: { newValue in
                            draft.port = newValue
                            draft.errorMessage = nil
                        }
                    ),
                    prompt: Text(verbatim: "例如：/dev/cu.usbserial-0001").foregroundStyle(theme.textDisabled.color)
                )
                .textFieldStyle(.plain)
                .font(.system(size: LayoutMetrics.fontSizeBody))
                .foregroundStyle(theme.textPrimary.color)
                .serialFieldBackground(theme: theme)
            }

            if let portsError = draft.portsError {
                Text(verbatim: portsError)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.warning.color)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    // MARK: - 串口参数

    private var parametersSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            sectionTitle("串口参数")

            HStack(alignment: .top, spacing: LayoutMetrics.spacingS) {
                field("波特率", required: true) {
                    TextField(
                        "",
                        text: Binding(
                            get: { draft.baudRateText },
                            set: { newValue in
                                draft.baudRateText = newValue
                                draft.errorMessage = nil
                            }
                        ),
                        prompt: Text(verbatim: "115200").foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody, design: .monospaced))
                    .foregroundStyle(
                        draft.parsedBaudRate == nil ? theme.error.color : theme.textPrimary.color
                    )
                    .serialFieldBackground(theme: theme)
                }
                field("数据位") {
                    Picker("", selection: Binding(get: { draft.dataBits }, set: { draft.dataBits = $0 })) {
                        ForEach([5, 6, 7, 8], id: \.self) { bits in
                            Text(verbatim: "\(bits)").tag(bits)
                        }
                    }
                    .labelsHidden()
                    .pickerStyle(.menu)
                    .serialFieldBackground(theme: theme)
                }
            }

            HStack(alignment: .top, spacing: LayoutMetrics.spacingS) {
                field("校验位") {
                    Picker("", selection: Binding(get: { draft.parity }, set: { draft.parity = $0 })) {
                        ForEach(SerialSessionDraft.parityOptions, id: \.self) { value in
                            Text(verbatim: parityLabel(value)).tag(value)
                        }
                    }
                    .labelsHidden()
                    .pickerStyle(.menu)
                    .serialFieldBackground(theme: theme)
                }
                field("停止位") {
                    Picker("", selection: Binding(get: { draft.stopBits }, set: { draft.stopBits = $0 })) {
                        ForEach(SerialSessionDraft.stopBitsOptions, id: \.self) { value in
                            Text(verbatim: value).tag(value)
                        }
                    }
                    .labelsHidden()
                    .pickerStyle(.menu)
                    .serialFieldBackground(theme: theme)
                }
            }

            field("流控") {
                Picker("", selection: Binding(get: { draft.flowControl }, set: { draft.flowControl = $0 })) {
                    ForEach(SerialSessionDraft.flowControlOptions, id: \.self) { value in
                        Text(verbatim: flowControlLabel(value)).tag(value)
                    }
                }
                .labelsHidden()
                .pickerStyle(.menu)
                .serialFieldBackground(theme: theme)
            }

            Text(verbatim: "常用波特率：9600 / 19200 / 57600 / 115200 / 230400 / 460800 / 921600；默认 115200 8N1、无流控。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    // MARK: - 说明

    private var hintSection: some View {
        FormTechnicalNote(
            text: "串口输出直接显示在当前终端标签中；关闭标签或窗格即释放串口设备。",
            theme: theme
        )
    }

    // MARK: - 底部按钮

    private var footerContent: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            if let validation = draft.validationMessage, !draft.trimmedPort.isEmpty || draft.parsedBaudRate == nil {
                Text(verbatim: validation)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.error.color)
                    .lineLimit(2)
            }
            Spacer(minLength: 0)
            Button {
                terminal.dismissSerialSheet()
            } label: {
                SheetButtonLabel(title: "取消", kind: .secondary, theme: theme)
            }
            .buttonStyle(.plain)
            .keyboardShortcut(.cancelAction)

            Button {
                openSerial()
            } label: {
                SheetButtonLabel(title: "打开串口", kind: .primary, theme: theme, systemImage: "cable.connector")
            }
            .buttonStyle(.plain)
            .disabled(!draft.canSubmit || !core.isConnected)
            .keyboardShortcut(.defaultAction)
        }
        .frame(maxWidth: .infinity)
    }

    private func openSerial() {
        guard let config = draft.makeConfig() else {
            draft.errorMessage = draft.validationMessage ?? "串口参数无效"
            return
        }
        terminal.dismissSerialSheet()
        _ = terminal.openSerialTab(config: config, core: core)
    }

    // MARK: - 小组件

    private func sectionTitle(_ title: String) -> some View {
        Text(verbatim: title)
            .font(.system(size: LayoutMetrics.fontSizeBody, weight: .semibold))
            .foregroundStyle(theme.textSecondary.color)
    }

    private func field<Content: View>(
        _ title: String,
        required: Bool = false,
        @ViewBuilder content: () -> Content
    ) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 2) {
                Text(verbatim: title)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                if required {
                    Text(verbatim: "*")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.error.color)
                }
            }
            content()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func parityLabel(_ value: String) -> String {
        switch value {
        case "none": return "无（None）"
        case "odd": return "奇校验（Odd）"
        case "even": return "偶校验（Even）"
        case "mark": return "Mark（1）"
        case "space": return "Space（0）"
        default: return value
        }
    }

    private func flowControlLabel(_ value: String) -> String {
        switch value {
        case "none": return "无"
        case "rtscts": return "RTS/CTS（硬件）"
        case "xonxoff": return "XON/XOFF（软件）"
        default: return value
        }
    }
}

private extension View {
    func serialFieldBackground(
        theme: Theme,
        minHeight: CGFloat = LayoutMetrics.controlHeight
    ) -> some View {
        self
            .padding(.horizontal, LayoutMetrics.spacingXS)
            .padding(.vertical, 6)
            .frame(minHeight: minHeight, alignment: .leading)
            .background(
                theme.inputBackground.color,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
            .overlay(
                RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    .strokeBorder(theme.inputBorder.color, lineWidth: LayoutMetrics.borderWidth)
            )
    }
}
