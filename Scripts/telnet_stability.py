#!/usr/bin/env python3
"""路线图 G3 Telnet 真实主机/内存/稳定性验证。

在临时 HOME 下的真实 dockmoord 上，通过真实 Unix socket JSON-RPC 与二进制终端流
连接本机真实 GNU inetutils telnetd（非模拟服务端），验证：
  - 真实 telnetd 选项协商、登录 shell 提示与命令执行（无原始 IAC 泄漏）
  - 真实 PTY 窗口尺寸与 resize→NAWS（stty size 100x30 → 120x40）
  - 客户端关闭（Exit(0)）与远端主动断开（终止真实 telnetd → EOF → exited → Exit(0)）
  - 20 轮串行新建/命令/关闭、8 路并发 × 2 MiB 输出、单会话 8 MiB 连续输出、
    10 秒长连接心跳的稳定性与 dockmoord RSS 采样
  - 结束后无残留 telnetd/shell 进程、无残留会话、开关关闭后不再拨号
不触碰真实 hosts.db / ~/.ssh/known_hosts / 真实 macOS Keychain。
"""
from __future__ import annotations

import os
import signal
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


def env_float(name: str, default: float) -> float:
    value = float(os.environ.get(name, str(default)))
    if value <= 0:
        raise SystemExit(f"{name} 必须为正数")
    return value


ROUNDS = env_int("DOCKMOOR_TELNET_G3_ROUNDS", 20)
CONCURRENCY = env_int("DOCKMOOR_TELNET_G3_CONCURRENCY", 8)
CONC_PAYLOAD = env_int("DOCKMOOR_TELNET_G3_CONCURRENCY_BYTES", 2 * 1024 * 1024)
THROUGHPUT_BYTES = env_int("DOCKMOOR_TELNET_G3_THROUGHPUT_BYTES", 8 * 1024 * 1024)
IDLE_SECONDS = env_float("DOCKMOOR_TELNET_G3_IDLE_SECONDS", 10.0)
MAX_RSS_KB = env_int("DOCKMOOR_TELNET_G3_MAX_RSS_KB", 192 * 1024)
MAX_GROWTH_KB = env_int("DOCKMOOR_TELNET_G3_MAX_GROWTH_KB", 96 * 1024)


def rss_kb(pid: int) -> int:
    res = subprocess.run(
        ["ps", "-o", "rss=", "-p", str(pid)],
        capture_output=True,
        text=True,
        check=False,
    )
    out = res.stdout.strip()
    return int(out) if out else 0


def mib(kb: int) -> str:
    return f"{kb / 1024:.1f} MiB"


class RSSMonitor:
    def __init__(self, pid: int, interval: float = 0.05):
        self.pid = pid
        self.interval = interval
        self.stop = threading.Event()
        self.samples: list[int] = []
        self.peak = 0
        self.thread = threading.Thread(target=self._run, daemon=True)

    def _run(self) -> None:
        while not self.stop.wait(self.interval):
            value = rss_kb(self.pid)
            if value > 0:
                self.samples.append(value)
                if value > self.peak:
                    self.peak = value

    def start(self) -> None:
        self.thread.start()

    def finish(self) -> int:
        self.stop.set()
        self.thread.join(timeout=2.0)
        final = rss_kb(self.pid)
        if final > self.peak:
            self.peak = final
        return self.peak


