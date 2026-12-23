# Dockmoor 私有目录/文件同 UID TOCTOU 加固（阶段 I6）

日期：2026-12-23  
环境：macOS 27.3 arm64，Go 1.27.5  
范围：`Core/internal/platform` 的 `EnsurePrivateDir` / `EnsurePrivateFile` Unix 实现；Windows 保持原有路径检查回退。

## 1. 背景

I4 已用 `os.Lstat` 拒绝最终路径为符号链接或非普通文件，但 `Lstat` 与随后的 `os.Chmod` 之间仍是分离的路径操作：同一 UID 进程可在这个窗口把私有文件/目录替换为符号链接，使 `chmod` 跟随链接修改其他目标。I4 报告将其列为残余风险，并建议 Unix 上使用 `O_NOFOLLOW` 与 fd 级 `fchmod` 收紧。

## 2. 改动

- `Core/internal/platform/platform.go`
  - `EnsurePrivateDir` 在 `MkdirAll` 与 `Lstat` 最终路径检查后，改为调用 `chmodPrivateDirNoFollow(dir)`，不再对路径直接 `os.Chmod`。
  - `EnsurePrivateFile` 保留空路径检查与前置 `checkPrivateFileTarget`（提供清晰的符号链接/目录错误），随后调用 `writePrivateFileNoFollow(path)`。
- 新增 `Core/internal/platform/file_unix.go`（`//go:build !windows`，使用 `golang.org/x/sys/unix`）
  - `writePrivateFileNoFollow`：以 `O_CREAT|O_WRONLY|O_NOFOLLOW|O_CLOEXEC|O_NONBLOCK` 打开；`ELOOP` 映射为符号链接拒绝；对同一个 fd 执行 `Fstat` 校验 `S_IFREG`，再 `Fchmod(0600)` 并关闭。`O_NONBLOCK` 防止竞争窗口内路径被替换为 FIFO 时阻塞。
  - `chmodPrivateDirNoFollow`：以 `O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_CLOEXEC` 打开目录；对同一个 fd `Fstat` 校验 `S_IFDIR` 后 `Fchmod(0700)`。
- 新增 `Core/internal/platform/file_windows.go`：Windows 回退为原 `os.OpenFile` + `Close` + 复查 + `os.Chmod` / `os.Chmod(dir)` 行为，保持交叉编译与既有语义。
- 新增 `Core/internal/platform/file_unix_test.go`（5 个测试）：`O_NOFOLLOW` 路径拒绝符号链接且目标权限不变、文件保留内容并收紧到 0600、目录被拒绝、目录 `O_NOFOLLOW` 拒绝符号链接且目标权限不变、目录收紧到 0700。
- `Scripts/audit-security.py`：新增一项静态检查，要求 `file_unix.go` 同时包含 `unix.O_NOFOLLOW`、`unix.Fstat`、`unix.Fchmod`、`unix.O_NONBLOCK`；静态检查总数由 8 项增至 9 项。

## 3. 验证结果

- `cd Core && go test -count=1 ./internal/platform`：通过（含新增 5 个 Unix 测试）。
- `cd Core && go test -race -count=1 ./internal/platform`：通过。
- `./Scripts/validate-security-audit.sh`：通过（9 项静态检查 + 安全关键包单测/竞态；Swift 50 文件、Go 生产代码 89 文件）。
- `./Scripts/validate-core-hardening.sh`：通过（gofmt、go vet、关键包测试、RPC 竞态、Linux/Windows 交叉编译；Windows 回退实现通过编译）。
- `cd Core && go test -count=1 ./...`：全部包通过。
- `./Scripts/build-mac.sh`：重新打包签名通过，`dockmoord 0.1.0`、`RDP helper 0.3.0`、`VNC helper 0.2.0` 自检正常。
- `cd App && swift test`：46 tests / 8 suites 通过。

## 4. 残余边界

- 最终路径组件的 `Lstat→chmod` 竞争在 Unix 上已消除；但父目录链仍依赖系统路径与 I4 的最终路径检查，未实现逐级 `openat`/`fstatat` 目录句柄遍历（macOS 系统临时/配置路径本身可能含 `/var → /private/var` 类符号链接，强制拒绝父链接会破坏正常路径）。
- `EnsurePrivateDir` 仍先执行 `os.MkdirAll`，创建阶段沿用标准库行为；`MkdirAll` 后的 fchmod 基于 `O_NOFOLLOW|O_DIRECTORY` fd。
- Windows 回退分支仍是路径级检查与 `os.Chmod`，未使用等价于 Unix `O_NOFOLLOW` 的 reparse point 句柄加固；当前主要交付平台为 macOS。
- 保护仅针对运行 Dockmoor 的同一 UID 下恶意进程的路径替换竞争，不改变同 UID IPC 信任边界本身。
