// Package ssh 封装对系统 OpenSSH 客户端的调用：读取默认 ssh_config 路径，
// 并通过绝对路径的 ssh -G 解析某个目标最终生效的连接配置。
//
// 本包不建立网络连接、不执行远程命令、不修改用户 ~/.ssh/config，
// 也不把任何密码、口令或 token 放入命令行参数、环境变量或日志。
package ssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"dockmoor/core/internal/security"
)

const (
	// DefaultResolveTimeout 是执行一次 ssh -G 的默认超时。
	DefaultResolveTimeout = 5 * time.Second

	maxShowConfigOutputBytes = 1 << 20 // ssh -G 标准输出硬上限：1 MiB
	maxShowConfigStderrBytes = 8 << 10 // 失败时保留的 stderr 上限：8 KiB
	maxTargetBytes           = 255
	maxUserBytes             = 128
	maxResolvedUserBytes     = 256
	maxHostnameBytes         = 1024
	maxProxyValueBytes       = 16 << 10
	maxErrorDetailBytes      = 512
)

// 哨兵错误。调用方可使用 errors.Is 判断错误类别。
var (
	ErrInvalidTarget     = errors.New("ssh: invalid target")
	ErrInvalidUser       = errors.New("ssh: invalid user")
	ErrInvalidPort       = errors.New("ssh: invalid port")
	ErrInvalidConfigPath = errors.New("ssh: invalid ssh config path")
	ErrConfigNotFound    = errors.New("ssh: ssh config file not found")
	ErrResolveFailed     = errors.New("ssh: failed to resolve ssh config")
)

// Resolver 使用系统 OpenSSH 客户端解析 ssh_config 生效值。
// 可被多个 goroutine 并发调用；除内嵌的主机密钥预检缓存外不保存可变状态。
type Resolver struct {
	sshPath           string
	defaultConfigPath string
	askpassPath       string
	timeout           time.Duration

	// hostKeyVerified 缓存最近一次成功的主机密钥预检结果，避免同一进程内
	// 每次新建会话都发起一次不认证预检连接（OpenSSH 10.6+ 的
	// PerSourcePenalties 会把这类连接视为认证失败并惩罚来源地址）。
	// 实际会话仍以 StrictHostKeyChecking=yes 对 known_hosts 二次硬校验，
	// 因此跳过预检不会放宽主机密钥变更/未知主机的拒绝语义。
	hostKeyMu       sync.Mutex
	hostKeyVerified map[hostKeyCacheKey]time.Time
}

type hostKeyCacheKey struct {
	target       string
	user         string
	port         int
	configPath   string
	configExists bool
	configMod    int64
	configSize   int64
}

// ResolveRequest 是解析某个目标生效配置的输入。
// ConfigPath 为空表示使用默认 ssh config 路径；User/Port 为 0 值表示沿用配置。
type ResolveRequest struct {
	Target     string `json:"target"`
	User       string `json:"user,omitempty"`
	Port       int    `json:"port,omitempty"`
	ConfigPath string `json:"configPath,omitempty"`
}

// EffectiveConfig 是 ssh -G 解析后的最终生效连接参数。
// ProxyJump / ProxyCommand 未启用时为空字符串。
type EffectiveConfig struct {
	Target       string `json:"target"`
	Hostname     string `json:"hostname"`
	User         string `json:"user"`
	Port         int    `json:"port"`
	ProxyJump    string `json:"proxyJump"`
	ProxyCommand string `json:"proxyCommand"`
}

// ConfigPathInfo 是 ssh config 路径检查结果（只读 stat，不创建/修改文件）。
type ConfigPathInfo struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
}

// Directive 是 ssh -G 输出中的一行 key value。
type Directive struct {
	Key   string
	Value string
}

// NewResolver 创建解析器。sshPath 与 defaultConfigPath 都必须是绝对路径；
// 本函数不检查文件是否存在，实际调用失败时会在 Resolve 中返回错误。
func NewResolver(sshPath, defaultConfigPath string) (*Resolver, error) {
	return NewResolverWithAskpass(sshPath, defaultConfigPath, "")
}

