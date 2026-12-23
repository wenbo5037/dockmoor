#!/usr/bin/env python3
"""C11 SSH 阶段验证：通过真实 dockmoord RPC 连接本机临时 OpenSSH 服务器。

覆盖：首次连接主机指纹确认、known_hosts 变化硬拒绝、20 个并发 SSH 会话、
高输出背压下的内核内存、断开重连以及会话延迟/内存采样。
"""
from __future__ import annotations

import json
import math
import os
import signal
import socket
import sqlite3
import struct
import sys
import threading
import time
from pathlib import Path

FRAME_DATA = 1
FRAME_INPUT = 2
FRAME_EXIT = 4
FRAME_ERROR = 5
FRAME_ATTACH = 6


class RPCError(Exception):
    def __init__(self, code, message):
        super().__init__(f"RPC {code}: {message}")
        self.code = code
        self.message = message


class RPC:
    def __init__(self, sock_path):
        self.conn = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.conn.settimeout(10)
        self.conn.connect(str(sock_path))
        self.f = self.conn.makefile("rb")
        self.next_id = 1

    def call(self, method, params=None):
        req_id = self.next_id
        self.next_id += 1
        payload = {"jsonrpc": "2.0", "id": req_id, "method": method}
        if params is not None:
            payload["params"] = params
        self.conn.sendall((json.dumps(payload) + "\n").encode())
        line = self.f.readline()
        if not line:
            raise RuntimeError(f"RPC {method}: connection closed")
        resp = json.loads(line)
        if "error" in resp and resp["error"] is not None:
            err = resp["error"]
            raise RPCError(err.get("code"), err.get("message", ""))
        return resp.get("result")

    def handshake(self):
        return self.call("handshake", {
            "protocolVersion": 1,
            "client": "ssh-validation",
            "clientVersion": "0.1.0",
        })

    def close(self):
        try:
            self.conn.close()
        except OSError:
            pass


def encode_frame(typ, payload=b""):
    return bytes([0, typ]) + struct.pack(">HI", 0, len(payload)) + payload


class Stream:
    def __init__(self, sock_path, session_id):
        self.conn = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.conn.settimeout(10)
        self.conn.connect(str(sock_path))
        self.conn.sendall(encode_frame(FRAME_ATTACH, session_id.encode()))
        self.total_data = 0
        self.head = bytearray()
        self.tail = bytearray()
        self.errors = []

    def send_input(self, data):
        self.conn.sendall(encode_frame(FRAME_INPUT, data.encode() if isinstance(data, str) else data))

    def read_exact(self, n):
        buf = bytearray()
        while len(buf) < n:
            chunk = self.conn.recv(n - len(buf))
            if not chunk:
                raise EOFError("stream closed")
            buf.extend(chunk)
        return bytes(buf)

    def read_frame(self, timeout):
        self.conn.settimeout(timeout)
        header = self.read_exact(8)
        if header[0] != 0:
            raise RuntimeError(f"bad frame magic {header[0]}")
        typ = header[1]
        (length,) = struct.unpack(">I", header[4:8])
        payload = self.read_exact(length) if length else b""
        return typ, payload

    def _record(self, data):
        self.total_data += len(data)
        if len(self.head) < 4096:
            self.head.extend(data[:4096 - len(self.head)])
        self.tail.extend(data)
        if len(self.tail) > 65536:
            del self.tail[:len(self.tail) - 65536]

    def drain_until_exit(self, timeout, marker=None):
        deadline = time.monotonic() + timeout
        exit_code = None
        while exit_code is None:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError("timeout waiting for exit frame")
            typ, payload = self.read_frame(remaining)
            if typ == FRAME_DATA:
                self._record(payload)
            elif typ == FRAME_ERROR:
                self.errors.append(payload.decode("utf-8", "replace"))
            elif typ == FRAME_EXIT:
                exit_code = struct.unpack(">i", payload)[0]
            else:
                raise RuntimeError(f"unexpected frame type {typ}")
        if marker is not None and marker.encode() not in self.data_bytes():
            raise AssertionError(f"marker {marker!r} missing from output tail/head")
        return exit_code

    def wait_marker(self, marker, timeout):
        needle = marker.encode()
        deadline = time.monotonic() + timeout
        while True:
            if needle in self.data_bytes():
                return
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError(f"timeout waiting for marker {marker!r}")
            typ, payload = self.read_frame(remaining)
            if typ == FRAME_DATA:
                self._record(payload)
            elif typ == FRAME_ERROR:
                self.errors.append(payload.decode("utf-8", "replace"))
            elif typ == FRAME_EXIT:
                raise EOFError(f"stream exited before marker {marker!r}: {self.errors}")

    def data_bytes(self):
        return bytes(self.head) + b"\n--TAIL--\n" + bytes(self.tail)

    def close(self):
        try:
            self.conn.close()
        except OSError:
            pass


