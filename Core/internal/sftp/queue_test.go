//go:build !windows

package sftp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dockmoor/core/internal/ssh"
)

func sparseFileForTest(t *testing.T, dir, name string, size int64) string {
	t.Helper()
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create sparse %s: %v", name, err)
	}
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		t.Fatalf("truncate sparse %s: %v", name, err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close sparse %s: %v", name, err)
	}
	return path
}

func transferByID(t *testing.T, m *Manager, id string) TransferInfo {
	t.Helper()
	for _, tr := range m.ListTransfers("") {
		if tr.ID == id {
			return tr
		}
	}
	t.Fatalf("transfer %s not found", id)
	return TransferInfo{}
}

func TestTransferQueueConcurrencyAndQueuedCancel(t *testing.T) {
	env := newSFTPTestEnv(t)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	localDir := t.TempDir()
	// 两个 64 MiB 稀疏文件占满并发槽位，第三个小文件排队。
	big1 := sparseFileForTest(t, localDir, "big1.bin", 64<<20)
	big2 := sparseFileForTest(t, localDir, "big2.bin", 64<<20)
	small := filepath.Join(localDir, "small.txt")
	if err := os.WriteFile(small, []byte("queued-retry"), 0o600); err != nil {
		t.Fatalf("write small: %v", err)
	}
	job1, err := m.StartUpload(context.Background(), info.ID, big1, filepath.Join(env.root, "q1.bin"), false)
	if err != nil {
		t.Fatalf("StartUpload big1: %v", err)
	}
	job2, err := m.StartUpload(context.Background(), info.ID, big2, filepath.Join(env.root, "q2.bin"), false)
	if err != nil {
		t.Fatalf("StartUpload big2: %v", err)
	}
	queued, err := m.StartUpload(context.Background(), info.ID, small, filepath.Join(env.root, "q3.txt"), false)
	if err != nil {
		t.Fatalf("StartUpload small: %v", err)
	}

	states := map[string]string{}
	for _, tr := range m.ListTransfers(info.ID) {
		states[tr.ID] = tr.State
	}
	if states[queued.ID] != TransferQueued {
		t.Fatalf("third transfer state = %q, want %q (all=%v)", states[queued.ID], TransferQueued, states)
	}
	running := 0
	for _, state := range states {
		if state == TransferRunning {
			running++
		}
	}
	if running > maxConcurrentTransfers || running == 0 {
		t.Fatalf("running count = %d, want 1..%d (states=%v)", running, maxConcurrentTransfers, states)
	}

	// 排队任务不可 dismiss、不可重试；运行中任务也不可重试。
	if err := m.DismissTransfer(queued.ID); !errors.Is(err, ErrTransferActive) {
		t.Fatalf("DismissTransfer queued error = %v, want ErrTransferActive", err)
	}
	if _, err := m.RetryTransfer(context.Background(), queued.ID); !errors.Is(err, ErrTransferActive) {
		t.Fatalf("RetryTransfer queued error = %v, want ErrTransferActive", err)
	}
	if states[job1.ID] == TransferRunning {
		if _, err := m.RetryTransfer(context.Background(), job1.ID); !errors.Is(err, ErrTransferActive) {
			t.Fatalf("RetryTransfer running error = %v, want ErrTransferActive", err)
		}
	}

	// 取消排队任务：立即变为 cancelled 且不产生远端文件；可移除。
	if err := m.CancelTransfer(queued.ID); err != nil {
		t.Fatalf("CancelTransfer queued: %v", err)
	}
	cancelled := transferByID(t, m, queued.ID)
	if cancelled.State != TransferCancelled || cancelled.Error != "" || cancelled.FinishedAt <= 0 {
		t.Fatalf("queued cancel result = %+v", cancelled)
	}
	if _, err := os.Stat(filepath.Join(env.root, "q3.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled queued target exists: %v", err)
	}
	if err := m.DismissTransfer(queued.ID); err != nil {
		t.Fatalf("DismissTransfer cancelled queued: %v", err)
	}

	// 重试取消任务会生成新任务；取消占槽任务后新任务应完成。
	retried, err := m.RetryTransfer(context.Background(), queued.ID)
	if !errors.Is(err, ErrTransferNotFound) {
		t.Fatalf("RetryTransfer dismissed error = %v, want ErrTransferNotFound", err)
	}
	_ = retried

	// 保留一条已取消任务用于验证重试。
	queued2, err := m.StartUpload(context.Background(), info.ID, small, filepath.Join(env.root, "q4.txt"), false)
	if err != nil {
		t.Fatalf("StartUpload small2: %v", err)
	}
	if err := m.CancelTransfer(queued2.ID); err != nil {
		t.Fatalf("CancelTransfer queued2: %v", err)
	}
	if got := transferByID(t, m, queued2.ID); got.State != TransferCancelled {
		t.Fatalf("queued2 state = %+v", got)
	}
	// 先取消两个占槽任务，释放并发槽位。
	_ = m.CancelTransfer(job1.ID)
	_ = m.CancelTransfer(job2.ID)
	for _, id := range []string{job1.ID, job2.ID} {
		done := waitTransferDone(t, m, id)
		if done.State != TransferCancelled && done.State != TransferCompleted {
			t.Fatalf("slot job %s result = %+v", id, done)
		}
	}
	retryInfo, err := m.RetryTransfer(context.Background(), queued2.ID)
	if err != nil {
		t.Fatalf("RetryTransfer cancelled: %v", err)
	}
	if retryInfo.ID == queued2.ID {
		t.Fatalf("retry reused old id %s", retryInfo.ID)
	}
	if done := waitTransferDone(t, m, retryInfo.ID); done.State != TransferCompleted || done.BytesTransferred != 12 {
		t.Fatalf("retry result = %+v", done)
	}
	if data, err := os.ReadFile(filepath.Join(env.root, "q4.txt")); err != nil || string(data) != "queued-retry" {
		t.Fatalf("retried upload = %q, err=%v", data, err)
	}
	if _, err := m.RetryTransfer(context.Background(), retryInfo.ID); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("RetryTransfer completed error = %v, want ErrOperationFailed", err)
	}
	// 清理可能写出的占位文件，避免影响临时目录之外的状态。
	for _, name := range []string{"q1.bin", "q2.bin", "q3.txt", "q4.txt"} {
		_ = os.Remove(filepath.Join(env.root, name))
	}
	if temps := remoteTempFiles(t, env.root); len(temps) != 0 {
		t.Fatalf("leftover upload temp files = %v", temps)
	}
}

