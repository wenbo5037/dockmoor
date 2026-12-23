#!/usr/bin/env python3
"""路线图 H3 VNC 阶段真实验证：临时 HOME 下的 dockmoord + 本机 sshd + 真实本地 VNC 测试服务器。

验证 VNC 固定经 SSH 隧道（127.0.0.1 本地转发）：
  - session.create(kind=vnc) 使用 SSH host 配置建立隧道，内部隧道不出现在 forward.list
  - helper 通过 127.0.0.1 本地转发端口完成 RFB 连接
  - 二进制流 FrameVNCBegin + FrameVNCChunk 首帧与周期脏块、FrameVNCInput 键盘/指针
  - session.close 后流收到 Exit(0)，helper 与 ssh 转发进程均已退出
不触碰真实 hosts.db / ~/.ssh / Keychain。
"""
from __future__ import annotations

import json
import os
import socket
import struct
import subprocess
import sys
import time
from pathlib import Path

FRAME_EXIT = 4
FRAME_ERROR = 5
FRAME_ATTACH = 6
FRAME_VNC_BEGIN = 32
FRAME_VNC_CHUNK = 33
FRAME_VNC_INPUT = 34
STREAM_LIMIT = 16 * 1024 * 1024


MEMORY_REPORT = os.environ.get("DOCKMOOR_VNC_MEMORY_REPORT") == "1"


def process_rss_kib(pid):
    try:
        out = subprocess.check_output(["ps", "-o", "rss=", "-p", str(pid)], text=True).strip()
    except (OSError, subprocess.CalledProcessError):
        return None
    return int(out) if out.isdigit() else None


def report_memory(stage, daemon_pid, helper_pid=None):
    if not MEMORY_REPORT:
        return
    daemon_rss = process_rss_kib(daemon_pid)
    helper_rss = process_rss_kib(helper_pid) if helper_pid is not None else None
    print(
        f"[vnc-memory] stage={stage} "
        f"daemon_rss_kib={daemon_rss if daemon_rss is not None else 'na'} "
        f"helper_rss_kib={helper_rss if helper_rss is not None else 'na'}"
    )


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
            "client": "vnc-validation",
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
        self.buf = bytearray()

    def send_vnc_input(self, payload):
        self.conn.sendall(encode_frame(FRAME_VNC_INPUT, payload))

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

    def read_vnc_update(self, timeout=8.0):
        deadline = time.monotonic() + timeout
        begin = None
        while begin is None:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError("timeout waiting for VNC begin")
            typ, payload = self.read_frame(remaining)
            if typ == FRAME_ERROR:
                raise AssertionError(f"unexpected error frame: {payload!r}")
            if typ == FRAME_EXIT:
                raise AssertionError(f"session exited while waiting VNC frame: {struct.unpack('>i', payload)[0]}")
            if typ == FRAME_VNC_BEGIN:
                begin = payload
        if len(begin) != 52:
            raise AssertionError(f"bad VNC begin length {len(begin)}")
        seq, ts, fw, fh, stride, x, y, w, h, total = struct.unpack(">QQIIIIIIII", begin[:48])
        full = begin[48] != 0
        if begin[49:52] != b"\x00\x00\x00":
            raise AssertionError("VNC begin reserved bytes nonzero")
        if total != w * h * 4 or stride < fw * 4:
            raise AssertionError(f"bad VNC begin geometry stride={stride} {w}x{h} total={total}")
        pixels = bytearray()
        while len(pixels) < total:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError("timeout reading VNC chunks")
            typ, payload = self.read_frame(remaining)
            if typ != FRAME_VNC_CHUNK:
                raise AssertionError(f"unexpected frame type {typ} while reading VNC chunk")
            if len(payload) > 256 * 1024:
                raise AssertionError(f"chunk too large: {len(payload)}")
            pixels.extend(payload)
        if len(pixels) != total:
            raise AssertionError(f"reassembled {len(pixels)} bytes, want {total}")
        return {
            "seq": seq, "ts": ts, "fw": fw, "fh": fh, "stride": stride,
            "x": x, "y": y, "w": w, "h": h, "full": full, "pixels": bytes(pixels),
        }

    def read_until_exit(self, timeout=5.0):
        deadline = time.monotonic() + timeout
        errors = []
        exit_code = None
        while exit_code is None:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError(f"timeout waiting exit; errors={errors}")
            typ, payload = self.read_frame(remaining)
            if typ == FRAME_ERROR:
                errors.append(payload.decode("utf-8", "replace"))
            elif typ == FRAME_EXIT:
                exit_code = struct.unpack(">i", payload)[0]
            elif typ in (FRAME_VNC_BEGIN, FRAME_VNC_CHUNK):
                continue
            else:
                raise RuntimeError(f"unexpected frame type {typ}")
        return exit_code, errors

    def close(self):
        try:
            self.conn.close()
        except OSError:
            pass