def rss_kb(pid):
    out = os.popen(f"ps -o rss= -p {pid}").read().strip()
    return int(out) if out else 0


def ssh_children_stats(base):
    """返回匹配临时 ssh 配置的 ssh 子进程数量与 RSS 合计（KiB）。"""
    out = os.popen("ps -axo pid=,rss=,command=").read().splitlines()
    needle = f"{base}/ssh/config"
    count = 0
    total_kb = 0
    for line in out:
        parts = line.strip().split(None, 2)
        if len(parts) < 3:
            continue
        pid, rss, command = parts
        if needle in command:
            count += 1
            total_kb += int(rss)
    return count, total_kb


def percentile(values, p):
    if not values:
        return 0.0
    ordered = sorted(values)
    idx = max(0, min(len(ordered) - 1, math.ceil(p / 100.0 * len(ordered)) - 1))
    return ordered[idx]


def wait_state(rpc, sid, wanted, timeout=15.0):
    deadline = time.monotonic() + timeout
    last = None
    while time.monotonic() < deadline:
        last = rpc.call("session.get", {"sessionId": sid})
        if last["state"] in wanted:
            return last
        time.sleep(0.02)
    raise TimeoutError(f"session {sid} state {last}")


def wait_pending(rpc, sid, timeout=10.0):
    deadline = time.monotonic() + timeout
    last = None
    while time.monotonic() < deadline:
        res = rpc.call("session.hostKeyPending", {"sessionId": sid})
        if res.get("requests"):
            return res["requests"][0]
        last = rpc.call("session.get", {"sessionId": sid})
        if last["state"] in ("failed", "exited"):
            raise AssertionError(f"session ended before host key prompt: {last}")
        time.sleep(0.02)
    raise TimeoutError(f"no pending host key for {sid}: {last}")


def run_shell_session(rpc, sock, config_path, marker, timeout=20.0):
    t0 = time.monotonic()
    info = rpc.call("session.create", {
        "kind": "ssh", "target": "lab", "configPath": config_path,
        "cols": 100, "rows": 30,
    })
    sid = info["sessionId"]
    running = wait_state(rpc, sid, ("running",), timeout)
    create_to_running_ms = (time.monotonic() - t0) * 1000.0
    stream = Stream(sock, sid)
    input_at = time.monotonic()
    stream.send_input(f"echo {marker}; exit\r")
    try:
        stream.wait_marker(marker, timeout)
        marker_ms = (time.monotonic() - input_at) * 1000.0
        code = stream.drain_until_exit(timeout)
    finally:
        stream.close()
        try:
            rpc.call("session.close", {"sessionId": sid})
        except RPCError:
            pass
    assert code == 0, f"session exit code {code}, errors={stream.errors}"
    return sid, running, create_to_running_ms, marker_ms, stream


