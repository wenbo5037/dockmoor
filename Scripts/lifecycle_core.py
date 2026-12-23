#!/usr/bin/env python3
"""阶段 I3：dockmoord 信号/RPC 退出、活跃会话清理与陈旧 socket 重启验证。

覆盖：
  - SIGTERM / SIGINT / RPC shutdown：活跃本地 PTY 会话（前台 sleep）、已 Attach 流、
    半开 IPC 连接存在时，daemon 优雅退出码 0；CloseAll 等待子进程退出；
    所有被跟踪的子进程消失；同一 HOME 可在陈旧 socket 上重新启动并 ping/shutdown。
  - SIGKILL：模拟异常终止后，PTY 主端由内核关闭使前台子进程退出（无残留）；
    同一 HOME 重新启动时会移除失效 socket 并恢复正常服务。
仅使用临时 HOME，不触碰真实 hosts.db / known_hosts / Keychain。
"""
from __future__ import annotations

import os
import signal
import socket
import subprocess
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import telnet_validation as tv  # noqa: E402

SOCK_REL = Path("Library/Application Support/Dockmoor/run/core.sock")


def sock_path(base: Path) -> Path:
    return base / SOCK_REL


def child_pids(pid: int) -> list[int]:
    res = subprocess.run(["pgrep", "-P", str(pid)], capture_output=True, text=True, check=False)
    result: list[int] = []
    for line in res.stdout.split():
        try:
            result.append(int(line))
        except ValueError:
            pass
    return result


def descendants(pid: int) -> list[int]:
    out: list[int] = []
    stack = [pid]
    while stack:
        for child in child_pids(stack.pop()):
            out.append(child)
            stack.append(child)
    return out


def command_of(pid: int) -> str:
    res = subprocess.run(["ps", "-o", "command=", "-p", str(pid)], capture_output=True, text=True, check=False)
    return res.stdout.strip()


def process_alive(pid: int) -> bool:
    res = subprocess.run(["ps", "-o", "stat=", "-p", str(pid)], capture_output=True, text=True, check=False)
    stat = res.stdout.strip()
    return bool(stat) and not stat.startswith("Z")


def wait_all_dead(pids: list[int], timeout: float = 5.0) -> list[int]:
    deadline = time.time() + timeout
    while time.time() < deadline:
        alive = [pid for pid in pids if process_alive(pid)]
        if not alive:
            return []
        time.sleep(0.1)
    return [pid for pid in pids if process_alive(pid)]


def start_daemon(binary: Path, base: Path, log_name: str) -> tuple[subprocess.Popen, Path, object]:
    env = os.environ.copy()
    env["HOME"] = str(base)
    log_path = base / log_name
    log_file = open(log_path, "wb")
    proc = subprocess.Popen(
        [str(binary)],
        env=env,
        stdout=log_file,
        stderr=subprocess.STDOUT,
        stdin=subprocess.DEVNULL,
    )
    deadline = time.time() + 6.0
    path = sock_path(base)
    while time.time() < deadline:
        if proc.poll() is not None:
            log_file.close()
            raise AssertionError(f"dockmoord 提前退出 rc={proc.returncode}：{log_path.read_text(errors='replace')}")
        if path.exists():
            return proc, path, log_file
        time.sleep(0.05)
    raise AssertionError(f"等待 socket 超时：{path}")


def open_rpc(path: Path, proc: subprocess.Popen, timeout: float = 6.0) -> tv.RPC:
    deadline = time.time() + timeout
    last: Exception | None = None
    while time.time() < deadline:
        if proc.poll() is not None:
            raise AssertionError(f"dockmoord 提前退出 rc={proc.returncode}")
        rpc = None
        try:
            rpc = tv.RPC(path)
            hs = rpc.handshake()
            if hs.get("protocolVersion") != 1:
                raise AssertionError(f"unexpected handshake: {hs}")
            return rpc
        except Exception as exc:  # noqa: BLE001
            last = exc
            if rpc is not None:
                try:
                    rpc.close()
                except Exception:  # noqa: BLE001
                    pass
            time.sleep(0.05)
    raise AssertionError(f"连接 dockmoord 失败：{last}")


def close_quietly(obj) -> None:
    try:
        obj.close()
    except Exception:  # noqa: BLE001
        pass