class RealTelnetdServer:
    """用 inetd 风格把每个 TCP 连接交给真实 GNU telnetd（-h -E /bin/sh）。

    telnetd 以独立会话/进程组运行，stdin/stdout/stderr 绑定到已接受的 TCP socket；
    测试只绑定 127.0.0.1，不修改系统 inetd 配置，也不以登录用户身份认证。
    """

    def __init__(self, telnetd: str, home: Path):
        self.telnetd = telnetd
        self.home = home
        self.listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.listener.bind(("127.0.0.1", 0))
        self.listener.listen(32)
        self.listener.settimeout(0.1)
        self.port = self.listener.getsockname()[1]
        self.stop = threading.Event()
        self.lock = threading.Lock()
        self.procs: list[subprocess.Popen] = []
        self.accept_count = 0
        self.thread = threading.Thread(target=self._accept_loop, daemon=True)
        self.thread.start()

    def _accept_loop(self) -> None:
        while not self.stop.is_set():
            try:
                conn, _ = self.listener.accept()
            except socket.timeout:
                continue
            except OSError:
                return
            try:
                proc = subprocess.Popen(
                    [self.telnetd, "-h", "-E", "/bin/sh"],
                    stdin=conn.fileno(),
                    stdout=conn.fileno(),
                    stderr=subprocess.DEVNULL,
                    close_fds=True,
                    start_new_session=True,
                    env={
                        "PATH": "/usr/bin:/bin:/usr/sbin:/sbin",
                        "TERM": "xterm-256color",
                        "HOME": str(self.home),
                        "LANG": "C",
                    },
                )
            except OSError as exc:
                print(f"[g3] 启动 telnetd 失败：{exc}", file=sys.stderr)
                conn.close()
                continue
            conn.close()
            with self.lock:
                self.procs.append(proc)
                self.accept_count += 1

    def kill_latest(self) -> None:
        """终止最近一次 telnetd 子进程组，模拟远端主机主动关闭连接。"""
        with self.lock:
            if not self.procs:
                raise RuntimeError("尚无 telnetd 连接可终止")
            proc = self.procs[-1]
        if proc.poll() is None:
            try:
                os.killpg(proc.pid, signal.SIGTERM)
            except OSError:
                pass
        try:
            proc.wait(timeout=2.0)
        except Exception:
            try:
                os.killpg(proc.pid, signal.SIGKILL)
            except OSError:
                pass
            try:
                proc.wait(timeout=1.0)
            except Exception:
                pass

    def live_pids(self) -> list[int]:
        with self.lock:
            procs = list(self.procs)
        return [p.pid for p in procs if p.poll() is None]

    def wait_no_live(self, timeout: float = 8.0) -> None:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            live = self.live_pids()
            if not live:
                return
            time.sleep(0.05)
        raise AssertionError(f"telnetd/shell 子进程未退出：{self.live_pids()}")

    def close(self) -> None:
        self.stop.set()
        try:
            self.listener.close()
        except OSError:
            pass
        self.thread.join(timeout=1.0)
        with self.lock:
            procs = list(self.procs)
        for proc in procs:
            if proc.poll() is None:
                try:
                    os.killpg(proc.pid, signal.SIGTERM)
                except OSError:
                    pass
        time.sleep(0.1)
        for proc in procs:
            if proc.poll() is None:
                try:
                    os.killpg(proc.pid, signal.SIGKILL)
                except OSError:
                    pass
            try:
                proc.wait(timeout=1.0)
            except Exception:
                pass


def wait_prompt(stream: tv.Stream, timeout: float = 8.0) -> bytes:
    """读取真实 shell 初始输出直到出现提示符（非 root sh 为 '$ '）。"""
    deadline = time.monotonic() + timeout
    data = bytearray()
    while time.monotonic() < deadline:
        typ, payload = stream.read_frame(max(0.1, deadline - time.monotonic()))
        if typ == tv.FRAME_DATA:
            data.extend(payload)
            if data.endswith(b"$ ") or data.endswith(b"# "):
                return bytes(data)
        elif typ == tv.FRAME_ERROR:
            raise AssertionError(f"读取提示符前收到 error 帧：{payload!r}")
        elif typ == tv.FRAME_EXIT:
            raise AssertionError(f"读取提示符前会话已退出：{payload!r}")
        else:
            raise RuntimeError(f"unexpected frame type {typ}")
    raise TimeoutError(f"等待 shell 提示符超时；已收到 {bytes(data)!r}")


def run_command(stream: tv.Stream, command: str, marker: bytes, timeout: float = 10.0) -> bytes:
    stream.send_input((command + "\r\n").encode())
    return stream.read_data_until(marker, timeout)


def open_session(
    rpc: tv.RPC,
    sock_path: Path,
    port: int,
    cols: int = 100,
    rows: int = 30,
) -> tuple[str, tv.Stream]:
    info = rpc.call("session.create", {
        "kind": "telnet",
        "target": "127.0.0.1",
        "port": port,
        "cols": cols,
        "rows": rows,
    })
    assert info["kind"] == "telnet" and info["state"] == "connecting" and info["pid"] == 0, info
    sid = info["sessionId"]
    running = tv.wait_state(rpc, sid, "running", 5.0)
    assert running["pid"] == 0, running
    stream = tv.Stream(sock_path, sid)
    banner = wait_prompt(stream, 8.0)
    assert b"\xff" not in banner, f"真实 telnetd 协商字节泄漏到终端数据：{banner!r}"
    return sid, stream


