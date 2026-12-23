package ssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"dockmoor/core/internal/pty"
	"dockmoor/core/internal/security"
)

const (
	// maxHostKeyProbeBytes 限制主机密钥探测连接的总输出，防止畸形配置/程序打爆内存。
	maxHostKeyProbeBytes = 64 * 1024
	// hostKeyPromptMarker 是 OpenSSH 首次连接确认主机密钥时的末尾提示（LC_ALL=C 固定英文）。
	hostKeyPromptMarker = "Are you sure you want to continue connecting (yes/no/[fingerprint])?"
	// hostKeyExcerptBytes 是失败错误信息中保留的探测输出上限（经脱敏）。
	hostKeyExcerptBytes = 2048
	// hostKeyVerifiedTTL 是成功主机密钥预检的进程内缓存时长。
	// 实际会话仍会以 StrictHostKeyChecking=yes 对 known_hosts 做二次校验。
	hostKeyVerifiedTTL = 5 * time.Minute
)

// 主机密钥校验相关错误。
var (
	// ErrHostKeyChanged 表示 known_hosts 中已有主机密钥与远端不一致；必须硬拒绝。
	ErrHostKeyChanged = errors.New("ssh: remote host key has changed")
	// ErrHostKeyRejected 表示用户在首次连接确认中拒绝了主机密钥。
	ErrHostKeyRejected = errors.New("ssh: host key was not accepted")
	// ErrHostKeyVerification 表示主机密钥校验失败（非变更、非用户拒绝）。
	ErrHostKeyVerification = errors.New("ssh: host key verification failed")
	// ErrHostKeyPromptInvalid 表示捕获到了确认提示，但无法可靠解析主机/指纹。
	ErrHostKeyPromptInvalid = errors.New("ssh: invalid host key prompt")
	// ErrHostKeyConfirmationRequired 表示当前操作要求先通过异步主机密钥确认流程预检；
	// 由非交互调用方在遇到首次连接提示时立即返回，不阻塞等待 UI。
	ErrHostKeyConfirmationRequired = errors.New("ssh: host key confirmation required")
)

// HostKeyPrompt 是捕获到的系统 ssh 主机密钥确认提示。
// 同时提供原始提示与解析后的字段，UI 必须展示指纹并等待用户确认。
type HostKeyPrompt struct {
	Target      string `json:"target"`
	Host        string `json:"host"`
	KeyType     string `json:"keyType"`
	Fingerprint string `json:"fingerprint"`
	Prompt      string `json:"prompt"`
}

// HostKeyPrompter 把主机密钥确认交给上层（内核 RPC/UI），返回是否接受。
// 返回 false 表示用户拒绝；返回 error 表示确认流程失败或超时。
type HostKeyPrompter interface {
	ConfirmHostKey(ctx context.Context, prompt HostKeyPrompt) (bool, error)
}

// HostKeyPrompterFunc 把函数适配为 HostKeyPrompter。
type HostKeyPrompterFunc func(ctx context.Context, prompt HostKeyPrompt) (bool, error)

// ConfirmHostKey 实现 HostKeyPrompter。
func (f HostKeyPrompterFunc) ConfirmHostKey(ctx context.Context, prompt HostKeyPrompt) (bool, error) {
	return f(ctx, prompt)
}

var (
	hostKeyHostRE        = regexp.MustCompile(`(?m)^The authenticity of host '([^']+)' can't be established\.?[ \t]*$`)
	hostKeyFingerprintRE = regexp.MustCompile(`(?m)^([A-Za-z0-9_-]+) key fingerprint is:?[ \t]+(SHA256:[A-Za-z0-9+/=]+|MD5:(?:[0-9a-fA-F]{2}:){15}[0-9a-fA-F]{2})\.?[ \t]*$`)
)

func normalizeProbeText(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	return raw
}

