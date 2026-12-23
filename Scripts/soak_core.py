#!/usr/bin/env python3
"""阶段 I2：Go 内核 IPC / 会话资源回收与短时 soak 验证。

在临时 HOME 下的真实 dockmoord 上验证：
  - 多线程重复建立/握手/关闭控制连接，服务端不泄漏 fd/goroutine
  - 串行多轮本地 PTY 会话创建、命令输出、关闭与清理
  - 多路并发本地 PTY 会话 + 连续输出，结束后 fd / RSS 回落
  - 半开 IPC 连接（只发 `{` 或流魔数 0x00）在首消息超时后被服务端回收
  - 结束时 daemon 仍可 ping/shutdown，RSS 与 fd 增长在阈值内
不触碰真实 hosts.db / ~/.ssh/known_hosts / Keychain。
"""
from __future__ import annotations

import os
import select
import socket
import statistics
import subprocess
import sys
import threading
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import telnet_validation as tv  # noqa: E402


def env_int(name: str, default: int) -> int:
    value = int(os.environ.get(name, str(default)))
    if value <= 0:
        raise SystemExit(f"{name} 必须为正整数")
    return value


CONTROL_CONNECTIONS = env_int("DOCKMOOR_SOAK_CONTROL_CONNECTIONS", 200)
CONTROL_THREADS = env_int("DOCKMOOR_SOAK_CONTROL_THREADS", 8)
SESSION_ROUNDS = env_int("DOCKMOOR_SOAK_SESSION_ROUNDS", 30)
CONCURRENCY = env_int("DOCKMOOR_SOAK_CONCURRENCY", 8)
CONC_PAYLOAD = env_int("DOCKMOOR_SOAK_CONCURRENCY_BYTES", 64 * 1024)
STALL_COUNT = env_int("DOCKMOOR_SOAK_STALL_CONNECTIONS", 4)
STALL_TIMEOUT = float(os.environ.get("DOCKMOOR_SOAK_STALL_TIMEOUT", "15"))
MAX_FD_GROWTH = env_int("DOCKMOOR_SOAK_MAX_FD_GROWTH", 8)
MAX_RSS_GROWTH_KB = env_int("DOCKMOOR_SOAK_MAX_RSS_GROWTH_KB", 64 * 1024)


def rss_kb(pid: int) -> int:
    res = subprocess.run(
        ["ps", "-o", "rss=", "-p", str(pid)],
        capture_output=True,
        text=True,
        check=False,
    )
    return int(res.stdout.strip() or "0")


def fd_count(pid: int) -> int:
    res = subprocess.run(
        ["/usr/sbin/lsof", "-nP", "-p", str(pid), "-Fn"],
        capture_output=True,
        text=True,
        check=False,
    )
    return sum(1 for line in res.stdout.splitlines() if line.startswith("f"))


def mib(kb: int) -> str:
    return f"{kb / 1024:.1f} MiB"


class Snapshotter:
    def __init__(self, pid: int):
        self.pid = pid
        self.stop = threading.Event()
        self.peak_rss = 0
        self.thread = threading.Thread(target=self._run, daemon=True)

    def _run(self) -> None:
        while not self.stop.wait(0.05):
            value = rss_kb(self.pid)
            if value > self.peak_rss:
                self.peak_rss = value

    def start(self) -> None:
        self.thread.start()

    def finish(self) -> int:
        self.stop.set()
        self.thread.join(timeout=2.0)
        final = rss_kb(self.pid)
        if final > self.peak_rss:
            self.peak_rss = final
        return self.peak_rss


def close_local_session(rpc: tv.RPC, sid: str, stream: tv.Stream) -> None:
    rpc.call("session.close", {"sessionId": sid})
    _code, errors, _data = stream.read_until_exit(8.0)
    stream.close()
    if errors:
        raise AssertionError(f"关闭会话 {sid} 时收到错误帧：{errors}")
    tv.expect_rpc_error(lambda: rpc.call("session.get", {"sessionId": sid}), -32004)


