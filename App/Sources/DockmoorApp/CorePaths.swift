import DockmoorRPC
import Foundation

/// Dockmoor 本机路径约定，与 Go 内核 `internal/platform` 保持一致。
enum CorePaths {
    static let appName = "Dockmoor"

    /// ~/Library/Application Support/Dockmoor
    static var appSupportDirectory: URL {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        return base.appendingPathComponent(appName, isDirectory: true)
    }

    /// ~/Library/Application Support/Dockmoor/run
    static var runDirectory: URL {
        appSupportDirectory.appendingPathComponent("run", isDirectory: true)
    }

    /// ~/Library/Application Support/Dockmoor/run/core.sock
    static var socketPath: String {
        runDirectory.appendingPathComponent(RPCProtocol.socketFileName).path
    }

    /// ~/Library/Application Support/Dockmoor/settings.json（本地 UI 设置，0600）
    static var settingsURL: URL {
        appSupportDirectory.appendingPathComponent("settings.json", isDirectory: false)
    }

    /// ~/Library/Application Support/Dockmoor/themes.json（自定义主题库，0600）
    static var themesURL: URL {
        appSupportDirectory.appendingPathComponent("themes.json", isDirectory: false)
    }

    /// App 内置 Go 内核：Contents/MacOS/dockmoord（与主程序同目录）。
    static var bundledDaemonURL: URL? {
        guard let executableURL = Bundle.main.executableURL else { return nil }
        let url = executableURL.deletingLastPathComponent().appendingPathComponent("dockmoord")
        guard FileManager.default.isExecutableFile(atPath: url.path) else { return nil }
        return url
    }

    static var appVersion: String {
        (Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String) ?? "dev"
    }
}