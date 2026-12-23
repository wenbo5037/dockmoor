package ssh

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"dockmoor/core/internal/pty"
)

// 会话启动相关错误。
var (
	// ErrInvalidSecret 表示传入的凭据为空、超长或包含换行/NUL 等非法字符。
	ErrInvalidSecret = errors.New("ssh: invalid secret")
	// ErrAskpassUnavailable 表示需要 askpass 但辅助程序未配置或不可执行。
	ErrAskpassUnavailable = errors.New("ssh: askpass helper is unavailable")
)

// SessionOptions 控制一次 SSH 会话是否接入 ControlMaster 复用。
// ControlPath 非空时必须为绝对路径；ControlMaster 只能是 yes（主连接）
// 或 no（复用已有 mux socket 的从连接）。ControlPath 通过 -S 单独传参，
// 以支持包含空格的 macOS 应用支持目录路径。
type SessionOptions struct {
	ControlPath   string
	ControlMaster string
}

// ControlEnabled 报告选项是否启用 ControlMaster 复用。
func (o SessionOptions) ControlEnabled() bool {
	return o.ControlPath != "" || o.ControlMaster != ""
}

func (o SessionOptions) validate() error {
	if !o.ControlEnabled() {
		return nil
	}
	if o.ControlPath == "" || !filepath.IsAbs(o.ControlPath) || strings.ContainsRune(o.ControlPath, '\x00') {
		return fmt.Errorf("ssh: control path must be absolute: %q", o.ControlPath)
	}
	if o.ControlMaster != "yes" && o.ControlMaster != "no" {
		return fmt.Errorf("ssh: invalid control master mode %q", o.ControlMaster)
	}
	return nil
}

// StartSession 在伪终端中启动一个交互式系统 ssh 子进程并返回 PTY。
//
//   - 使用绝对路径 sshPath + 参数数组，不经过 shell，不把密码放入 argv；
//   - 子进程环境为白名单清理后的最小集合（HOME/USER/LOGNAME/SHELL/TMPDIR/
//     SSH_AUTH_SOCK/LANG/LC_ALL/LC_CTYPE + 固定 PATH/TERM/COLORTERM）；
//   - secret 非空时不会写入 argv/env/文件/日志：通过继承 FD 3 的管道交给
//     SSH_ASKPASS 辅助程序（继承 FD 方案），并设置 SSH_ASKPASS_REQUIRE=force；
//   - secret 为空时不设置 SSH_ASKPASS，ssh 在 PTY 中按正常方式交互提示；
//   - ssh 的 stdout/stderr 都写入 PTY，由 session/rpc 转为二进制帧。
func (r *Resolver) StartSession(req ResolveRequest, secret string, size pty.Size) (pty.PTY, error) {
	return r.StartSessionWithOptions(req, secret, size, SessionOptions{})
}

// StartSessionWithOptions 是 StartSession 的扩展版本，可将会话接入
// ControlMaster（主连接）或复用已有 mux socket（从连接）。
//
// 启用 ControlMaster 时使用 -o RequestTTY=force 而不是 -tt：OpenSSH 10
// 中以 -tt 启动的 ControlMaster 会拒绝后续 mux session 请求；这两种写法
// 都强制申请远端 PTY，且 RequestTTY=force 的主连接可正常承载从连接。
func (r *Resolver) StartSessionWithOptions(req ResolveRequest, secret string, size pty.Size, opts SessionOptions) (pty.PTY, error) {
	if r == nil {
		return nil, errors.New("ssh: nil resolver")
	}
	if err := opts.validate(); err != nil {
		return nil, err
	}
	configPath, exists, err := r.prepareRequest(req)
	if err != nil {
		return nil, err
	}
	if err := r.validateSessionCredentials(secret); err != nil {
		return nil, err
	}

	// 参数数组：直接会话用 -tt 强制申请远端 PTY；接入 ControlMaster 时
	// 改用 -o RequestTTY=force，避免 -tt 导致主连接拒绝 mux session。
	// 每个值独立成参数，不经过 shell。主机密钥已由 VerifyHostKey 预检并
	// 写入/匹配 known_hosts；实际会话强制 StrictHostKeyChecking=yes。
	args := []string{}
	if opts.ControlEnabled() {
		args = append(args, "-o", "RequestTTY=force")
	} else {
		args = append(args, "-tt")
	}
	if exists {
		args = append(args, "-F", configPath)
	}
	if req.User != "" {
		args = append(args, "-l", req.User)
	}
	if req.Port > 0 {
		args = append(args, "-p", strconv.Itoa(req.Port))
	}
	args = append(args, "-o", "StrictHostKeyChecking=yes")
	if opts.ControlEnabled() {
		// -S 单独传参，路径可包含空格；它覆盖 ssh_config 里的 ControlPath。
		// 显式指定 ControlMaster 与 ControlPersist=no，避免用户配置把从连接
		// 变成新的主连接，或让主连接在退出后继续驻留。
		if opts.ControlMaster == "yes" {
			args = append(args, "-M")
		}
		args = append(args,
			"-S", opts.ControlPath,
			"-o", "ControlMaster="+opts.ControlMaster,
			"-o", "ControlPersist=no",
		)
	}
	args = append(args, "--", req.Target)
	useAskpass := secret != ""

	env := sshSessionEnv(useAskpass, r.askpassPath)

	var extraFiles []*os.File
	if useAskpass {
		readEnd, err := makeSecretPipe(secret)
		if err != nil {
			return nil, err
		}
		// pty.Start 会同步把 ExtraFiles 复制到子进程（fd 3）；
		// 返回后关闭父进程持有的读端，避免泄漏。
		defer func() { _ = readEnd.Close() }()
		extraFiles = []*os.File{readEnd}
	}

	home, _ := os.UserHomeDir()
	term, err := pty.Start(pty.Options{
		Path:       r.sshPath,
		Args:       args,
		Env:        env,
		Dir:        home,
		Size:       size,
		ExtraFiles: extraFiles,
	})
	if err != nil {
		return nil, fmt.Errorf("ssh: start session: %w", err)
	}
	return term, nil
}