def run_local_round(
    rpc: tv.RPC,
    sock_path: Path,
    index: int,
    payload: int = 0,
    stream_timeout: float = 15.0,
) -> tuple[float, float]:
    t0 = time.perf_counter()
    info = rpc.call("session.create", {"kind": "local", "cols": 80, "rows": 24})
    if info.get("kind") != "local":
        raise AssertionError(f"unexpected session.create result: {info}")
    sid = info["sessionId"]
    stream = tv.Stream(sock_path, sid)
    t1 = time.perf_counter()
    # 命令文本使用 printf 格式化参数，避免 PTY echo 提前出现完整 marker。
    marker = f"SOAK_OK_{index}".encode()
    if payload > 0:
        # \121 是 Q 的八进制转义，命令文本本身不含 Q，便于精确计数。
        command = (
            f"head -c {payload} /dev/zero | tr '\\0' '\\121'; "
            f"printf '\\nSOAK_%s_%s\\n' OK {index}\n"
        )
    else:
        command = f"printf 'SOAK_%s_%s\\n' OK {index}\n"
    stream.send_input(command)
    data = stream.read_data_until(marker, stream_timeout)
    if payload > 0:
        count = data.count(b"Q")
        if count != payload:
            raise AssertionError(f"会话 {index} 输出 Q 字节数 {count} != {payload}")
    t2 = time.perf_counter()
    close_local_session(rpc, sid, stream)
    return (t1 - t0) * 1000.0, (t2 - t1) * 1000.0


def control_worker(count: int, sock_path: Path, errors: list[str]) -> None:
    try:
        for _ in range(count):
            rpc = tv.RPC(sock_path)
            try:
                rpc.handshake()
                pong = rpc.call("ping")
                if not pong.get("pong"):
                    raise AssertionError(f"unexpected ping result: {pong}")
            finally:
                rpc.close()
    except Exception as exc:  # noqa: BLE001
        errors.append(f"控制连接循环：{type(exc).__name__}: {exc}")


def concurrent_worker(
    index: int,
    sock_path: Path,
    payload: int,
    results: list[dict],
    errors: list[str],
) -> None:
    rpc = tv.RPC(sock_path)
    try:
        rpc.handshake()
        open_ms, cmd_ms = run_local_round(rpc, sock_path, 1000 + index, payload, 30.0)
        results.append({"index": index, "open_ms": open_ms, "cmd_ms": cmd_ms})
    except Exception as exc:  # noqa: BLE001
        errors.append(f"并发会话 {index}: {type(exc).__name__}: {exc}")
    finally:
        rpc.close()


def open_stalled_connections(sock_path: Path, count: int) -> list[socket.socket]:
    socks: list[socket.socket] = []
    for i in range(count):
        sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        sock.settimeout(3.0)
        sock.connect(str(sock_path))
        if i % 2 == 0:
            sock.sendall(b"{")  # 半开控制请求：无换行
        else:
            sock.sendall(b"\x00")  # 半开流：只有 FrameMagic，无完整帧头
        socks.append(sock)
    return socks


def wait_socket_closed(sock: socket.socket, timeout: float) -> float:
    started = time.perf_counter()
    deadline = started + timeout
    sock.setblocking(False)
    while time.perf_counter() < deadline:
        readable, _, _ = select.select([sock], [], [], 0.1)
        if readable:
            try:
                data = sock.recv(4096)
            except BlockingIOError:
                continue
            if data == b"":
                return time.perf_counter() - started
            # 半开控制连接超时后可能先收到一条错误响应，继续读到 EOF。
        elif sock.fileno() < 0:
            return time.perf_counter() - started
    raise AssertionError(f"半开连接在 {timeout:.1f}s 内未被服务端关闭")


