package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSystemName(t *testing.T) {
	got := System().Name()
	if got != runtime.GOOS {
		t.Fatalf("System().Name() = %q, want %q", got, runtime.GOOS)
	}
}

func TestSystemPaths(t *testing.T) {
	p := System()

	support, err := p.AppSupportDir()
	if err != nil {
		t.Fatalf("AppSupportDir() error: %v", err)
	}
	if !filepath.IsAbs(support) {
		t.Fatalf("AppSupportDir() = %q, want absolute path", support)
	}
	if filepath.Base(support) != AppName {
		t.Fatalf("AppSupportDir() base = %q, want %q", filepath.Base(support), AppName)
	}
	if runtime.GOOS == "darwin" {
		wantSuffix := filepath.Join("Library", "Application Support", AppName)
		if !hasPathSuffix(support, wantSuffix) {
			t.Fatalf("AppSupportDir() = %q, want suffix %q", support, wantSuffix)
		}
	}

	runDir, err := p.RunDir()
	if err != nil {
		t.Fatalf("RunDir() error: %v", err)
	}
	wantRunDir := filepath.Join(support, "run")
	if runDir != wantRunDir {
		t.Fatalf("RunDir() = %q, want %q", runDir, wantRunDir)
	}

	dbPath, err := p.DatabasePath()
	if err != nil {
		t.Fatalf("DatabasePath() error: %v", err)
	}
	wantDBPath := filepath.Join(support, DatabaseFileName)
	if dbPath != wantDBPath {
		t.Fatalf("DatabasePath() = %q, want %q", dbPath, wantDBPath)
	}

	controlDir, err := p.ControlMasterDir()
	if err != nil {
		t.Fatalf("ControlMasterDir() error: %v", err)
	}
	wantControlDir := filepath.Join(support, ControlMasterDirName)
	if controlDir != wantControlDir {
		t.Fatalf("ControlMasterDir() = %q, want %q", controlDir, wantControlDir)
	}
	if controlDir != filepath.Join(support, ControlMasterDirName) {
		t.Fatalf("ControlMasterDir() = %q, want suffix %q", controlDir, ControlMasterDirName)
	}
}

func TestSystemSSHConfigPath(t *testing.T) {
	home := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	} else {
		t.Setenv("HOME", home)
	}

	got, err := System().SSHConfigPath()
	if err != nil {
		t.Fatalf("SSHConfigPath() error: %v", err)
	}
	want := filepath.Join(home, ".ssh", "config")
	if got != want {
		t.Fatalf("SSHConfigPath() = %q, want %q", got, want)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("SSHConfigPath() = %q, want absolute path", got)
	}
	if _, err := os.Stat(filepath.Join(home, ".ssh")); !os.IsNotExist(err) {
		t.Fatalf("SSHConfigPath() must not create ~/.ssh, stat err = %v", err)
	}
}

func TestHelperPathFromExecutable(t *testing.T) {
	exe := filepath.Join(string(filepath.Separator), "Applications", "Dockmoor.app", "Contents", "MacOS", "dockmoord")
	want := filepath.Join(string(filepath.Separator), "Applications", "Dockmoor.app", "Contents", "Helpers", AskpassHelperName)
	if got := helperPathFromExecutable(exe, AskpassHelperName); got != want {
		t.Fatalf("helperPathFromExecutable() = %q, want %q", got, want)
	}
	wantRDP := filepath.Join(string(filepath.Separator), "Applications", "Dockmoor.app", "Contents", "Helpers", RDPHelperName)
	if got := helperPathFromExecutable(exe, RDPHelperName); got != wantRDP {
		t.Fatalf("helperPathFromExecutable(RDP) = %q, want %q", got, wantRDP)
	}
	wantVNC := filepath.Join(string(filepath.Separator), "Applications", "Dockmoor.app", "Contents", "Helpers", VNCHELPERName)
	if got := helperPathFromExecutable(exe, VNCHELPERName); got != wantVNC {
		t.Fatalf("helperPathFromExecutable(VNC) = %q, want %q", got, wantVNC)
	}
}

func TestSystemSSHPath(t *testing.T) {
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
	default:
		t.Skipf("no SSH path expectation for %s", runtime.GOOS)
	}

	got, err := System().SSHPath()
	if err != nil {
		t.Fatalf("SSHPath() error: %v", err)
	}
	if got != sshBinaryPath {
		t.Fatalf("SSHPath() = %q, want %q", got, sshBinaryPath)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("SSHPath() = %q, want absolute path", got)
	}
	info, err := os.Stat(got)
	if err != nil {
		t.Fatalf("stat(%q): %v", got, err)
	}
	if !isExecutable(info.Mode()) {
		t.Fatalf("%q is not executable", got)
	}
}

