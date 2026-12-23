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

func mustWriteTestFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatalf("mkdir parent %s: %v", p, err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func TestRecursiveDirectoryDownloadFlow(t *testing.T) {
	env := newSFTPTestEnv(t)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	remoteTree := filepath.Join(env.root, "tree")
	mustWriteTestFile(t, filepath.Join(remoteTree, "a.txt"), "alpha")
	mustWriteTestFile(t, filepath.Join(remoteTree, "sub", "b.txt"), "bravo!")
	if err := os.MkdirAll(filepath.Join(remoteTree, "empty"), 0o700); err != nil {
		t.Fatalf("mkdir empty: %v", err)
	}
	localTarget := filepath.Join(t.TempDir(), "out")

	jobs, err := m.StartDirectoryDownload(context.Background(), info.ID, remoteTree, localTarget, false)
	if err != nil {
		t.Fatalf("StartDirectoryDownload: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("jobs len = %d, want 2 (%+v)", len(jobs), jobs)
	}
	names := map[string]bool{}
	for _, job := range jobs {
		names[job.Name] = true
		if job.Direction != DirectionDownload {
			t.Fatalf("job direction = %q", job.Direction)
		}
		if done := waitTransferDone(t, m, job.ID); done.State != TransferCompleted || done.Error != "" {
			t.Fatalf("download task %s result = %+v", job.Name, done)
		}
	}
	if !names["a.txt"] || !names["sub/b.txt"] {
		t.Fatalf("job names = %v", names)
	}
	if data, err := os.ReadFile(filepath.Join(localTarget, "a.txt")); err != nil || string(data) != "alpha" {
		t.Fatalf("a.txt = %q, err=%v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(localTarget, "sub", "b.txt")); err != nil || string(data) != "bravo!" {
		t.Fatalf("sub/b.txt = %q, err=%v", data, err)
	}
	if fi, err := os.Stat(filepath.Join(localTarget, "sub")); err != nil || !fi.IsDir() {
		t.Fatalf("sub dir missing: %v, %v", fi, err)
	}
	if fi, err := os.Stat(filepath.Join(localTarget, "empty")); err != nil || !fi.IsDir() {
		t.Fatalf("empty dir missing: %v, %v", fi, err)
	}
	if fi, err := os.Stat(filepath.Join(localTarget, "a.txt")); err != nil || fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("a.txt mode = %v, err=%v", fi, err)
	}

	// overwrite=false 时任一目标文件已存在：预检失败且不新增任务。
	before := len(m.ListTransfers(info.ID))
	if _, err := m.StartDirectoryDownload(context.Background(), info.ID, remoteTree, localTarget, false); !errors.Is(err, ErrTargetExists) {
		t.Fatalf("existing target error = %v, want ErrTargetExists", err)
	}
	if after := len(m.ListTransfers(info.ID)); after != before {
		t.Fatalf("failed precheck created transfers: before=%d after=%d", before, after)
	}

	// overwrite=true 覆盖已有文件。
	mustWriteTestFile(t, filepath.Join(remoteTree, "sub", "b.txt"), "bravo-v2")
	jobs, err = m.StartDirectoryDownload(context.Background(), info.ID, remoteTree, localTarget, true)
	if err != nil {
		t.Fatalf("StartDirectoryDownload overwrite: %v", err)
	}
	for _, job := range jobs {
		if done := waitTransferDone(t, m, job.ID); done.State != TransferCompleted {
			t.Fatalf("overwrite task %s = %+v", job.Name, done)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(localTarget, "sub", "b.txt")); string(data) != "bravo-v2" {
		t.Fatalf("overwritten sub/b.txt = %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(localTarget, "a.txt")); string(data) != "alpha" {
		t.Fatalf("untouched a.txt = %q", data)
	}

	// 错误场景：符号链接、非目录、根目录、本地目标冲突。
	link := filepath.Join(remoteTree, "link")
	if err := os.Symlink("a.txt", link); err != nil {
		t.Fatalf("symlink remote: %v", err)
	}
	if _, err := m.StartDirectoryDownload(context.Background(), info.ID, remoteTree, filepath.Join(t.TempDir(), "x"), false); !errors.Is(err, ErrOperationFailed) || !strings.Contains(err.Error(), "符号链接") {
		t.Fatalf("remote symlink error = %v", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatalf("remove symlink: %v", err)
	}
	if _, err := m.StartDirectoryDownload(context.Background(), info.ID, filepath.Join(env.root, "zeta.txt"), filepath.Join(t.TempDir(), "x"), false); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("remote file source error = %v", err)
	}
	if _, err := m.StartDirectoryDownload(context.Background(), info.ID, "/", filepath.Join(t.TempDir(), "x"), false); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("remote root error = %v", err)
	}
	if _, err := m.StartDirectoryDownload(context.Background(), info.ID, remoteTree, "/", false); !errors.Is(err, ErrInvalidLocalPath) {
		t.Fatalf("local root error = %v", err)
	}
	if _, err := m.StartDirectoryDownload(context.Background(), info.ID, remoteTree, filepath.Join(t.TempDir(), "no-parent", "x"), false); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("missing local parent error = %v", err)
	}
	localFile := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(localFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("write local file: %v", err)
	}
	if _, err := m.StartDirectoryDownload(context.Background(), info.ID, remoteTree, localFile, true); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("local file target error = %v", err)
	}
	localLink := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(localFile, localLink); err != nil {
		t.Fatalf("symlink local: %v", err)
	}
	if _, err := m.StartDirectoryDownload(context.Background(), info.ID, remoteTree, localLink, true); !errors.Is(err, ErrInvalidLocalPath) {
		t.Fatalf("local symlink target error = %v", err)
	}
}

func TestRecursiveDirectoryUploadFlow(t *testing.T) {
	env := newSFTPTestEnv(t)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	localTree := filepath.Join(t.TempDir(), "src")
	mustWriteTestFile(t, filepath.Join(localTree, "a.txt"), "alpha")
	mustWriteTestFile(t, filepath.Join(localTree, "sub", "b.txt"), "bravo!")
	if err := os.MkdirAll(filepath.Join(localTree, "empty"), 0o700); err != nil {
		t.Fatalf("mkdir empty: %v", err)
	}
	remoteTarget := filepath.Join(env.root, "uploaded")

	jobs, err := m.StartDirectoryUpload(context.Background(), info.ID, localTree, remoteTarget, false)
	if err != nil {
		t.Fatalf("StartDirectoryUpload: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("jobs len = %d, want 2 (%+v)", len(jobs), jobs)
	}
	names := map[string]bool{}
	for _, job := range jobs {
		names[job.Name] = true
		if job.Direction != DirectionUpload {
			t.Fatalf("job direction = %q", job.Direction)
		}
		if done := waitTransferDone(t, m, job.ID); done.State != TransferCompleted || done.Error != "" {
			t.Fatalf("upload task %s result = %+v", job.Name, done)
		}
	}
	if !names["a.txt"] || !names["sub/b.txt"] {
		t.Fatalf("job names = %v", names)
	}
	if data, err := os.ReadFile(filepath.Join(remoteTarget, "a.txt")); err != nil || string(data) != "alpha" {
		t.Fatalf("remote a.txt = %q, err=%v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(remoteTarget, "sub", "b.txt")); err != nil || string(data) != "bravo!" {
		t.Fatalf("remote sub/b.txt = %q, err=%v", data, err)
	}
	if fi, err := os.Stat(filepath.Join(remoteTarget, "empty")); err != nil || !fi.IsDir() {
		t.Fatalf("remote empty dir missing: %v, %v", fi, err)
	}
	if temps := remoteTempFiles(t, remoteTarget); len(temps) != 0 {
		t.Fatalf("leftover upload temps: %v", temps)
	}

	// overwrite=false 遇到已存在远端文件：ErrTargetExists 且不新增任务。
	before := len(m.ListTransfers(info.ID))
	if _, err := m.StartDirectoryUpload(context.Background(), info.ID, localTree, remoteTarget, false); !errors.Is(err, ErrTargetExists) {
		t.Fatalf("existing remote error = %v, want ErrTargetExists", err)
	}
	if after := len(m.ListTransfers(info.ID)); after != before {
		t.Fatalf("failed upload precheck created transfers: before=%d after=%d", before, after)
	}

	// overwrite=true 覆盖同名文件。
	mustWriteTestFile(t, filepath.Join(localTree, "sub", "b.txt"), "bravo-v2")
	jobs, err = m.StartDirectoryUpload(context.Background(), info.ID, localTree, remoteTarget, true)
	if err != nil {
		t.Fatalf("StartDirectoryUpload overwrite: %v", err)
	}
	for _, job := range jobs {
		if done := waitTransferDone(t, m, job.ID); done.State != TransferCompleted {
			t.Fatalf("overwrite upload %s = %+v", job.Name, done)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(remoteTarget, "sub", "b.txt")); string(data) != "bravo-v2" {
		t.Fatalf("overwritten remote sub/b.txt = %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(remoteTarget, "a.txt")); string(data) != "alpha" {
		t.Fatalf("untouched remote a.txt = %q", data)
	}
	if temps := remoteTempFiles(t, remoteTarget); len(temps) != 0 {
		t.Fatalf("leftover upload temps after overwrite: %v", temps)
	}

	// 空目录上传/下载：创建目录但不产生任务。
	emptyLocal := filepath.Join(t.TempDir(), "emptydir")
	if err := os.Mkdir(emptyLocal, 0o700); err != nil {
		t.Fatalf("mkdir emptydir: %v", err)
	}
	emptyRemote := filepath.Join(env.root, "remote-empty")
	jobs, err = m.StartDirectoryUpload(context.Background(), info.ID, emptyLocal, emptyRemote, false)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("empty dir upload = (%+v, %v)", jobs, err)
	}
	if fi, err := os.Stat(emptyRemote); err != nil || !fi.IsDir() {
		t.Fatalf("empty remote dir not created: %v, %v", fi, err)
	}
	emptyTarget := filepath.Join(t.TempDir(), "downloaded-empty")
	jobs, err = m.StartDirectoryDownload(context.Background(), info.ID, emptyRemote, emptyTarget, false)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("empty dir download = (%+v, %v)", jobs, err)
	}
	if fi, err := os.Stat(emptyTarget); err != nil || !fi.IsDir() {
		t.Fatalf("empty local dir not created: %v, %v", fi, err)
	}

	// 错误场景。
	if _, err := m.StartDirectoryUpload(context.Background(), info.ID, filepath.Join(env.root, "zeta.txt"), filepath.Join(env.root, "x"), false); !errors.Is(err, ErrInvalidLocalPath) {
		t.Fatalf("local file source error = %v", err)
	}
	if _, err := m.StartDirectoryUpload(context.Background(), info.ID, "/", filepath.Join(env.root, "x"), false); !errors.Is(err, ErrInvalidLocalPath) {
		t.Fatalf("local root source error = %v", err)
	}
	if _, err := m.StartDirectoryUpload(context.Background(), info.ID, localTree, "/", false); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("remote root target error = %v", err)
	}
	if _, err := m.StartDirectoryUpload(context.Background(), info.ID, localTree, filepath.Join(env.root, "no-parent", "up"), false); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("missing remote parent error = %v", err)
	}
	if _, err := m.StartDirectoryUpload(context.Background(), info.ID, localTree, filepath.Join(remoteTarget, "a.txt"), true); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("remote file target error = %v", err)
	}
	// 本地目录内符号链接拒绝。
	linkTree := filepath.Join(t.TempDir(), "links")
	mustWriteTestFile(t, filepath.Join(linkTree, "a.txt"), "a")
	if err := os.Symlink("a.txt", filepath.Join(linkTree, "link")); err != nil {
		t.Fatalf("symlink local tree: %v", err)
	}
	if _, err := m.StartDirectoryUpload(context.Background(), info.ID, linkTree, filepath.Join(env.root, "links-up"), false); !errors.Is(err, ErrOperationFailed) || !strings.Contains(err.Error(), "符号链接") {
		t.Fatalf("local tree symlink error = %v", err)
	}
	// 本地目录根本身是符号链接。
	rootLink := filepath.Join(t.TempDir(), "root-link")
	if err := os.Symlink(localTree, rootLink); err != nil {
		t.Fatalf("symlink local root: %v", err)
	}
	if _, err := m.StartDirectoryUpload(context.Background(), info.ID, rootLink, filepath.Join(env.root, "root-link-up"), false); !errors.Is(err, ErrInvalidLocalPath) {
		t.Fatalf("local root symlink error = %v", err)
	}
	// 远端同名目录位置被文件占用。
	conflict := filepath.Join(env.root, "conflict")
	if err := os.Mkdir(conflict, 0o700); err != nil {
		t.Fatalf("mkdir conflict: %v", err)
	}
	if err := os.WriteFile(filepath.Join(conflict, "sub"), []byte("file"), 0o600); err != nil {
		t.Fatalf("write conflict file: %v", err)
	}
	if _, err := m.StartDirectoryUpload(context.Background(), info.ID, localTree, conflict, true); !errors.Is(err, ErrOperationFailed) || !strings.Contains(err.Error(), "同名文件") {
		t.Fatalf("remote dir conflict error = %v", err)
	}
	// 本地目录深度上限。
	deep := filepath.Join(t.TempDir(), "deep")
	dir := deep
	for i := 0; i < maxTreeDepth+2; i++ {
		dir = filepath.Join(dir, "d")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir deep: %v", err)
	}
	if _, err := m.StartDirectoryUpload(context.Background(), info.ID, deep, filepath.Join(env.root, "too-deep"), false); !errors.Is(err, ErrOperationFailed) || !strings.Contains(err.Error(), "层级超过上限") {
		t.Fatalf("deep tree error = %v", err)
	}
}