// NewResolverWithAskpass 创建带 askpass 辅助程序路径的解析器。
// askpassPath 为空表示未配置（仅可使用交互式终端输入）；非空时必须是绝对路径。
func NewResolverWithAskpass(sshPath, defaultConfigPath, askpassPath string) (*Resolver, error) {
	if sshPath == "" || !filepath.IsAbs(sshPath) || strings.ContainsRune(sshPath, '\x00') {
		return nil, fmt.Errorf("ssh: ssh binary path must be absolute: %q", sshPath)
	}
	if defaultConfigPath == "" || !filepath.IsAbs(defaultConfigPath) || strings.ContainsRune(defaultConfigPath, '\x00') {
		return nil, fmt.Errorf("%w: default path must be absolute: %q", ErrInvalidConfigPath, defaultConfigPath)
	}
	if askpassPath != "" && (!filepath.IsAbs(askpassPath) || strings.ContainsRune(askpassPath, '\x00')) {
		return nil, fmt.Errorf("%w: askpass helper path must be absolute: %q", ErrAskpassUnavailable, askpassPath)
	}
	resolver := &Resolver{
		sshPath:           filepath.Clean(sshPath),
		defaultConfigPath: filepath.Clean(defaultConfigPath),
		timeout:           DefaultResolveTimeout,
		hostKeyVerified:   make(map[hostKeyCacheKey]time.Time),
	}
	if askpassPath != "" {
		resolver.askpassPath = filepath.Clean(askpassPath)
	}
	return resolver, nil
}

// InspectConfigPath 检查显式指定的 ssh config 路径，未指定时检查默认路径。
// 文件不存在返回 Exists=false 而非错误；相对路径、非普通文件返回 ErrInvalidConfigPath。
func (r *Resolver) InspectConfigPath(explicit string) (ConfigPathInfo, error) {
	if r == nil {
		return ConfigPathInfo{}, errors.New("ssh: nil resolver")
	}
	path, exists, err := r.locateConfig(explicit)
	if err != nil {
		return ConfigPathInfo{}, err
	}
	return ConfigPathInfo{Path: path, Exists: exists}, nil
}

// prepareRequest 校验 ResolveRequest 并定位配置文件。
func (r *Resolver) prepareRequest(req ResolveRequest) (configPath string, exists bool, err error) {
	if err := validateTarget(req.Target); err != nil {
		return "", false, err
	}
	if req.User != "" {
		if err := validateUser(req.User); err != nil {
			return "", false, err
		}
	}
	if req.Port < 0 || req.Port > 65535 {
		return "", false, fmt.Errorf("%w: port must be between 1 and 65535", ErrInvalidPort)
	}
	configPath, exists, err = r.locateConfig(req.ConfigPath)
	if err != nil {
		return "", false, err
	}
	if req.ConfigPath != "" && !exists {
		return "", false, fmt.Errorf("%w: %s", ErrConfigNotFound, configPath)
	}
	return configPath, exists, nil
}

// BinaryPath 返回构造该解析器时配置的 ssh 可执行文件绝对路径。
// 供 internal/forward 构造非交互转发命令；调用方必须继续使用参数数组，不经过 shell。
func (r *Resolver) BinaryPath() string {
	if r == nil {
		return ""
	}
	return r.sshPath
}

// ConfigForRequest 校验连接请求并返回对应的配置文件路径与是否存在状态。
// 不执行 ssh、不建立网络连接；显式配置不存在时返回 ErrConfigNotFound。
func (r *Resolver) ConfigForRequest(req ResolveRequest) (path string, exists bool, err error) {
	if r == nil {
		return "", false, errors.New("ssh: nil resolver")
	}
	return r.prepareRequest(req)
}

// NonInteractiveEnvironment 返回非交互 ssh 子进程（如独立端口转发进程）
// 使用的最小环境变量白名单：保留 SSH_AUTH_SOCK 等必要项，不传递 DISPLAY /
// SSH_ASKPASS / LD_PRELOAD / DYLD_* 等变量，也不包含任何凭据。
func (r *Resolver) NonInteractiveEnvironment() []string {
	return sshSessionEnv(false, "")
}

// Resolve 调用系统 ssh -G 解析目标最终生效的 hostname/user/port/proxyjump/proxycommand。
func (r *Resolver) Resolve(ctx context.Context, req ResolveRequest) (EffectiveConfig, error) {
	if r == nil {
		return EffectiveConfig{}, errors.New("ssh: nil resolver")
	}
	configPath, exists, err := r.prepareRequest(req)
	if err != nil {
		return EffectiveConfig{}, err
	}

	// 使用参数数组，不经过 shell。目标前加 "--"，避免被当作 ssh 选项。
	args := []string{"-G"}
	if exists {
		// 显式 -F 控制用户配置文件；默认路径不存在时不传 -F，
		// 与直接执行 ssh 且没有 ~/.ssh/config 时的行为一致。
		args = append(args, "-F", configPath)
	}
	if req.User != "" {
		args = append(args, "-l", req.User)
	}
	if req.Port > 0 {
		args = append(args, "-p", strconv.Itoa(req.Port))
	}
	args = append(args, "--", req.Target)

	output, err := r.runShowConfig(ctx, args)
	if err != nil {
		return EffectiveConfig{}, err
	}
	return parseEffectiveConfig(req.Target, string(output))
}

