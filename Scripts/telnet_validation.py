#!/usr/bin/env python3
"""路线图 G1 Telnet 阶段真实验证：临时 HOME 下的 dockmoord + 本地 Telnet 模拟服务端。

覆盖：Telnet 默认关闭、显式 confirmInsecure 启用、禁用后阻止新会话、
参数校验、TCP 连接与异步 connecting→running、IAC 选项协商（ECHO/SGA/NAWS/TTYPE
与未知选项拒绝）、字面 0xFF 转义、脏数据剥离、resize→NAWS、关闭/Exit(0)、
连接失败（Error+Exit(-1)+failed）。不触碰真实数据目录/Keychain。
"""
from __future__ import annotations

import json
import socket
import struct
import sys
import threading
import time
from pathlib import Path

FRAME_DATA = 1
FRAME_INPUT = 2
FRAME_RESIZE = 3
FRAME_EXIT = 4
FRAME_ERROR = 5
FRAME_ATTACH = 6
STREAM_LIMIT = 16 * 1024 * 1024

IAC = 255
WILL, WONT, DO, DONT, SB, SE = 251, 252, 253, 254, 250, 240
ECHO, SGA, TTYPE, NAWS = 1, 3, 24, 31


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
            "client": "telnet-validation",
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

    def read_data_until(self, contains, timeout=5.0):
        deadline = time.monotonic() + timeout
        data = bytearray()
        while contains not in data:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError(f"timeout waiting data containing {contains!r}; got {bytes(data)!r}")
            typ, payload = self.read_frame(remaining)
            if typ == FRAME_DATA:
                data.extend(payload)
            elif typ == FRAME_ERROR:
                raise AssertionError(f"unexpected error frame: {payload!r}")
            elif typ == FRAME_EXIT:
                raise AssertionError(f"session exited before data: {struct.unpack('>i', payload)[0]}")
            else:
                raise RuntimeError(f"unexpected frame type {typ}")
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


class FakeTelnetServer:
    """本地 TCP Telnet 模拟服务端：记录客户端发来的协商/输入字节，支持主动发送数据。"""

    def __init__(self):
        self.listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.listener.bind(("127.0.0.1", 0))
        self.listener.listen(4)
        self.listener.settimeout(0.1)
        self.port = self.listener.getsockname()[1]
        self.mu = threading.Lock()
        self.conn = None
        self.buf = bytearray()
        self.stop = threading.Event()
        self.connected = threading.Event()
        self.closed = threading.Event()
        self.accept_count = 0
        self.thread = threading.Thread(target=self._accept_loop, daemon=True)
        self.thread.start()

    def _accept_loop(self):
        while not self.stop.is_set():
            try:
                conn, _ = self.listener.accept()
            except socket.timeout:
                continue
            except OSError:
                return
            with self.mu:
                self.conn = conn
                self.accept_count += 1
            self.connected.set()
            threading.Thread(target=self._read_loop, args=(conn,), daemon=True).start()

    def _read_loop(self, conn):
        conn.settimeout(0.1)
        while not self.stop.is_set():
            try:
                chunk = conn.recv(4096)
            except socket.timeout:
                continue
            except OSError:
                break
            if not chunk:
                break
            with self.mu:
                self.buf.extend(chunk)
        self.closed.set()

    def wait_connected(self, timeout=3.0):
        if not self.connected.wait(timeout):
            raise TimeoutError("timeout waiting telnet client connection")

    def send(self, data):
        with self.mu:
            conn = self.conn
        if conn is None:
            raise RuntimeError("no telnet client connected")
        conn.sendall(data)

    def snapshot(self):
        with self.mu:
            return bytes(self.buf)

    def wait_contains(self, want, timeout=3.0):
        deadline = time.monotonic() + timeout
        while True:
            got = self.snapshot()
            if want in got:
                return got
            if time.monotonic() > deadline:
                raise AssertionError(f"timeout waiting server bytes {want!r}; got {got!r}")
            time.sleep(0.01)

    def wait_closed(self, timeout=3.0):
        if not self.closed.wait(timeout):
            raise TimeoutError("timeout waiting client disconnect")

    def close(self):
        self.stop.set()
        try:
            self.listener.close()
        except OSError:
            pass
        with self.mu:
            conn = self.conn
        if conn is not None:
            try:
                conn.close()
            except OSError:
                pass


