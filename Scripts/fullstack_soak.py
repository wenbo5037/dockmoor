#!/usr/bin/env python3
"""阶段 I7：真实 OpenSSH 全栈长时 soak（SSH 交互 + SFTP 传输 + 本地端口转发 + IPC）。

在临时 HOME 下的真实 dockmoord 上循环执行：
  - 多线程控制连接握手/ping/关闭
  - SSH shell 会话创建、输入命令、输出 marker、退出清理
  - SFTP 连接、上传/下载校验、远端删除与关闭
  - 本地端口转发创建、本机 TCP 目标访问、取消与清理
并在循环期间采样 dockmoord RSS 与 fd，验证无持续增长、无残留 ssh/sftp 进程。
不触碰真实 hosts.db / ~/.ssh/known_hosts / Keychain。
"""
from __future__ import annotations

import os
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


ROUNDS = env_int("DOCKMOOR_FULLSTACK_ROUNDS", 6)
CONTROL_PER_ROUND = env_int("DOCKMOOR_FULLSTACK_CONTROL_PER_ROUND", 8)
SFTP_BYTES = env_int("DOCKMOOR_FULLSTACK_SFTP_BYTES", 100 * 1024)
MAX_FINAL_FD_GROWTH = env_int("DOCKMOOR_FULLSTACK_MAX_FD_GROWTH", 8)
MAX_FINAL_RSS_GROWTH_KB = env_int("DOCKMOOR_FULLSTACK_MAX_RSS_GROWTH_KB", 64 * 1024)
MAX_PEAK_RSS_GROWTH_KB = env_int("DOCKMOOR_FULLSTACK_MAX_PEAK_RSS_GROWTH_KB", 128 * 1024)


def rss_kb(pid: int) -> int:
    res = subprocess.run(["ps", "-o", "rss=", "-p", str(pid)], capture_output=True, text=True, check=False)
    return int(res.stdout.strip() or "0")


def fd_count(pid: int) -> int:
    res = subprocess.run(["/usr/sbin/lsof", "-nP", "-p", str(pid), "-Fn"], capture_output=True, text=True, check=False)
    return sum(1 for line in res.stdout.splitlines() if line.startswith("f"))


def mib(kb: int) -> str:
    return f"{kb / 1024:.1f} MiB"


def matching_processes(needle: str) -> list[str]:
    out = subprocess.check_output(["ps", "-axww", "-o", "pid=,command="], text=True)
    return [line.strip() for line in out.splitlines() if needle in line and "ps -axww" not in line]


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


class ForwardBannerServer:
    """本地 TCP 目标：每次连接发送固定 banner 后关闭，记录连接次数。"""

    def __init__(self, banner: bytes):
        self.banner = banner
        self.listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.listener.bind(("127.0.0.1", 0))
        self.listener.listen(8)
        self.listener.settimeout(0.2)
        self.port = self.listener.getsockname()[1]
        self.stop = threading.Event()
        self.connections = 0
        self.lock = threading.Lock()
        self.thread = threading.Thread(target=self._run, daemon=True)

    def start(self) -> None:
        self.thread.start()

    def _run(self) -> None:
        while not self.stop.is_set():
            try:
                conn, _ = self.listener.accept()
            except socket.timeout:
                continue
            except OSError:
                return
            with self.lock:
                self.connections += 1
            try:
                conn.sendall(self.banner)
            finally:
                conn.close()

    def close(self) -> None:
        self.stop.set()
        try:
            self.listener.close()
        except OSError:
            pass
        self.thread.join(timeout=1.0)


def wait_for(predicate, timeout: float, message: str):
    deadline = time.monotonic() + timeout
    last_exc = None
    while time.monotonic() < deadline:
        try:
            value = predicate()
            if value:
                return value
        except Exception as exc:  # noqa: BLE001
            last_exc = exc
        time.sleep(0.05)
    raise AssertionError(f"{message} (last error: {last_exc})")


def wait_session_running(rpc: tv.RPC, sid: str, timeout: float = 15.0) -> dict:
    def check():
        info = rpc.call("session.get", {"sessionId": sid})
        if info.get("state") == "running":
            return info
        if info.get("state") in ("failed", "exited"):
            raise AssertionError(f"session {sid} ended early: {info}")
        return None

    return wait_for(check, timeout, f"session {sid} did not reach running")


def close_session_quiet(rpc: tv.RPC, sid: str) -> None:
    try:
        rpc.call("session.close", {"sessionId": sid})
    except tv.RPCError:
        pass


def poll_transfer(rpc: tv.RPC, sftp_id: str, transfer_id: str, timeout: float = 15.0) -> dict:
    def check():
        result = rpc.call("sftp.transfers", {"id": sftp_id})
        for item in result.get("transfers", []):
            if item.get("id") == transfer_id:
                if item.get("state") == "completed":
                    return item
                if item.get("state") in ("failed", "cancelled"):
                    raise AssertionError(f"transfer {transfer_id} ended as {item.get('state')}: {item.get('error')}")
        return None

    return wait_for(check, timeout, f"transfer {transfer_id} did not complete")


