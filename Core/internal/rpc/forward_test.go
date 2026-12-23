package rpc

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"dockmoor/core/internal/forward"
	"dockmoor/core/internal/ssh"
)

func newForwardTestManager(t *testing.T) *forward.Manager {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("forward RPC tests use a POSIX fake ssh script")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-ssh")
	script := `#!/bin/sh
` + rpcKnownProbeBranch + `
trap 'exit 0' TERM
while true; do sleep 1; done
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake ssh: %v", err)
	}
	resolver, err := ssh.NewResolver(bin, filepath.Join(dir, "no-config"))
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	m := forward.NewManager(resolver, nil)
	t.Cleanup(m.Close)
	return m
}

func TestForwardRPCUnavailableAndHandshake(t *testing.T) {
	ts := startTestServer(t)
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()

	requireRPCError(t, client.Call(MethodForwardList, nil, nil), CodeHandshakeRequired)
	if _, err := client.Handshake("forward-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	requireRPCError(t, client.Call(MethodForwardList, nil, nil), CodeInternalError)
	requireRPCError(t, client.Call(MethodForwardCreate, ForwardCreateParams{}, nil), CodeInternalError)
	requireRPCError(t, client.Call(MethodForwardCancel, ForwardCancelParams{ID: "f1"}, nil), CodeInternalError)
}

func TestForwardRPCFlow(t *testing.T) {
	forwards := newForwardTestManager(t)
	ts := startTestServerWith(t, func(srv *Server) {
		srv.forwards = forwards
	})
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Handshake("forward-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}

	var initial ForwardListResult
	if err := client.Call(MethodForwardList, nil, &initial); err != nil {
		t.Fatalf("forward.list empty: %v", err)
	}
	if len(initial.Forwardings) != 0 {
		t.Fatalf("initial forwardings = %+v, want empty", initial.Forwardings)
	}

	// 参数校验与错误映射。
	requireRPCError(t, client.Call(MethodForwardCreate, map[string]any{"listenPort": "bad"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodForwardCreate, ForwardCreateParams{
		Kind: "bogus", Target: "host.example", ListenPort: 1080,
	}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodForwardCreate, ForwardCreateParams{
		Kind: "local", Target: "-oProxyCommand=id", ListenPort: 8080, DestHost: "dest", DestPort: 80,
	}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodForwardCancel, map[string]any{"id": 42}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodForwardCancel, ForwardCancelParams{}, nil), CodeInvalidParams)

	missingConfig := filepath.Join(t.TempDir(), "missing.conf")
	requireRPCError(t, client.Call(MethodForwardCreate, ForwardCreateParams{
		Kind: "local", Target: "host.example", ConfigPath: missingConfig,
		ListenPort: 8080, DestHost: "dest", DestPort: 80,
	}, nil), CodeSSHConfigNotFound)

	var created forward.Info
	err = client.Call(MethodForwardCreate, ForwardCreateParams{
		Kind:       "local",
		Target:     "host.example",
		User:       "alice",
		Port:       2222,
		ListenPort: 18080,
		DestHost:   "dest.internal",
		DestPort:   80,
	}, &created)
	if err != nil {
		t.Fatalf("forward.create local: %v", err)
	}
	if created.ID != "f1" || created.Kind != forward.KindLocal || created.State != forward.StateActive ||
		created.Mode != forward.ModeProcess || created.PID <= 0 || created.ListenHost != "127.0.0.1" ||
		created.Target != "host.example" || created.DestHost != "dest.internal" || created.DestPort != 80 {
		t.Fatalf("created forward = %+v", created)
	}

	// 完全相同的活动转发必须被拒绝（OpenSSH mux 对重复请求会误报成功）。
	requireRPCError(t, client.Call(MethodForwardCreate, ForwardCreateParams{
		Kind:       "local",
		Target:     "host.example",
		User:       "alice",
		Port:       2222,
		ListenPort: 18080,
		DestHost:   "dest.internal",
		DestPort:   80,
	}, nil), CodeForwardDuplicate)

	var dynamic forward.Info
	if err := client.Call(MethodForwardCreate, ForwardCreateParams{
		Kind: "dynamic", Target: "host.example", ListenHost: "127.0.0.1", ListenPort: 11080,
	}, &dynamic); err != nil {
		t.Fatalf("forward.create dynamic: %v", err)
	}
	if dynamic.ID != "f2" || dynamic.Kind != forward.KindDynamic || dynamic.DestHost != "" || dynamic.DestPort != 0 {
		t.Fatalf("dynamic forward = %+v", dynamic)
	}

	var listed ForwardListResult
	if err := client.Call(MethodForwardList, nil, &listed); err != nil {
		t.Fatalf("forward.list: %v", err)
	}
	if len(listed.Forwardings) != 2 || listed.Forwardings[0].ID != "f1" || listed.Forwardings[1].ID != "f2" {
		t.Fatalf("listed forwardings = %+v", listed.Forwardings)
	}

	var ok OKResult
	if err := client.Call(MethodForwardCancel, ForwardCancelParams{ID: "f1"}, &ok); err != nil || !ok.OK {
		t.Fatalf("forward.cancel f1 = (%+v, %v)", ok, err)
	}
	if err := client.Call(MethodForwardList, nil, &listed); err != nil {
		t.Fatalf("forward.list after cancel: %v", err)
	}
	if len(listed.Forwardings) != 1 || listed.Forwardings[0].ID != "f2" {
		t.Fatalf("listed after cancel = %+v", listed.Forwardings)
	}
	requireRPCError(t, client.Call(MethodForwardCancel, ForwardCancelParams{ID: "f1"}, nil), CodeForwardNotFound)

	if err := client.Call(MethodForwardCancel, ForwardCancelParams{ID: "f2"}, &ok); err != nil || !ok.OK {
		t.Fatalf("forward.cancel f2 = (%+v, %v)", ok, err)
	}
	if err := client.Call(MethodForwardList, nil, &listed); err != nil {
		t.Fatalf("forward.list final: %v", err)
	}
	if len(listed.Forwardings) != 0 {
		t.Fatalf("final forwardings = %+v, want empty", listed.Forwardings)
	}

	// 确保 RPC 测试不因进程残留而挂起。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(forwards.List()) == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := forwards.List(); len(got) != 0 {
		t.Fatalf("manager still has forwards: %s", fmt.Sprint(got))
	}
}
