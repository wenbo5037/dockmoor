// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "Dockmoor",
    platforms: [
        .macOS(.v14),
    ],
    products: [
        .executable(name: "Dockmoor", targets: ["DockmoorApp"]),
    ],
    dependencies: [
        // 终端模拟器：锁定 1.11.2（纯 AppKit 实现；1.12+ 引入 Metal 着色器资源，
        // 需要完整 Xcode 的 metal 工具链，本机仅有 Command Line Tools）。
        .package(url: "https://github.com/migueldeicaza/SwiftTerm.git", exact: "1.11.2"),
    ],
    targets: [
        // Go 内核（dockmoord）的本地 IPC 客户端：控制连接（JSON-RPC 2.0）与终端二进制帧流。
        .target(
            name: "DockmoorRPC",
            dependencies: ["DockmoorFrames"],
            path: "Sources/DockmoorRPC"
        ),
        // 主题与 UI 基础：集中定义 Dockmoor Aurora 色板 / ANSI 16 色，SwiftUI 与 SwiftTerm 共用。
        .target(
            name: "DockmoorUI",
            path: "Sources/DockmoorUI"
        ),
        // 终端渲染封装：依赖 SwiftTerm、AppKit 与主题 token，不感知协议与进程。
        .target(
            name: "DockmoorTerminal",
            dependencies: [
                "DockmoorUI",
                .product(name: "SwiftTerm", package: "SwiftTerm"),
            ],
            path: "Sources/DockmoorTerminal"
        ),
        // RDP/VNC 画面显示与输入转发：AppKit 视图 + 离屏 BGRA 缓冲 + 键鼠映射，不感知协议与进程。
        .target(
            name: "DockmoorFrames",
            dependencies: ["DockmoorUI"],
            path: "Sources/DockmoorFrames"
        ),
        .executableTarget(
            name: "DockmoorApp",
            dependencies: ["DockmoorRPC", "DockmoorUI", "DockmoorTerminal", "DockmoorFrames"],
            path: "Sources/DockmoorApp"
        ),
        .testTarget(
            name: "DockmoorUITests",
            dependencies: ["DockmoorUI", "DockmoorRPC", "DockmoorFrames"],
            path: "Tests/DockmoorUITests"
        ),
        .testTarget(
            name: "DockmoorFramesTests",
            dependencies: ["DockmoorFrames"],
            path: "Tests/DockmoorFramesTests"
        ),
    ]
)
