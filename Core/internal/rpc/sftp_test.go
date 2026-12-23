package rpc

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	pkgsftp "github.com/pkg/sftp"

	"dockmoor/core/internal/sftp"
	"dockmoor/core/internal/ssh"
	"dockmoor/core/internal/storage"
)

func TestRPCSFTPHelperProcess(t *testing.T) {
	if os.Getenv("DOCKMOOR_RPC_SFTP_HELPER") != "1" {
		return
	}
	root := os.Getenv("DOCKMOOR_RPC_SFTP_ROOT")
	rwc := &rpcSFTPStdio{reader: os.Stdin, writer: os.Stdout}
	server, err := pkgsftp.NewServer(rwc, pkgsftp.WithServerWorkingDirectory(root))
	if err != nil {
		fmt.Fprintln(os.Stderr, "sftp helper:", err)
		os.Exit(1)
	}
	if err := server.Serve(); err != nil && !errors.Is(err, io.EOF) {
		fmt.Fprintln(os.Stderr, "sftp helper serve:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

type rpcSFTPStdio struct {
	reader io.Reader
	writer io.Writer
}

func (s *rpcSFTPStdio) Read(p []byte) (int, error)  { return s.reader.Read(p) }
func (s *rpcSFTPStdio) Write(p []byte) (int, error) { return s.writer.Write(p) }
func (s *rpcSFTPStdio) Close() error                { return nil }

type rpcSFTPEnv struct {
	manager *sftp.Manager
	root    string
	base    string
}

func newRPCSFTPTestManager(t *testing.T) *rpcSFTPEnv {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("sftp RPC tests use a POSIX fake ssh script")
	}
	base := t.TempDir()
	root := filepath.Join(base, "root")
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o700); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "readme.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatalf("write readme: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("abc"), 0o600); err != nil {
		t.Fatalf("write note: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	bin := filepath.Join(base, "fake-ssh")
	script := fmt.Sprintf(`#!/bin/sh
`+rpcKnownProbeBranch+`
if [ -f %s ]; then
  echo 'Host key verification failed.' >&2
  exit 255
fi
DOCKMOOR_RPC_SFTP_HELPER=1 DOCKMOOR_RPC_SFTP_ROOT=%s exec %s -test.run='^TestRPCSFTPHelperProcess$'
`, "'"+filepath.Join(base, "fail_open")+"'", "'"+root+"'", "'"+exe+"'")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake ssh: %v", err)
	}
	resolver, err := ssh.NewResolver(bin, filepath.Join(base, "no-config"))
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	m := sftp.NewManager(resolver, nil)
	t.Cleanup(m.Close)
	return &rpcSFTPEnv{manager: m, root: root, base: base}
}

func TestSFTPRPCUnavailableAndHandshake(t *testing.T) {
	ts := startTestServer(t)
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()

	requireRPCError(t, client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "host.example"}, nil), CodeHandshakeRequired)
	if _, err := client.Handshake("sftp-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	requireRPCError(t, client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "host.example"}, nil), CodeInternalError)
	requireRPCError(t, client.Call(MethodSFTPList, SFTPListParams{ID: "sftp-1"}, nil), CodeInternalError)
	requireRPCError(t, client.Call(MethodSFTPClose, SFTPCloseParams{ID: "sftp-1"}, nil), CodeInternalError)
}

func TestSFTPRPCFlowAndErrors(t *testing.T) {
	env := newRPCSFTPTestManager(t)
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sftp = env.manager
	})
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Handshake("sftp-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}

	requireRPCError(t, client.Call(MethodSFTPOpen, map[string]any{"port": "bad"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPOpen, SFTPOpenParams{}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPOpen, SFTPOpenParams{
		Target:     "host.example",
		ConfigPath: filepath.Join(env.base, "missing.conf"),
	}, nil), CodeSSHConfigNotFound)
	requireRPCError(t, client.Call(MethodSFTPList, map[string]any{"id": 42}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPList, SFTPListParams{}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPList, SFTPListParams{ID: "sftp-404"}, nil), CodeSFTPNotFound)
	requireRPCError(t, client.Call(MethodSFTPClose, map[string]any{"id": 42}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPClose, SFTPCloseParams{}, nil), CodeInvalidParams)

	var opened SFTPOpenResult
	if err := client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "host.example", User: "alice", Port: 2222}, &opened); err != nil {
		t.Fatalf("sftp.open: %v", err)
	}
	if opened.ID != "sftp-1" || opened.Target != "host.example" || opened.State != sftp.StateConnected ||
		opened.Mode != sftp.ModeProcess || opened.PID <= 0 || opened.Home == "" {
		t.Fatalf("sftp.open result = %+v", opened)
	}

	var listing SFTPListResult
	if err := client.Call(MethodSFTPList, SFTPListParams{ID: opened.ID}, &listing); err != nil {
		t.Fatalf("sftp.list home: %v", err)
	}
	if listing.Path == "" || listing.Parent == "" || len(listing.Entries) != 2 {
		t.Fatalf("home listing = %+v", listing)
	}
	if listing.Entries[0].Name != "docs" || !listing.Entries[0].IsDir || listing.Entries[1].Name != "note.txt" || listing.Entries[1].Size != 3 {
		t.Fatalf("home entries = %+v", listing.Entries)
	}

	var sub SFTPListResult
	if err := client.Call(MethodSFTPList, SFTPListParams{ID: opened.ID, Path: listing.Entries[0].Path}, &sub); err != nil {
		t.Fatalf("sftp.list docs: %v", err)
	}
	if sub.Path != listing.Entries[0].Path || len(sub.Entries) != 1 || sub.Entries[0].Name != "readme.txt" {
		t.Fatalf("sub listing = %+v", sub)
	}

	requireRPCError(t, client.Call(MethodSFTPList, SFTPListParams{ID: opened.ID, Path: "relative"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPList, SFTPListParams{ID: opened.ID, Path: "/dockmoor-not-here"}, nil), CodeSFTPFailed)

	var ok OKResult
	if err := client.Call(MethodSFTPClose, SFTPCloseParams{ID: opened.ID}, &ok); err != nil || !ok.OK {
		t.Fatalf("sftp.close = (%+v, %v)", ok, err)
	}
	if _, exists := env.manager.Get(opened.ID); exists {
		t.Fatal("session still exists after sftp.close")
	}
	requireRPCError(t, client.Call(MethodSFTPClose, SFTPCloseParams{ID: opened.ID}, nil), CodeSFTPNotFound)
	requireRPCError(t, client.Call(MethodSFTPList, SFTPListParams{ID: opened.ID}, nil), CodeSFTPNotFound)

	// 打开失败：假 ssh 返回主机密钥校验错误，RPC 必须映射为 -32051 且不登记会话。
	if err := os.WriteFile(filepath.Join(env.base, "fail_open"), []byte("1"), 0o600); err != nil {
		t.Fatalf("touch fail_open: %v", err)
	}
	err = client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "host.example"}, nil)
	requireRPCError(t, err, CodeSFTPFailed)
	if !strings.Contains(err.Error(), "Host key verification failed") {
		t.Fatalf("open failure message = %v", err)
	}
}