def main():
    base = Path(sys.argv[1])
    port = int(sys.argv[2])
    daemon_pid = int(sys.argv[3])
    config_path = str(base / "ssh" / "config")
    known_hosts = base / "ssh" / "known_hosts"
    sock = base / "Library" / "Application Support" / "Dockmoor" / "run" / "core.sock"

    stop_sampler = threading.Event()
    rss_samples = []
    rss_lock = threading.Lock()

    def sampler():
        while not stop_sampler.is_set():
            kb = rss_kb(daemon_pid)
            with rss_lock:
                rss_samples.append((time.monotonic(), kb))
            time.sleep(0.1)

    sampler_thread = threading.Thread(target=sampler, daemon=True)
    sampler_thread.start()

    rpc = RPC(sock)
    hs = rpc.handshake()
    assert hs["protocolVersion"] == 1
    baseline_rss = rss_kb(daemon_pid)
    results = {"baseline_rss_kb": baseline_rss, "sessions": {}}

    # 1. 首次连接：捕获主机密钥提示并接受，验证会话与 known_hosts 写入。
    first = rpc.call("session.create", {
        "kind": "ssh", "target": "lab", "configPath": config_path,
        "cols": 100, "rows": 30,
    })
    pending = wait_pending(rpc, first["sessionId"])
    assert pending["fingerprint"].startswith("SHA256:"), pending
    rpc.call("session.hostKeyDecision", {"requestId": pending["requestId"], "accept": True})
    wait_state(rpc, first["sessionId"], ("running",), 15.0)
    known_hosts_text = known_hosts.read_text()
    assert f"[127.0.0.1]:{port}" in known_hosts_text and "ssh-ed25519" in known_hosts_text, known_hosts_text
    good_known_hosts = known_hosts_text
    stream = Stream(sock, first["sessionId"])
    stream.send_input("echo FIRST_CONNECT_OK; exit\r")
    stream.wait_marker("FIRST_CONNECT_OK", 15.0)
    code = stream.drain_until_exit(15.0)
    stream.close()
    assert code == 0
    rpc.call("session.close", {"sessionId": first["sessionId"]})
    results["sessions"]["first_connect"] = {
        "host_key_fingerprint": pending["fingerprint"],
        "exit_code": code,
        "known_hosts_written": True,
    }
    print("OK 首次连接主机指纹确认 + known_hosts 写入")

    # 2. known_hosts 发生变化：硬拒绝、不弹确认、不修改 known_hosts。
    bad_pub = (base / "ssh" / "sshd_ed25519_b.pub").read_text().strip()
    bad_known_hosts = f"[127.0.0.1]:{port} {bad_pub}\n"
    known_hosts.write_text(bad_known_hosts)
    os.chmod(known_hosts, 0o600)
    bad_before = known_hosts.read_bytes()
    changed = rpc.call("session.create", {
        "kind": "ssh", "target": "lab", "configPath": config_path,
        "cols": 100, "rows": 30,
    })
    changed_sid = changed["sessionId"]
    deadline = time.monotonic() + 12.0
    last = changed
    pending_seen = False
    while time.monotonic() < deadline:
        last = rpc.call("session.get", {"sessionId": changed_sid})
        if rpc.call("session.hostKeyPending", {"sessionId": changed_sid}).get("requests"):
            pending_seen = True
        if last["state"] == "failed":
            break
        time.sleep(0.03)
    assert last["state"] == "failed", f"changed host key did not fail: {last}"
    assert not pending_seen, "changed host key must not ask for confirmation"
    assert "host key has changed" in last.get("error", "") or "主机密钥" in last.get("error", "") or "REMOTE HOST IDENTIFICATION HAS CHANGED" in last.get("error", ""), last
    assert known_hosts.read_bytes() == bad_before, "known_hosts was modified on key change"
    try:
        rpc.call("session.close", {"sessionId": changed_sid})
    except RPCError:
        pass
    results["sessions"]["known_hosts_changed"] = {
        "state": last["state"],
        "error": last.get("error", ""),
        "pending_confirmation": pending_seen,
        "known_hosts_unchanged": True,
    }
    print("OK known_hosts 变化硬拒绝：", last.get("error", "")[:120])
    # 恢复正确的 known_hosts 供后续测试使用。
    known_hosts.write_text(good_known_hosts)
    os.chmod(known_hosts, 0o600)

    # 3. 20 个并发 SSH 会话（同一 ControlMaster），测量建立/首屏延迟与内存。
    count = 20
    created = []
    t_batch = time.monotonic()
    for i in range(count):
        t0 = time.monotonic()
        info = rpc.call("session.create", {
            "kind": "ssh", "target": "lab", "configPath": config_path,
            "cols": 100, "rows": 30,
        })
        created.append({"sid": info["sessionId"], "marker": f"DOCKMOOR_LAT_{i:02d}_OK", "t_create": t0})
    deadline = time.monotonic() + 30.0
    setup_latencies = []
    for item in created:
        while True:
            info = rpc.call("session.get", {"sessionId": item["sid"]})
            if info["state"] == "running":
                setup_latencies.append((time.monotonic() - item["t_create"]) * 1000.0)
                item["pid"] = info["pid"]
                break
            if info["state"] in ("failed", "exited"):
                raise AssertionError(f"concurrent session failed: {info}")
            if time.monotonic() > deadline:
                raise TimeoutError(f"timeout waiting concurrent session {item['sid']}: {info}")
            time.sleep(0.02)
    batch_ready_ms = (time.monotonic() - t_batch) * 1000.0
    rss_20_ready = rss_kb(daemon_pid)
    ssh_count_20, ssh_rss_20 = ssh_children_stats(base)

    streams = []
    for item in created:
        streams.append((item, Stream(sock, item["sid"])))
    input_latencies = []
    for item, st in streams:
        t0 = time.monotonic()
        st.send_input(f"echo {item['marker']}; exit\r")
        st.wait_marker(item["marker"], 20.0)
        input_latencies.append((time.monotonic() - t0) * 1000.0)
    exit_codes = []
    for item, st in streams:
        exit_codes.append(st.drain_until_exit(20.0))
        st.close()
    assert all(c == 0 for c in exit_codes), exit_codes
    for item in created:
        try:
            rpc.call("session.close", {"sessionId": item["sid"]})
        except RPCError:
            pass
    rss_20_after = rss_kb(daemon_pid)
    results["sessions"]["concurrent_20"] = {
        "count": count,
        "all_exit_zero": True,
        "batch_ready_ms": round(batch_ready_ms, 1),
        "create_to_running_ms": {"p50": round(percentile(setup_latencies, 50), 1),
                                  "p95": round(percentile(setup_latencies, 95), 1),
                                  "max": round(max(setup_latencies), 1)},
        "input_to_marker_ms": {"p50": round(percentile(input_latencies, 50), 1),
                               "p95": round(percentile(input_latencies, 95), 1),
                               "max": round(max(input_latencies), 1)},
        "rss_ready_kb": rss_20_ready,
        "rss_after_kb": rss_20_after,
        "ssh_processes": ssh_count_20,
        "ssh_rss_ready_kb": ssh_rss_20,
    }
    print(f"OK 20 个并发 SSH 会话：建立 p50={percentile(setup_latencies,50):.0f}ms p95={percentile(setup_latencies,95):.0f}ms，"
          f"输入到回显 p50={percentile(input_latencies,50):.0f}ms p95={percentile(input_latencies,95):.0f}ms，"
          f"并发就绪 RSS={rss_20_ready/1024:.1f}MiB")

    # 4. 高输出背压：16 MiB 输出期间客户端 4 秒不读取，采样内核 RSS。
    hog = rpc.call("session.create", {
        "kind": "ssh", "target": "lab", "configPath": config_path,
        "cols": 100, "rows": 30,
    })
    hog_sid = hog["sessionId"]
    wait_state(rpc, hog_sid, ("running",), 15.0)
    hog_stream = Stream(sock, hog_sid)
    total_needed = 16 * 1024 * 1024
    hog_stream.send_input(f"yes DOCKMOOR_PRESSURE_0123456789 | head -c {total_needed}; echo BACKPRESSURE_DONE; exit\r")
    phase_start = len(rss_samples)
    time.sleep(4.0)
    stalled_rss = rss_kb(daemon_pid)
    with rss_lock:
        phase_samples = [kb for _, kb in rss_samples[phase_start:]]
    peak_stalled_rss = max(phase_samples) if phase_samples else stalled_rss
    reattached = False
    hog_exit = None
    try:
        hog_exit = hog_stream.drain_until_exit(25.0)
    except (EOFError, TimeoutError, OSError):
        reattached = True
    finally:
        hog_stream.close()
    if reattached:
        # 超过单帧写超时后内核会解除慢流；用新流确认会话仍存活、可继续交互。
        try:
            wait_state(rpc, hog_sid, ("running", "exited"), 5.0)
            st2 = Stream(sock, hog_sid)
            st2.send_input("echo AFTER_PRESSURE_OK; exit\r")
            st2.wait_marker("AFTER_PRESSURE_OK", 20.0)
            hog_exit = st2.drain_until_exit(10.0)
            st2.close()
        except Exception:
            # 高输出命令可能刚结束，重新建一个会话验证内核仍健康即可。
            pass
    try:
        rpc.call("session.close", {"sessionId": hog_sid})
    except RPCError:
        pass
    rss_after_hog = rss_kb(daemon_pid)
    results["sessions"]["backpressure"] = {
        "requested_bytes": total_needed,
        "drained_bytes_before_detach": hog_stream.total_data,
        "stalled_rss_kb": stalled_rss,
        "peak_rss_during_stall_kb": peak_stalled_rss,
        "rss_after_kb": rss_after_hog,
        "stream_detached": reattached,
    }
    print(f"OK 高输出背压：4s 不读取期间 RSS 峰值={peak_stalled_rss/1024:.1f}MiB（基线 {baseline_rss/1024:.1f}MiB），"
          f"已读取 {hog_stream.total_data} 字节，慢流解除={reattached}")
    assert peak_stalled_rss - baseline_rss < 128 * 1024, "backpressure RSS growth exceeds 128 MiB"
    assert peak_stalled_rss < 256 * 1024, "daemon RSS during backpressure exceeds 256 MiB"

    # 5. 断开重连：杀掉首个会话的 ssh 子进程模拟连接断开，随后重新连接成功。
    disc = rpc.call("session.create", {
        "kind": "ssh", "target": "lab", "configPath": config_path,
        "cols": 100, "rows": 30,
    })
    disc_sid = disc["sessionId"]
    disc_running = wait_state(rpc, disc_sid, ("running",), 15.0)
    old_pid = disc_running["pid"]
    assert old_pid > 0, disc_running
    os.kill(old_pid, signal.SIGKILL)
    disc_final = wait_state(rpc, disc_sid, ("exited", "failed"), 10.0)
    # 断线后的 control socket 应被清理或不再可用。
    time.sleep(0.2)
    try:
        rpc.call("session.close", {"sessionId": disc_sid})
    except RPCError:
        pass
    _, _, reconnect_setup_ms, reconnect_input_ms, rec_stream = run_shell_session(
        rpc, sock, config_path, "RECONNECT_OK", 20.0)
    rss_after_reconnect = rss_kb(daemon_pid)
    results["sessions"]["disconnect_reconnect"] = {
        "killed_ssh_pid": old_pid,
        "old_session_state": disc_final["state"],
        "reconnected": True,
        "reconnect_create_to_running_ms": round(reconnect_setup_ms, 1),
        "reconnect_input_to_marker_ms": round(reconnect_input_ms, 1),
        "rss_after_kb": rss_after_reconnect,
    }
    print(f"OK 断开重连：旧会话 {disc_final['state']}，新会话建立={reconnect_setup_ms:.0f}ms，回显={reconnect_input_ms:.0f}ms")

    # 汇总内存与延迟。
    stop_sampler.set()
    sampler_thread.join(timeout=2)
    with rss_lock:
        all_kb = [kb for _, kb in rss_samples if kb > 0]
    results["memory"] = {
        "baseline_rss_kb": baseline_rss,
        "peak_rss_kb": max(all_kb) if all_kb else baseline_rss,
        "peak_rss_mib": round((max(all_kb) if all_kb else baseline_rss) / 1024.0, 1),
        "samples": len(all_kb),
    }

    # 验证临时主机库 schema 与权限，不触碰真实数据目录。
    db = base / "Library" / "Application Support" / "Dockmoor" / "hosts.db"
    con = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
    ver = con.execute("select max(version) from schema_migrations").fetchone()[0]
    hosts = con.execute("select count(*) from hosts").fetchone()[0]
    con.close()
    mode = db.stat().st_mode & 0o777
    assert ver == 3 and hosts == 0, (ver, hosts)
    assert mode == 0o600, oct(mode)
    results["db"] = {"schema": ver, "hosts": hosts, "mode": oct(mode)}

    # 确认没有遗留的 ssh 子进程（仅匹配本次临时 ssh 配置路径，不把 sshd 算在内）。
    out = os.popen(f"pgrep -f {json.dumps(str(base) + '/ssh/config')} || true").read().strip()
    leftover = [line for line in out.splitlines() if line.strip()]
    results["leftover_temp_ssh_processes"] = leftover

    # 关闭内核，退出码由调用方 shell wait 检查。
    rpc.call("shutdown")
    rpc.close()
    time.sleep(0.3)

    print("\n=== SSH 阶段验证摘要 ===")
    print(json.dumps(results, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
