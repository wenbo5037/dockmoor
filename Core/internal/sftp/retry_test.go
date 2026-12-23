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
	"dockmoor/core/internal/storage"
)

func TestInterruptedHistoryAutoRetryResumesUpload(t *testing.T) {
	env := newSFTPTestEnv(t)
	store := openTestTransferStore(t)
	m1 := NewManager(env.resolver, nil)
	if err := m1.AttachTransferStore(store); err != nil {
		t.Fatalf("AttachTransferStore m1: %v", err)
	}
	info, err := m1.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open m1: %v", err)
	}
	if info.Target != "host.example" {
		t.Fatalf("session target = %q", info.Target)
	}

	const size = 64 << 20
	localDir := t.TempDir()
	localPath := sparseFileForTest(t, localDir, "history-upload.bin", size)
	remotePath := filepath.Join(env.root, "history-upload.bin")

	// 1) 取消一次续传上传，留下断点与 .meta，并验证取消记录带有 target/resume。
	cancelled, err := m1.StartUploadWithOptions(context.Background(), info.ID, localPath, remotePath, TransferOptions{Resume: true})
	if err != nil {
		t.Fatalf("StartUploadWithOptions: %v", err)
	}
	cancelled = cancelRunningAfterProgress(t, m1, cancelled.ID)
	if cancelled.Target != "host.example" || !cancelled.Resume || cancelled.Interrupted {
		t.Fatalf("cancelled transfer metadata = %+v", cancelled)
	}
	partPath, metaPath := uploadResumePaths(filepath.Dir(remotePath), remotePath)
	partInfo, err := os.Stat(partPath)
	if err != nil || partInfo.Size() <= 0 {
		t.Fatalf("partial upload after cancel = (%v, %v)", partInfo, err)
	}
	if _, err := os.Stat(metaPath); err != nil {
		t.Fatalf("partial meta after cancel: %v", err)
	}

	// 2) 重新开始同一续传上传，待有进展后关闭管理器模拟内核退出（记录停留在 running）。
	runJob, err := m1.StartUploadWithOptions(context.Background(), info.ID, localPath, remotePath, TransferOptions{Overwrite: true, Resume: true})
	if err != nil {
		t.Fatalf("StartUploadWithOptions second: %v", err)
	}
	waitForCondition(t, 10*time.Second, "second upload progress", func() bool {
		tr := transferByID(t, m1, runJob.ID)
		return tr.State == TransferRunning && tr.BytesTransferred > 0
	})
	partBefore, err := os.Stat(partPath)
	if err != nil || partBefore.Size() <= 0 {
		t.Fatalf("partial before close = (%v, %v)", partBefore, err)
	}
	partInodeBefore := fileInode(t, partPath)
	wantLocalHash := sha256File(t, localPath)
	m1.Close()

	// 存储中 running 记录保留待下次挂载时标记中断。
	records, err := store.ListSFTPTransfers()
	if err != nil {
		t.Fatalf("List records before reopen: %v", err)
	}
	storedRun := storage.SFTPTransferRecord{}
	for _, rec := range records {
		if rec.ID == runJob.ID {
			storedRun = rec
		}
	}
	if storedRun.State != TransferRunning || storedRun.Target != "host.example" || !storedRun.Resume || !storedRun.Overwrite {
		t.Fatalf("stored interrupted upload = %+v", storedRun)
	}
	if _, err := os.Stat(partPath); err != nil {
		t.Fatalf("partial file did not survive manager close: %v", err)
	}

	// 3) 新内核挂载同一存储：运行记录恢复为 failed + interrupted，保留 target/resume。
	m2 := NewManager(env.resolver, nil)
	defer m2.Close()
	if err := m2.AttachTransferStore(store); err != nil {
		t.Fatalf("AttachTransferStore m2: %v", err)
	}
	restored := transferInfoByID(t, m2.ListTransfers(""), runJob.ID)
	if restored.State != TransferFailed || !restored.Restored || !restored.Interrupted || !restored.Resume || restored.Target != "host.example" {
		t.Fatalf("restored interrupted upload = %+v", restored)
	}
	if got := transferInfoByID(t, m2.ListTransfers(""), cancelled.ID); got.State != TransferCancelled || got.Interrupted {
		t.Fatalf("restored cancelled transfer = %+v", got)
	}

	// 4) 错误目标主机的会话拒绝手动重试，且不会创建新任务。
	wrong, err := m2.Open(context.Background(), ssh.ResolveRequest{Target: "other.example"})
	if err != nil {
		t.Fatalf("Open wrong target: %v", err)
	}
	if _, err := m2.RetryTransferInSession(context.Background(), runJob.ID, wrong.ID); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("RetryTransferInSession wrong target error = %v, want ErrOperationFailed", err)
	}
	if _, err := m2.RetryTransferInSession(context.Background(), cancelled.ID, wrong.ID); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("RetryTransferInSession non-interrupted history error = %v, want ErrOperationFailed", err)
	}
	if _, err := m2.RetryTransferInSession(context.Background(), "transfer-404", wrong.ID); !errors.Is(err, ErrTransferNotFound) {
		t.Fatalf("RetryTransferInSession unknown transfer error = %v, want ErrTransferNotFound", err)
	}
	if len(m2.ListTransfers("")) != 2 {
		t.Fatalf("wrong-target retry created transfer: %+v", m2.ListTransfers(""))
	}
	if err := m2.CloseSession(wrong.ID); err != nil {
		t.Fatalf("CloseSession wrong: %v", err)
	}

	// 5) 同目标开启自动重试：自动创建新任务，从原断点续传并完成。
	right, err := m2.OpenWithOptions(context.Background(), ssh.ResolveRequest{Target: "host.example"}, OpenOptions{AutoRetry: true})
	if err != nil {
		t.Fatalf("OpenWithOptions right: %v", err)
	}
	var retried TransferInfo
	waitForCondition(t, 10*time.Second, "auto retry transfer creation", func() bool {
		for _, tr := range m2.ListTransfers("") {
			if !tr.Restored && tr.ID != runJob.ID && tr.ID != cancelled.ID {
				retried = tr
				return true
			}
		}
		return false
	})
	if retried.ID != "transfer-3" || retried.SessionID != right.ID || retried.Direction != DirectionUpload ||
		retried.RemotePath != remotePath || retried.LocalPath != localPath || !retried.Resume || retried.Restored || retried.Interrupted || retried.Target != "host.example" {
		t.Fatalf("auto retry transfer = %+v", retried)
	}
	if got := waitTransferDone(t, m2, retried.ID); got.State != TransferCompleted || got.BytesTransferred != size || got.Error != "" {
		t.Fatalf("auto retry transfer result = %+v", got)
	}
	if !strings.HasPrefix(retried.ID, "transfer-") {
		t.Fatalf("auto retry ID = %q", retried.ID)
	}
	if got := fileInode(t, remotePath); got != partInodeBefore {
		t.Fatalf("auto retry remote inode = %d, want resumed partial inode %d", got, partInodeBefore)
	}
	if got := sha256File(t, remotePath); got != wantLocalHash {
		t.Fatalf("auto retry remote hash = %s, want %s", got, wantLocalHash)
	}
	if _, err := os.Stat(partPath); !os.IsNotExist(err) {
		t.Fatalf("partial file after auto retry = %v, want removed", err)
	}
	if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
		t.Fatalf("partial meta after auto retry = %v, want removed", err)
	}
	// 历史记录仍保留且可手动识别，不修改原记录为完成。
	if got := transferInfoByID(t, m2.ListTransfers(""), runJob.ID); got.State != TransferFailed || !got.Restored || !got.Interrupted {
		t.Fatalf("history record after auto retry = %+v", got)
	}

	// 6) 同一内核进程再次打开同目标会话不会重复自动重试。
	again, err := m2.OpenWithOptions(context.Background(), ssh.ResolveRequest{Target: "host.example"}, OpenOptions{AutoRetry: true})
	if err != nil {
		t.Fatalf("OpenWithOptions again: %v", err)
	}
	_ = again
	time.Sleep(150 * time.Millisecond)
	all := m2.ListTransfers("")
	if len(all) != 3 {
		t.Fatalf("auto retry repeated: %+v", all)
	}

	// 7) 正确会话下手动重试历史中断记录也可行，仍沿用 resume。
	manual, err := m2.RetryTransferInSession(context.Background(), runJob.ID, right.ID)
	if err != nil {
		t.Fatalf("RetryTransferInSession right: %v", err)
	}
	if manual.ID == runJob.ID || manual.ID == retried.ID || manual.SessionID != right.ID || !manual.Resume || manual.Restored || manual.Interrupted || manual.Target != "host.example" {
		t.Fatalf("manual retry transfer = %+v", manual)
	}
	if got := waitTransferDone(t, m2, manual.ID); got.State != TransferCompleted {
		t.Fatalf("manual retry result = %+v", got)
	}
	if got := sha256File(t, remotePath); got != wantLocalHash {
		t.Fatalf("manual retry remote hash = %s", got)
	}
}