def pixel(update, x, y):
    rel_x = x - update["x"]
    rel_y = y - update["y"]
    if rel_x < 0 or rel_y < 0 or rel_x >= update["w"] or rel_y >= update["h"]:
        return b""
    off = (rel_y * update["w"] + rel_x) * 4
    return update["pixels"][off:off + 4]


def wait_session_state(client, session_id, want, timeout=8.0):
    deadline = time.monotonic() + timeout
    last = None
    while time.monotonic() < deadline:
        last = client.call("session.get", {"sessionId": session_id})
        if last.get("state") == want:
            return last
        if last.get("state") in ("failed", "exited") and want != "failed":
            raise AssertionError(f"session ended early: {last}")
        time.sleep(0.05)
    raise AssertionError(f"timeout waiting session {want}: {last}")


def ps_lines():
    out = subprocess.check_output(["ps", "-axww", "-o", "pid=,command="], text=True)
    return [line.strip() for line in out.splitlines() if line.strip()]


def is_vnc_tunnel_line(line, vnc_port):
    return ("ssh" in line and " -L " in line and "127.0.0.1:" in line
            and f":127.0.0.1:{vnc_port}" in line and "-- lab" in line)


def wait_for_condition(predicate, timeout, message):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return
        time.sleep(0.05)
    raise AssertionError(message)