func pollRPCTransfer(t *testing.T, client *Client, sessionID, transferID string) sftp.TransferInfo {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	var last sftp.TransferInfo
	for time.Now().Before(deadline) {
		var list SFTPTransferListResult
		if err := client.Call(MethodSFTPTransfers, SFTPTransfersParams{ID: sessionID}, &list); err != nil {
			t.Fatalf("sftp.transfers: %v", err)
		}
		for _, tr := range list.Transfers {
			if tr.ID == transferID {
				last = tr
				if tr.State != sftp.TransferRunning && tr.State != sftp.TransferQueued {
					return tr
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("transfer %s did not finish: %+v", transferID, last)
	return last
}

func TestSFTPTransferRPCFlowAndErrors(t *testing.T) {
	env := newRPCSFTPTestManager(t)
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sftp = env.manager
	})
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Handshake("sftp-transfer-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}

	var opened SFTPOpenResult
	if err := client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "host.example"}, &opened); err != nil {
		t.Fatalf("sftp.open: %v", err)
	}

	localDir := t.TempDir()
	remoteSource := filepath.Join(env.root, "note.txt")
	localDown := filepath.Join(localDir, "note.txt")

	// 参数与错误码。
	requireRPCError(t, client.Call(MethodSFTPDownload, map[string]any{"id": opened.ID}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPDownload, SFTPDownloadParams{ID: opened.ID, RemotePath: remoteSource, LocalPath: "relative.txt"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPDownload, SFTPDownloadParams{ID: "sftp-404", RemotePath: remoteSource, LocalPath: localDown}, nil), CodeSFTPNotFound)
	requireRPCError(t, client.Call(MethodSFTPDownload, SFTPDownloadParams{ID: opened.ID, RemotePath: filepath.Join(env.root, "missing.txt"), LocalPath: localDown}, nil), CodeSFTPFailed)
	requireRPCError(t, client.Call(MethodSFTPDownload, SFTPDownloadParams{ID: opened.ID, RemotePath: remoteSource, LocalPath: filepath.Join(localDir, "no-dir", "x")}, nil), CodeSFTPFailed)
	requireRPCError(t, client.Call(MethodSFTPUpload, SFTPUploadParams{ID: opened.ID, LocalPath: filepath.Join(localDir, "missing.txt"), RemotePath: filepath.Join(env.root, "up.txt")}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPUpload, SFTPUploadParams{ID: opened.ID, LocalPath: localDir, RemotePath: filepath.Join(env.root, "up.txt")}, nil), CodeInvalidParams)

	// 下载。
	var down SFTPTransferResult
	if err := client.Call(MethodSFTPDownload, SFTPDownloadParams{ID: opened.ID, RemotePath: remoteSource, LocalPath: localDown}, &down); err != nil {
		t.Fatalf("sftp.download: %v", err)
	}
	if down.Direction != sftp.DirectionDownload || down.Name != "note.txt" || down.TotalBytes != 3 || down.SessionID != opened.ID {
		t.Fatalf("download info = %+v", down)
	}
	done := pollRPCTransfer(t, client, opened.ID, down.ID)
	if done.State != sftp.TransferCompleted || done.BytesTransferred != 3 || done.Error != "" {
		t.Fatalf("download result = %+v", done)
	}
	data, err := os.ReadFile(localDown)
	if err != nil || string(data) != "abc" {
		t.Fatalf("downloaded = %q, err=%v", data, err)
	}
	requireRPCError(t, client.Call(MethodSFTPDownload, SFTPDownloadParams{ID: opened.ID, RemotePath: remoteSource, LocalPath: localDown}, nil), CodeSFTPTargetExists)

	// 上传与覆盖。
	upLocal := filepath.Join(localDir, "up.txt")
	if err := os.WriteFile(upLocal, []byte("upload-rpc"), 0o600); err != nil {
		t.Fatalf("write upload source: %v", err)
	}
	upRemote := filepath.Join(env.root, "docs", "up.txt")
	var up SFTPTransferResult
	if err := client.Call(MethodSFTPUpload, SFTPUploadParams{ID: opened.ID, LocalPath: upLocal, RemotePath: upRemote}, &up); err != nil {
		t.Fatalf("sftp.upload: %v", err)
	}
	if up.Direction != sftp.DirectionUpload || up.Name != "up.txt" || up.TotalBytes != 10 {
		t.Fatalf("upload info = %+v", up)
	}
	if done = pollRPCTransfer(t, client, opened.ID, up.ID); done.State != sftp.TransferCompleted || done.BytesTransferred != 10 {
		t.Fatalf("upload result = %+v", done)
	}
	if data, err = os.ReadFile(upRemote); err != nil || string(data) != "upload-rpc" {
		t.Fatalf("uploaded = %q, err=%v", data, err)
	}
	requireRPCError(t, client.Call(MethodSFTPUpload, SFTPUploadParams{ID: opened.ID, LocalPath: upLocal, RemotePath: upRemote}, nil), CodeSFTPTargetExists)
	if err := os.WriteFile(upLocal, []byte("upload-rpc-v2"), 0o600); err != nil {
		t.Fatalf("rewrite upload source: %v", err)
	}
	if err := client.Call(MethodSFTPUpload, SFTPUploadParams{ID: opened.ID, LocalPath: upLocal, RemotePath: upRemote, Overwrite: true}, &up); err != nil {
		t.Fatalf("sftp.upload overwrite: %v", err)
	}
	if done = pollRPCTransfer(t, client, opened.ID, up.ID); done.State != sftp.TransferCompleted {
		t.Fatalf("overwrite upload result = %+v", done)
	}
	if data, _ = os.ReadFile(upRemote); string(data) != "upload-rpc-v2" {
		t.Fatalf("overwritten upload = %q", data)
	}

	// 运行中任务不可 dismiss；取消后状态为 cancelled。
	big := filepath.Join(localDir, "big.bin")
	bf, err := os.Create(big)
	if err != nil {
		t.Fatalf("create big: %v", err)
	}
	if err := bf.Truncate(32 << 20); err != nil {
		_ = bf.Close()
		t.Fatalf("truncate big: %v", err)
	}
	_ = bf.Close()
	var bigJob SFTPTransferResult
	if err := client.Call(MethodSFTPUpload, SFTPUploadParams{ID: opened.ID, LocalPath: big, RemotePath: filepath.Join(env.root, "big.bin")}, &bigJob); err != nil {
		t.Fatalf("sftp.upload big: %v", err)
	}
	requireRPCError(t, client.Call(MethodSFTPTransferDismiss, SFTPTransferDismissParams{TransferID: bigJob.ID}, nil), CodeSFTPTransferActive)
	var ok OKResult
	if err := client.Call(MethodSFTPTransferCancel, SFTPTransferCancelParams{TransferID: bigJob.ID}, &ok); err != nil || !ok.OK {
		t.Fatalf("sftp.transferCancel = (%+v, %v)", ok, err)
	}
	if done = pollRPCTransfer(t, client, opened.ID, bigJob.ID); done.State != sftp.TransferCancelled {
		t.Fatalf("cancelled upload result = %+v", done)
	}

	// 取消幂等、dismiss 与未知任务错误码。
	if err := client.Call(MethodSFTPTransferCancel, SFTPTransferCancelParams{TransferID: bigJob.ID}, &ok); err != nil || !ok.OK {
		t.Fatalf("cancel finished = (%+v, %v)", ok, err)
	}
	requireRPCError(t, client.Call(MethodSFTPTransferCancel, SFTPTransferCancelParams{}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPTransferCancel, SFTPTransferCancelParams{TransferID: "transfer-404"}, nil), CodeSFTPTransferNotFound)
	requireRPCError(t, client.Call(MethodSFTPTransferDismiss, SFTPTransferDismissParams{}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPTransferDismiss, SFTPTransferDismissParams{TransferID: "transfer-404"}, nil), CodeSFTPTransferNotFound)
	if err := client.Call(MethodSFTPTransferDismiss, SFTPTransferDismissParams{TransferID: bigJob.ID}, &ok); err != nil || !ok.OK {
		t.Fatalf("dismiss big = (%+v, %v)", ok, err)
	}
	if err := client.Call(MethodSFTPTransferDismiss, SFTPTransferDismissParams{TransferID: bigJob.ID}, &ok); err == nil {
		t.Fatal("second dismiss unexpectedly succeeded")
	}

	var list SFTPTransferListResult
	if err := client.Call(MethodSFTPTransfers, nil, &list); err != nil {
		t.Fatalf("sftp.transfers without params: %v", err)
	}
	if len(list.Transfers) != 3 {
		t.Fatalf("all transfers count = %d (%+v), want 3", len(list.Transfers), list.Transfers)
	}

	// 关闭会话会清理该会话的传输记录。
	if err := client.Call(MethodSFTPClose, SFTPCloseParams{ID: opened.ID}, &ok); err != nil {
		t.Fatalf("sftp.close: %v", err)
	}
	if err := client.Call(MethodSFTPTransfers, SFTPTransfersParams{ID: opened.ID}, &list); err != nil {
		t.Fatalf("sftp.transfers after close: %v", err)
	}
	if len(list.Transfers) != 0 {
		t.Fatalf("transfers after close = %+v", list.Transfers)
	}
	if err := client.Call(MethodSFTPTransfers, nil, &list); err != nil || len(list.Transfers) != 0 {
		t.Fatalf("all transfers after close = (%+v, %v)", list.Transfers, err)
	}
}

func TestSFTPOperationRPCFlowAndErrors(t *testing.T) {
	env := newRPCSFTPTestManager(t)
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sftp = env.manager
	})
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Handshake("sftp-ops-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}

	var opened SFTPOpenResult
	if err := client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "host.example"}, &opened); err != nil {
		t.Fatalf("sftp.open: %v", err)
	}
	var ok OKResult

	// 参数与路径校验。
	requireRPCError(t, client.Call(MethodSFTPMkdir, map[string]any{"id": opened.ID}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPMkdir, SFTPMkdirParams{ID: opened.ID, Path: "relative"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPMkdir, SFTPMkdirParams{ID: opened.ID, Path: env.root + "/a/../b"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPMkdir, SFTPMkdirParams{ID: "sftp-404", Path: filepath.Join(env.root, "x")}, nil), CodeSFTPNotFound)

	// 新建目录、重复创建与父目录缺失。
	created := filepath.Join(env.root, "created")
	if err := client.Call(MethodSFTPMkdir, SFTPMkdirParams{ID: opened.ID, Path: created}, &ok); err != nil || !ok.OK {
		t.Fatalf("sftp.mkdir = (%+v, %v)", ok, err)
	}
	if fi, err := os.Stat(created); err != nil || !fi.IsDir() {
		t.Fatalf("created dir stat = %v, err=%v", fi, err)
	}
	requireRPCError(t, client.Call(MethodSFTPMkdir, SFTPMkdirParams{ID: opened.ID, Path: created}, nil), CodeSFTPFailed)
	requireRPCError(t, client.Call(MethodSFTPMkdir, SFTPMkdirParams{ID: opened.ID, Path: filepath.Join(env.root, "no-parent", "child")}, nil), CodeSFTPFailed)

	// 重命名文件与目录；目标存在、同路径、穿越路径均拒绝。
	note := filepath.Join(env.root, "note.txt")
	renamed := filepath.Join(env.root, "renamed.txt")
	if err := client.Call(MethodSFTPRename, SFTPRenameParams{ID: opened.ID, OldPath: note, NewPath: renamed}, &ok); err != nil || !ok.OK {
		t.Fatalf("sftp.rename file = (%+v, %v)", ok, err)
	}
	if data, err := os.ReadFile(renamed); err != nil || string(data) != "abc" {
		t.Fatalf("renamed content = %q, err=%v", data, err)
	}
	requireRPCError(t, client.Call(MethodSFTPRename, SFTPRenameParams{ID: opened.ID, OldPath: renamed, NewPath: filepath.Join(env.root, "docs", "readme.txt")}, nil), CodeSFTPFailed)
	requireRPCError(t, client.Call(MethodSFTPRename, SFTPRenameParams{ID: opened.ID, OldPath: renamed, NewPath: renamed}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPRename, map[string]any{"id": opened.ID, "oldPath": renamed}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPRename, SFTPRenameParams{ID: opened.ID, OldPath: renamed, NewPath: env.root + "/../escape"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPRename, SFTPRenameParams{ID: "sftp-404", OldPath: renamed, NewPath: filepath.Join(env.root, "x")}, nil), CodeSFTPNotFound)
	created2 := filepath.Join(env.root, "created2")
	if err := client.Call(MethodSFTPRename, SFTPRenameParams{ID: opened.ID, OldPath: created, NewPath: created2}, &ok); err != nil || !ok.OK {
		t.Fatalf("sftp.rename dir = (%+v, %v)", ok, err)
	}

	// 删除文件、空目录与非空目录（非递归拒绝、递归成功）。
	if err := client.Call(MethodSFTPRemove, SFTPRemoveParams{ID: opened.ID, Path: renamed}, &ok); err != nil || !ok.OK {
		t.Fatalf("sftp.remove file = (%+v, %v)", ok, err)
	}
	if _, err := os.Lstat(renamed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("renamed file still exists: %v", err)
	}
	if err := client.Call(MethodSFTPRemove, SFTPRemoveParams{ID: opened.ID, Path: created2}, &ok); err != nil || !ok.OK {
		t.Fatalf("sftp.remove empty dir = (%+v, %v)", ok, err)
	}
	docs := filepath.Join(env.root, "docs")
	requireRPCError(t, client.Call(MethodSFTPRemove, SFTPRemoveParams{ID: opened.ID, Path: docs}, nil), CodeSFTPFailed)
	if _, err := os.Stat(filepath.Join(docs, "readme.txt")); err != nil {
		t.Fatalf("non-empty dir modified: %v", err)
	}
	if err := client.Call(MethodSFTPRemove, SFTPRemoveParams{ID: opened.ID, Path: docs, Recursive: true}, &ok); err != nil || !ok.OK {
		t.Fatalf("sftp.remove recursive = (%+v, %v)", ok, err)
	}
	if _, err := os.Lstat(docs); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("docs still exists: %v", err)
	}
	requireRPCError(t, client.Call(MethodSFTPRemove, SFTPRemoveParams{ID: opened.ID, Path: "/"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPRemove, SFTPRemoveParams{ID: opened.ID, Path: env.root + "/x/../y"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPRemove, map[string]any{"id": opened.ID}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPRemove, SFTPRemoveParams{ID: opened.ID, Path: filepath.Join(env.root, "missing")}, nil), CodeSFTPFailed)
	requireRPCError(t, client.Call(MethodSFTPRemove, SFTPRemoveParams{ID: "sftp-404", Path: env.root}, nil), CodeSFTPNotFound)
}

func TestSFTPTransferRetryAndQueueRPC(t *testing.T) {
	env := newRPCSFTPTestManager(t)
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sftp = env.manager
	})
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Handshake("sftp-retry-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	var opened SFTPOpenResult
	if err := client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "host.example"}, &opened); err != nil {
		t.Fatalf("sftp.open: %v", err)
	}

	localDir := t.TempDir()
	makeSparse := func(name string, size int64) string {
		p := filepath.Join(localDir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if err := f.Truncate(size); err != nil {
			_ = f.Close()
			t.Fatalf("truncate %s: %v", name, err)
		}
		_ = f.Close()
		return p
	}
	big1 := makeSparse("big1.bin", 64<<20)
	big2 := makeSparse("big2.bin", 64<<20)
	small := filepath.Join(localDir, "small.txt")
	if err := os.WriteFile(small, []byte("retry-rpc"), 0o600); err != nil {
		t.Fatalf("write small: %v", err)
	}
	var j1, j2, queued SFTPTransferResult
	if err := client.Call(MethodSFTPUpload, SFTPUploadParams{ID: opened.ID, LocalPath: big1, RemotePath: filepath.Join(env.root, "q1.bin")}, &j1); err != nil {
		t.Fatalf("upload big1: %v", err)
	}
	if err := client.Call(MethodSFTPUpload, SFTPUploadParams{ID: opened.ID, LocalPath: big2, RemotePath: filepath.Join(env.root, "q2.bin")}, &j2); err != nil {
		t.Fatalf("upload big2: %v", err)
	}
	if err := client.Call(MethodSFTPUpload, SFTPUploadParams{ID: opened.ID, LocalPath: small, RemotePath: filepath.Join(env.root, "q3.txt")}, &queued); err != nil {
		t.Fatalf("upload small: %v", err)
	}
	if queued.State != sftp.TransferQueued {
		t.Fatalf("queued transfer = %+v, want state queued", queued)
	}

	// 排队/运行中不可重试，排队中不可 dismiss。
	requireRPCError(t, client.Call(MethodSFTPTransferRetry, SFTPTransferRetryParams{TransferID: queued.ID}, nil), CodeSFTPTransferActive)
	requireRPCError(t, client.Call(MethodSFTPTransferRetry, SFTPTransferRetryParams{TransferID: j1.ID}, nil), CodeSFTPTransferActive)
	requireRPCError(t, client.Call(MethodSFTPTransferDismiss, SFTPTransferDismissParams{TransferID: queued.ID}, nil), CodeSFTPTransferActive)
	requireRPCError(t, client.Call(MethodSFTPTransferRetry, SFTPTransferRetryParams{}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPTransferRetry, SFTPTransferRetryParams{TransferID: "transfer-404"}, nil), CodeSFTPTransferNotFound)

	var ok OKResult
	if err := client.Call(MethodSFTPTransferCancel, SFTPTransferCancelParams{TransferID: queued.ID}, &ok); err != nil || !ok.OK {
		t.Fatalf("cancel queued = (%+v, %v)", ok, err)
	}
	if got := pollRPCTransfer(t, client, opened.ID, queued.ID); got.State != sftp.TransferCancelled {
		t.Fatalf("queued cancel state = %+v", got)
	}
	var retried SFTPTransferResult
	if err := client.Call(MethodSFTPTransferRetry, SFTPTransferRetryParams{TransferID: queued.ID}, &retried); err != nil {
		t.Fatalf("sftp.transferRetry: %v", err)
	}
	if retried.ID == queued.ID || retried.Direction != sftp.DirectionUpload || retried.Name != "q3.txt" {
		t.Fatalf("retry info = %+v", retried)
	}
	for _, id := range []string{j1.ID, j2.ID} {
		if err := client.Call(MethodSFTPTransferCancel, SFTPTransferCancelParams{TransferID: id}, &ok); err != nil || !ok.OK {
			t.Fatalf("cancel big %s = (%+v, %v)", id, ok, err)
		}
	}
	done := pollRPCTransfer(t, client, opened.ID, retried.ID)
	if done.State != sftp.TransferCompleted || done.BytesTransferred != 9 {
		t.Fatalf("retry result = %+v", done)
	}
	if data, err := os.ReadFile(filepath.Join(env.root, "q3.txt")); err != nil || string(data) != "retry-rpc" {
		t.Fatalf("retried file = %q, err=%v", data, err)
	}
	requireRPCError(t, client.Call(MethodSFTPTransferRetry, SFTPTransferRetryParams{TransferID: retried.ID}, nil), CodeSFTPFailed)
}

func TestSFTPDirectoryTransferRPCFlow(t *testing.T) {
	env := newRPCSFTPTestManager(t)
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sftp = env.manager
	})
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Handshake("sftp-dir-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	var opened SFTPOpenResult
	if err := client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "host.example"}, &opened); err != nil {
		t.Fatalf("sftp.open: %v", err)
	}

	localTree := filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(filepath.Join(localTree, "docs"), 0o700); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(localTree, "empty"), 0o700); err != nil {
		t.Fatalf("mkdir empty: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localTree, "README.md"), []byte("hello"), 0o600); err != nil {
		t.Fatalf("write README: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localTree, "docs", "guide.txt"), []byte("guide-data"), 0o600); err != nil {
		t.Fatalf("write guide: %v", err)
	}
	remoteTarget := filepath.Join(env.root, "project-up")

	var uploaded SFTPTransferBatchResult
	if err := client.Call(MethodSFTPUploadDir, SFTPUploadDirParams{
		ID: opened.ID, LocalPath: localTree, RemotePath: remoteTarget,
	}, &uploaded); err != nil {
		t.Fatalf("sftp.uploadDir: %v", err)
	}
	if len(uploaded.Transfers) != 2 {
		t.Fatalf("uploadDir transfers = %+v", uploaded.Transfers)
	}
	for _, tr := range uploaded.Transfers {
		if tr.Direction != sftp.DirectionUpload {
			t.Fatalf("upload direction = %q", tr.Direction)
		}
		if done := pollRPCTransfer(t, client, opened.ID, tr.ID); done.State != sftp.TransferCompleted {
			t.Fatalf("uploadDir task %s = %+v", tr.Name, done)
		}
	}
	if data, err := os.ReadFile(filepath.Join(remoteTarget, "docs", "guide.txt")); err != nil || string(data) != "guide-data" {
		t.Fatalf("remote guide.txt = %q, err=%v", data, err)
	}
	if fi, err := os.Stat(filepath.Join(remoteTarget, "empty")); err != nil || !fi.IsDir() {
		t.Fatalf("remote empty dir: %v, %v", fi, err)
	}

	// 已存在且 overwrite=false -> -32053。
	requireRPCError(t, client.Call(MethodSFTPUploadDir, SFTPUploadDirParams{
		ID: opened.ID, LocalPath: localTree, RemotePath: remoteTarget, Overwrite: false,
	}, nil), CodeSFTPTargetExists)
	// overwrite=true 允许合并覆盖。
	var overwritten SFTPTransferBatchResult
	if err := client.Call(MethodSFTPUploadDir, SFTPUploadDirParams{
		ID: opened.ID, LocalPath: localTree, RemotePath: remoteTarget, Overwrite: true,
	}, &overwritten); err != nil {
		t.Fatalf("sftp.uploadDir overwrite: %v", err)
	}
	for _, tr := range overwritten.Transfers {
		if done := pollRPCTransfer(t, client, opened.ID, tr.ID); done.State != sftp.TransferCompleted {
			t.Fatalf("overwrite upload task %s = %+v", tr.Name, done)
		}
	}

	localTarget := filepath.Join(t.TempDir(), "downloaded")
	var downloaded SFTPTransferBatchResult
	if err := client.Call(MethodSFTPDownloadDir, SFTPDownloadDirParams{
		ID: opened.ID, RemotePath: remoteTarget, LocalPath: localTarget,
	}, &downloaded); err != nil {
		t.Fatalf("sftp.downloadDir: %v", err)
	}
	if len(downloaded.Transfers) != 2 {
		t.Fatalf("downloadDir transfers = %+v", downloaded.Transfers)
	}
	for _, tr := range downloaded.Transfers {
		if tr.Direction != sftp.DirectionDownload {
			t.Fatalf("download direction = %q", tr.Direction)
		}
		if done := pollRPCTransfer(t, client, opened.ID, tr.ID); done.State != sftp.TransferCompleted {
			t.Fatalf("downloadDir task %s = %+v", tr.Name, done)
		}
	}
	if data, err := os.ReadFile(filepath.Join(localTarget, "docs", "guide.txt")); err != nil || string(data) != "guide-data" {
		t.Fatalf("downloaded guide.txt = %q, err=%v", data, err)
	}
	if fi, err := os.Stat(filepath.Join(localTarget, "empty")); err != nil || !fi.IsDir() {
		t.Fatalf("downloaded empty dir: %v, %v", fi, err)
	}

	// 参数与错误码映射。
	requireRPCError(t, client.Call(MethodSFTPUploadDir, SFTPUploadDirParams{ID: opened.ID}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPDownloadDir, SFTPDownloadDirParams{ID: opened.ID, RemotePath: remoteTarget}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSFTPDownloadDir, SFTPDownloadDirParams{
		ID: opened.ID, RemotePath: filepath.Join(env.root, "README.md"), LocalPath: filepath.Join(t.TempDir(), "x"),
	}, nil), CodeSFTPFailed)
	requireRPCError(t, client.Call(MethodSFTPDownloadDir, SFTPDownloadDirParams{
		ID: "sftp-404", RemotePath: remoteTarget, LocalPath: filepath.Join(t.TempDir(), "x"),
	}, nil), CodeSFTPNotFound)
	requireRPCError(t, client.Call(MethodSFTPUploadDir, SFTPUploadDirParams{
		ID: opened.ID, LocalPath: localTree, RemotePath: "/",
	}, nil), CodeInvalidParams)
}

func TestSFTPResumeOptionsRPC(t *testing.T) {
	env := newRPCSFTPTestManager(t)
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sftp = env.manager
	})
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Handshake("sftp-resume-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}

	var opened SFTPOpenResult
	if err := client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "host.example"}, &opened); err != nil {
		t.Fatalf("sftp.open: %v", err)
	}
	localDir := t.TempDir()
	localDown := filepath.Join(localDir, "resume-note.txt")
	remoteSource := filepath.Join(env.root, "note.txt")

	var down SFTPTransferResult
	if err := client.Call(MethodSFTPDownload, SFTPDownloadParams{
		ID:         opened.ID,
		RemotePath: remoteSource,
		LocalPath:  localDown,
		Resume:     true,
	}, &down); err != nil {
		t.Fatalf("sftp.download resume: %v", err)
	}
	if done := pollRPCTransfer(t, client, opened.ID, down.ID); done.State != sftp.TransferCompleted || done.BytesTransferred != 3 {
		t.Fatalf("download resume result = %+v", done)
	}
	if data, err := os.ReadFile(localDown); err != nil || string(data) != "abc" {
		t.Fatalf("downloaded resume = %q, err=%v", data, err)
	}

	localUp := filepath.Join(localDir, "resume-upload.txt")
	if err := os.WriteFile(localUp, []byte("resume-upload-content"), 0o600); err != nil {
		t.Fatalf("write upload source: %v", err)
	}
	remoteUp := filepath.Join(env.root, "resume-upload.txt")
	var up SFTPTransferResult
	if err := client.Call(MethodSFTPUpload, SFTPUploadParams{
		ID:         opened.ID,
		LocalPath:  localUp,
		RemotePath: remoteUp,
		Resume:     true,
	}, &up); err != nil {
		t.Fatalf("sftp.upload resume: %v", err)
	}
	if done := pollRPCTransfer(t, client, opened.ID, up.ID); done.State != sftp.TransferCompleted || done.BytesTransferred != 21 {
		t.Fatalf("upload resume result = %+v", done)
	}
	if data, err := os.ReadFile(remoteUp); err != nil || string(data) != "resume-upload-content" {
		t.Fatalf("uploaded resume = %q, err=%v", data, err)
	}
	matches, _ := filepath.Glob(filepath.Join(env.root, ".dockmoor-upload-*"))
	if len(matches) != 0 {
		t.Fatalf("leftover resumable temp/meta files: %v", matches)
	}
}