func TestRetryTransferLiveSessionValidation(t *testing.T) {
	env := newSFTPTestEnv(t)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	const size = 64 << 20
	localPath := sparseFileForTest(t, t.TempDir(), "live.bin", size)
	remotePath := filepath.Join(env.root, "live.bin")
	job, err := m.StartUploadWithOptions(context.Background(), info.ID, localPath, remotePath, TransferOptions{Overwrite: true, Resume: true})
	if err != nil {
		t.Fatalf("StartUploadWithOptions: %v", err)
	}
	waitForCondition(t, 10*time.Second, "live upload progress", func() bool {
		tr := transferByID(t, m, job.ID)
		return tr.State == TransferRunning && tr.BytesTransferred > 0
	})
	if _, err := m.RetryTransferInSession(context.Background(), job.ID, "sftp-other"); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("live retry explicit wrong session error = %v, want ErrOperationFailed", err)
	}
	if _, err := m.RetryTransferInSession(context.Background(), job.ID, info.ID); !errors.Is(err, ErrTransferActive) {
		t.Fatalf("live retry active error = %v, want ErrTransferActive", err)
	}
	if err := m.CancelTransfer(job.ID); err != nil {
		t.Fatalf("CancelTransfer: %v", err)
	}
	if got := waitTransferDone(t, m, job.ID); got.State != TransferCancelled {
		t.Fatalf("cancelled live job = %+v", got)
	}
	if _, err := m.RetryTransferInSession(context.Background(), job.ID, "sftp-other"); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("live cancelled retry wrong session error = %v, want ErrOperationFailed", err)
	}
	retried, err := m.RetryTransferInSession(context.Background(), job.ID, info.ID)
	if err != nil {
		t.Fatalf("live retry same session: %v", err)
	}
	if retried.ID == job.ID || retried.SessionID != info.ID || !retried.Resume || retried.Restored || retried.Interrupted || retried.Target != "host.example" {
		t.Fatalf("live retried transfer = %+v", retried)
	}
	if got := waitTransferDone(t, m, retried.ID); got.State != TransferCompleted || got.BytesTransferred != size {
		t.Fatalf("live retry result = %+v", got)
	}
}