// ParseHostKeyPrompt 从捕获到的 OpenSSH 提示文本中解析主机、密钥类型与指纹。
// 只有同时包含确认提示、主机行与指纹行时才接受；否则返回 ErrHostKeyPromptInvalid。
func ParseHostKeyPrompt(raw string) (HostKeyPrompt, error) {
	text := normalizeProbeText(raw)
	if !strings.Contains(text, hostKeyPromptMarker) {
		return HostKeyPrompt{}, fmt.Errorf("%w: confirmation marker missing", ErrHostKeyPromptInvalid)
	}
	if idx := strings.Index(text, "The authenticity of host"); idx >= 0 {
		text = text[idx:]
	}
	hostMatch := hostKeyHostRE.FindStringSubmatch(text)
	fingerprintMatch := hostKeyFingerprintRE.FindStringSubmatch(text)
	if len(hostMatch) != 2 || len(fingerprintMatch) != 3 {
		return HostKeyPrompt{}, fmt.Errorf("%w: missing host or fingerprint", ErrHostKeyPromptInvalid)
	}
	host := strings.TrimSpace(hostMatch[1])
	fingerprint := fingerprintMatch[2]
	if host == "" || fingerprint == "" {
		return HostKeyPrompt{}, fmt.Errorf("%w: empty host or fingerprint", ErrHostKeyPromptInvalid)
	}
	return HostKeyPrompt{
		Host:        host,
		KeyType:     strings.ToUpper(fingerprintMatch[1]),
		Fingerprint: fingerprint,
		Prompt:      strings.TrimSpace(text),
	}, nil
}

// probeArgs 构造主机密钥预检连接参数：
//   - 强制 StrictHostKeyChecking=ask 覆盖用户配置中的 no；
//   - 强制 BatchMode=no，避免用户配置关闭确认提示；
//   - 关闭全部认证方式，预检连接不会进行登录或执行远端命令；
//   - -v 用于获得明确的主机密钥匹配/写入提示（仅内核捕获，不转发 PTY 输出）。
func (r *Resolver) probeArgs(configPath string, configExists bool, req ResolveRequest) []string {
	args := []string{"-v", "-tt"}
	if configExists {
		args = append(args, "-F", configPath)
	}
	if req.User != "" {
		args = append(args, "-l", req.User)
	}
	if req.Port > 0 {
		args = append(args, "-p", strconv.Itoa(req.Port))
	}
	args = append(args,
		"-o", "StrictHostKeyChecking=ask",
		"-o", "BatchMode=no",
		"-o", "PreferredAuthentications=none",
		"-o", "PasswordAuthentication=no",
		"-o", "KbdInteractiveAuthentication=no",
		"-o", "PubkeyAuthentication=no",
		"-o", "GSSAPIAuthentication=no",
		"-o", "HostbasedAuthentication=no",
		"-o", "UpdateHostKeys=no",
		"--", req.Target,
	)
	return args
}

// sshProbeEnv 是主机密钥预检连接的最小环境：不带走 SSH_AUTH_SOCK，
// 固定 LC_ALL/LANG=C 让 OpenSSH 提示文本稳定；不含 DISPLAY/SSH_ASKPASS。
func sshProbeEnv() []string {
	base := sshSessionEnv(false, "")
	env := make([]string, 0, len(base)+2)
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "SSH_AUTH_SOCK", "LANG", "LC_ALL", "LC_CTYPE":
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "LC_ALL=C", "LANG=C")
	return env
}

// probeExcerpt 保留探测输出的非 debug 关键行（警告、指纹、错误），经脱敏并限制长度。
func probeExcerpt(output string) string {
	raw := normalizeProbeText(output)
	lines := strings.Split(raw, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" ||
			strings.HasPrefix(trimmed, "debug1:") ||
			strings.HasPrefix(trimmed, "debug2:") ||
			strings.HasPrefix(trimmed, "debug3:") {
			continue
		}
		kept = append(kept, line)
	}
	text := strings.TrimSpace(strings.Join(kept, "\n"))
	if text == "" {
		text = strings.TrimSpace(raw)
	}
	text = strings.TrimSpace(security.Redact(text))
	if len(text) > hostKeyExcerptBytes {
		text = text[len(text)-hostKeyExcerptBytes:]
	}
	if text == "" {
		return "no probe output"
	}
	return text
}

type probeRead struct {
	data []byte
	err  error
}

