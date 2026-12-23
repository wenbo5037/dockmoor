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

func TestMkdirRenameRemoveFlow(t *testing.T) {
	env := newSFTPTestEnv(t)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx := context.Background()

	// 新建目录与重复/父目录缺失校验。
	newDir := filepath.Join(env.root, "newdir")
	if err := m.Mkdir(ctx, info.ID, newDir); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if fi, err := os.Stat(newDir); err != nil || !fi.IsDir() {
		t.Fatalf("created dir stat = %v, err=%v", fi, err)
	}
	if err := m.Mkdir(ctx, info.ID, newDir); !errors.Is(err, ErrOperationFailed) || !strings.Contains(err.Error(), "目标已存在") {
		t.Fatalf("duplicate Mkdir error = %v", err)
	}
	if err := m.Mkdir(ctx, info.ID, filepath.Join(env.root, "no-parent", "child")); !errors.Is(err, ErrOperationFailed) || !strings.Contains(err.Error(), "父目录不存在") {
		t.Fatalf("missing parent Mkdir error = %v", err)
	}

	// 路径校验：相对路径、根目录、. / .. 段均拒绝。
	for _, bad := range []string{"relative/dir", "/", env.root + "/./x", env.root + "/a/../b"} {
		if err := m.Mkdir(ctx, info.ID, bad); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Mkdir(%q) error = %v, want ErrInvalidPath", bad, err)
		}
	}
	if err := m.Remove(ctx, info.ID, "/", true); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Remove root error = %v, want ErrInvalidPath", err)
	}
	if err := m.Mkdir(ctx, "sftp-404", newDir); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown session error = %v, want ErrNotFound", err)
	}

	// 重命名文件；目标已存在时拒绝覆盖。
	aPath := filepath.Join(env.root, "a.txt")
	bPath := filepath.Join(env.root, "b.txt")
	cPath := filepath.Join(env.root, "c.txt")
	write := func(p, content string) {
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	write(aPath, "aaa")
	write(cPath, "ccc")
	if err := m.Rename(ctx, info.ID, aPath, bPath); err != nil {
		t.Fatalf("Rename file: %v", err)
	}
	if _, err := os.Stat(aPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old path still exists: %v", err)
	}
	if data, err := os.ReadFile(bPath); err != nil || string(data) != "aaa" {
		t.Fatalf("renamed file = %q, err=%v", data, err)
	}
	if err := m.Rename(ctx, info.ID, bPath, cPath); !errors.Is(err, ErrOperationFailed) || !strings.Contains(err.Error(), "目标已存在") {
		t.Fatalf("rename onto existing error = %v", err)
	}
	if data, _ := os.ReadFile(cPath); string(data) != "ccc" {
		t.Fatalf("existing target was modified: %q", data)
	}
	if err := m.Rename(ctx, info.ID, bPath, bPath); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("rename same path error = %v", err)
	}
	if err := m.Rename(ctx, info.ID, filepath.Join(env.root, "missing.txt"), filepath.Join(env.root, "x.txt")); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("rename missing source error = %v", err)
	}
	if err := m.Rename(ctx, info.ID, aPath, "/tmp/../x.txt"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("rename traversal error = %v", err)
	}

	// 重命名目录；禁止移动到自身子目录。
	renamedDir := filepath.Join(env.root, "newdir2")
	if err := m.Rename(ctx, info.ID, newDir, renamedDir); err != nil {
		t.Fatalf("Rename dir: %v", err)
	}
	if err := m.Rename(ctx, info.ID, renamedDir, filepath.Join(renamedDir, "sub")); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("rename dir into itself error = %v", err)
	}
	if err := m.Remove(ctx, info.ID, renamedDir, false); err != nil {
		t.Fatalf("Remove empty dir: %v", err)
	}

	// 删除文件。
	if err := m.Remove(ctx, info.ID, bPath, false); err != nil {
		t.Fatalf("Remove file: %v", err)
	}
	if _, err := os.Stat(bPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file still exists after Remove: %v", err)
	}
	if err := m.Remove(ctx, info.ID, bPath, false); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("Remove missing error = %v", err)
	}

	// 非空目录：recursive=false 拒绝且保留目录；recursive=true 递归删除。
	tree := filepath.Join(env.root, "tree")
	if err := os.MkdirAll(filepath.Join(tree, "nested"), 0o700); err != nil {
		t.Fatalf("mkdir tree: %v", err)
	}
	write(filepath.Join(tree, "nested", "deep.txt"), "deep")
	write(filepath.Join(tree, "top.txt"), "top")
	if err := m.Remove(ctx, info.ID, tree, false); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("Remove non-empty dir error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(tree, "top.txt")); err != nil {
		t.Fatalf("non-empty dir was modified: %v", err)
	}
	if err := m.Remove(ctx, info.ID, tree, true); err != nil {
		t.Fatalf("Remove tree: %v", err)
	}
	if _, err := os.Lstat(tree); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("tree still exists: %v", err)
	}
}