func TestEnsurePrivateDirCreatesWith0700(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Dockmoor", "run")
	if err := EnsurePrivateDir(dir); err != nil {
		t.Fatalf("EnsurePrivateDir() error: %v", err)
	}
	assertPerm(t, dir, 0o700)
}

func TestEnsurePrivateDirTightensExistingDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "loose")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("Chmod: %v", err)
	}

	if err := EnsurePrivateDir(dir); err != nil {
		t.Fatalf("EnsurePrivateDir() error: %v", err)
	}
	assertPerm(t, dir, 0o700)
}

func TestEnsurePrivateDirRejectsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := EnsurePrivateDir(path); err == nil {
		t.Fatal("EnsurePrivateDir() on a file returned nil error, want error")
	}
}

func TestEnsurePrivateDirRejectsEmptyPath(t *testing.T) {
	if err := EnsurePrivateDir(""); err == nil {
		t.Fatal("EnsurePrivateDir(\"\") returned nil error, want error")
	}
}

func TestEnsurePrivateDirRejectsSymlink(t *testing.T) {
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
	if err := EnsurePrivateDir(link); err == nil {
		t.Fatal("EnsurePrivateDir() on symlink returned nil error, want error")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("Stat target: %v", err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("target permissions changed to %o, want 0755 (symlink target must not be chmodded)", info.Mode().Perm())
	}
}

func TestEnsurePrivateFileCreatesWith0600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core.sock")
	if err := EnsurePrivateFile(path); err != nil {
		t.Fatalf("EnsurePrivateFile() error: %v", err)
	}
	assertPerm(t, path, 0o600)
}

func TestEnsurePrivateFileTightensAndKeepsContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	if err := os.WriteFile(path, []byte("keep-me"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("Chmod: %v", err)
	}

	if err := EnsurePrivateFile(path); err != nil {
		t.Fatalf("EnsurePrivateFile() error: %v", err)
	}
	assertPerm(t, path, 0o600)

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(content) != "keep-me" {
		t.Fatalf("file content = %q, want %q", content, "keep-me")
	}
}

func TestEnsurePrivateFileRejectsEmptyPath(t *testing.T) {
	if err := EnsurePrivateFile(""); err == nil {
		t.Fatal("EnsurePrivateFile(\"\") returned nil error, want error")
	}
}

func TestEnsurePrivateFileRejectsSymlink(t *testing.T) {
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
	if err := EnsurePrivateFile(link); err == nil {
		t.Fatal("EnsurePrivateFile() on symlink returned nil error, want error")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "keep" {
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

func TestEnsurePrivateFileRejectsDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "subdir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := EnsurePrivateFile(dir); err == nil {
		t.Fatal("EnsurePrivateFile() on directory returned nil error, want error")
	}
}

func TestResolveExecutableRejectsRelativePath(t *testing.T) {
	if _, err := resolveExecutable("ssh"); err == nil {
		t.Fatal("resolveExecutable(\"ssh\") returned nil error, want error")
	}
}

func TestResolveExecutableRejectsNonExecutable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plain.txt")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := resolveExecutable(path); err == nil {
		t.Fatal("resolveExecutable(non-executable) returned nil error, want error")
	}
}

func TestResolveExecutableRejectsDirectory(t *testing.T) {
	if _, err := resolveExecutable(t.TempDir()); err == nil {
		t.Fatal("resolveExecutable(dir) returned nil error, want error")
	}
}

func TestResolveExecutableAcceptsExecutable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	got, err := resolveExecutable(path)
	if err != nil {
		t.Fatalf("resolveExecutable() error: %v", err)
	}
	if got != path {
		t.Fatalf("resolveExecutable() = %q, want %q", got, path)
	}
}

func assertPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat(%q): %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s permissions = %#o, want %#o", path, got, want)
	}
}

func hasPathSuffix(path, suffix string) bool {
	sep := string(filepath.Separator)
	return len(path) >= len(suffix) &&
		path[len(path)-len(suffix):] == suffix &&
		(len(path) == len(suffix) || path[len(path)-len(suffix)-1] == sep[0])
}

func TestSystemShellPath(t *testing.T) {
	got, err := System().ShellPath()
	if err != nil {
		t.Fatalf("ShellPath() error: %v", err)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("ShellPath() = %q, want absolute path", got)
	}
	if runtime.GOOS == "darwin" && got != shellBinaryPath {
		t.Fatalf("ShellPath() = %q, want %q", got, shellBinaryPath)
	}
	info, err := os.Stat(got)
	if err != nil {
		t.Fatalf("stat shell: %v", err)
	}
	if info.IsDir() || info.Mode()&0o111 == 0 {
		t.Fatalf("shell %q is not executable", got)
	}
}