// ValidateSession 校验会话请求、密码与 askpass 条件，但不启动任何进程。
// 供异步创建 SSH 会话时在返回 pending 状态前同步检查参数错误。
func (r *Resolver) ValidateSession(req ResolveRequest, secret string) error {
	if r == nil {
		return errors.New("ssh: nil resolver")
	}
	if _, _, err := r.prepareRequest(req); err != nil {
		return err
	}
	return r.validateSessionCredentials(secret)
}

func (r *Resolver) validateSessionCredentials(secret string) error {
	return r.validateAskpassCredentials(secret)
}

func (r *Resolver) validateAskpassCredentials(secret string) error {
	if secret == "" {
		return nil
	}
	if err := validateSecret(secret); err != nil {
		return err
	}
	if r.askpassPath == "" {
		return fmt.Errorf("%w: not configured", ErrAskpassUnavailable)
	}
	if err := validateExecutableFile(r.askpassPath); err != nil {
		return fmt.Errorf("%w: %v", ErrAskpassUnavailable, err)
	}
	return nil
}

// PrepareAskpass 为无 PTY 的 ssh 子进程（SFTP、独立端口转发等）准备凭据注入环境。
//
// secret 为空时返回 NonInteractiveEnvironment 与 nil extraFiles，表示不使用 askpass；
// secret 非空时校验凭据与 askpass 可执行文件，创建预写入凭据的匿名管道，返回：
//   - 带 SSH_ASKPASS / SSH_ASKPASS_REQUIRE=force 的最小环境；
//   - 需要作为子进程 fd 3 传入的 *os.File 列表；
//   - cleanup：子进程 Start 之后必须调用，用于关闭父进程持有的读端。
//
// 凭据不会进入 argv、环境变量、文件或日志。调用方必须把 BatchMode=no（或省略
// BatchMode=yes），否则 OpenSSH 会禁用密码/口令提示而忽略 askpass。
func (r *Resolver) PrepareAskpass(secret string) (env []string, extraFiles []*os.File, cleanup func(), err error) {
	if r == nil {
		return nil, nil, nil, errors.New("ssh: nil resolver")
	}
	if secret == "" {
		return r.NonInteractiveEnvironment(), nil, func() {}, nil
	}
	if err := r.validateAskpassCredentials(secret); err != nil {
		return nil, nil, nil, err
	}
	readEnd, err := makeSecretPipe(secret)
	if err != nil {
		return nil, nil, nil, err
	}
	return sshSessionEnv(true, r.askpassPath), []*os.File{readEnd}, func() { _ = readEnd.Close() }, nil
}

func validateSecret(secret string) error {
	if secret == "" {
		return fmt.Errorf("%w: empty", ErrInvalidSecret)
	}
	if len(secret) > MaxAskpassSecretBytes {
		return fmt.Errorf("%w: exceeds %d bytes", ErrInvalidSecret, MaxAskpassSecretBytes)
	}
	if strings.ContainsAny(secret, "\n\r\x00") {
		return fmt.Errorf("%w: contains newline, carriage return or NUL", ErrInvalidSecret)
	}
	return nil
}

func validateExecutableFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("%s is not an executable file", path)
	}
	return nil
}

// makeSecretPipe 创建管道并预先写入 "<secret>\n"，随后立即关闭写端。
// 子进程通过继承 FD 3 读取该行；数据只存在于内核管道缓冲中，不落盘、不进 argv/env。
func makeSecretPipe(secret string) (*os.File, error) {
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("ssh: create askpass pipe: %w", err)
	}
	line := make([]byte, 0, len(secret)+1)
	line = append(line, secret...)
	line = append(line, '\n')
	defer zeroBytes(line)

	written := 0
	for written < len(line) {
		n, writeErr := writeEnd.Write(line[written:])
		written += n
		if writeErr != nil {
			_ = writeEnd.Close()
			_ = readEnd.Close()
			return nil, fmt.Errorf("ssh: write askpass secret: %w", writeErr)
		}
	}
	if err := writeEnd.Close(); err != nil {
		_ = readEnd.Close()
		return nil, fmt.Errorf("ssh: close askpass pipe: %w", err)
	}
	return readEnd, nil
}

// sshSessionEnv 构造 SSH 子进程的最小环境变量白名单。
// 不继承父进程的 SSH_ASKPASS/DISPLAY/LD_PRELOAD/DYLD_* 等敏感或注入类变量；
// 凭据永不进入环境变量。
func sshSessionEnv(useAskpass bool, askpassPath string) []string {
	env := make([]string, 0, 16)

	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		env = append(env, "HOME="+home)
	} else if value := os.Getenv("HOME"); value != "" {
		env = append(env, "HOME="+value)
	}
	env = append(env,
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
	)

	for _, key := range []string{"USER", "LOGNAME", "SHELL", "TMPDIR", "SSH_AUTH_SOCK", "LANG", "LC_ALL", "LC_CTYPE"} {
		value := os.Getenv(key)
		if value == "" || strings.ContainsAny(value, "\n\r\x00") {
			continue
		}
		if (key == "TMPDIR" || key == "SSH_AUTH_SOCK") && !filepath.IsAbs(value) {
			continue
		}
		env = append(env, key+"="+value)
	}

	if useAskpass {
		env = append(env,
			"SSH_ASKPASS="+askpassPath,
			"SSH_ASKPASS_REQUIRE=force",
		)
	}
	return env
}