func TestRemoveDoesNotFollowSymlinks(t *testing.T) {
	env := newSFTPTestEnv(t)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	outsideDir := filepath.Join(env.dir, "outside-dir")
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatalf("mkdir outside: %v", err)
	}
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}

	tree := filepath.Join(env.root, "tree-links")
	if err := os.MkdirAll(tree, 0o700); err != nil {
		t.Fatalf("mkdir tree: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(tree, "link-dir")); err != nil {
		t.Fatalf("symlink dir: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(tree, "link-file")); err != nil {
		t.Fatalf("symlink file: %v", err)
	}
	if err := m.Remove(context.Background(), info.ID, tree, true); err != nil {
		t.Fatalf("Remove tree with symlinks: %v", err)
	}
	if _, err := os.Lstat(tree); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("tree still exists: %v", err)
	}
	if data, err := os.ReadFile(outsideFile); err != nil || string(data) != "keep" {
		t.Fatalf("symlink target was modified: %q, err=%v", data, err)
	}

	// 单独删除符号链接只移除链接本身。
	single := filepath.Join(env.root, "single-link")
	if err := os.Symlink(outsideFile, single); err != nil {
		t.Fatalf("symlink single: %v", err)
	}
	if err := m.Remove(context.Background(), info.ID, single, true); err != nil {
		t.Fatalf("Remove symlink: %v", err)
	}
	if _, err := os.Lstat(single); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("symlink still exists: %v", err)
	}
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("symlink target missing: %v", err)
	}
}

func TestOperationPermissionError(t *testing.T) {
	env := newSFTPTestEnv(t)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx := context.Background()

	readonly := filepath.Join(env.root, "readonly")
	if err := os.MkdirAll(readonly, 0o700); err != nil {
		t.Fatalf("mkdir readonly: %v", err)
	}
	inside := filepath.Join(readonly, "inside.txt")
	if err := os.WriteFile(inside, []byte("x"), 0o600); err != nil {
		t.Fatalf("write inside: %v", err)
	}
	source := filepath.Join(env.root, "source.txt")
	if err := os.WriteFile(source, []byte("s"), 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}
	if err := os.Chmod(readonly, 0o500); err != nil {
		t.Fatalf("chmod readonly: %v", err)
	}
	defer func() { _ = os.Chmod(readonly, 0o700) }()

	assertPermission := func(label string, err error) {
		t.Helper()
		if !errors.Is(err, ErrOperationFailed) || !strings.Contains(err.Error(), "权限不足") {
			t.Fatalf("%s error = %v, want ErrOperationFailed with 权限不足", label, err)
		}
	}
	assertPermission("Mkdir in readonly", m.Mkdir(ctx, info.ID, filepath.Join(readonly, "sub")))
	assertPermission("Remove in readonly", m.Remove(ctx, info.ID, inside, false))
	// OpenSSH sftp-server 对不可写目录中的 rename 可能返回通用失败而非 permission denied。
	if err := m.Rename(ctx, info.ID, source, filepath.Join(readonly, "moved.txt")); !errors.Is(err, ErrOperationFailed) ||
		(!strings.Contains(err.Error(), "权限不足") && !strings.Contains(err.Error(), "远端服务器拒绝操作")) {
		t.Fatalf("Rename into readonly error = %v", err)
	}
	if data, err := os.ReadFile(inside); err != nil || string(data) != "x" {
		t.Fatalf("readonly file should remain: %q, err=%v", data, err)
	}
}

func TestRemoveDepthLimit(t *testing.T) {
	env := newSFTPTestEnv(t)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	root := filepath.Join(env.root, "deep")
	dir := root
	for i := 0; i <= maxRemoveDepth+1; i++ {
		dir = filepath.Join(dir, "d")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir deep tree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "leaf.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write leaf: %v", err)
	}
	err = m.Remove(context.Background(), info.ID, root, true)
	if !errors.Is(err, ErrOperationFailed) || !strings.Contains(err.Error(), "目录层级超过上限") {
		t.Fatalf("Remove deep tree error = %v", err)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatalf("cleanup deep tree: %v", err)
	}
}
