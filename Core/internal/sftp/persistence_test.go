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
	"dockmoor/core/internal/storage"
)

func openTestTransferStore(t *testing.T) *storage.Store {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "hosts.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func transferInfoByID(t *testing.T, items []TransferInfo, id string) TransferInfo {
	t.Helper()
	for _, tr := range items {
		if tr.ID == id {
			return tr
		}
	}
	t.Fatalf("transfer %s not found in %+v", id, items)
	return TransferInfo{}
}

func TestTransferPersistenceRestoreAfterRestart(t *testing.T) {
	env := newSFTPTestEnv(t)
	store := openTestTransferStore(t)
	m1 := NewManager(env.resolver, nil)
	if err := m1.AttachTransferStore(store); err != nil {
		t.Fatalf("AttachTransferStore m1: %v", err)
	}
	info, err := m1.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	localDir := t.TempDir()
	small := filepath.Join(localDir, "small.txt")
	if err := os.WriteFile(small, []byte("persisted-data"), 0o600); err != nil {
		t.Fatalf("write small: %v", err)
	}

	// 1) 完成的上传
	doneJob, err := m1.StartUpload(context.Background(), info.ID, small, filepath.Join(env.root, "persisted.txt"), false)
	if err != nil {
		t.Fatalf("StartUpload: %v", err)
	}
	if got := waitTransferDone(t, m1, doneJob.ID); got.State != TransferCompleted || got.BytesTransferred != 14 {
		t.Fatalf("completed upload = %+v", got)
	}

	// 2) 失败的下载（只读本地目录）
	readOnlyDir := filepath.Join(localDir, "ro")
	if err := os.Mkdir(readOnlyDir, 0o700); err != nil {
		t.Fatalf("mkdir ro: %v", err)
	}
	target := filepath.Join(readOnlyDir, "target.txt")
	if err := os.WriteFile(target, []byte("keep-me"), 0o600); err != nil {
		t.Fatalf("write target: %v", err)
	}
	if err := os.Chmod(readOnlyDir, 0o500); err != nil {
		t.Fatalf("chmod ro: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnlyDir, 0o700) })
	failJob, err := m1.StartDownload(context.Background(), info.ID, filepath.Join(env.root, "persisted.txt"), target, true)
	if err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	if got := waitTransferDone(t, m1, failJob.ID); got.State != TransferFailed {
		t.Fatalf("failed download = %+v", got)
	}

	// 3) 两个运行中 + 一个排队中任务，随后模拟内核关闭
	big1 := sparseFileForTest(t, localDir, "big1.bin", 64<<20)
	big2 := sparseFileForTest(t, localDir, "big2.bin", 64<<20)
	q3 := filepath.Join(localDir, "q3.txt")
	if err := os.WriteFile(q3, []byte("queued"), 0o600); err != nil {
		t.Fatalf("write q3: %v", err)
	}
	run1, err := m1.StartUpload(context.Background(), info.ID, big1, filepath.Join(env.root, "big1.bin"), false)
	if err != nil {
		t.Fatalf("StartUpload big1: %v", err)
	}
	run2, err := m1.StartUpload(context.Background(), info.ID, big2, filepath.Join(env.root, "big2.bin"), false)
	if err != nil {
		t.Fatalf("StartUpload big2: %v", err)
	}
	queued, err := m1.StartUpload(context.Background(), info.ID, q3, filepath.Join(env.root, "q3.txt"), false)
	if err != nil {
		t.Fatalf("StartUpload queued: %v", err)
	}
	if queued.State != TransferQueued {
		t.Fatalf("third upload state = %q, want queued", queued.State)
	}
	m1.Close()
	if _, err := m1.StartUpload(context.Background(), info.ID, small, filepath.Join(env.root, "x"), false); !errors.Is(err, ErrClosed) {
		t.Fatalf("StartUpload after Close = %v, want ErrClosed", err)
	}

	// 关闭时保留的持久化记录：完成/失败保持终态，运行/排队保持原状态等待下次启动标记中断。
	records, err := store.ListSFTPTransfers()
	if err != nil {
		t.Fatalf("ListSFTPTransfers: %v", err)
	}
	if len(records) != 5 {
		t.Fatalf("persisted records = %d, want 5: %+v", len(records), records)
	}
	recStates := map[string]string{}
	for _, rec := range records {
		recStates[rec.ID] = rec.State
	}
	if recStates[doneJob.ID] != TransferCompleted || recStates[failJob.ID] != TransferFailed ||
		recStates[run1.ID] != TransferRunning || recStates[run2.ID] != TransferRunning ||
		recStates[queued.ID] != TransferQueued {
		t.Fatalf("persisted states before reopen = %v", recStates)
	}

	// 重启后的新管理器挂载同一存储：恢复历史并中断任务标记失败。
	m2 := NewManager(env.resolver, nil)
	defer m2.Close()
	if err := m2.AttachTransferStore(store); err != nil {
		t.Fatalf("AttachTransferStore m2: %v", err)
	}
	all := m2.ListTransfers("")
	if len(all) != 5 {
		t.Fatalf("restored transfers = %d, want 5: %+v", len(all), all)
	}
	for _, tr := range all {
		if !tr.Restored {
			t.Fatalf("restored transfer not flagged: %+v", tr)
		}
	}
	if got := transferInfoByID(t, all, doneJob.ID); got.State != TransferCompleted || got.BytesTransferred != 14 || got.Error != "" || got.FinishedAt <= 0 || got.Interrupted || got.Target != "host.example" || got.Resume {
		t.Fatalf("restored completed = %+v", got)
	}
	if got := transferInfoByID(t, all, failJob.ID); got.State != TransferFailed || !strings.Contains(got.Error, "创建本地临时文件失败") || got.Interrupted || got.Target != "host.example" {
		t.Fatalf("restored failed = %+v", got)
	}
	for _, id := range []string{run1.ID, run2.ID, queued.ID} {
		got := transferInfoByID(t, all, id)
		if got.State != TransferFailed || !strings.Contains(got.Error, "内核已重启") || got.FinishedAt <= 0 {
			t.Fatalf("restored interrupted %s = %+v", id, got)
		}
		if !got.Interrupted || got.Target != "host.example" || got.Resume {
			t.Fatalf("restored interrupted metadata %s = %+v", id, got)
		}
	}
	if got := m2.ListTransfers("sftp-other"); len(got) != 5 {
		t.Fatalf("restored history should be visible regardless of session filter, got %+v", got)
	}
	records, err = store.ListSFTPTransfers()
	if err != nil {
		t.Fatalf("List after restore: %v", err)
	}
	for _, rec := range records {
		if rec.State == TransferRunning || rec.State == TransferQueued {
			t.Fatalf("interrupted record still active in storage: %+v", rec)
		}
	}
	if _, err := m2.RetryTransfer(context.Background(), failJob.ID); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("RetryTransfer restored error = %v, want ErrOperationFailed", err)
	}
	if _, err := m2.RetryTransfer(context.Background(), run1.ID); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("RetryTransfer restored interrupted without session error = %v, want ErrOperationFailed", err)
	}
	if _, err := m2.RetryTransferInSession(context.Background(), run1.ID, "sftp-missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RetryTransferInSession missing session error = %v, want ErrNotFound", err)
	}
	if err := m2.DismissTransfer(run1.ID); err != nil {
		t.Fatalf("DismissTransfer restored: %v", err)
	}
	if got := transferInfoByID(t, m2.ListTransfers(""), failJob.ID); got.ID != failJob.ID {
		t.Fatalf("unexpected restored list after dismiss: %+v", got)
	}
	if len(m2.ListTransfers("")) != 4 {
		t.Fatalf("restored list after dismiss = %+v", m2.ListTransfers(""))
	}

	// 新会话复用同一 session ID（sftp-1）时，新任务 ID 不能与历史冲突；关闭新会话不能删除历史。
	info2, err := m2.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open m2: %v", err)
	}
	if info2.ID != info.ID {
		t.Fatalf("test expects reused session id, got old=%q new=%q", info.ID, info2.ID)
	}
	newJob, err := m2.StartUpload(context.Background(), info2.ID, small, filepath.Join(env.root, "new.txt"), false)
	if err != nil {
		t.Fatalf("StartUpload m2: %v", err)
	}
	if newJob.ID != "transfer-6" {
		t.Fatalf("new transfer id = %q, want transfer-6", newJob.ID)
	}
	if got := waitTransferDone(t, m2, newJob.ID); got.State != TransferCompleted || got.Restored {
		t.Fatalf("new transfer after restore = %+v", got)
	}
	if err := m2.CloseSession(info2.ID); err != nil {
		t.Fatalf("CloseSession m2: %v", err)
	}
	remaining := m2.ListTransfers("")
	if len(remaining) != 4 {
		t.Fatalf("after CloseSession restored count = %d, want 4: %+v", len(remaining), remaining)
	}
	for _, tr := range remaining {
		if !tr.Restored || tr.ID == newJob.ID {
			t.Fatalf("unexpected transfer after CloseSession: %+v", tr)
		}
	}
	records, err = store.ListSFTPTransfers()
	if err != nil {
		t.Fatalf("List final: %v", err)
	}
	if len(records) != 4 {
		t.Fatalf("persisted records after CloseSession = %d, want 4", len(records))
	}
	for _, rec := range records {
		if rec.ID == newJob.ID {
			t.Fatalf("closed session live transfer record was not deleted: %+v", rec)
		}
	}
}