// VerifyHostKey 通过一次不进行认证的系统 ssh 预检连接校验主机密钥：
//   - known_hosts 中已有且匹配：直接成功，不会触发确认；
//   - 首次连接（未知主机）：捕获系统 ssh 的主机密钥提示，交给 prompter 确认；
//     接受时由系统 ssh 将密钥写入 known_hosts，拒绝时中止并返回 ErrHostKeyRejected；
//   - known_hosts 中已有 key 发生变化：系统 ssh 直接硬拒绝，返回 ErrHostKeyChanged；
//   - 连接失败、输出超限、无法解析提示或确认流程出错时返回错误，不会放行会话。
//
// 预检只禁用认证、不执行远端命令；通过后由 StartSession 以 StrictHostKeyChecking=yes
// 启动真实会话，第二次校验 known_hosts，避免预检与实际连接之间发生密钥替换（TOCTOU）。
func (r *Resolver) VerifyHostKey(ctx context.Context, req ResolveRequest, prompter HostKeyPrompter) error {
	if r == nil {
		return errors.New("ssh: nil resolver")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	configPath, exists, err := r.prepareRequest(req)
	if err != nil {
		return err
	}
	if prompter == nil {
		return errors.New("ssh: nil host key prompter")
	}
	cacheKey := r.hostKeyCacheKeyFor(req, configPath, exists)
	if r.hostKeyCacheHit(cacheKey) {
		return nil
	}
	home, _ := os.UserHomeDir()
	term, err := pty.Start(pty.Options{
		Path: r.sshPath,
		Args: r.probeArgs(configPath, exists, req),
		Env:  sshProbeEnv(),
		Dir:  home,
		Size: pty.Size{Cols: 120, Rows: 40},
	})
	if err != nil {
		return fmt.Errorf("ssh: start host key probe: %w", err)
	}

	stopRead := make(chan struct{})
	var stopOnce sync.Once
	stopReader := func() { stopOnce.Do(func() { close(stopRead) }) }

	readCh := make(chan probeRead, 16)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, readErr := term.Read(buf)
			if n > 0 {
				chunk := append([]byte(nil), buf[:n]...)
				select {
				case readCh <- probeRead{data: chunk}:
				case <-stopRead:
					return
				}
			}
			if readErr != nil {
				select {
				case readCh <- probeRead{err: readErr}:
				case <-stopRead:
				}
				return
			}
		}
	}()
	waitCh := make(chan int, 1)
	go func() {
		code, _ := term.Wait()
		waitCh <- code
	}()

	reap := func(kill bool) int {
		stopReader()
		if kill {
			_ = term.Kill()
		}
		var code int
		select {
		case code = <-waitCh:
		case <-time.After(2 * time.Second):
			_ = term.Kill()
			select {
			case code = <-waitCh:
			case <-time.After(time.Second):
				code = -1
			}
		}
		_ = term.Close()
		return code
	}

	var (
		output    []byte
		prompted  bool
		accepted  bool
		prompt    HostKeyPrompt
		readDone  bool
		exitCode  int
		cancelErr error
	)
	for !readDone {
		select {
		case <-ctx.Done():
			cancelErr = ctx.Err()
			readDone = true
		case rr := <-readCh:
			if len(rr.data) > 0 {
				if len(output)+len(rr.data) > maxHostKeyProbeBytes {
					_ = reap(true)
					return fmt.Errorf("%w: host key probe output exceeded %d bytes", ErrHostKeyVerification, maxHostKeyProbeBytes)
				}
				output = append(output, rr.data...)
				if !prompted && bytes.Contains(output, []byte(hostKeyPromptMarker)) {
					end := bytes.Index(output, []byte(hostKeyPromptMarker)) + len(hostKeyPromptMarker)
					parsed, parseErr := ParseHostKeyPrompt(string(output[:end]))
					if parseErr != nil {
						_, _ = term.Write([]byte("no\n"))
						_ = reap(false)
						return parseErr
					}
					parsed.Target = req.Target
					type confirmResult struct {
						accept bool
						err    error
					}
					confirmCh := make(chan confirmResult, 1)
					go func(p HostKeyPrompt) {
						accept, err := prompter.ConfirmHostKey(ctx, p)
						confirmCh <- confirmResult{accept: accept, err: err}
					}(parsed)
					var res confirmResult
					select {
					case res = <-confirmCh:
					case <-ctx.Done():
						_, _ = term.Write([]byte("no\n"))
						_ = reap(true)
						return fmt.Errorf("ssh: host key verification canceled: %w", ctx.Err())
					}
					if res.err != nil {
						_, _ = term.Write([]byte("no\n"))
						_ = reap(false)
						return fmt.Errorf("ssh: host key confirmation failed: %w", res.err)
					}
					prompted = true
					accepted = res.accept
					prompt = parsed
					answer := "no\n"
					if res.accept {
						answer = "yes\n"
					}
					if _, writeErr := term.Write([]byte(answer)); writeErr != nil {
						_ = reap(true)
						return fmt.Errorf("%w: answer host key prompt: %v", ErrHostKeyVerification, writeErr)
					}
				}
			}
			if rr.err != nil {
				readDone = true
			}
		}
	}

	if cancelErr != nil {
		_ = reap(true)
		return fmt.Errorf("ssh: host key verification canceled: %w", cancelErr)
	}
	exitCode = reap(false)
	_ = exitCode

	text := normalizeProbeText(string(output))
	excerpt := probeExcerpt(text)
	changed := strings.Contains(text, "REMOTE HOST IDENTIFICATION HAS CHANGED") ||
		strings.Contains(text, "host key has changed") ||
		(strings.Contains(text, "Host key for ") && strings.Contains(text, "has changed"))
	if changed {
		return fmt.Errorf("%w for %q: %s", ErrHostKeyChanged, req.Target, excerpt)
	}
	if prompted {
		if !accepted {
			return fmt.Errorf("%w: host %s (%s) %s", ErrHostKeyRejected, prompt.Host, prompt.KeyType, prompt.Fingerprint)
		}
		if strings.Contains(text, "Host key verification failed") || strings.Contains(text, "Failed to add the host") {
			return fmt.Errorf("%w: %s", ErrHostKeyVerification, excerpt)
		}
		r.rememberHostKey(cacheKey)
		return nil
	}
	if strings.Contains(text, "Host key verification failed") || strings.Contains(text, "Failed to add the host") {
		return fmt.Errorf("%w: %s", ErrHostKeyVerification, excerpt)
	}
	if strings.Contains(text, "is known and matches") ||
		strings.Contains(text, "Permission denied") ||
		strings.Contains(text, "Authenticated to") ||
		exitCode == 0 {
		r.rememberHostKey(cacheKey)
		return nil
	}
	return fmt.Errorf("%w: %s", ErrHostKeyVerification, excerpt)
}

