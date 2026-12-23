//go:build !windows

package sftp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"dockmoor/core/internal/ssh"
)

func cancelRunningAfterProgress(t *testing.T, m *Manager, transferID string) TransferInfo {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		tr := transferByID(t, m, transferID)
		switch tr.State {
		case TransferCompleted:
			t.Fatalf("transfer %s completed before cancellation (bytes=%d)", transferID, tr.BytesTransferred)
		case TransferFailed:
			t.Fatalf("transfer %s failed before cancellation: %s", transferID, tr.Error)
		case TransferRunning:
			if tr.BytesTransferred > 0 {
				if err := m.CancelTransfer(transferID); err != nil {
					t.Fatalf("CancelTransfer %s: %v", transferID, err)
				}
				done := waitTransferDone(t, m, transferID)
				if done.State != TransferCancelled {
					t.Fatalf("transfer %s state after cancel = %s (bytes=%d, err=%s)", transferID, done.State, done.BytesTransferred, done.Error)
				}
				return done
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for progress on %s", transferID)
	return TransferInfo{}
}

func sha256File(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatalf("hash %s: %v", path, err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestDownloadResumeAfterCancelAndStalePartial(t *testing.T) {
	env := newSFTPTestEnv(t)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	const size = 64 << 20
	remote := sparseFileForTest(t, env.root, "resume-download.bin", size)
	localDir := t.TempDir()
	localPath := filepath.Join(localDir, "resume-download.bin")

	job, err := m.StartDownloadWithOptions(context.Background(), info.ID, remote, localPath, TransferOptions{Resume: true})
	if err != nil {
		t.Fatalf("StartDownloadWithOptions: %v", err)
	}
	cancelled := cancelRunningAfterProgress(t, m, job.ID)
	if cancelled.BytesTransferred <= 0 || cancelled.BytesTransferred >= size {
		t.Fatalf("cancelled progress = %d, want 0 < n < %d", cancelled.BytesTransferred, size)
	}
	partPath := downloadPartPath(localPath)
	metaPath := downloadMetaPath(partPath)
	partInfo, err := os.Stat(partPath)
	if err != nil {
		t.Fatalf("partial file missing after cancel: %v", err)
	}
	if partInfo.Size() <= 0 || partInfo.Size() >= size {
		t.Fatalf("partial size = %d, want partial", partInfo.Size())
	}
	if partInfo.Mode().Perm()&0o077 != 0 {
		t.Fatalf("partial mode = %v, want 0600", partInfo.Mode().Perm())
	}
	if _, err := os.Stat(metaPath); err != nil {
		t.Fatalf("resume meta missing after cancel: %v", err)
	}
	partInode := fileInode(t, partPath)
	if _, err := os.Stat(localPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("target exists before resume completes: %v", err)
	}

	// 重试沿用 resume 选项，应从部分文件偏移继续并完成。
	retried, err := m.RetryTransfer(context.Background(), job.ID)
	if err != nil {
		t.Fatalf("RetryTransfer: %v", err)
	}
	done := waitTransferDone(t, m, retried.ID)
	if done.State != TransferCompleted || done.BytesTransferred != size || done.TotalBytes != size {
		t.Fatalf("resumed download = %+v", done)
	}
	if got, want := sha256File(t, localPath), sha256File(t, remote); got != want {
		t.Fatalf("resumed content hash = %s, want %s", got, want)
	}
	if got := fileInode(t, localPath); got != partInode {
		t.Fatalf("resumed download inode = %d, want original partial inode %d", got, partInode)
	}
	if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial file remains after completion: %v", err)
	}
	if _, err := os.Stat(metaPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("meta file remains after completion: %v", err)
	}

	// 远端内容/大小变化后，旧断点必须被丢弃并重新下载。
	staleLocal := filepath.Join(localDir, "stale-download.bin")
	stalePart := downloadPartPath(staleLocal)
	staleMeta := downloadMetaPath(stalePart)
	if err := os.WriteFile(stalePart, []byte("stale-partial"), 0o600); err != nil {
		t.Fatalf("write stale partial: %v", err)
	}
	badMeta, _ := json.Marshal(downloadResumeMeta{RemotePath: remote, RemoteSize: 11, RemoteModTime: 1})
	if err := os.WriteFile(staleMeta, badMeta, 0o600); err != nil {
		t.Fatalf("write stale meta: %v", err)
	}
	freshRemote := filepath.Join(env.root, "fresh-download.txt")
	if err := os.WriteFile(freshRemote, []byte("fresh-remote-content"), 0o600); err != nil {
		t.Fatalf("write fresh remote: %v", err)
	}
	// 让 stale 路径对应新远端路径但元数据仍不匹配。
	if err := os.WriteFile(staleMeta, mustJSON(t, downloadResumeMeta{
		RemotePath:    freshRemote,
		RemoteSize:    999,
		RemoteModTime: 1,
	}), 0o600); err != nil {
		t.Fatalf("write stale meta 2: %v", err)
	}
	freshJob, err := m.StartDownloadWithOptions(context.Background(), info.ID, freshRemote, staleLocal, TransferOptions{Resume: true})
	if err != nil {
		t.Fatalf("StartDownloadWithOptions fresh: %v", err)
	}
	if done = waitTransferDone(t, m, freshJob.ID); done.State != TransferCompleted {
		t.Fatalf("fresh download = %+v", done)
	}
	if content, err := os.ReadFile(staleLocal); err != nil || string(content) != "fresh-remote-content" {
		t.Fatalf("fresh content = %q, err=%v", content, err)
	}
	if _, err := os.Stat(stalePart); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale part remains: %v", err)
	}
	if _, err := os.Stat(staleMeta); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale meta remains: %v", err)
	}
}

func TestUploadResumeAfterCancelAndLocalChange(t *testing.T) {
	env := newSFTPTestEnv(t)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	const size = 64 << 20
	localDir := t.TempDir()
	localPath := sparseFileForTest(t, localDir, "resume-upload.bin", size)
	remotePath := filepath.Join(env.root, "resume-upload.bin")
	partPath, metaPath := uploadResumePaths(env.root, remotePath)

	job, err := m.StartUploadWithOptions(context.Background(), info.ID, localPath, remotePath, TransferOptions{Resume: true})
	if err != nil {
		t.Fatalf("StartUploadWithOptions: %v", err)
	}
	cancelled := cancelRunningAfterProgress(t, m, job.ID)
	if cancelled.BytesTransferred <= 0 || cancelled.BytesTransferred >= size {
		t.Fatalf("cancelled upload progress = %d, want partial", cancelled.BytesTransferred)
	}
	partInfo, err := os.Stat(partPath)
	if err != nil {
		t.Fatalf("remote partial missing after cancel: %v", err)
	}
	if partInfo.Size() <= 0 || partInfo.Size() >= size {
		t.Fatalf("remote partial size = %d, want partial", partInfo.Size())
	}
	if _, err := os.Stat(metaPath); err != nil {
		t.Fatalf("remote meta missing after cancel: %v", err)
	}
	partInode := fileInode(t, partPath)
	if _, err := os.Stat(remotePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remote target exists before resume completes: %v", err)
	}

	// 重试沿用 resume 选项，继续写远端部分文件并原子提交。
	retried, err := m.RetryTransfer(context.Background(), job.ID)
	if err != nil {
		t.Fatalf("RetryTransfer: %v", err)
	}
	done := waitTransferDone(t, m, retried.ID)
	if done.State != TransferCompleted || done.BytesTransferred != size || done.TotalBytes != size {
		t.Fatalf("resumed upload = %+v", done)
	}
	if got, want := sha256File(t, remotePath), sha256File(t, localPath); got != want {
		t.Fatalf("resumed upload hash = %s, want %s", got, want)
	}
	if got := fileInode(t, remotePath); got != partInode {
		t.Fatalf("resumed upload inode = %d, want original remote partial inode %d", got, partInode)
	}
	if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remote partial remains after completion: %v", err)
	}
	if _, err := os.Stat(metaPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remote meta remains after completion: %v", err)
	}

	// 本地文件变化后，旧断点元数据失效，应丢弃远端部分文件并从头上传。
	staleLocal := filepath.Join(localDir, "stale-upload.txt")
	if err := os.WriteFile(staleLocal, []byte("new-local-content"), 0o600); err != nil {
		t.Fatalf("write stale local: %v", err)
	}
	staleRemote := filepath.Join(env.root, "stale-upload.txt")
	stalePart, staleMeta := uploadResumePaths(env.root, staleRemote)
	if err := os.WriteFile(stalePart, []byte("stale-remote-part"), 0o600); err != nil {
		t.Fatalf("write stale remote partial: %v", err)
	}
	staleMetaData, _ := json.Marshal(uploadResumeMeta{RemotePath: staleRemote, LocalSize: 1, LocalModTime: 1})
	if err := os.WriteFile(staleMeta, staleMetaData, 0o600); err != nil {
		t.Fatalf("write stale remote meta: %v", err)
	}
	freshJob, err := m.StartUploadWithOptions(context.Background(), info.ID, staleLocal, staleRemote, TransferOptions{Resume: true})
	if err != nil {
		t.Fatalf("StartUploadWithOptions fresh: %v", err)
	}
	if done = waitTransferDone(t, m, freshJob.ID); done.State != TransferCompleted {
		t.Fatalf("fresh upload = %+v", done)
	}
	if content, err := os.ReadFile(staleRemote); err != nil || string(content) != "new-local-content" {
		t.Fatalf("fresh upload content = %q, err=%v", content, err)
	}
	matches, _ := filepath.Glob(filepath.Join(env.root, ".dockmoor-upload-*"))
	for _, match := range matches {
		if strings.HasSuffix(match, ".part") || strings.HasSuffix(match, ".meta") {
			t.Fatalf("leftover resumable metadata/temp: %s", match)
		}
	}
}