def main():
    base = Path(sys.argv[1])
    vnc_port = int(sys.argv[2])
    daemon_pid = int(sys.argv[3])
    events_path = base / "vnc_events.log"
    sock_path = base / "Library/Application Support/Dockmoor/run/core.sock"

    rpc = RPC(sock_path)
    rpc.handshake()
    report_memory("baseline", daemon_pid)
    initial_forwards = rpc.call("forward.list", None).get("forwardings", [])
    assert initial_forwards == [], f"unexpected initial forwards: {initial_forwards}"

    # 同步参数校验应返回 RPC 错误。
    rpc_errors = 0
    for params in (
        {"kind": "vnc"},  # 缺少 SSH target
        {"kind": "vnc", "target": "-oProxyCommand=x"},
        {"kind": "vnc", "target": "lab", "remoteHost": "bad host"},
        {"kind": "vnc", "target": "lab", "remotePort": 70000},
        {"kind": "vnc", "target": "lab", "width": 99999, "height": 1080},
    ):
        try:
            rpc.call("session.create", params)
        except RPCError:
            rpc_errors += 1
        else:
            raise AssertionError(f"invalid VNC create params accepted: {params}")
    assert rpc_errors == 5, f"invalid VNC create errors = {rpc_errors}/5"

    info = rpc.call("session.create", {
        "kind": "vnc",
        "target": "lab",
        "remoteHost": "127.0.0.1",
        "remotePort": vnc_port,
        "width": 320,
        "height": 200,
    })
    sid = info["sessionId"]
    assert info["kind"] == "vnc" and info["state"] == "connecting" and info["width"] == 320 and info["height"] == 200, info

    running = wait_session_state(rpc, sid, "running", 12.0)
    assert running["pid"] > 0 and running["width"] == 320 and running["height"] == 200, running

    # 内部隧道不应暴露给 forward.list；应能看到 ssh -L 127.0.0.1:<local>:127.0.0.1:<vnc_port>。
    assert rpc.call("forward.list", None).get("forwardings", []) == [], "internal VNC tunnel leaked into forward.list"
    tunnel_seen = any(is_vnc_tunnel_line(line, vnc_port) for line in ps_lines())
    assert tunnel_seen, "did not find active ssh -L VNC tunnel process"

    stream = Stream(sock_path, sid)
    try:
        first = stream.read_vnc_update(10.0)
        report_memory("first_frame", daemon_pid, running["pid"])
        assert first["seq"] > 0 and first["full"] and first["fw"] == 320 and first["fh"] == 200, first
        assert first["w"] == 320 and first["h"] == 200 and len(first["pixels"]) == 320 * 200 * 4
        base_px = pixel(first, 40, 50)
        assert base_px[0] == 64 and base_px[1] == 50 and base_px[2] == 40, f"pixel(40,50)={base_px!r}"

        # 键鼠输入：key 'a' down/up + pointer (50,40) left button mask 1。
        stream.send_vnc_input(bytes([1, 1, 0, 0, 0, 0, 0, 97]))
        stream.send_vnc_input(bytes([2, 1, 0, 0, 0, 50, 0, 40]))
        stream.send_vnc_input(bytes([1, 0, 0, 0, 0, 0, 0, 97]))

        def events_ready():
            try:
                data = events_path.read_text()
            except OSError:
                return False
            return "key down 97" in data and "pointer 1 50 40" in data and "key up 97" in data

        wait_for_condition(events_ready, 4.0, "VNC test server did not record keyboard/pointer input")
        events = events_path.read_text()
        assert "key down 97" in events and "pointer 1 50 40" in events and "key up 97" in events, events

        toggled = False
        for _ in range(10):
            update = stream.read_vnc_update(5.0)
            assert update["seq"] > first["seq"] and len(update["pixels"]) == update["w"] * update["h"] * 4, update
            if update["x"] <= 80 < update["x"] + update["w"] and update["y"] <= 60 < update["y"] + update["h"]:
                p = pixel(update, 80, 60)
                assert (p[0] == 0 and p[1] == 0 and p[2] == 255) or (p[0] == 0 and p[1] == 255 and p[2] == 0), p
                toggled = True
                break
        assert toggled, "did not observe toggled (80,60) dirty rect"
        report_memory("dirty_frame", daemon_pid, running["pid"])

        # 关闭会话：流收到 Exit(0)，内部隧道与 helper 清理，且 forward.list 仍为空。
        rpc.call("session.close", {"sessionId": sid})
        code, errors = stream.read_until_exit(5.0)
        assert code == 0 and errors == [], f"close exit={code} errors={errors}"
    finally:
        stream.close()

    def session_gone():
        try:
            rpc.call("session.get", {"sessionId": sid})
            return False
        except RPCError:
            return True

    wait_for_condition(session_gone, 4.0, "VNC session still present after close")
    helper_pid = running["pid"]

    def helper_gone():
        try:
            os.kill(helper_pid, 0)
            return False
        except ProcessLookupError:
            return True
        except PermissionError:
            return False

    wait_for_condition(helper_gone, 4.0, f"VNC helper pid {helper_pid} still alive after close")
    wait_for_condition(lambda: rpc.call("forward.list", None).get("forwardings", []) == [], 3.0,
                       "internal tunnel appeared after close")

    def tunnel_gone():
        return not any(is_vnc_tunnel_line(line, vnc_port) for line in ps_lines())

    wait_for_condition(tunnel_gone, 4.0, "ssh -L VNC tunnel process still alive after close")
    report_memory("after_close", daemon_pid)

    rpc.call("shutdown", None)
    rpc.close()
    print("[vnc-validation] 通过：SSH 隧道强制、VNC 首帧/脏块、键鼠输入、关闭与清理均正常")


if __name__ == "__main__":
    main()