def close_session(rpc: tv.RPC, sid: str, stream: tv.Stream) -> None:
    rpc.call("session.close", {"sessionId": sid})
    code, errors, _ = stream.read_until_exit(5.0)
    assert code == 0 and not errors, (code, errors)
    stream.close()
    tv.expect_rpc_error(lambda: rpc.call("session.get", {"sessionId": sid}), -32004)


def remote_close_session(
    rpc: tv.RPC,
    sid: str,
    stream: tv.Stream,
    server: RealTelnetdServer,
) -> None:
    """远端主机主动断开（终止真实 telnetd 子进程）→ 客户端收到 EOF→exited→Exit(0)。"""
    server.kill_latest()
    code, errors, _ = stream.read_until_exit(8.0)
    assert code == 0 and not errors, (code, errors)
    tv.wait_state(rpc, sid, "exited", 3.0)
    rpc.call("session.close", {"sessionId": sid})
    stream.close()
    tv.expect_rpc_error(lambda: rpc.call("session.get", {"sessionId": sid}), -32004)


def percentile(values: list[float], p: float) -> float:
    if not values:
        return 0.0
    ordered = sorted(values)
    index = min(len(ordered) - 1, max(0, int(round((len(ordered) - 1) * p))))
    return ordered[index]


def concurrent_worker(
    index: int,
    sock_path: Path,
    port: int,
    payload: int,
    results: list[dict],
    errors: list[str],
) -> None:
    rpc = tv.RPC(sock_path)
    stream: tv.Stream | None = None
    try:
        rpc.handshake()
        sid, stream = open_session(rpc, sock_path, port, cols=100 + index, rows=30)
        marker = f"CONC_OK_{index}".encode()
        command = (
            f"head -c {payload} /dev/zero | tr '\\0' '\\132'; "
            f"printf '\\nCONC_%s_%s\\n' OK {index}"
        )
        started = time.perf_counter()
        stream.send_input((command + "\r\n").encode())
        data = stream.read_data_until(marker, 30.0)
        elapsed = time.perf_counter() - started
        z_count = data.count(b"Z")
        assert z_count == payload, f"并发会话 {index} 输出 Z 字节数 {z_count} != {payload}"
        close_session(rpc, sid, stream)
        stream = None
        results.append({
            "index": index,
            "elapsed": elapsed,
            "bytes": payload,
            "zi": z_count,
        })
    except Exception as exc:  # noqa: BLE001
        errors.append(f"并发会话 {index}: {type(exc).__name__}: {exc}")
        if stream is not None:
            stream.close()
    finally:
        rpc.close()


