#!/usr/bin/env python3
"""E3 串口阶段验证与内存报告：用伪终端（pty）模拟串口设备，通过真实 dockmoord RPC 测试。

覆盖：无设备/不存在设备不崩溃、二进制帧输入输出、正常关闭、模拟拔出断开
（Error 帧 + Exit(-1) + failed 状态）、清理后重新打开、20 个并发串口会话与
2 MiB 连续输出的内核 RSS 采样。不触碰真实数据目录。
"""
from __future__ import annotations

import json
import os
import pty
import select
import socket
import struct
import sys
import threading
import time
import tty
from pathlib import Path

FRAME_DATA = 1
FRAME_INPUT = 2
FRAME_EXIT = 4
FRAME_ERROR = 5
FRAME_ATTACH = 6
STREAM_LIMIT = 16 * 1024 * 1024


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
        if resp.get("error") is not None:
            err = resp["error"]
            raise RPCError(err.get("code"), err.get("message", ""))
        return resp.get("result")

    def handshake(self):
        return self.call("handshake", {
            "protocolVersion": 1,
            "client": "serial-validation",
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
        self.conn.settimeout(10)
        self.buf = bytearray()

    def send_input(self, data):
        if isinstance(data, str):
            data = data.encode()
        self.conn.sendall(encode_frame(FRAME_INPUT, data))

    def _read_exact(self, n, timeout):
        deadline = time.monotonic() + timeout
        while len(self.buf) < n:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError("timeout reading stream frame")
            self.conn.settimeout(remaining)
            chunk = self.conn.recv(max(4096, n - len(self.buf)))
            if not chunk:
                raise EOFError("stream closed")
            self.buf.extend(chunk)
        out = bytes(self.buf[:n])
        del self.buf[:n]
        return out

    def read_frame(self, timeout=5.0):
        header = self._read_exact(8, timeout)
        if header[0] != 0:
            raise RuntimeError(f"bad frame magic {header[0]}")
        typ = header[1]
        (length,) = struct.unpack(">I", header[4:8])
        if length > STREAM_LIMIT:
            raise RuntimeError(f"frame too large: {length}")
        payload = self._read_exact(length, timeout) if length else b""
        return typ, payload

    def read_until(self, want_type, timeout=5.0, contains=None):
        deadline = time.monotonic() + timeout
        data = bytearray()
        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError(f"timeout waiting for frame type {want_type}")
            typ, payload = self.read_frame(remaining)
            if typ == FRAME_ERROR and want_type != FRAME_ERROR:
                raise AssertionError(f"unexpected error frame: {payload!r}")
            if typ == want_type:
                data.extend(payload)
                if contains is None or contains in data:
                    return bytes(data)

    def read_until_exit(self, timeout=5.0):
        deadline = time.monotonic() + timeout
        errors = []
        exit_code = None
        data = bytearray()
        while exit_code is None:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError(f"timeout waiting exit; errors={errors}")
            typ, payload = self.read_frame(remaining)
            if typ == FRAME_DATA:
                data.extend(payload)
            elif typ == FRAME_ERROR:
                errors.append(payload.decode("utf-8", "replace"))
            elif typ == FRAME_EXIT:
                exit_code = struct.unpack(">i", payload)[0]
            else:
                raise RuntimeError(f"unexpected frame type {typ}")
        return exit_code, errors, bytes(data)

    def close(self):
        try:
            self.conn.close()
        except OSError:
            pass


class FakeSerial:
    """伪终端模拟串口设备：daemon 打开 slave，测试通过 master 收发与模拟拔出。"""

    def __init__(self):
        self.master, self.slave = pty.openpty()
        tty.setraw(self.slave)
        tty.setraw(self.master)
        self.name = os.ttyname(self.slave)
        os.set_blocking(self.master, False)

    def write_master(self, data, timeout=3.0):
        view = memoryview(data)
        deadline = time.monotonic() + timeout
        while view:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError("timeout writing master")
            _, writable, _ = select.select([], [self.master], [], remaining)
            if not writable:
                raise TimeoutError("master not writable")
            n = os.write(self.master, view)
            view = view[n:]

    def read_master(self, expected, timeout=3.0):
        data = bytearray()
        deadline = time.monotonic() + timeout
        while expected not in data:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError(f"timeout reading master; got {bytes(data)!r}")
            readable, _, _ = select.select([self.master], [], [], remaining)
            if not readable:
                continue
            try:
                chunk = os.read(self.master, 4096)
            except BlockingIOError:
                continue
            except OSError as exc:
                raise AssertionError(f"master read failed: {exc}") from exc
            if not chunk:
                raise EOFError("master EOF")
            data.extend(chunk)
        return bytes(data)

    def unplug(self):
        for fd in (self.master, self.slave):
            try:
                os.close(fd)
            except OSError:
                pass
        self.master = -1
        self.slave = -1


def rss_kb(pid):
    out = os.popen(f"ps -o rss= -p {pid}").read().strip()
    return int(out) if out else 0


def expect_rpc_error(rpc, method, params, code):
    try:
        rpc.call(method, params)
    except RPCError as exc:
        assert exc.code == code, f"{method} error {exc.code} != {code}: {exc.message}"
        return exc.message
    raise AssertionError(f"{method} should fail with RPC {code}")


def create_serial(rpc, port, **overrides):
    params = {"kind": "serial", "serialPort": port, "cols": 100, "rows": 30}
    params.update(overrides)
    return rpc.call("session.create", params)


def close_session(rpc, sid):
    return rpc.call("session.close", {"sessionId": sid})


def main():
    base = Path(sys.argv[1])
    daemon_pid = int(sys.argv[2])
    sock = base / "Library" / "Application Support" / "Dockmoor" / "run" / "core.sock"
    rpc = RPC(sock)
    rpc.handshake()
    results = {}

    baseline_rss = rss_kb(daemon_pid)
    results["baseline_rss_kb"] = baseline_rss
    print(f"[serial] 内核基线 RSS={baseline_rss/1024:.1f}MiB")

    # 1. 无设备/不存在设备：serial.list 返回数组（可为空），打开不存在路径返回 -32070，内核不崩溃。
    listed = rpc.call("serial.list")
    assert isinstance(listed.get("ports"), list), listed
    results["discovered_ports_count"] = len(listed["ports"])
    missing_msg = expect_rpc_error(
        rpc, "session.create", {"kind": "serial", "serialPort": "/dev/dockmoor-no-such-port-xyz"}, -32070
    )
    assert "failed to open serial port" in missing_msg
    pong = rpc.call("ping")
    assert pong.get("pong") is True
    results["missing_port"] = {"code": -32070, "daemon_alive": True, "message": missing_msg}
    print(f"OK 无设备/不存在设备：serial.list={len(listed['ports'])} 项，打开返回 -32070，内核存活")

    # 2. 基础串口会话：二进制帧输入输出 + 正常关闭。
    dev = FakeSerial()
    info = create_serial(rpc, dev.name)
    sid = info["sessionId"]
    assert info["kind"] == "serial" and info["state"] == "running" and info["pid"] == 0
    assert info["cols"] == 100 and info["rows"] == 30
    stream = Stream(sock, sid)
    stream.send_input(b"AT+DOCKMOOR\r")
    dev.read_master(b"AT+DOCKMOOR\r")
    dev.write_master(b"BOOT OK\r\n")
    got = stream.read_until(FRAME_DATA, timeout=3.0, contains=b"BOOT OK")
    assert b"BOOT OK" in got
    results["roundtrip"] = {"input": "AT+DOCKMOOR\\r", "output": got.decode("utf-8", "replace")}
    close_session(rpc, sid)
    exit_code, errors, _ = stream.read_until_exit()
    assert exit_code == 0 and not errors, (exit_code, errors)
    stream.close()
    dev.unplug()
    expect_rpc_error(rpc, "session.get", {"sessionId": sid}, -32004)
    print("OK 基础串口会话：Input/Data 二进制帧双向收发，session.close 后 Exit(0)")

    # 3. 模拟拔出：先收到 Error 帧，再收到 Exit(-1)，session.get 为 failed；随后用新设备重新打开。
    dev = FakeSerial()
    info1 = create_serial(rpc, dev.name, baudRate=115200)
    sid1 = info1["sessionId"]
    stream1 = Stream(sock, sid1)
    stream1.send_input(b"PING\r")
    dev.read_master(b"PING\r")
    stream1.send_input(b"PENDING")
    dev.read_master(b"PENDING")
    print(f"[serial] 模拟拔出 {dev.name} …")
    dev.unplug()
    exit_code, errors, _ = stream1.read_until_exit(timeout=5.0)
    assert exit_code == -1, exit_code
    assert errors, "拔出后未收到 Error 帧"
    assert dev.name in errors[0] and "disconnected" in errors[0], errors
    stream1.close()
    failed = rpc.call("session.get", {"sessionId": sid1})
    assert failed["state"] == "failed" and failed.get("error"), failed
    close_session(rpc, sid1)
    expect_rpc_error(rpc, "session.get", {"sessionId": sid1}, -32004)
    results["disconnect"] = {
        "exit_code": exit_code,
        "error_frame": errors[0],
        "state": failed["state"],
        "cleaned": True,
    }
    print(f"OK 模拟拔出：Error 帧 + Exit(-1)，状态 failed，清理后会话不存在")

    # 新设备重开（等价于 UI 的“重新打开”动作：旧会话已清理，重新 session.create 并 attach）。
    dev2 = FakeSerial()
    info2 = create_serial(rpc, dev2.name)
    sid2 = info2["sessionId"]
    assert sid2 != sid1 and info2["state"] == "running"
    stream2 = Stream(sock, sid2)
    stream2.send_input(b"REOPEN\r")
    dev2.read_master(b"REOPEN\r")
    dev2.write_master(b"REOPENED\r\n")
    assert b"REOPENED" in stream2.read_until(FRAME_DATA, timeout=3.0, contains=b"REOPENED")
    results["reopen"] = {"old_session": sid1, "new_session": sid2, "ok": True}
    close_session(rpc, sid2)
    exit_code, errors, _ = stream2.read_until_exit()
    assert exit_code == 0 and not errors
    stream2.close()
    dev2.unplug()
    print(f"OK 重新打开：{sid1} → {sid2}，输入/输出恢复正常")

    # 4. 并发 20 个串口会话 + 2 MiB 连续输出内存采样。
    devices = []
    streams = []
    sessions = []
    for i in range(20):
        d = FakeSerial()
        inf = create_serial(rpc, d.name)
        st = Stream(sock, inf["sessionId"])
        payload = f"DEV{i:02d}".encode()
        st.send_input(payload)
        d.read_master(payload)
        d.write_master(f"OUT{i:02d}\r\n".encode())
        st.read_until(FRAME_DATA, timeout=3.0, contains=f"OUT{i:02d}".encode())
        devices.append(d)
        streams.append(st)
        sessions.append(inf["sessionId"])
    rss_20 = rss_kb(daemon_pid)
    results["sessions_20"] = {"count": len(sessions), "rss_kb": rss_20}
    print(f"OK 20 个并发串口会话：内核 RSS={rss_20/1024:.1f}MiB（基线 {baseline_rss/1024:.1f}MiB）")

    # 2 MiB 连续输出（在第一个会话上），边写边读，采样期间峰值 RSS。
    big_mb = 2
    total_bytes = big_mb * 1024 * 1024
    chunk = b"0123456789ABCDEF" * 256  # 4 KiB
    target_stream = streams[0]
    target_dev = devices[0]
    writer_err = []

    def writer():
        sent = 0
        try:
            while sent < total_bytes:
                piece = chunk if total_bytes - sent >= len(chunk) else chunk[: total_bytes - sent]
                target_dev.write_master(piece, timeout=10.0)
                sent += len(piece)
        except Exception as exc:  # noqa: BLE001
            writer_err.append(exc)

    peak_rss = rss_kb(daemon_pid)
    stop_sampler = threading.Event()

    def sampler():
        nonlocal peak_rss
        while not stop_sampler.is_set():
            current = rss_kb(daemon_pid)
            if current > peak_rss:
                peak_rss = current
            time.sleep(0.02)

    sample_thread = threading.Thread(target=sampler, daemon=True)
    sample_thread.start()
    write_thread = threading.Thread(target=writer)
    write_thread.start()
    received = 0
    deadline = time.monotonic() + 20.0
    while received < total_bytes:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise TimeoutError(f"timeout receiving 2 MiB; got {received}")
        typ, payload = target_stream.read_frame(remaining)
        if typ == FRAME_DATA:
            received += len(payload)
        elif typ == FRAME_ERROR:
            raise AssertionError(f"unexpected error during bulk output: {payload!r}")
        elif typ == FRAME_EXIT:
            raise AssertionError("stream exited during bulk output")
    write_thread.join(timeout=10.0)
    stop_sampler.set()
    sample_thread.join(timeout=2.0)
    assert not writer_err, writer_err
    rss_after_bulk = rss_kb(daemon_pid)
    if rss_after_bulk > peak_rss:
        peak_rss = rss_after_bulk
    results["bulk_output"] = {
        "bytes": total_bytes,
        "peak_rss_kb": peak_rss,
        "after_rss_kb": rss_after_bulk,
    }
    print(f"OK {big_mb} MiB 串口连续输出：峰值 RSS={peak_rss/1024:.1f}MiB，结束后 {rss_after_bulk/1024:.1f}MiB")
    assert peak_rss - baseline_rss < 128 * 1024, "serial RSS growth exceeds 128 MiB"
    assert peak_rss < 256 * 1024, "daemon RSS exceeds 256 MiB"

    # 关闭全部 20 个会话并退出会话流，确认内核内存回落且无残留会话。
    for sid, st in zip(sessions, streams):
        close_session(rpc, sid)
        code, errs, _ = st.read_until_exit()
        assert code == 0 and not errs, (sid, code, errs)
        st.close()
    for d in devices:
        d.unplug()
    time.sleep(0.3)
    rss_after_close = rss_kb(daemon_pid)
    results["after_close_rss_kb"] = rss_after_close
    results["after_close_growth_kb"] = rss_after_close - baseline_rss
    print(f"OK 关闭 20 个串口会话：内核 RSS={rss_after_close/1024:.1f}MiB（相对基线 +{(rss_after_close-baseline_rss)/1024:.1f}MiB）")

    results["rss_mib"] = {
        "baseline": round(baseline_rss / 1024.0, 1),
        "sessions_20": round(rss_20 / 1024.0, 1),
        "peak_with_bulk": round(peak_rss / 1024.0, 1),
        "after_close": round(rss_after_close / 1024.0, 1),
    }

    # 清理后不再有该实例的会话：尝试再关闭旧 session 应为 not found。
    expect_rpc_error(rpc, "session.get", {"sessionId": sessions[0]}, -32004)

    # 关闭内核，退出码由调用方 shell wait 检查。
    rpc.call("shutdown")
    rpc.close()
    time.sleep(0.3)

    print("\n=== 串口阶段验证与内存报告摘要 ===")
    print(json.dumps(results, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