def control_round_worker(count: int, sock_path: Path, errors: list[str]) -> None:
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
        errors.append(f"control: {type(exc).__name__}: {exc}")


def run_ssh_round(rpc: tv.RPC, sock_path: Path, config_path: str, index: int) -> dict:
    info = rpc.call("session.create", {
        "kind": "ssh", "target": "lab", "configPath": config_path,
        "cols": 100, "rows": 30,
    })
    sid = info["sessionId"]
    wait_session_running(rpc, sid)
    marker = f"FULLSTACK_SSH_OK_{index}"
    stream = tv.Stream(sock_path, sid)
    t0 = time.perf_counter()
    try:
        stream.send_input(f"printf '%s\\n' {marker}; exit\r")
        stream.read_data_until(marker.encode(), 15.0)
        code, errors, _data = stream.read_until_exit(10.0)
        if code != 0 or errors:
            raise AssertionError(f"SSH session exit={code} errors={errors}")
    finally:
        stream.close()
        close_session_quiet(rpc, sid)
    return {"index": index, "marker_ms": (time.perf_counter() - t0) * 1000.0}


def run_sftp_round(rpc: tv.RPC, base: Path, config_path: str, index: int) -> dict:
    opened = rpc.call("sftp.open", {"target": "lab", "configPath": config_path})
    sftp_id = opened["id"]
    if opened.get("state") != "connected":
        raise AssertionError(f"unexpected sftp.open result: {opened}")
    local_dir = base / "local"
    remote_dir = base / "remote"
    local_dir.mkdir(parents=True, exist_ok=True)
    remote_dir.mkdir(parents=True, exist_ok=True)
    unit = f"dockmoor-fullstack-{index}-".encode()
    payload = (unit * (SFTP_BYTES // len(unit) + 1))[:SFTP_BYTES]
    local_up = local_dir / f"up-{index}.bin"
    local_down = local_dir / f"down-{index}.bin"
    remote_up = remote_dir / f"remote-{index}.bin"
    local_up.write_bytes(payload)
    if local_down.exists():
        local_down.unlink()
    t0 = time.perf_counter()
    try:
        up = rpc.call("sftp.upload", {
            "id": sftp_id, "localPath": str(local_up), "remotePath": str(remote_up), "overwrite": True,
        })
        up_done = poll_transfer(rpc, sftp_id, up["id"])
        if up_done.get("bytesTransferred") != len(payload):
            raise AssertionError(f"upload bytes mismatch: {up_done}")
        down = rpc.call("sftp.download", {
            "id": sftp_id, "remotePath": str(remote_up), "localPath": str(local_down), "overwrite": True,
        })
        down_done = poll_transfer(rpc, sftp_id, down["id"])
        if down_done.get("bytesTransferred") != len(payload):
            raise AssertionError(f"download bytes mismatch: {down_done}")
        if local_down.read_bytes() != payload:
            raise AssertionError("downloaded content mismatch")
        rpc.call("sftp.remove", {"id": sftp_id, "path": str(remote_up)})
    finally:
        rpc.call("sftp.close", {"id": sftp_id})
    return {"index": index, "bytes": len(payload), "ms": (time.perf_counter() - t0) * 1000.0}


def free_port() -> int:
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]
    s.close()
    return port


def run_forward_round(rpc: tv.RPC, config_path: str, banner: ForwardBannerServer, index: int) -> dict:
    listen_port = free_port()
    created = rpc.call("forward.create", {
        "kind": "local", "target": "lab", "configPath": config_path,
        "listenHost": "127.0.0.1", "listenPort": listen_port,
        "destHost": "127.0.0.1", "destPort": banner.port,
    })
    fid = created["id"]
    if created.get("state") != "active":
        raise AssertionError(f"unexpected forward.create result: {created}")
    t0 = time.perf_counter()
    try:
        def try_connect():
            with socket.create_connection(("127.0.0.1", listen_port), timeout=2.0) as conn:
                conn.settimeout(3.0)
                data = b""
                while b"\n" not in data:
                    chunk = conn.recv(256)
                    if not chunk:
                        break
                    data += chunk
                return data

        def attempt():
            data = try_connect()
            return data or None

        data = wait_for(attempt, 8.0, "forward did not deliver banner")
        if data != b"DOCKMOOR_FORWARD_OK\n":
            raise AssertionError(f"unexpected forward banner: {data!r}")
        before = banner.connections
        if before < 1:
            raise AssertionError("forward target server saw no connections")
        listed = rpc.call("forward.list", None).get("forwardings", [])
        if not any(item.get("id") == fid for item in listed):
            raise AssertionError(f"forward {fid} missing from forward.list: {listed}")
    finally:
        rpc.call("forward.cancel", {"id": fid})
        wait_for(lambda: rpc.call("forward.list", None).get("forwardings", []) == [], 5.0,
                 "forward still listed after cancel")
    return {"index": index, "ms": (time.perf_counter() - t0) * 1000.0, "connections": banner.connections}


def main() -> None:
    if len(sys.argv) < 4:
        raise SystemExit("usage: fullstack_soak.py <base_dir> <ssh_port> <daemon_pid>")
    base = Path(sys.argv[1])
    ssh_port = int(sys.argv[2])
    daemon_pid = int(sys.argv[3])
    sock_path = base / "Library/Application Support/Dockmoor/run/core.sock"
    config_path = str(base / "ssh" / "config")

    rpc = tv.RPC(sock_path)
    hs = rpc.handshake()
    if hs.get("protocolVersion") != 1:
        raise AssertionError(f"unexpected handshake: {hs}")
    print(f"[fullstack-soak] 握手成功：{hs.get('coreVersion')} (daemon pid {daemon_pid})")

    monitor = Snapshotter(daemon_pid)
    monitor.start()

    def snapshot(label: str) -> tuple[int, int]:
        rss = rss_kb(daemon_pid)
        fds = fd_count(daemon_pid)
        print(f"[fullstack-soak] {label}: RSS {mib(rss)}，fd {fds}")
        return rss, fds

    baseline_rss, baseline_fds = snapshot("基线")
    if baseline_rss <= 0 or baseline_fds <= 0:
        raise AssertionError(f"无法采样基线资源：rss={baseline_rss} fds={baseline_fds}")

    banner = ForwardBannerServer(b"DOCKMOOR_FORWARD_OK\n")
    banner.start()
    ssh_ms: list[float] = []
    sftp_ms: list[float] = []
    fwd_ms: list[float] = []
    try:
        for index in range(1, ROUNDS + 1):
            control_errors: list[str] = []
            threads = [
                threading.Thread(target=control_round_worker, args=(CONTROL_PER_ROUND, sock_path, control_errors), daemon=True)
                for _ in range(4)
            ]
            for thread in threads:
                thread.start()
            for thread in threads:
                thread.join(timeout=20.0)
            if control_errors:
                raise AssertionError("; ".join(control_errors))

            ssh_result = run_ssh_round(rpc, sock_path, config_path, index)
            sftp_result = run_sftp_round(rpc, base, config_path, index)
            fwd_result = run_forward_round(rpc, config_path, banner, index)
            ssh_ms.append(ssh_result["marker_ms"])
            sftp_ms.append(sftp_result["ms"])
            fwd_ms.append(fwd_result["ms"])
            if index == 1 or index == ROUNDS or index % 2 == 0:
                snapshot(f"第 {index}/{ROUNDS} 轮后")
        snapshot("循环结束")
    finally:
        banner.close()

    final_rss, final_fds = snapshot("关闭前")
    peak_rss = monitor.finish()

    # 关闭主 RPC 并等待会话/转发/SFTP 资源清理。
    rpc.call("shutdown", None)
    rpc.close()
    fd_growth = final_fds - baseline_fds
    rss_growth = final_rss - baseline_rss
    peak_growth = peak_rss - baseline_rss
    if fd_growth > MAX_FINAL_FD_GROWTH:
        raise AssertionError(f"fd 增长 {fd_growth} 超过阈值 {MAX_FINAL_FD_GROWTH}")
    if rss_growth > MAX_FINAL_RSS_GROWTH_KB:
        raise AssertionError(f"RSS 增长 {rss_growth} KiB 超过阈值 {MAX_FINAL_RSS_GROWTH_KB} KiB")
    if peak_growth > MAX_PEAK_RSS_GROWTH_KB:
        raise AssertionError(f"RSS 峰值增长 {peak_growth} KiB 超过阈值 {MAX_PEAK_RSS_GROWTH_KB} KiB")

    try:
        wait_for(lambda: not matching_processes(config_path), 5.0, "残留 ssh/sftp 进程未退出")
    except AssertionError as exc:
        raise AssertionError(f"{exc}: {matching_processes(config_path)}") from exc

    print(
        f"[fullstack-soak] 通过：{ROUNDS} 轮（SSH 中位 {statistics.median(ssh_ms):.0f}ms，"
        f"SFTP 中位 {statistics.median(sftp_ms):.0f}ms，转发中位 {statistics.median(fwd_ms):.0f}ms），"
        f"fd 增长 {fd_growth}，最终 RSS 增长 {mib(rss_growth)}，峰值增长 {mib(peak_growth)}，无残留进程"
    )


if __name__ == "__main__":
    main()