def main() -> None:
    if len(sys.argv) < 4:
        raise SystemExit("usage: telnet_stability.py <base_dir> <daemon_pid> <telnetd_path>")
    base = Path(sys.argv[1])
    daemon_pid = int(sys.argv[2])
    telnetd = sys.argv[3]
    sock_path = base / "Library/Application Support/Dockmoor/run/core.sock"

    rpc = tv.RPC(sock_path)
    hs = rpc.handshake()
    assert hs["protocolVersion"] == 1
    print(f"[g3] 握手成功：{hs['coreVersion']} ({hs['platform']}, daemon pid {daemon_pid})")

    version = subprocess.run(
        [telnetd, "--version"], capture_output=True, text=True, check=False
    ).stdout.splitlines()[0].strip()
    print(f"[g3] 真实 telnetd：{version}（{telnetd}）")

    baseline_rss = rss_kb(daemon_pid)
    assert baseline_rss > 0, "无法读取 dockmoord RSS"
    monitor = RSSMonitor(daemon_pid)
    monitor.start()

    server = RealTelnetdServer(telnetd, base)
    try:
        # 1. 真实 telnetd 端到端：协商/提示/命令/NAWS/客户端关闭。
        status = rpc.call("telnet.status")
        assert status == {"enabled": False}, status
        rpc.call("telnet.setEnabled", {"enabled": True, "confirmInsecure": True})

        sid, stream = open_session(rpc, sock_path, server.port, 100, 30)
        stream.send_input(b"stty size\r\n")
        out = stream.read_data_until(b"30 100", 5.0)
        assert b"30 100" in out
        rpc.call("session.resize", {"sessionId": sid, "cols": 120, "rows": 40})
        stream.send_input(b"stty size\r\n")
        out = stream.read_data_until(b"40 120", 5.0)
        assert b"40 120" in out
        out = run_command(stream, "printf 'G3_%s_%s\\n' OK REAL", b"G3_OK_REAL", 5.0)
        assert b"G3_OK_REAL" in out
        close_session(rpc, sid, stream)
        server.wait_no_live(5.0)
        print(f"[g3] 真实 telnetd 端到端：协商/提示正常，stty size 30x100→40x120，命令执行与 Exit(0) 通过（会话 {sid}）")

        # 2. 远端主机主动断开（终止真实 telnetd 子进程）→ EOF → exited → 客户端清理。
        sid2, stream2 = open_session(rpc, sock_path, server.port, 100, 30)
        remote_close_session(rpc, sid2, stream2, server)
        server.wait_no_live(5.0)
        print(f"[g3] 远端断开：EOF→exited→Exit(0)，会话记录清理正常（会话 {sid2}）")

        # 3. 串行新建/命令/关闭稳定性。
        open_samples: list[float] = []
        cmd_samples: list[float] = []
        for i in range(ROUNDS):
            t0 = time.perf_counter()
            sid, stream = open_session(rpc, sock_path, server.port, 100, 30)
            open_samples.append((time.perf_counter() - t0) * 1000.0)
            marker = f"SEQ_OK_{i}".encode()
            t1 = time.perf_counter()
            run_command(stream, f"printf 'SEQ_%s_%s\\n' OK {i}", marker, 8.0)
            cmd_samples.append((time.perf_counter() - t1) * 1000.0)
            if i % 5 == 4:
                rpc.call("session.resize", {"sessionId": sid, "cols": 110, "rows": 35})
                out = run_command(stream, "stty size", b"35 110", 5.0)
                assert b"35 110" in out
            if i % 4 == 3:
                remote_close_session(rpc, sid, stream, server)
            else:
                close_session(rpc, sid, stream)
            server.wait_no_live(5.0)
            if (i + 1) % 5 == 0:
                print(f"[g3] 串行稳定性：{i + 1}/{ROUNDS} 轮完成，dockmoord RSS {mib(rss_kb(daemon_pid))}")
        assert len(server.live_pids()) == 0
        after_rounds_rss = rss_kb(daemon_pid)
        print(
            f"[g3] 串行稳定性通过：{ROUNDS} 轮，打开 p50/p95={statistics.median(open_samples):.1f}/"
            f"{percentile(open_samples, 0.95):.1f} ms，命令 p50/p95={statistics.median(cmd_samples):.1f}/"
            f"{percentile(cmd_samples, 0.95):.1f} ms，RSS {mib(after_rounds_rss)}"
        )

        # 4. 并发会话 + 每会话连续 2 MiB 输出，校验字节数与清理。
        results: list[dict] = []
        errors: list[str] = []
        threads = [
            threading.Thread(
                target=concurrent_worker,
                args=(i, sock_path, server.port, CONC_PAYLOAD, results, errors),
                daemon=True,
            )
            for i in range(CONCURRENCY)
        ]
        conc_started = time.perf_counter()
        for thread in threads:
            thread.start()
        for thread in threads:
            thread.join(timeout=40.0)
            assert not thread.is_alive(), "并发会话线程超时"
        conc_elapsed = time.perf_counter() - conc_started
        assert not errors, "；".join(errors)
        assert len(results) == CONCURRENCY, (len(results), CONCURRENCY)
        server.wait_no_live(8.0)
        after_conc_rss = rss_kb(daemon_pid)
        total_conc_bytes = CONC_PAYLOAD * CONCURRENCY
        print(
            f"[g3] 并发稳定性通过：{CONCURRENCY} 路 × {CONC_PAYLOAD} 字节，"
            f"总计 {total_conc_bytes / (1024 * 1024):.1f} MiB，耗时 {conc_elapsed:.2f}s，"
            f"RSS {mib(after_conc_rss)}"
        )

        # 5. 单会话 8 MiB 连续输出吞吐与有界队列背压。
        sid, stream = open_session(rpc, sock_path, server.port, 120, 40)
        marker = b"THR_OK"
        command = (
            f"head -c {THROUGHPUT_BYTES} /dev/zero | tr '\\0' '\\132'; "
            "printf '\\nTHR_%s\\n' OK"
        )
        t0 = time.perf_counter()
        stream.send_input((command + "\r\n").encode())
        data = stream.read_data_until(marker, 40.0)
        elapsed = time.perf_counter() - t0
        z_count = data.count(b"Z")
        assert z_count == THROUGHPUT_BYTES, f"吞吐输出 Z 字节数 {z_count} != {THROUGHPUT_BYTES}"
        close_session(rpc, sid, stream)
        server.wait_no_live(5.0)
        after_throughput_rss = rss_kb(daemon_pid)
        rate = (THROUGHPUT_BYTES / (1024 * 1024)) / elapsed
        print(
            f"[g3] 连续输出通过：{THROUGHPUT_BYTES / (1024 * 1024):.1f} MiB，"
            f"耗时 {elapsed:.2f}s，约 {rate:.1f} MiB/s，RSS {mib(after_throughput_rss)}"
        )

        # 6. 长连接空闲/心跳稳定性：持续 IDLE_SECONDS 秒逐秒命令交互。
        sid, stream = open_session(rpc, sock_path, server.port, 100, 30)
        beat_samples: list[float] = []
        beats = max(1, int(round(IDLE_SECONDS)))
        idle_started = time.perf_counter()
        for i in range(beats):
            marker = f"IDLE_OK_{i}".encode()
            t0 = time.perf_counter()
            run_command(stream, f"printf 'IDLE_%s_%s\\n' OK {i}", marker, 5.0)
            beat_samples.append((time.perf_counter() - t0) * 1000.0)
            alive = rpc.call("session.get", {"sessionId": sid})
            assert alive["state"] == "running", alive
            remaining = IDLE_SECONDS - (time.perf_counter() - idle_started)
            if remaining > 0 and i < beats - 1:
                time.sleep(min(1.0, remaining))
        close_session(rpc, sid, stream)
        server.wait_no_live(5.0)
        after_idle_rss = rss_kb(daemon_pid)
        print(
            f"[g3] 长连接稳定性通过：{IDLE_SECONDS:.1f}s / {beats} 次心跳，"
            f"命令 p50/p95={statistics.median(beat_samples):.1f}/{percentile(beat_samples, 0.95):.1f} ms，"
            f"RSS {mib(after_idle_rss)}"
        )

        # 7. 结束后检查：无活动会话、无残留 telnetd、关闭开关阻止新会话、ping 正常。
        time.sleep(0.3)
        final_rss = rss_kb(daemon_pid)
        peak_rss = monitor.finish()
        assert server.live_pids() == [], f"仍有 telnetd 子进程：{server.live_pids()}"
        pong = rpc.call("ping")
        assert pong.get("pong") is True, pong
        status = rpc.call("telnet.setEnabled", {"enabled": False})
        assert status == {"enabled": False}, status
        accepts_before = server.accept_count
        tv.expect_rpc_error(
            lambda: rpc.call("session.create", {
                "kind": "telnet", "target": "127.0.0.1", "port": server.port,
            }),
            -32090, "disabled",
        )
        time.sleep(0.15)
        assert server.accept_count == accepts_before, "禁用后仍向真实 telnetd 拨号"
        assert server.accept_count == 1 + 1 + ROUNDS + CONCURRENCY + 1 + 1, server.accept_count

        growth = final_rss - baseline_rss
        print(
            f"[g3] 内存：基线 {mib(baseline_rss)}；串行后 {mib(after_rounds_rss)}；"
            f"并发后 {mib(after_conc_rss)}；连续输出后 {mib(after_throughput_rss)}；"
            f"长连接后 {mib(after_idle_rss)}；最终 {mib(final_rss)}；峰值 {mib(peak_rss)}；"
            f"增长 {growth / 1024:.1f} MiB"
        )
        assert peak_rss <= MAX_RSS_KB, f"峰值 RSS {peak_rss} KB 超过上限 {MAX_RSS_KB} KB"
        assert growth <= MAX_GROWTH_KB, f"RSS 增长 {growth} KB 超过上限 {MAX_GROWTH_KB} KB"
        print(
            f"[g3] 进程与会话清理通过：真实 telnetd 接受 {server.accept_count} 次连接，"
            f"结束后 0 残留子进程/会话，开关关闭后未拨号"
        )

        rpc.call("shutdown")
        rpc.close()
        print("[g3] 全部验证通过")
    finally:
        monitor.stop.set()
        server.close()
        try:
            rpc.close()
        except Exception:
            pass


if __name__ == "__main__":
    main()