func TestTransferRetryFailedDownload(t *testing.T) {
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
		t.Fatalf("write target: %v", err)
	}
	if err := os.Chmod(readOnlyDir, 0o500); err != nil {
		t.Fatalf("chmod ro: %v", err)
	}
	job, err := m.StartDownload(context.Background(), info.ID, filepath.Join(env.root, "zeta.txt"), target, true)
	if err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	failed := waitTransferDone(t, m, job.ID)
	if failed.State != TransferFailed || !strings.Contains(failed.Error, "创建本地临时文件失败") {
		t.Fatalf("expected failed download, got %+v", failed)
	}
	// 原任务仍在列表中；恢复写权限后重试应成功并替换目标。
	if err := os.Chmod(readOnlyDir, 0o700); err != nil {
		t.Fatalf("chmod ro back: %v", err)
	}
	retryInfo, err := m.RetryTransfer(context.Background(), failed.ID)
	if err != nil {
		t.Fatalf("RetryTransfer failed download: %v", err)
	}
	done := waitTransferDone(t, m, retryInfo.ID)
	if done.State != TransferCompleted || done.BytesTransferred != 5 || done.Error != "" {
		t.Fatalf("retry download result = %+v", done)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "12345" {
		t.Fatalf("retried download content = %q, err=%v", data, err)
	}
	if got := transferByID(t, m, failed.ID); got.State != TransferFailed {
		t.Fatalf("original failed record changed: %+v", got)
	}
	if _, err := m.RetryTransfer(context.Background(), "transfer-404"); !errors.Is(err, ErrTransferNotFound) {
		t.Fatalf("RetryTransfer unknown error = %v", err)
	}
}