type failingTransferStore struct{}

func (failingTransferStore) SaveSFTPTransfer(storage.SFTPTransferRecord) error {
	return errors.New("disk full")
}
func (failingTransferStore) ListSFTPTransfers() ([]storage.SFTPTransferRecord, error) {
	return nil, nil
}
func (failingTransferStore) DeleteSFTPTransfer(string) error {
	return errors.New("disk full")
}

func TestTransferPersistenceFailureDoesNotBreakTransfers(t *testing.T) {
	env := newSFTPTestEnv(t)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	if err := m.AttachTransferStore(failingTransferStore{}); err != nil {
		t.Fatalf("AttachTransferStore fake: %v", err)
	}
	if err := m.AttachTransferStore(nil); err == nil {
		t.Fatal("AttachTransferStore(nil) should fail")
	}
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	local := filepath.Join(t.TempDir(), "ok.txt")
	if err := os.WriteFile(local, []byte("ok"), 0o600); err != nil {
		t.Fatalf("write local: %v", err)
	}
	job, err := m.StartUpload(context.Background(), info.ID, local, filepath.Join(env.root, "ok.txt"), false)
	if err != nil {
		t.Fatalf("StartUpload: %v", err)
	}
	if got := waitTransferDone(t, m, job.ID); got.State != TransferCompleted {
		t.Fatalf("transfer with failing store = %+v", got)
	}
	if err := m.DismissTransfer(job.ID); err != nil {
		t.Fatalf("DismissTransfer with failing store: %v", err)
	}
}