func fileInode(t *testing.T, path string) uint64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("stat %s has no syscall.Stat_t", path)
	}
	return uint64(stat.Ino)
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

func TestDownloadResumeMetaRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.meta")
	meta := downloadResumeMeta{RemotePath: "/remote/file.bin", RemoteSize: 123, RemoteModTime: 456}
	targetData, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal target meta: %v", err)
	}
	if err := os.WriteFile(target, targetData, 0o644); err != nil {
		t.Fatalf("WriteFile target: %v", err)
	}
	if err := os.Chmod(target, 0o644); err != nil {
		t.Fatalf("Chmod target: %v", err)
	}
	link := downloadMetaPath(filepath.Join(dir, ".dockmoor-download-part.part"))
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("os.Symlink unavailable: %v", err)
	}
	if _, ok := readDownloadResumeMeta(link); ok {
		t.Fatal("readDownloadResumeMeta() followed symlink, want rejection")
	}
	err = writeDownloadResumeMeta(link, downloadResumeMeta{RemotePath: "/changed", RemoteSize: 1, RemoteModTime: 2})
	if err == nil {
		t.Fatal("writeDownloadResumeMeta() followed symlink, want error")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != string(targetData) {
		t.Fatalf("target content changed: %q err=%v", data, err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("Stat target: %v", err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("target permissions changed to %o, want 0644", info.Mode().Perm())
	}
}
