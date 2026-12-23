//go:build !windows

package sftp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dockmoor/core/internal/ssh"
)

func waitTransferDone(t *testing.T, m *Manager, transferID string) TransferInfo {
	t.Helper()
	var got TransferInfo
	ok := false
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		for _, tr := range m.ListTransfers("") {
			if tr.ID == transferID {
				got = tr
				ok = true
				if tr.State != TransferRunning && tr.State != TransferQueued {
					return got
				}
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !ok {
		t.Fatalf("transfer %s disappeared before finishing", transferID)
	}
	t.Fatalf("transfer %s still running after timeout: %+v", transferID, got)
	return got
}

func remoteTempFiles(t *testing.T, root string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(root, ".dockmoor-upload-*.part"))
	if err != nil {
		t.Fatalf("glob temp files: %v", err)
	}
	return matches
}

func TestDownloadAndUploadFlow(t *testing.T) {
	env := newSFTPTestEnv(t)
	seedListingTree(t, env.root)
	m := NewManager(env.resolver, nil)
	defer m.Close()

	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	localDir := t.TempDir()
	localFile := filepath.Join(localDir, "downloaded.txt")
	remoteSource := filepath.Join(env.root, "zeta.txt")

	// 下载：完成、进度、权限 0600。
	job, err := m.StartDownload(context.Background(), info.ID, remoteSource, localFile, false)
	if err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	if job.Direction != DirectionDownload || job.Name != "zeta.txt" || job.SessionID != info.ID || job.TotalBytes != 5 {
		t.Fatalf("download job info = %+v", job)
	}
	done := waitTransferDone(t, m, job.ID)
	if done.State != TransferCompleted || done.Error != "" || done.BytesTransferred != 5 || done.FinishedAt <= 0 {
		t.Fatalf("download result = %+v", done)
	}
	content, err := os.ReadFile(localFile)
	if err != nil {
		t.Fatalf("read downloaded: %v", err)
	}
	if string(content) != "12345" {
		t.Fatalf("downloaded content = %q", content)
	}
	if stat, err := os.Stat(localFile); err != nil || stat.Mode().Perm()&0o077 != 0 {
		t.Fatalf("downloaded mode = %v, err=%v", stat, err)
	}

	// 目标已存在且未允许覆盖 -> ErrTargetExists，原文件保持不变。
	if _, err := m.StartDownload(context.Background(), info.ID, remoteSource, localFile, false); !errors.Is(err, ErrTargetExists) {
		t.Fatalf("duplicate download error = %v, want ErrTargetExists", err)
	}
	if err := os.WriteFile(localFile, []byte("old"), 0o600); err != nil {
		t.Fatalf("overwrite local old: %v", err)
	}
	// 允许覆盖：成功替换。
	job, err = m.StartDownload(context.Background(), info.ID, remoteSource, localFile, true)
	if err != nil {
		t.Fatalf("StartDownload overwrite: %v", err)
	}
	if done = waitTransferDone(t, m, job.ID); done.State != TransferCompleted {
		t.Fatalf("overwrite download result = %+v", done)
	}
	if content, _ = os.ReadFile(localFile); string(content) != "12345" {
		t.Fatalf("overwritten content = %q", content)
	}

	// 同步校验错误。
	if _, err := m.StartDownload(context.Background(), info.ID, filepath.Join(env.root, "missing.txt"), filepath.Join(localDir, "missing.txt"), false); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("missing remote error = %v", err)
	}
	if _, err := m.StartDownload(context.Background(), info.ID, filepath.Join(env.root, "alpha"), filepath.Join(localDir, "dir.txt"), false); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("remote dir error = %v", err)
	}
	if _, err := m.StartDownload(context.Background(), info.ID, remoteSource, filepath.Join(localDir, "no-such-dir", "x.txt"), false); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("missing local parent error = %v", err)
	}
	linkTarget := filepath.Join(localDir, "link")
	if err := os.Symlink(localFile, linkTarget); err != nil {
		t.Fatalf("symlink local: %v", err)
	}
	if _, err := m.StartDownload(context.Background(), info.ID, remoteSource, linkTarget, true); !errors.Is(err, ErrInvalidLocalPath) {
		t.Fatalf("symlink local target error = %v", err)
	}
	if _, err := m.StartDownload(context.Background(), info.ID, remoteSource, "relative/file", false); !errors.Is(err, ErrInvalidLocalPath) {
		t.Fatalf("relative local path error = %v", err)
	}

	// 上传：新文件。
	localUpload := filepath.Join(localDir, "upload.txt")
	if err := os.WriteFile(localUpload, []byte("upload-data-123"), 0o600); err != nil {
		t.Fatalf("write upload source: %v", err)
	}
	remoteUpload := filepath.Join(env.root, "uploaded.txt")
	job, err = m.StartUpload(context.Background(), info.ID, localUpload, remoteUpload, false)
	if err != nil {
		t.Fatalf("StartUpload: %v", err)
	}
	if job.Direction != DirectionUpload || job.Name != "uploaded.txt" || job.TotalBytes != 15 {
		t.Fatalf("upload job info = %+v", job)
	}
	if done = waitTransferDone(t, m, job.ID); done.State != TransferCompleted || done.BytesTransferred != 15 || done.Error != "" {
		t.Fatalf("upload result = %+v", done)
	}
	if content, err = os.ReadFile(remoteUpload); err != nil || string(content) != "upload-data-123" {
		t.Fatalf("uploaded content = %q, err=%v", content, err)
	}
	if temps := remoteTempFiles(t, env.root); len(temps) != 0 {
		t.Fatalf("leftover upload temp files = %v", temps)
	}

	// 目标已存在且未允许覆盖 -> ErrTargetExists；允许覆盖 -> 内容替换。
	if _, err := m.StartUpload(context.Background(), info.ID, localUpload, remoteUpload, false); !errors.Is(err, ErrTargetExists) {
		t.Fatalf("duplicate upload error = %v, want ErrTargetExists", err)
	}
	if err := os.WriteFile(localUpload, []byte("replaced-content"), 0o600); err != nil {
		t.Fatalf("rewrite upload source: %v", err)
	}
	job, err = m.StartUpload(context.Background(), info.ID, localUpload, remoteUpload, true)
	if err != nil {
		t.Fatalf("StartUpload overwrite: %v", err)
	}
	if done = waitTransferDone(t, m, job.ID); done.State != TransferCompleted {
		t.Fatalf("overwrite upload result = %+v", done)
	}
	if content, err = os.ReadFile(remoteUpload); err != nil || string(content) != "replaced-content" {
		t.Fatalf("overwritten upload content = %q, err=%v", content, err)
	}
	if temps := remoteTempFiles(t, env.root); len(temps) != 0 {
		t.Fatalf("leftover overwrite temp files = %v", temps)
	}

	// 上传校验错误。
	if _, err := m.StartUpload(context.Background(), info.ID, filepath.Join(localDir, "nope.txt"), filepath.Join(env.root, "nope.txt"), false); !errors.Is(err, ErrInvalidLocalPath) {
		t.Fatalf("missing local upload error = %v", err)
	}
	if _, err := m.StartUpload(context.Background(), info.ID, localDir, filepath.Join(env.root, "dir-upload"), false); !errors.Is(err, ErrInvalidLocalPath) {
		t.Fatalf("local dir upload error = %v", err)
	}
	if _, err := m.StartUpload(context.Background(), info.ID, localUpload, filepath.Join(env.root, "missing-parent", "x.txt"), false); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("missing remote parent error = %v", err)
	}
	if _, err := m.StartUpload(context.Background(), info.ID, localUpload, filepath.Join(env.root, "alpha"), true); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("remote dir upload error = %v", err)
	}
	if _, err := m.StartUpload(context.Background(), info.ID, localUpload, filepath.Join(env.root, "link"), true); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("remote symlink upload error = %v", err)
	}
	if _, err := m.StartUpload(context.Background(), info.ID, localUpload, "relative/remote.txt", false); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("relative remote upload error = %v", err)
	}
}