// locateConfig 解析并检查配置文件路径，不打开、不修改文件。
// explicit 非空时必须是绝对路径的普通文件（不存在返回 exists=false）；
// explicit 为空时使用默认路径，不存在也返回 exists=false（不视为错误）。
func (r *Resolver) locateConfig(explicit string) (path string, exists bool, err error) {
	if explicit != "" {
		if !filepath.IsAbs(explicit) || strings.ContainsRune(explicit, '\x00') {
			return "", false, fmt.Errorf("%w: path must be absolute", ErrInvalidConfigPath)
		}
		path = filepath.Clean(explicit)
	} else {
		path = r.defaultConfigPath
		if path == "" || !filepath.IsAbs(path) || strings.ContainsRune(path, '\x00') {
			return "", false, fmt.Errorf("%w: default path is not configured", ErrInvalidConfigPath)
		}
	}

	info, statErr := os.Stat(path)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			return path, false, nil
		}
		return path, false, fmt.Errorf("ssh: stat ssh config %s: %w", path, statErr)
	}
	if !info.Mode().IsRegular() {
		return path, false, fmt.Errorf("%w: %s is not a regular file", ErrInvalidConfigPath, path)
	}
	return path, true, nil
}

// resolverEnvironment 构造调用 ssh -G 的最小环境变量集合：
// 保留 HOME（用于 ~ 展开）、USER/LOGNAME 与固定 PATH/LC_ALL，不把凭据传给子进程。
func resolverEnvironment() []string {
	env := []string{
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"LC_ALL=C",
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		env = append(env, "HOME="+home)
	}
	for _, key := range []string{"USER", "LOGNAME"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func (r *Resolver) runShowConfig(parent context.Context, args []string) ([]byte, error) {
	if parent == nil {
		parent = context.Background()
	}
	timeout := r.timeout
	if timeout <= 0 {
		timeout = DefaultResolveTimeout
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, r.sshPath, args...)
	cmd.Env = resolverEnvironment()
	stdout := &limitedBuffer{limit: maxShowConfigOutputBytes}
	stderr := &limitedBuffer{limit: maxShowConfigStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	runErr := cmd.Run()
	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w: ssh -G timed out after %s", ErrResolveFailed, timeout)
		}
		return nil, fmt.Errorf("%w: ssh -G cancelled", ErrResolveFailed)
	}
	if runErr != nil {
		detail := lastNonEmptyLine(stderr.String())
		if detail == "" {
			detail = runErr.Error()
		}
		detail = truncateBytes(security.Redact(detail), maxErrorDetailBytes)
		return nil, fmt.Errorf("%w: %s", ErrResolveFailed, detail)
	}
	if stdout.overflow {
		return nil, fmt.Errorf("%w: ssh -G output exceeds %d bytes", ErrResolveFailed, maxShowConfigOutputBytes)
	}
	return stdout.Bytes(), nil
}

// ParseShowConfig 解析 ssh -G 的标准输出为 key/value 指令列表。
// 输出必须是非空文本，每行形如 "key value"；畸形输出返回 ErrResolveFailed。
func ParseShowConfig(output string) ([]Directive, error) {
	if output == "" {
		return nil, fmt.Errorf("%w: empty ssh -G output", ErrResolveFailed)
	}
	lines := strings.Split(output, "\n")
	directives := make([]Directive, 0, len(lines))
	for index, raw := range lines {
		line := strings.TrimSuffix(raw, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		sep := strings.IndexAny(line, " \t")
		if sep <= 0 {
			return nil, fmt.Errorf("%w: malformed ssh -G output at line %d", ErrResolveFailed, index+1)
		}
		key := line[:sep]
		if !validDirectiveKey(key) {
			return nil, fmt.Errorf("%w: invalid ssh -G key at line %d", ErrResolveFailed, index+1)
		}
		value := strings.TrimSpace(line[sep+1:])
		directives = append(directives, Directive{Key: key, Value: value})
	}
	if len(directives) == 0 {
		return nil, fmt.Errorf("%w: empty ssh -G output", ErrResolveFailed)
	}
	return directives, nil
}

func validDirectiveKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			continue
		}
		return false
	}
	return true
}