def run_case(binary: Path, root: Path, name: str, action: str) -> None:
    base = root / name
    base.mkdir(parents=True, exist_ok=True)
    proc, path, log_file = start_daemon(binary, base, f"{name}.log")
    rpc = None
    streams: list[tv.Stream] = []
    stalled: list[socket.socket] = []
    tracked: list[int] = []
    try:
        rpc = open_rpc(path, proc)
        session_pids: list[int] = []
        for i in range(3):
            info = rpc.call("session.create", {"kind": "local", "cols": 80, "rows": 24})
            sid = info["sessionId"]
            if info.get("kind") != "local":
                raise AssertionError(f"unexpected session info: {info}")
            pid = int(info.get("pid") or 0)
            if pid <= 0:
                raise AssertionError(f"session 未返回 pid: {info}")
            session_pids.append(pid)
            stream = tv.Stream(path, sid)
            streams.append(stream)
            stream.send_input(b"sleep 300\n")

        # 等待每个会话的前台 sleep 真正出现在进程树中。
        def has_foreground_sleep(session_pid: int) -> bool:
            return any("sleep 300" in command_of(pid) for pid in descendants(session_pid))

        for _ in range(40):
            if all(has_foreground_sleep(pid) for pid in session_pids):
                break
            time.sleep(0.1)
        else:
            details = {pid: [command_of(d) for d in descendants(pid)] for pid in session_pids}
            raise AssertionError(f"未观察齐前台 sleep 子进程，sessions={details}")
        tracked = list(session_pids)
        for pid in session_pids:
            tracked.extend(descendants(pid))
        if len(tracked) < 6:
            raise AssertionError(f"活跃进程数量异常：{tracked}")

        stalled.append(socket.socket(socket.AF_UNIX, socket.SOCK_STREAM))
        stalled[0].connect(str(path))
        stalled[0].sendall(b"{")
        stalled.append(socket.socket(socket.AF_UNIX, socket.SOCK_STREAM))
        stalled[1].connect(str(path))
        stalled[1].sendall(b"\x00")

        if action == "SIGTERM":
            os.kill(proc.pid, signal.SIGTERM)
            expected_rc = 0
        elif action == "SIGINT":
            os.kill(proc.pid, signal.SIGINT)
            expected_rc = 0
        elif action == "SIGKILL":
            os.kill(proc.pid, signal.SIGKILL)
            expected_rc = -signal.SIGKILL
        elif action == "SHUTDOWN":
            rpc.call("shutdown")
            expected_rc = 0
        else:
            raise AssertionError(f"unknown action: {action}")

        try:
            rc = proc.wait(timeout=6.0)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=3.0)
            raise AssertionError(f"{name}: daemon 未在 6s 内退出")
        if rc != expected_rc:
            raise AssertionError(f"{name}: daemon 退出码 {rc}，期望 {expected_rc}")

        still_alive = wait_all_dead(tracked, 5.0)
        if still_alive:
            detail = "; ".join(f"{pid}={command_of(pid)!r}" for pid in still_alive)
            raise AssertionError(f"{name}: 退出后仍有子进程存活：{detail}")

        log_file.flush()
        log_text = (base / f"{name}.log").read_text(errors="replace")
        if action == "SIGKILL":
            if "stopped" in log_text:
                raise AssertionError(f"{name}: SIGKILL 场景不应记录 stopped")
        else:
            if "received signal" in log_text and action != "SHUTDOWN":
                pass
            elif action != "SHUTDOWN":
                raise AssertionError(f"{name}: 日志缺少 received signal：{log_text!r}")
            if "stopped" not in log_text:
                raise AssertionError(f"{name}: 日志缺少 stopped：{log_text!r}")

        for stream in streams:
            close_quietly(stream)
        streams.clear()
        for sock in stalled:
            close_quietly(sock)
        stalled.clear()
        close_quietly(rpc)
        rpc = None
    finally:
        close_quietly(log_file)
        if proc.poll() is None:
            proc.kill()
            proc.wait(timeout=3.0)
        for stream in streams:
            close_quietly(stream)
        for sock in stalled:
            close_quietly(sock)
        if rpc is not None:
            close_quietly(rpc)

    # 同一 HOME 重启：验证失效 socket 被 ListenIPC 清理且服务恢复，随后 RPC shutdown 正常退出。
    proc2, path2, log2 = start_daemon(binary, base, f"{name}-restart.log")
    rpc2 = None
    try:
        rpc2 = open_rpc(path2, proc2)
        pong = rpc2.call("ping")
        if not pong.get("pong"):
            raise AssertionError(f"{name}: 重启后 ping 失败：{pong}")
        rpc2.call("shutdown")
        rc2 = proc2.wait(timeout=6.0)
        if rc2 != 0:
            raise AssertionError(f"{name}: 重启 daemon 退出码 {rc2}，期望 0")
        log2.flush()
        if "stopped" not in (base / f"{name}-restart.log").read_text(errors="replace"):
            raise AssertionError(f"{name}: 重启日志缺少 stopped")
    finally:
        close_quietly(log2)
        if rpc2 is not None:
            close_quietly(rpc2)
        if proc2.poll() is None:
            proc2.kill()
            proc2.wait(timeout=3.0)

    print(f"[lifecycle] {name}: 退出码、子进程回收、陈旧 socket 重启全部通过")


def main() -> None:
    if len(sys.argv) < 3:
        raise SystemExit("usage: lifecycle_core.py <dockmoord_binary> <temp_root>")
    binary = Path(sys.argv[1])
    root = Path(sys.argv[2])
    for name, action in [
        ("sigterm", "SIGTERM"),
        ("sigint", "SIGINT"),
        ("shutdown", "SHUTDOWN"),
        ("sigkill", "SIGKILL"),
    ]:
        run_case(binary, root, name, action)
    print("[lifecycle] 全部通过")


if __name__ == "__main__":
    main()
