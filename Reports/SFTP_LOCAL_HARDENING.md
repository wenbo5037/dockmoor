# Dockmoor SFTP 本地文件 O_NOFOLLOW 加固（阶段 I8）

日期：2026-12-23  
环境：macOS 27.3 arm64，Go 1.27.5  
范围：`Core/internal/platform` 新增通用 `OpenPrivateFileNoFollow`，并接入 `Core/internal/sftp` 的本地下载临时文件、断点元数据与上传源文件打开路径。

## 1. 背景

I6 加固了平台私有目录/文件（应用数据、运行目录、数据库等），但 SFTP 模块仍有独立的本机文件打开点：

- 续传下载打开确定性 `.part` 文件（`os.OpenFile(partPath, O_WRONLY, 0600)`）与新建 `.part` 文件；
- 断点元数据读写（`readDownloadResumeMeta` 的 `os.ReadFile` 与 `writeDownloadResumeMeta` 的 `os.OpenFile(..., O_TRUNC)`）；
- 上传源文件打开（`os.Open(localPath)`）。

这些位置在此前有路径级 `Lstat` 或目录层级校验，但打开与检查分离，同一 UID 进程可在窗口内以符号链接替换路径。I8 将打开动作统一收口到带 `O_NOFOLLOW` 的封装，并在同一 fd 上完成类型校验与权限收紧。

## 2. 改动

- `Core/internal/platform/file_unix.go`：新增 `OpenPrivateFileNoFollow(path string, flag int, perm os.FileMode) (*os.File, error)`：
  - `os.OpenFile(path, flag|unix.O_NOFOLLOW, perm)`，`ELOOP` 映射为明确的符号链接拒绝错误；
  - 对同一 fd 执行 `Fstat`，仅允许 `S_IFREG`；
  - 仅当 `flag` 含 `O_WRONLY`/`O_RDWR` 时 `file.Chmod(perm)`（即写打开收紧到 0600；只读打开不修改上传源文件等既有权限）。
- `Core/internal/platform/file_windows.go`：Windows 回退为 `os.OpenFile` + `file.Stat()` 普通文件校验 + 写打开 `file.Chmod`，保持交叉编译。
- `Core/internal/sftp/transfer.go`：
  - 下载续传匹配：以 `platform.OpenPrivateFileNoFollow(partPath, O_WRONLY, 0600)` 打开 `.part` 后在 fd 上校验大小；
  - 新建 `.part`：使用 `platform.OpenPrivateFileNoFollow(partPath, O_WRONLY|O_CREATE|O_EXCL, 0600)`；
  - 上传源文件：使用 `platform.OpenPrivateFileNoFollow(localPath, O_RDONLY, 0)`（不改变源文件权限）。
- `Core/internal/sftp/resume.go`：
  - `readDownloadResumeMeta` 改为 `OpenPrivateFileNoFollow(metaPath, O_RDONLY, 0)` + fd `Stat` + `io.LimitReader(4096+1)`；
  - `writeDownloadResumeMeta` 改为 `OpenPrivateFileNoFollow(metaPath, O_WRONLY|O_CREATE|O_TRUNC, 0600)`。
- 测试：
  - `Core/internal/platform/file_unix_test.go` 新增 3 个测试：`OpenPrivateFileNoFollow` 拒绝符号链接（读写两种模式）且目标权限不变；只读打开保持 0644；新建/写打开收紧到 0600 且保留旧内容。
  - `Core/internal/sftp/resume_test.go` 新增 `TestDownloadResumeMetaRejectsSymlink`：符号链接 `.meta` 不能被读取或被写入覆盖，目标内容与 0644 权限不变。
- `Scripts/audit-security.py`：新增第 10 项静态检查，要求 `internal/sftp/transfer.go` 与 `resume.go` 使用 `platform.OpenPrivateFileNoFollow`，且不得残留 `os.OpenFile(partPath`、`os.OpenFile(metaPath`、`os.Open(localPath)` 原始调用。

## 3. 验证结果

- `cd Core && go test -count=1 ./internal/platform ./internal/sftp`：通过（含新增 4 个测试与原有 SFTP 传输/续传套件）。
- `go test -race -count=1 ./internal/platform ./internal/sftp -run 'TestOpenPrivateFile|TestDownloadResumeMetaRejectsSymlink'`：通过。
- `./Scripts/validate-security-audit.sh`：通过（10 项静态检查全部满足 + 安全关键包单测/竞态）。
- `./Scripts/validate-core-hardening.sh`：通过（含 Linux/Windows 交叉编译，Windows 回退实现通过编译）。
- `cd Core && go test -count=1 ./...`：全部包通过。
- `DOCKMOOR_FULLSTACK_ROUNDS=2 ./Scripts/validate-core-fullstack-soak.sh`：真实 sshd 下 SFTP 上传/下载/远端删除与 SSH/转发循环通过（fd 增长 0、RSS +6.2 MiB、无残留进程、真实 hosts.db/known_hosts 未变）。
- `./Scripts/build-mac.sh`：重新打包签名通过，helper 自检正常。
- `cd App && swift test`：46 tests / 8 suites 通过。

## 4. 残余边界

- Unix 最终组件 `O_NOFOLLOW` 已覆盖，但父目录链仍未逐级 `openat`（与 I6 相同：系统路径可能包含合法 `/var → /private/var` 类符号链接）。
- Windows 分支仍为路径级 `os.OpenFile` + fd `Stat`/`file.Chmod`，未用 reparse point 句柄加固。
- SFTP 远端路径校验沿用远端 `Lstat`/`Rename` 语义，服务端实现（如 OpenSSH sftp-server）内部行为不在本项目控制范围；不改变同 UID IPC 信任边界。
- `commitDownloadedFile` 的 `os.Link`/`os.Rename` 本身不会跟随目标符号链接替换链接文件，前置检查保持；但父目录替换竞争未消除。