func TestTransferFailureKeepsExistingLocalFile(t *testing.T) {
	env := newSFTPTestEnv(t)
	seedListingTree(t, env.root)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	readOnlyDir := filepath.Join(t.TempDir(), "ro")
	if err := os.Mkdir(readOnlyDir, 0o700); err != nil {
		t.Fatalf("mkdir ro: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnlyDir, 0o700) })
	target := filepath.Join(readOnlyDir, "target.txt")
	if err := os.WriteFile(target, []byte("keep-me"), 0o600); err != nil {
		t.Fatalf("write existing target: %v", err)
	}
	if err := os.Chmod(readOnlyDir, 0o500); err != nil {
		t.Fatalf("chmod ro: %v", err)
	}
	job, err := m.StartDownload(context.Background(), info.ID, filepath.Join(env.root, "zeta.txt"), target, true)
	if err != nil {
		t.Fatalf("StartDownload into read-only dir: %v", err)
	}
	done := waitTransferDone(t, m, job.ID)
	if done.State != TransferFailed || !strings.Contains(done.Error, "创建本地临时文件失败") {
		t.Fatalf("read-only download result = %+v", done)
	}
	content, err := os.ReadFile(target)
	if err != nil || string(content) != "keep-me" {
		t.Fatalf("existing target modified after failed download: content=%q err=%v", content, err)
	}
}

func TestTransferCancelDismissAndSessionClose(t *testing.T) {
	env := newSFTPTestEnv(t)
	seedListingTree(t, env.root)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// 32 MiB 稀疏文件，保证取消测试在传输完成前发生。
	bigLocal := filepath.Join(t.TempDir(), "big.bin")
	f, err := os.Create(bigLocal)
	if err != nil {
		t.Fatalf("create big: %v", err)
	}
	if err := f.Truncate(32 << 20); err != nil {
		_ = f.Close()
		t.Fatalf("truncate big: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close big: %v", err)
	}

	// 取消运行中的上传：状态变为 cancelled，目标与远端临时文件都不留下。
	remoteCancel := filepath.Join(env.root, "cancelled.bin")
	job, err := m.StartUpload(context.Background(), info.ID, bigLocal, remoteCancel, false)
	if err != nil {
		t.Fatalf("StartUpload cancel case: %v", err)
	}
	if err := m.CancelTransfer(job.ID); err != nil {
		t.Fatalf("CancelTransfer: %v", err)
	}
	done := waitTransferDone(t, m, job.ID)
	if done.State != TransferCancelled || done.Error != "" {
		t.Fatalf("cancelled upload result = %+v", done)
	}
	if _, err := os.Stat(remoteCancel); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled target exists: %v", err)
	}
	if temps := remoteTempFiles(t, env.root); len(temps) != 0 {
		t.Fatalf("leftover temp after cancel = %v", temps)
	}

	// 取消已完成任务幂等；运行中不能 dismiss。
	if err := m.CancelTransfer(job.ID); err != nil {
		t.Fatalf("CancelTransfer after finish: %v", err)
	}
	if err := m.DismissTransfer(job.ID); err != nil {
		t.Fatalf("DismissTransfer finished: %v", err)
	}
	if err := m.DismissTransfer(job.ID); !errors.Is(err, ErrTransferNotFound) {
		t.Fatalf("second DismissTransfer error = %v", err)
	}
	if err := m.CancelTransfer("transfer-404"); !errors.Is(err, ErrTransferNotFound) {
		t.Fatalf("CancelTransfer unknown error = %v", err)
	}

	remoteBusy := filepath.Join(env.root, "busy.bin")
	busy, err := m.StartUpload(context.Background(), info.ID, bigLocal, remoteBusy, false)
	if err != nil {
		t.Fatalf("StartUpload dismiss case: %v", err)
	}
	if err := m.DismissTransfer(busy.ID); !errors.Is(err, ErrTransferActive) {
		t.Fatalf("DismissTransfer running error = %v, want ErrTransferActive", err)
	}
	if err := m.CancelTransfer(busy.ID); err != nil {
		t.Fatalf("CancelTransfer busy: %v", err)
	}
	if done = waitTransferDone(t, m, busy.ID); done.State != TransferCancelled {
		t.Fatalf("busy upload result = %+v", done)
	}
	if err := m.DismissTransfer(busy.ID); err != nil {
		t.Fatalf("DismissTransfer busy after cancel: %v", err)
	}
	if got := m.ListTransfers(""); len(got) != 0 {
		t.Fatalf("transfers after dismiss = %+v", got)
	}
	if got := m.ListTransfers("other-session"); got == nil || len(got) != 0 {
		t.Fatalf("filtered transfers = %#v, want non-nil empty", got)
	}

	// 关闭会话应取消并移除该会话的全部任务，且远端临时文件被清理。
	remoteClosing := filepath.Join(env.root, "closing.bin")
	closingJob, err := m.StartUpload(context.Background(), info.ID, bigLocal, remoteClosing, false)
	if err != nil {
		t.Fatalf("StartUpload close case: %v", err)
	}
	if err := m.CloseSession(info.ID); err != nil {
		t.Fatalf("CloseSession with running transfer: %v", err)
	}
	if got := m.ListTransfers(info.ID); len(got) != 0 {
		t.Fatalf("transfers remain after CloseSession: %+v", got)
	}
	if _, err := os.Stat(remoteClosing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("closing target exists: %v", err)
	}
	if temps := remoteTempFiles(t, env.root); len(temps) != 0 {
		t.Fatalf("leftover temp after CloseSession = %v (job %+v)", temps, closingJob)
	}

	// Manager.Close 同样拒绝新任务并清理运行中的传输。
	info2, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open second: %v", err)
	}
	remoteFinal := filepath.Join(env.root, "final.bin")
	finalJob, err := m.StartUpload(context.Background(), info2.ID, bigLocal, remoteFinal, false)
	if err != nil {
		t.Fatalf("StartUpload final: %v", err)
	}
	m.Close()
	if _, err := m.StartDownload(context.Background(), info2.ID, filepath.Join(env.root, "zeta.txt"), filepath.Join(t.TempDir(), "x"), false); !errors.Is(err, ErrClosed) {
		t.Fatalf("StartDownload after Close error = %v, want ErrClosed", err)
	}
	if _, err := os.Stat(remoteFinal); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("final target exists after Manager.Close: %v (job %+v)", err, finalJob)
	}
	if temps := remoteTempFiles(t, env.root); len(temps) != 0 {
		t.Fatalf("leftover temp after Manager.Close = %v", temps)
	}
}