def main() -> None:
    if len(sys.argv) < 3:
        raise SystemExit("usage: soak_core.py <base_dir> <daemon_pid>")
    base = Path(sys.argv[1])
    daemon_pid = int(sys.argv[2])
    sock_path = base / "Library/Application Support/Dockmoor/run/core.sock"

    rpc = tv.RPC(sock_path)
    hs = rpc.handshake()
    if hs.get("protocolVersion") != 1:
        raise AssertionError(f"unexpected handshake: {hs}")
    print(f"[soak] 握手成功：{hs.get('coreVersion')} ({hs.get('platform')}, daemon pid {daemon_pid})")

    monitor = Snapshotter(daemon_pid)
    monitor.start()

    def snapshot(label: str) -> tuple[int, int]:
        rss = rss_kb(daemon_pid)
        fds = fd_count(daemon_pid)
        print(f"[soak] {label}: RSS {mib(rss)}，fd {fds}")
        return rss, fds

    baseline_rss, baseline_fds = snapshot("基线")
    if baseline_rss <= 0 or baseline_fds <= 0:
        raise AssertionError(f"无法采样基线资源：rss={baseline_rss} fds={baseline_fds}")

    # 1. 并发短连接循环：握手 + ping + 关闭。
    errors: list[str] = []
    threads = []
    base_count, remainder = divmod(CONTROL_CONNECTIONS, CONTROL_THREADS)
    for i in range(CONTROL_THREADS):
        count = base_count + (1 if i < remainder else 0)
        if count == 0:
            continue
        thread = threading.Thread(target=control_worker, args=(count, sock_path, errors), daemon=True)
        threads.append(thread)
        thread.start()
    for thread in threads:
        thread.join(timeout=60)
    if errors:
        raise AssertionError("; ".join(errors))
    if any(thread.is_alive() for thread in threads):
        raise AssertionError("控制连接循环线程超时")
    pong = rpc.call("ping")
    if not pong.get("pong"):
        raise AssertionError(f"控制连接循环后 ping 失败：{pong}")
    snapshot(f"控制连接 {CONTROL_CONNECTIONS} 次后")

    # 2. 串行本地 PTY 会话多轮创建/输出/关闭。
    open_samples: list[float] = []
    cmd_samples: list[float] = []
    for i in range(SESSION_ROUNDS):
        open_ms, cmd_ms = run_local_round(rpc, sock_path, i)
        open_samples.append(open_ms)
        cmd_samples.append(cmd_ms)
        if (i + 1) % 10 == 0 or i + 1 == SESSION_ROUNDS:
            rss = rss_kb(daemon_pid)
            fds = fd_count(daemon_pid)
            print(f"[soak] 串行会话 {i + 1}/{SESSION_ROUNDS}: RSS {mib(rss)}，fd {fds}")
    snapshot("串行会话后")
    print(
        f"[soak] 串行会话通过：{SESSION_ROUNDS} 轮，创建 p50={statistics.median(open_samples):.1f} ms，"
        f"命令 p50={statistics.median(cmd_samples):.1f} ms"
    )

    # 3. 并发本地 PTY 会话 + 每会话连续输出。
    results: list[dict] = []
    errors = []
    threads = [
        threading.Thread(
            target=concurrent_worker,
            args=(i, sock_path, CONC_PAYLOAD, results, errors),
            daemon=True,
        )
        for i in range(CONCURRENCY)
    ]
    started = time.perf_counter()
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join(timeout=60)
    elapsed = time.perf_counter() - started
    if errors:
        raise AssertionError("; ".join(errors))
    if any(thread.is_alive() for thread in threads):
        raise AssertionError("并发会话线程超时")
    snapshot(f"并发会话 {CONCURRENCY} 路 × {CONC_PAYLOAD // 1024} KiB 后")
    if results:
        print(
            f"[soak] 并发会话通过：{CONCURRENCY} 路，各输出 {CONC_PAYLOAD // 1024} KiB，"
            f"总耗时 {elapsed:.2f}s，创建 p50={statistics.median(r['open_ms'] for r in results):.1f} ms，"
            f"命令 p50={statistics.median(r['cmd_ms'] for r in results):.1f} ms"
        )

    # 4. 半开 IPC 连接回收（控制半行 / 流半帧）。
    stalled = open_stalled_connections(sock_path, STALL_COUNT)
    wait_results = [wait_socket_closed(sock, STALL_TIMEOUT) for sock in stalled]
    for sock in stalled:
        sock.close()
    snapshot(f"半开连接 {STALL_COUNT} 条回收后")
    print(
        f"[soak] 半开连接回收通过：{STALL_COUNT} 条均在首消息超时后关闭，"
        f"最长 {max(wait_results):.2f}s"
    )

    # 5. 结束检查：短连接/会话清理后 fd 回落、RSS 峰值有界、daemon 可正常 ping。
    time.sleep(0.5)
    final_rss, final_fds = snapshot("最终")
    peak_rss = monitor.finish()
    pong = rpc.call("ping")
    if not pong.get("pong"):
        raise AssertionError(f"结束时 ping 失败：{pong}")

    fd_growth = final_fds - baseline_fds
    rss_growth = final_rss - baseline_rss
    peak_growth = peak_rss - baseline_rss
    print(
        f"[soak] 资源汇总：基线 RSS {mib(baseline_rss)} / fd {baseline_fds}；"
        f"最终 RSS {mib(final_rss)} / fd {final_fds}；峰值 RSS {mib(peak_rss)}；"
        f"fd 增长 {fd_growth}，RSS 增长 {mib(rss_growth)}，峰值增长 {mib(peak_growth)}"
    )
    if fd_growth > MAX_FD_GROWTH:
        raise AssertionError(f"fd 增长 {fd_growth} 超过上限 {MAX_FD_GROWTH}")
    if peak_growth > MAX_RSS_GROWTH_KB:
        raise AssertionError(f"RSS 峰值增长 {peak_growth} KB 超过上限 {MAX_RSS_GROWTH_KB} KB")

    rpc.call("shutdown")
    rpc.close()
    print("[soak] 全部验证通过")


if __name__ == "__main__":
    main()