func (r *Resolver) hostKeyCacheKeyFor(req ResolveRequest, configPath string, exists bool) hostKeyCacheKey {
	key := hostKeyCacheKey{
		target:       req.Target,
		user:         req.User,
		port:         req.Port,
		configPath:   configPath,
		configExists: exists,
	}
	if info, err := os.Stat(configPath); err == nil {
		key.configMod = info.ModTime().UnixNano()
		key.configSize = info.Size()
	}
	return key
}

func (r *Resolver) hostKeyCacheHit(key hostKeyCacheKey) bool {
	if r == nil {
		return false
	}
	r.hostKeyMu.Lock()
	defer r.hostKeyMu.Unlock()
	at, ok := r.hostKeyVerified[key]
	if !ok {
		return false
	}
	if time.Since(at) > hostKeyVerifiedTTL {
		delete(r.hostKeyVerified, key)
		return false
	}
	return true
}

func (r *Resolver) rememberHostKey(key hostKeyCacheKey) {
	if r == nil {
		return
	}
	r.hostKeyMu.Lock()
	defer r.hostKeyMu.Unlock()
	if r.hostKeyVerified == nil {
		r.hostKeyVerified = make(map[hostKeyCacheKey]time.Time)
	}
	r.hostKeyVerified[key] = time.Now()
}
