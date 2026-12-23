package rpc

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"dockmoor/core/internal/platform"
	"dockmoor/core/internal/ssh"
)

func sshTestBinary(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("ssh -G RPC tests are skipped on Windows")
	}
	path, err := platform.System().SSHPath()
	if err != nil {
		t.Skipf("system ssh unavailable: %v", err)
	}
	return path
}

func startSSHTestServer(t *testing.T) (*testServer, string) {
	t.Helper()
	sshPath := sshTestBinary(t)
	dir := t.TempDir()
	defaultConfig := filepath.Join(dir, "config")
	content := strings.Join([]string{
		"Host web",
		"  HostName web.example.com",
		"  User deploy",
		"  Port 2222",
		"  ProxyJump bastion.example.com",
		"",
		"Host cmd",
		"  HostName cmd.example.com",
		"  ProxyCommand ssh -W %h:%p gateway.example.com",
		"",
		"Host *",
		"  User fallback",
		"  Port 2022",
	}, "\n") + "\n"
	if err := os.WriteFile(defaultConfig, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	resolver, err := ssh.NewResolver(sshPath, defaultConfig)
	if err != nil {
		t.Fatalf("ssh.NewResolver: %v", err)
	}
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sshResolver = resolver
	})
	return ts, defaultConfig
}

func TestSSHConfigRPCFlow(t *testing.T) {
	ts, defaultConfig := startSSHTestServer(t)

	// 握手前拒绝。
	rawClient, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = rawClient.Close() })
	requireRPCError(t, rawClient.Call(MethodSSHConfigPath, nil, nil), CodeHandshakeRequired)
	requireRPCError(t, rawClient.Call(MethodSSHResolve, SSHResolveParams{Target: "web"}, nil), CodeHandshakeRequired)

	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if _, err := client.Handshake("ssh-rpc-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}

	// 默认 config 路径检查（只读）。
	var pathInfo SSHConfigPathResult
	if err := client.Call(MethodSSHConfigPath, nil, &pathInfo); err != nil {
		t.Fatalf("ssh.configPath default: %v", err)
	}
	if pathInfo.Path != defaultConfig || !pathInfo.Exists {
		t.Fatalf("ssh.configPath default = %+v, want path=%q exists=true", pathInfo, defaultConfig)
	}

	// 显式不存在路径：Exists=false，不算错误。
	missing := filepath.Join(t.TempDir(), "missing.conf")
	var missingInfo SSHConfigPathResult
	if err := client.Call(MethodSSHConfigPath, SSHConfigPathParams{ConfigPath: missing}, &missingInfo); err != nil {
		t.Fatalf("ssh.configPath missing: %v", err)
	}
	if missingInfo.Path != missing || missingInfo.Exists {
		t.Fatalf("ssh.configPath missing = %+v", missingInfo)
	}
	requireRPCError(t, client.Call(MethodSSHConfigPath, SSHConfigPathParams{ConfigPath: "relative/config"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSSHConfigPath, map[string]any{"configPath": 42}, nil), CodeInvalidParams)

	// 解析生效配置：ProxyJump。
	var resolved SSHResolveResult
	if err := client.Call(MethodSSHResolve, SSHResolveParams{Target: "web"}, &resolved); err != nil {
		t.Fatalf("ssh.resolve web: %v", err)
	}
	want := SSHResolveResult{
		Target:    "web",
		Hostname:  "web.example.com",
		User:      "deploy",
		Port:      2222,
		ProxyJump: "bastion.example.com",
	}
	if resolved != want {
		t.Fatalf("ssh.resolve web = %+v, want %+v", resolved, want)
	}

	// 解析生效配置：ProxyCommand 与通配默认值。
	resolved = SSHResolveResult{}
	if err := client.Call(MethodSSHResolve, SSHResolveParams{Target: "cmd"}, &resolved); err != nil {
		t.Fatalf("ssh.resolve cmd: %v", err)
	}
	if resolved.Hostname != "cmd.example.com" || resolved.User != "fallback" || resolved.Port != 2022 ||
		resolved.ProxyJump != "" || resolved.ProxyCommand != "ssh -W %h:%p gateway.example.com" {
		t.Fatalf("ssh.resolve cmd = %+v", resolved)
	}

	// CLI user / port 覆盖配置。
	resolved = SSHResolveResult{}
	if err := client.Call(MethodSSHResolve, SSHResolveParams{Target: "web", User: "alice", Port: 2200}, &resolved); err != nil {
		t.Fatalf("ssh.resolve override: %v", err)
	}
	if resolved.User != "alice" || resolved.Port != 2200 || resolved.Hostname != "web.example.com" || resolved.ProxyJump != "bastion.example.com" {
		t.Fatalf("ssh.resolve override = %+v", resolved)
	}

	// 错误码映射。
	requireRPCError(t, client.Call(MethodSSHResolve, SSHResolveParams{Target: "web", ConfigPath: missing}, nil), CodeSSHConfigNotFound)
	requireRPCError(t, client.Call(MethodSSHResolve, SSHResolveParams{Target: "-oProxyCommand=id"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSSHResolve, SSHResolveParams{Target: "web", User: "bad user"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSSHResolve, SSHResolveParams{Target: "web", Port: 70000}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSSHResolve, SSHResolveParams{Target: "web", ConfigPath: "relative.conf"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSSHResolve, map[string]any{"target": "web", "port": "not-a-number"}, nil), CodeInvalidParams)
}

func TestSSHRPCRequiresResolver(t *testing.T) {
	ts := startTestServer(t)
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if _, err := client.Handshake("ssh-rpc-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	requireRPCError(t, client.Call(MethodSSHConfigPath, nil, nil), CodeInternalError)
	requireRPCError(t, client.Call(MethodSSHResolve, SSHResolveParams{Target: "web"}, nil), CodeInternalError)
}

func TestSSHResolveFailureIsRedacted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake ssh test is skipped on Windows")
	}
	dir := t.TempDir()
	fakeSSH := filepath.Join(dir, "fake-ssh")
	if err := os.WriteFile(fakeSSH, []byte("#!/bin/sh\necho \"password=hunter2\" >&2\nexit 255\n"), 0o700); err != nil {
		t.Fatalf("WriteFile(fake ssh): %v", err)
	}
	configPath := filepath.Join(dir, "config")
	if err := os.WriteFile(configPath, []byte("Host *\n  User fallback\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	resolver, err := ssh.NewResolver(fakeSSH, configPath)
	if err != nil {
		t.Fatalf("ssh.NewResolver: %v", err)
	}
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sshResolver = resolver
	})
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if _, err := client.Handshake("ssh-rpc-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}

	err = client.Call(MethodSSHResolve, SSHResolveParams{Target: "web"}, nil)
	rpcErr, ok := err.(*RPCError)
	if !ok {
		t.Fatalf("ssh.resolve error = %v (%T), want *RPCError", err, err)
	}
	if rpcErr.Code != CodeSSHResolveFailed {
		t.Fatalf("ssh.resolve error code = %d, want %d (%s)", rpcErr.Code, CodeSSHResolveFailed, rpcErr.Message)
	}
	if strings.Contains(rpcErr.Message, "hunter2") || !strings.Contains(rpcErr.Message, "[REDACTED]") {
		t.Fatalf("ssh.resolve error message not redacted: %q", rpcErr.Message)
	}
}