func TestSFTPAutoRetryAndHistoryRetrySessionRPC(t *testing.T) {
	env := newRPCSFTPTestManager(t)
	store, err := storage.Open(filepath.Join(env.base, "rpc-retry.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer store.Close()
	localDir := filepath.Join(env.base, "local")
	if err := os.MkdirAll(localDir, 0o700); err != nil {
		t.Fatalf("mkdir local: %v", err)
	}
	localPath := filepath.Join(localDir, "auto.txt")
	if err := os.WriteFile(localPath, []byte("rpc-retry"), 0o600); err != nil {
		t.Fatalf("write local: %v", err)
	}
	remotePath := filepath.Join(env.root, "auto.txt")
	seed := []storage.SFTPTransferRecord{
		{ID: "transfer-1", SessionID: "sftp-1", Direction: sftp.DirectionUpload, Name: "auto.txt", RemotePath: remotePath, LocalPath: localPath, State: sftp.TransferRunning, TotalBytes: 9, CreatedAt: 100, Overwrite: true, Resume: true, Target: "host.example"},
		{ID: "transfer-2", SessionID: "sftp-1", Direction: sftp.DirectionUpload, Name: "done.txt", RemotePath: filepath.Join(env.root, "done.txt"), LocalPath: localPath, State: sftp.TransferCompleted, BytesTransferred: 9, TotalBytes: 9, CreatedAt: 100, FinishedAt: 200, Target: "host.example"},
		{ID: "transfer-3", SessionID: "sftp-1", Direction: sftp.DirectionUpload, Name: "legacy.txt", RemotePath: filepath.Join(env.root, "legacy.txt"), LocalPath: localPath, State: sftp.TransferFailed, CreatedAt: 100, FinishedAt: 200, Interrupted: true},
	}
	for _, rec := range seed {
		if err := store.SaveSFTPTransfer(rec); err != nil {
			t.Fatalf("seed %s: %v", rec.ID, err)
		}
	}
	if err := env.manager.AttachTransferStore(store); err != nil {
		t.Fatalf("AttachTransferStore: %v", err)
	}

	ts := startTestServerWith(t, func(srv *Server) { srv.sftp = env.manager })
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Handshake("sftp-retry-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}

	// 打开同目标会话并开启 autoRetry：自动为 transfer-1 创建新任务并续传完成。
	var opened SFTPOpenResult
	if err := client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "host.example", AutoRetry: true}, &opened); err != nil {
		t.Fatalf("sftp.open autoRetry: %v", err)
	}
	if opened.ID != "sftp-1" || opened.Target != "host.example" {
		t.Fatalf("opened = %+v", opened)
	}
	var autoTransfer sftp.TransferInfo
	deadline := time.Now().Add(10 * time.Second)
	for {
		var list SFTPTransferListResult
		if err := client.Call(MethodSFTPTransfers, SFTPTransfersParams{ID: opened.ID}, &list); err != nil {
			t.Fatalf("sftp.transfers: %v", err)
		}
		found := false
		for _, tr := range list.Transfers {
			if tr.ID == "transfer-4" {
				found = true
				autoTransfer = tr
			}
		}
		if found && autoTransfer.State == sftp.TransferCompleted {
			break
		}
		if found && (autoTransfer.State == sftp.TransferFailed || autoTransfer.State == sftp.TransferCancelled) {
			t.Fatalf("auto retry failed: %+v", autoTransfer)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting auto retry: list=%+v", list.Transfers)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if autoTransfer.ID != "transfer-4" || autoTransfer.SessionID != "sftp-1" || autoTransfer.Direction != sftp.DirectionUpload ||
		autoTransfer.RemotePath != remotePath || autoTransfer.LocalPath != localPath || autoTransfer.BytesTransferred != 9 ||
		autoTransfer.TotalBytes != 9 || !autoTransfer.Resume || autoTransfer.Restored || autoTransfer.Interrupted || autoTransfer.Target != "host.example" {
		t.Fatalf("auto retry transfer = %+v", autoTransfer)
	}
	var list SFTPTransferListResult
	if err := client.Call(MethodSFTPTransfers, SFTPTransfersParams{ID: opened.ID}, &list); err != nil {
		t.Fatalf("sftp.transfers after: %v", err)
	}
	byID := map[string]sftp.TransferInfo{}
	for _, tr := range list.Transfers {
		byID[tr.ID] = tr
	}
	if tr := byID["transfer-1"]; tr.State != sftp.TransferFailed || !tr.Restored || !tr.Interrupted || !tr.Resume || tr.Target != "host.example" {
		t.Fatalf("restored transfer-1 = %+v", tr)
	}
	if tr := byID["transfer-2"]; tr.State != sftp.TransferCompleted || !tr.Restored || tr.Interrupted || tr.Target != "host.example" {
		t.Fatalf("restored transfer-2 = %+v", tr)
	}
	if tr := byID["transfer-3"]; tr.State != sftp.TransferFailed || !tr.Restored || !tr.Interrupted || tr.Target != "" {
		t.Fatalf("restored legacy transfer-3 = %+v", tr)
	}

	// 历史中断任务重试：缺少会话/错误会话/错误目标/非中断历史均被拒绝。
	requireRPCError(t, client.Call(MethodSFTPTransferRetry, SFTPTransferRetryParams{TransferID: "transfer-1"}, nil), CodeSFTPFailed)
	requireRPCError(t, client.Call(MethodSFTPTransferRetry, SFTPTransferRetryParams{TransferID: "transfer-1", SessionID: "sftp-404"}, nil), CodeSFTPNotFound)
	requireRPCError(t, client.Call(MethodSFTPTransferRetry, SFTPTransferRetryParams{TransferID: "transfer-3", SessionID: opened.ID}, nil), CodeSFTPFailed)
	requireRPCError(t, client.Call(MethodSFTPTransferRetry, SFTPTransferRetryParams{TransferID: "transfer-2", SessionID: opened.ID}, nil), CodeSFTPFailed)
	var wrong SFTPOpenResult
	if err := client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "other.example"}, &wrong); err != nil {
		t.Fatalf("sftp.open wrong target: %v", err)
	}
	requireRPCError(t, client.Call(MethodSFTPTransferRetry, SFTPTransferRetryParams{TransferID: "transfer-1", SessionID: wrong.ID}, nil), CodeSFTPFailed)

	// 正确目标会话重试历史中断任务成功。
	var right SFTPOpenResult
	if err := client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "host.example"}, &right); err != nil {
		t.Fatalf("sftp.open right target: %v", err)
	}
	var manual sftp.TransferInfo
	if err := client.Call(MethodSFTPTransferRetry, SFTPTransferRetryParams{TransferID: "transfer-1", SessionID: right.ID}, &manual); err != nil {
		t.Fatalf("sftp.transferRetry history: %v", err)
	}
	if manual.ID != "transfer-5" || manual.SessionID != right.ID || manual.Restored || manual.Interrupted || !manual.Resume || manual.Target != "host.example" {
		t.Fatalf("manual retry transfer = %+v", manual)
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		if err := client.Call(MethodSFTPTransfers, SFTPTransfersParams{ID: right.ID}, &list); err != nil {
			t.Fatalf("sftp.transfers manual: %v", err)
		}
		state := ""
		for _, tr := range list.Transfers {
			if tr.ID == "transfer-5" {
				state = tr.State
			}
		}
		if state == sftp.TransferCompleted {
			break
		}
		if state == sftp.TransferFailed || state == sftp.TransferCancelled || time.Now().After(deadline) {
			t.Fatalf("manual retry did not complete: state=%q list=%+v", state, list.Transfers)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 再次以 autoRetry 打开同目标会话不会对已自动尝试过的历史记录重复创建任务。
	var again SFTPOpenResult
	if err := client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "host.example", AutoRetry: true}, &again); err != nil {
		t.Fatalf("sftp.open autoRetry again: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	_ = again
	if err := client.Call(MethodSFTPTransfers, SFTPTransfersParams{}, &list); err != nil {
		t.Fatalf("sftp.transfers final: %v", err)
	}
	if len(list.Transfers) != 5 {
		t.Fatalf("transfers after repeated autoRetry = %d, want 5: %+v", len(list.Transfers), list.Transfers)
	}
}
