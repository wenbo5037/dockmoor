#!/usr/bin/env python3
"""阶段 I4：Dockmoor 安全基线静态审计。

只读扫描源码，不修改任何文件。检查项目既定安全约束：
  - Swift UI 不引入 WebKit / SwiftData / Electron / Tauri / Flutter / Qt，
    且不使用 @State / @Binding / @Bindable 宏；SwiftPM 依赖仅允许 SwiftTerm。
  - Go 内核生产代码不通过 shell -c 执行命令；helper C 代码不使用 system/popen/exec 系列。
  - Go 内核 exec.Command 调用不直接把 password/secret/token 变量放入命令行参数。
  - 平台私有目录/文件权限常量为 0700/0600，目录/文件准备路径使用 Lstat 拒绝符号链接，
    Unix 上进一步使用 O_NOFOLLOW 打开、fstat 类型校验与 fchmod 收紧权限。
  - Go 模块不引入被禁止的 WebView/桌面框架依赖。
"""
from __future__ import annotations

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
FAILURES: list[str] = []
NOTES: list[str] = []


def fail(message: str) -> None:
    FAILURES.append(message)


def iter_files(root: Path, suffixes: tuple[str, ...], skip_tests: bool = False):
    if not root.exists():
        return
    for path in sorted(root.rglob("*")):
        if not path.is_file() or path.suffix not in suffixes:
            continue
        if skip_tests and path.name.endswith("_test.go"):
            continue
        yield path


def strip_line_comment(line: str) -> str:
    # 足够用于审计：忽略 // 行注释（包括 /// 文档注释）；字符串中的 // 只可能出现在 URL，不影响禁用词判断。
    if line.lstrip().startswith("//"):
        return ""
    return line.split("//", 1)[0]


def check_swift_ui() -> None:
    swift_files = list(iter_files(ROOT / "App/Sources", (".swift",)))
    banned_import = re.compile(r"^\s*import\s+(WebKit|SwiftData|WebView|Electron|Tauri|Flutter|Qt)\b")
    banned_token = re.compile(r"\b(WKWebView|WebView|SwiftData|Electron|Tauri|Flutter|QtWidgets|QApplication)\b")
    banned_wrapper = re.compile(r"^\s*@(State|Binding|Bindable)\b")
    hits: list[str] = []
    string_literal = re.compile(r'"(?:\\.|[^"\\])*"')
    for path in swift_files:
        for no, raw in enumerate(path.read_text(errors="replace").splitlines(), 1):
            line = strip_line_comment(raw)
            if not line:
                continue
            # 忽略字符串字面量（例如 UI 文案“不内嵌 WebView”），只看实际代码标识符/导入。
            code = string_literal.sub('""', line)
            if banned_import.search(code) or banned_token.search(code) or banned_wrapper.search(code):
                hits.append(f"{path.relative_to(ROOT)}:{no}: {raw.strip()}")
    if hits:
        fail("Swift UI 违反技术约束：\n  " + "\n  ".join(hits[:20]))
    else:
        NOTES.append(f"Swift UI 约束通过：扫描 {len(swift_files)} 个源文件，无禁用框架/宏")

    pkg = (ROOT / "App/Package.swift").read_text(errors="replace")
    deps = re.findall(r"\.package\(url:\s*\"([^\"]+)\"", pkg)
    allowed = ["github.com/migueldeicaza/SwiftTerm"]
    bad = [dep for dep in deps if not any(ok in dep for ok in allowed)]
    if bad:
        fail(f"SwiftPM 引入未审计依赖：{bad}")
    else:
        NOTES.append(f"SwiftPM 依赖通过：{deps}")


