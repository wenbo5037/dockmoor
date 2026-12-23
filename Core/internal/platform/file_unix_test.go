//go:build !windows

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWritePrivateFileNoFollowRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chmod(target, 0o644); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("os.Symlink unavailable: %v", err)
	}
	if err := writePrivateFileNoFollow(link); err == nil {
		t.Fatal("writePrivateFileNoFollow() on symlink returned nil error, want error")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("Stat target: %v", err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("target permissions changed to %o, want 0644", info.Mode().Perm())
	}
}

func TestWritePrivateFileNoFollowTightensAndKeepsContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private.dat")
	if err := os.WriteFile(path, []byte("keep-me"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	if err := writePrivateFileNoFollow(path); err != nil {
		t.Fatalf("writePrivateFileNoFollow() error: %v", err)
	}
	assertPerm(t, path, 0o600)
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "keep-me" {
		t.Fatalf("content = %q err=%v, want keep-me", content, err)
	}
}

func TestWritePrivateFileNoFollowRejectsDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "subdir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := writePrivateFileNoFollow(dir); err == nil {
		t.Fatal("writePrivateFileNoFollow() on directory returned nil error, want error")
	}
}

func TestChmodPrivateDirNoFollowRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := os.Chmod(target, 0o755); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("os.Symlink unavailable: %v", err)
	}
	if err := chmodPrivateDirNoFollow(link); err == nil {
		t.Fatal("chmodPrivateDirNoFollow() on symlink returned nil error, want error")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("Stat target: %v", err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("target permissions changed to %o, want 0755", info.Mode().Perm())
	}
}

func TestChmodPrivateDirNoFollowTightens(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	if err := chmodPrivateDirNoFollow(dir); err != nil {
		t.Fatalf("chmodPrivateDirNoFollow() error: %v", err)
	}
	assertPerm(t, dir, 0o700)
}

func TestOpenPrivateFileNoFollowRejectsSymlinkAndLeavesTarget(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chmod(target, 0o644); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("os.Symlink unavailable: %v", err)
	}
	if _, err := OpenPrivateFileNoFollow(link, os.O_WRONLY, 0o600); err == nil {
		t.Fatal("OpenPrivateFileNoFollow() on symlink returned nil error, want error")
	}
	if _, err := OpenPrivateFileNoFollow(link, os.O_RDONLY, 0); err == nil {
		t.Fatal("OpenPrivateFileNoFollow(readonly) on symlink returned nil error, want error")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("Stat target: %v", err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("target permissions changed to %o, want 0644", info.Mode().Perm())
	}
}

func TestOpenPrivateFileNoFollowReadOnlyKeepsMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.bin")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	file, err := OpenPrivateFileNoFollow(path, os.O_RDONLY, 0)
	if err != nil {
		t.Fatalf("OpenPrivateFileNoFollow(readonly): %v", err)
	}
	_ = file.Close()
	assertPerm(t, path, 0o644)
}

func TestOpenPrivateFileNoFollowCreateAndTighten(t *testing.T) {
	dir := t.TempDir()
	created := filepath.Join(dir, "created.dat")
	file, err := OpenPrivateFileNoFollow(created, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatalf("OpenPrivateFileNoFollow(create): %v", err)
	}
	if _, err := file.WriteString("x"); err != nil {
		t.Fatalf("WriteString: %v", err)
	}
	_ = file.Close()
	assertPerm(t, created, 0o600)

	existing := filepath.Join(dir, "existing.dat")
	if err := os.WriteFile(existing, []byte("old"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chmod(existing, 0o644); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	file, err = OpenPrivateFileNoFollow(existing, os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("OpenPrivateFileNoFollow(write): %v", err)
	}
	_ = file.Close()
	assertPerm(t, existing, 0o600)
	data, err := os.ReadFile(existing)
	if err != nil || string(data) != "old" {
		t.Fatalf("content = %q err=%v, want old", data, err)
	}
}
