//go:build !windows

package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dockmoor/core/internal/ssh"
	"dockmoor/core/internal/vnc"
)

var _ vnc.HostKeyAwareTunnelOpener = (*sessionVNCV1AwareOpener)(nil)

type sessionVNCV1AwareOpener struct {
	prompted chan ssh.HostKeyPrompt
}

func (o *sessionVNCV1AwareOpener) Open(context.Context, ssh.ResolveRequest, string, int) (vnc.Tunnel, error) {
	return nil, errors.New("legacy Open must not be called")
}

func (o *sessionVNCV1AwareOpener) OpenWithSecretAndPrompter(ctx context.Context, _ ssh.ResolveRequest, _ string, _ int, _ string, prompter ssh.HostKeyPrompter) (vnc.Tunnel, error) {
	if prompter == nil {
		return nil, errors.New("missing host key prompter")
	}
	prompt := ssh.HostKeyPrompt{
		Target:      "host.example",
		Host:        "host.example",
		KeyType:     "ED25519",
		Fingerprint: "SHA256:vnc-session-test",
		Prompt:      "confirm?",
	}
	o.prompted <- prompt
	accept, err := prompter.ConfirmHostKey(ctx, prompt)
	if err != nil {
		return nil, err
	}
	if !accept {
		return nil, errors.New("ssh: host key was not accepted: synthetic vnc tunnel")
	}
	return nil, errors.New("unexpected acceptance")
}

func TestCreateVNCWithSecretsRoutesHostKeyPromptToSession(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "helper")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatalf("write helper: %v", err)
	}
	opener := &sessionVNCV1AwareOpener{prompted: make(chan ssh.HostKeyPrompt, 1)}
	mgr := NewManagerWithSSH("/bin/sh", nil)
	defer mgr.CloseAll()
	mgr.SetVNCHelper(helper)
	mgr.SetVNCTunnelOpener(opener)

	info, err := mgr.CreateVNCWithSecrets(ssh.ResolveRequest{Target: "host.example"}, "127.0.0.1", 5900, "", "", 320, 200)
	if err != nil {
		t.Fatalf("CreateVNCWithSecrets: %v", err)
	}
	sess, ok := mgr.Get(info.ID)
	if !ok {
		t.Fatalf("session %s not found", info.ID)
	}
	select {
	case <-opener.prompted:
	case <-time.After(5 * time.Second):
		t.Fatalf("timeout waiting for VNC tunnel host key prompt; info=%+v pending=%+v", sess.Info(), mgr.PendingHostKeys())
	}

	var pending PendingHostKey
	deadline := time.Now().Add(5 * time.Second)
	for {
		for _, item := range mgr.PendingHostKeys() {
			if item.SessionID == info.ID {
				pending = item
			}
		}
		if pending.RequestID != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for session-scoped pending host key; pending=%+v", mgr.PendingHostKeys())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pending.Operation != "vnc" || pending.JobID != "" || pending.Fingerprint != "SHA256:vnc-session-test" {
		t.Fatalf("pending = %+v", pending)
	}
	if err := mgr.DecideHostKey(pending.RequestID, false); err != nil {
		t.Fatalf("DecideHostKey(false): %v", err)
	}
	failed := waitInfoState(t, sess, StateFailed, 5*time.Second)
	if !strings.Contains(failed.Error, "host key was not accepted") {
		t.Fatalf("failed error = %q, want host key rejected", failed.Error)
	}
	waitPendingEmpty(t, mgr, 2*time.Second)
}