func parseEffectiveConfig(target, output string) (EffectiveConfig, error) {
	directives, err := ParseShowConfig(output)
	if err != nil {
		return EffectiveConfig{}, err
	}
	first := make(map[string]string, len(directives))
	for _, directive := range directives {
		if _, ok := first[directive.Key]; !ok {
			first[directive.Key] = directive.Value
		}
	}

	hostname, ok := first["hostname"]
	if !ok || hostname == "" {
		return EffectiveConfig{}, fmt.Errorf("%w: ssh -G output is missing hostname", ErrResolveFailed)
	}
	if len(hostname) > maxHostnameBytes || hasWhitespaceOrControl(hostname) {
		return EffectiveConfig{}, fmt.Errorf("%w: ssh -G returned invalid hostname", ErrResolveFailed)
	}

	user, ok := first["user"]
	if !ok || user == "" {
		return EffectiveConfig{}, fmt.Errorf("%w: ssh -G output is missing user", ErrResolveFailed)
	}
	if len(user) > maxResolvedUserBytes || hasWhitespaceOrControl(user) {
		return EffectiveConfig{}, fmt.Errorf("%w: ssh -G returned invalid user", ErrResolveFailed)
	}

	portText, ok := first["port"]
	if !ok || portText == "" {
		return EffectiveConfig{}, fmt.Errorf("%w: ssh -G output is missing port", ErrResolveFailed)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return EffectiveConfig{}, fmt.Errorf("%w: ssh -G returned invalid port", ErrResolveFailed)
	}

	proxyJump, err := normalizeProxyValue("proxyjump", first["proxyjump"])
	if err != nil {
		return EffectiveConfig{}, err
	}
	proxyCommand, err := normalizeProxyValue("proxycommand", first["proxycommand"])
	if err != nil {
		return EffectiveConfig{}, err
	}

	return EffectiveConfig{
		Target:       target,
		Hostname:     hostname,
		User:         user,
		Port:         port,
		ProxyJump:    proxyJump,
		ProxyCommand: proxyCommand,
	}, nil
}

func normalizeProxyValue(name, value string) (string, error) {
	if strings.EqualFold(value, "none") {
		return "", nil
	}
	if value == "" {
		return "", nil
	}
	if len(value) > maxProxyValueBytes || hasControl(value) {
		return "", fmt.Errorf("%w: ssh -G returned invalid %s", ErrResolveFailed, name)
	}
	return value, nil
}

func validateTarget(target string) error {
	if target == "" {
		return fmt.Errorf("%w: target is empty", ErrInvalidTarget)
	}
	if len(target) > maxTargetBytes {
		return fmt.Errorf("%w: target exceeds %d bytes", ErrInvalidTarget, maxTargetBytes)
	}
	if !utf8.ValidString(target) {
		return fmt.Errorf("%w: target is not valid UTF-8", ErrInvalidTarget)
	}
	if target[0] == '-' {
		return fmt.Errorf("%w: target must not start with '-'", ErrInvalidTarget)
	}
	if strings.ContainsAny(target, "@/\\") || hasWhitespaceOrControl(target) {
		return fmt.Errorf("%w: target contains forbidden characters", ErrInvalidTarget)
	}
	return nil
}

func validateUser(user string) error {
	if user == "" {
		return fmt.Errorf("%w: user is empty", ErrInvalidUser)
	}
	if len(user) > maxUserBytes {
		return fmt.Errorf("%w: user exceeds %d bytes", ErrInvalidUser, maxUserBytes)
	}
	if !utf8.ValidString(user) {
		return fmt.Errorf("%w: user is not valid UTF-8", ErrInvalidUser)
	}
	if user[0] == '-' {
		return fmt.Errorf("%w: user must not start with '-'", ErrInvalidUser)
	}
	if hasWhitespaceOrControl(user) {
		return fmt.Errorf("%w: user contains whitespace or control characters", ErrInvalidUser)
	}
	return nil
}

func hasWhitespaceOrControl(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if !b.overflow {
		if b.buf.Len()+len(p) > b.limit {
			if room := b.limit - b.buf.Len(); room > 0 {
				_, _ = b.buf.Write(p[:room])
			}
			b.overflow = true
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) Bytes() []byte {
	return b.buf.Bytes()
}

func (b *limitedBuffer) String() string {
	return b.buf.String()
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

func truncateBytes(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