def check_go_constraints() -> None:
    go_files = list(iter_files(ROOT / "Core", (".go",), skip_tests=True))
    shell_re = re.compile(r'"(?:/bin/|/usr/bin/)?(?:sh|bash|zsh)"\s*,\s*"-c"')
    command_re = re.compile(r"\bexec\.Command(?:Context)?\s*\(")
    secret_re = re.compile(r"(?i)password|secret|passphrase|token")
    shell_hits: list[str] = []
    argv_secret_hits: list[str] = []
    for path in go_files:
        lines = path.read_text(errors="replace").splitlines()
        for no, raw in enumerate(lines, 1):
            code = strip_line_comment(raw)
            if not code:
                continue
            if shell_re.search(code):
                shell_hits.append(f"{path.relative_to(ROOT)}:{no}: {raw.strip()}")
            if command_re.search(code):
                # 覆盖单行 exec.Command；多行调用由关键字检查兜底扫描后续 5 行。
                window = " ".join(strip_line_comment(lines[i]) for i in range(no - 1, min(no + 5, len(lines))))
                if secret_re.search(window):
                    argv_secret_hits.append(f"{path.relative_to(ROOT)}:{no}: {raw.strip()}")
    if shell_hits:
        fail("Go 生产代码通过 shell -c 执行命令：\n  " + "\n  ".join(shell_hits[:20]))
    else:
        NOTES.append(f"Go shell 约束通过：扫描 {len(go_files)} 个生产源文件，无 shell -c 调用")
    if argv_secret_hits:
        fail("Go exec.Command 附近出现凭据命名变量（需人工确认未进入 argv）：\n  " + "\n  ".join(argv_secret_hits[:20]))
    else:
        NOTES.append("Go exec.Command 凭据参数静态检查通过：未见 password/secret/token 变量贴近命令行构造")

    # 平台私有权限与符号链接拒绝
    platform_go = ROOT / "Core/internal/platform/platform.go"
    text = platform_go.read_text(errors="replace")
    if "DirPerm os.FileMode = 0o700" not in text or "FilePerm os.FileMode = 0o600" not in text:
        fail("platform.go 的 DirPerm/FilePerm 不再是 0700/0600")
    else:
        NOTES.append("平台权限常量通过：DirPerm=0700, FilePerm=0600")
    required_tokens = ["os.Lstat(dir)", "checkPrivateFileTarget(path)", "os.ModeSymlink"]
    missing = [tok for tok in required_tokens if tok not in text]
    if missing:
        fail(f"platform.go 缺少符号链接拒绝检查：{missing}")
    else:
        NOTES.append("平台私有目录/文件符号链接拒绝检查存在：Lstat + ModeSymlink")
    unix_file = ROOT / "Core/internal/platform/file_unix.go"
    if not unix_file.exists():
        fail("缺少平台 Unix O_NOFOLLOW 加固实现 file_unix.go")
    else:
        unix_text = unix_file.read_text(errors="replace")
        unix_required = ["unix.O_NOFOLLOW", "unix.Fstat", "unix.Fchmod", "unix.O_NONBLOCK"]
        unix_missing = [tok for tok in unix_required if tok not in unix_text]
        if unix_missing:
            fail(f"file_unix.go 缺少 O_NOFOLLOW/fstat/fchmod 加固：{unix_missing}")
        else:
            NOTES.append("平台 Unix 私有目录/文件基于 O_NOFOLLOW fd 校验与 fchmod 加固通过")

    # SFTP 本地临时文件/断点元数据打开使用 O_NOFOLLOW 封装
    sftp_transfer = (ROOT / "Core/internal/sftp/transfer.go").read_text(errors="replace")
    sftp_resume = (ROOT / "Core/internal/sftp/resume.go").read_text(errors="replace")
    sftp_text = sftp_transfer + "\n" + sftp_resume
    sftp_required = ["platform.OpenPrivateFileNoFollow"]
    sftp_missing = [tok for tok in sftp_required if tok not in sftp_text]
    raw_sftp_open = [tok for tok in ("os.OpenFile(partPath", "os.OpenFile(metaPath", "os.Open(localPath)") if tok in sftp_text]
    if sftp_missing or raw_sftp_open:
        fail(f"SFTP 本地文件未全部走 OpenPrivateFileNoFollow 封装：missing={sftp_missing} raw={raw_sftp_open}")
    else:
        NOTES.append("SFTP 本地临时文件/断点元数据/上传源文件使用 OpenPrivateFileNoFollow")

    # Go 模块禁用依赖
    gomod = (ROOT / "Core/go.mod").read_text(errors="replace").lower()
    banned = ["webview", "wails", "gtk", "electron", "tauri", "flutter", "qt", "rust"]
    hits = [word for word in banned if word in gomod]
    if hits:
        fail(f"Core/go.mod 出现禁用技术关键词：{hits}")
    else:
        NOTES.append("Core/go.mod 禁用框架检查通过")


def check_helpers() -> None:
    helper_files = list(iter_files(ROOT / "Helpers", (".c", ".h")))
    call_re = re.compile(r"\b(system|popen|execl|execv|execve|execvp|execvpe)\s*\(")
    hits: list[str] = []
    for path in helper_files:
        for no, raw in enumerate(path.read_text(errors="replace").splitlines(), 1):
            code = strip_line_comment(raw)
            if code and call_re.search(code):
                hits.append(f"{path.relative_to(ROOT)}:{no}: {raw.strip()}")
    if hits:
        fail("helper C 代码使用 system/popen/exec 系列：\n  " + "\n  ".join(hits[:20]))
    else:
        NOTES.append(f"helper C 约束通过：扫描 {len(helper_files)} 个 .c/.h 文件，无 system/popen/exec 系列")


def main() -> int:
    check_swift_ui()
    check_go_constraints()
    check_helpers()
    for note in NOTES:
        print(f"[audit-security] OK: {note}")
    if FAILURES:
        for failure in FAILURES:
            print(f"[audit-security] FAIL: {failure}", file=sys.stderr)
        print(f"[audit-security] 失败 {len(FAILURES)} 项", file=sys.stderr)
        return 1
    print(f"[audit-security] 通过：{len(NOTES)} 项静态检查全部满足")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