def expect_rpc_error(fn, code, contains=None):
    try:
        fn()
    except RPCError as exc:
        if exc.code != code:
            raise AssertionError(f"RPC error code = {exc.code} ({exc.message}), want {code}") from exc
        if contains is not None and contains not in exc.message:
            raise AssertionError(f"RPC error message = {exc.message!r}, want contains {contains!r}")
        return
    raise AssertionError(f"expected RPC error {code}, got success")


def free_port():
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]
    s.close()
    return port


def wait_state(rpc, session_id, want, timeout=3.0):
    deadline = time.monotonic() + timeout
    last = None
    while time.monotonic() < deadline:
        last = rpc.call("session.get", {"sessionId": session_id})
        if last["state"] == want:
            return last
        time.sleep(0.01)
    raise AssertionError(f"timeout waiting session {session_id} state {want}; last={last}")


def main():
    if len(sys.argv) < 3:
        raise SystemExit("usage: telnet_validation.py <base_dir> <daemon_pid>")
    base = Path(sys.argv[1])
    sock_path = base / "Library/Application Support/Dockmoor/run/core.sock"
    rpc = RPC(sock_path)
    hs = rpc.handshake()
    assert hs["protocolVersion"] == 1
    print(f"[telnet] 握手成功：{hs['coreVersion']} ({hs['platform']}, pid {hs['pid']})")

    server = FakeTelnetServer()
    try:
        # 1. 默认关闭，创建会话被拒绝且不发起 TCP 连接。
        status = rpc.call("telnet.status")
        assert status == {"enabled": False}, status
        expect_rpc_error(
            lambda: rpc.call("session.create", {"kind": "telnet", "target": "127.0.0.1", "port": server.port}),
            -32090, "disabled")
        time.sleep(0.15)
        assert server.accept_count == 0, "disabled Telnet must not dial remote host"
        print("[telnet] 默认关闭：telnet.status=false，session.create 返回 -32090 且未发起 TCP 连接")

        # 2. 启用必须显式 confirmInsecure=true。
        expect_rpc_error(lambda: rpc.call("telnet.setEnabled", {}), -32602)
        expect_rpc_error(lambda: rpc.call("telnet.setEnabled", {"enabled": True}), -32602)
        expect_rpc_error(lambda: rpc.call("telnet.setEnabled", {"enabled": True, "confirmInsecure": False}), -32602)
        status = rpc.call("telnet.setEnabled", {"enabled": True, "confirmInsecure": True})
        assert status == {"enabled": True}, status
        assert rpc.call("telnet.status") == {"enabled": True}
        print("[telnet] 显式启用：缺少 confirmInsecure 被拒绝，确认后 enabled=true")

        # 3. 参数校验（不建立连接）。
        for params in (
            {"kind": "telnet", "target": ""},
            {"kind": "telnet", "target": "bad host"},
            {"kind": "telnet", "target": "127.0.0.1", "port": 70000},
            {"kind": "telnet", "target": "127.0.0.1", "port": -1},
            {"kind": "telnet", "target": "127.0.0.1", "cols": 1001},
            {"kind": "telnet", "target": "127.0.0.1", "rows": 1001},
        ):
            expect_rpc_error(lambda p=params: rpc.call("session.create", p), -32602)
        assert server.accept_count == 0, "invalid params must not dial"
        print("[telnet] 参数校验：空/非法目标、非法端口与尺寸均返回 -32602")

        # 4. 创建真实 TCP 会话：connecting → running，走终端流二进制帧。
        info = rpc.call("session.create", {
            "kind": "telnet", "target": " 127.0.0.1 ", "port": server.port, "cols": 100, "rows": 30,
        })
        assert info["kind"] == "telnet" and info["state"] == "connecting" and info["cols"] == 100 and info["rows"] == 30, info
        server.wait_connected()
        running = wait_state(rpc, info["sessionId"], "running")
        assert running["pid"] == 0 and running["kind"] == "telnet", running
        print(f"[telnet] 会话 {info['sessionId']}：connecting → running，PID 0")

        stream = Stream(sock_path, info["sessionId"])
        banner = bytes([
            IAC, WILL, ECHO,
            IAC, WILL, SGA,
            IAC, WILL, 99,
            IAC, DO, NAWS,
            IAC, DO, TTYPE,
            IAC, DO, 99,
            IAC, SB, TTYPE, 1, IAC, SE,
        ]) + b"RDY" + bytes([IAC, IAC]) + b"!\r\n"
        server.send(banner)
        data = stream.read_data_until(b"RDY\xff!\r\n")
        assert b"RDY\xff!\r\n" in data, data
        print("[telnet] 输出帧：IAC 协商已剥离，字面 0xFF 还原成功")

        server.wait_contains(bytes([IAC, DO, ECHO, IAC, DO, SGA, IAC, DONT, 99]))
        server.wait_contains(bytes([IAC, WILL, NAWS, IAC, SB, NAWS, 0, 100, 0, 30, IAC, SE]))
        server.wait_contains(bytes([IAC, WILL, TTYPE]))
        server.wait_contains(bytes([IAC, WONT, 99]))
        server.wait_contains(bytes([IAC, SB, TTYPE, 0]) + b"xterm-256color" + bytes([IAC, SE]))
        print("[telnet] 选项协商：ECHO/SGA/NAWS/TTYPE 接受，未知选项 99 拒绝")

        stream.send_input(b"abc\r\xff")
        server.wait_contains(b"abc\r\xff\xff")
        server.send(b"ECHO:OK\r\n")
        data = stream.read_data_until(b"ECHO:OK\r\n")
        assert b"ECHO:OK\r\n" in data
        print("[telnet] 输入帧：普通输入到达服务端，字面 0xFF 转义为 IAC IAC，回显数据返回")

        rpc.call("session.resize", {"sessionId": info["sessionId"], "cols": 120, "rows": 40})
        server.wait_contains(bytes([IAC, SB, NAWS, 0, 120, 0, 40, IAC, SE]))
        print("[telnet] resize：NAWS 子协商 120x40 已发送")

        # 5. 关闭显式开关：只阻止新会话，不中断已建立会话。
        status = rpc.call("telnet.setEnabled", {"enabled": False})
        assert status == {"enabled": False}
        assert rpc.call("telnet.status") == {"enabled": False}
        expect_rpc_error(
            lambda: rpc.call("session.create", {"kind": "telnet", "target": "127.0.0.1", "port": server.port}),
            -32090, "disabled")
        assert wait_state(rpc, info["sessionId"], "running")["state"] == "running"
        print("[telnet] 关闭开关：新会话返回 -32090，已建立会话保持 running")

        # 6. 正常关闭：Exit(0)，服务端观察到断开，会话被移除。
        rpc.call("session.close", {"sessionId": info["sessionId"]})
        exit_code, errors, _ = stream.read_until_exit(3.0)
        assert exit_code == 0 and not errors, (exit_code, errors)
        server.wait_closed(3.0)
        expect_rpc_error(lambda: rpc.call("session.get", {"sessionId": info["sessionId"]}), -32004)
        stream.close()
        print("[telnet] 正常关闭：Exit(0)、服务端断开、会话已移除")

        # 7. 连接被拒绝：异步转 failed，流收到 Error + Exit(-1)。
        rpc.call("telnet.setEnabled", {"enabled": True, "confirmInsecure": True})
        bad_port = free_port()
        info2 = rpc.call("session.create", {"kind": "telnet", "target": "127.0.0.1", "port": bad_port})
        assert info2["state"] == "connecting", info2
        stream2 = Stream(sock_path, info2["sessionId"])
        exit_code, errors, _ = stream2.read_until_exit(4.0)
        assert exit_code == -1, exit_code
        assert any("telnet: connect" in e for e in errors), errors
        failed = wait_state(rpc, info2["sessionId"], "failed", 3.0)
        assert "telnet: connect" in failed.get("error", ""), failed
        rpc.call("session.close", {"sessionId": info2["sessionId"]})
        stream2.close()
        print("[telnet] 连接拒绝：failed + Error/Exit(-1)，错误包含 telnet: connect")

        rpc.call("telnet.setEnabled", {"enabled": False})
    finally:
        server.close()

    # 确认握手前不能访问 telnet 方法（新连接）。
    pre = RPC(sock_path)
    expect_rpc_error(lambda: pre.call("telnet.status"), -32002, "handshake")
    pre.close()

    rpc.call("shutdown")
    rpc.close()
    print("[telnet] 全部验证通过")


if __name__ == "__main__":
    main()
