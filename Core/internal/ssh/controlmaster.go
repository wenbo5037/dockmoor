package ssh

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"dockmoor/core/internal/platform"
)

// ControlMaster 会话复用管理器。
//
// 每个目标连接（target/user/port/configPath 规范化后）对应一个确定性的
// mux socket，放在应用支持目录的 control/ 子目录（0700）下，socket 文件
// 权限收紧为 0600。第一条会话以主连接（ssh -M -S <socket>）启动；后续
// 终端、命令、SFTP、端口转发等消费者只要传入同一个 ResolveRequest，就
// 会拿到同一个 socket 并从连接（ControlMaster=no）复用已有 SSH 连接。
//
// 生命周期与首个终端会话绑定：主会话退出或失败时立即清理该 socket 并
// 唤醒等待者；管理器创建/启动主连接前会清理遗留 socket（死 socket 直接
// 删除，仍存活的遗留主进程通过 ssh -O exit 结束）。
const (
	controlSocketPrefix    = "m-"
	controlSocketSuffix    = ".sock"
	controlSocketHashBytes = 8
	// macOS sun_path 共 104 字节（含结尾 NUL）；OpenSSH 创建主监听前还会在
	// ControlPath 后临时追加 ".随机串"（约 17 字节），因此基础路径需预留余量。
	maxControlSocketPathBytes = 83
	controlSocketPollInterval = 15 * time.Millisecond
	controlSocketOrphanWait   = 2 * time.Second
	controlSocketDialTimeout  = 150 * time.Millisecond
	controlCommandExitTimeout = 3 * time.Second
	controlPlaceholderTarget  = "dockmoor-mux-placeholder"
	controlMuxSocketPerm      = platform.FilePerm
)

// ControlMaster 相关错误。
var (
	// ErrControlMasterUnsupported 表示当前平台不支持 OpenSSH ControlMaster。
	ErrControlMasterUnsupported = errors.New("ssh: ControlMaster is not supported on this platform")
	// ErrControlMasterClosed 表示管理器已关闭或主连接已结束。
	ErrControlMasterClosed = errors.New("ssh: control master closed")
	// ErrControlMasterBusy 表示 socket 路径被占用或遗留主进程无法清理。
	ErrControlMasterBusy = errors.New("ssh: control master socket is busy")
	// ErrControlPathTooLong 表示 mux socket 路径超过 Unix socket 长度限制。
	ErrControlPathTooLong = errors.New("ssh: control master socket path is too long")
)

// ControlMasterSupported 报告当前平台是否启用 ControlMaster 复用。
// Windows 的 OpenSSH 不支持 Unix domain socket 多路复用，未来应以普通
// 连接降级（调用方不注入 ControlManager 即可）。
func ControlMasterSupported() bool {
	return runtime.GOOS != "windows"
}

// ControlRole 表示当前租约在主/从连接中的角色。
type ControlRole string

const (
	// ControlRoleMaster 是创建 mux socket 的主连接。
	ControlRoleMaster ControlRole = "master"
	// ControlRoleSlave 是复用已有 mux socket 的从连接。
	ControlRoleSlave ControlRole = "slave"
)

// ControlManager 管理某个 control 目录下的全部 ControlMaster socket。
// 可被多个 goroutine 并发调用。
type ControlManager struct {
	resolver *Resolver
	dir      string

	mu     sync.Mutex
	closed bool
	slots  map[string]*controlSlot
}

// controlSlot 是某个 socket 路径的共享槽位：最多一个主连接，多个从连接。
type controlSlot struct {
	path string
	// ready 在 socket 已出现并收紧为 0600 时以 nil 关闭；主连接在就绪前
	// 失败/关闭时以错误关闭。由 manager.mu 保护写入，channel 关闭提供可见性。
	ready       chan struct{}
	readyOnce   sync.Once
	readyErr    error
	masterReady bool
	done        chan struct{}
	doneOnce    sync.Once
}

func newControlSlot(path string) *controlSlot {
	return &controlSlot{
		path:  path,
		ready: make(chan struct{}),
		done:  make(chan struct{}),
	}
}

func (s *controlSlot) setReadyLocked(err error) {
	s.readyOnce.Do(func() {
		s.readyErr = err
		if err == nil {
			s.masterReady = true
		}
		close(s.ready)
	})
}

func (s *controlSlot) closeDone() {
	s.doneOnce.Do(func() { close(s.done) })
}

// ControlLease 是一次主/从连接的租约。Release/Fail 可重复调用。
type ControlLease struct {
	manager    *ControlManager
	slot       *controlSlot
	role       ControlRole
	socketPath string
	once       sync.Once
}

// Role 返回主/从角色。
func (l *ControlLease) Role() ControlRole {
	if l == nil {
		return ""
	}
	return l.role
}

// IsMaster 报告当前租约是否为主连接。
func (l *ControlLease) IsMaster() bool {
	return l != nil && l.role == ControlRoleMaster
}

// SocketPath 返回该连接固定的 mux socket 路径。
func (l *ControlLease) SocketPath() string {
	if l == nil {
		return ""
	}
	return l.socketPath
}

// SessionOptions 返回传给 Resolver.StartSessionWithOptions 的参数。
func (l *ControlLease) SessionOptions() SessionOptions {
	if l == nil {
		return SessionOptions{}
	}
	mode := "no"
	if l.role == ControlRoleMaster {
		mode = "yes"
	}
	return SessionOptions{ControlPath: l.socketPath, ControlMaster: mode}
}

// Started 通知管理器主连接子进程已启动，开始监视 mux socket 出现并收紧
// 权限。从连接无需调用（调用为空操作）。
func (l *ControlLease) Started() {
	if l == nil || l.role != ControlRoleMaster {
		return
	}
	l.manager.startReadyWatcher(l)
}

// WaitReady 等待主连接 mux socket 就绪；从连接立即返回 nil。
func (l *ControlLease) WaitReady(ctx context.Context) error {
	if l == nil || l.role != ControlRoleMaster {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-l.slot.ready:
		l.manager.mu.Lock()
		err := l.slot.readyErr
		l.manager.mu.Unlock()
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Fail 在主连接进程尚未启动/建立失败时结束租约，并把失败告知等待者。
func (l *ControlLease) Fail(err error) {
	l.finish(err)
}

// Release 结束租约：主连接会清理 mux socket 并唤醒等待者；从连接只释放自身。
func (l *ControlLease) Release() {
	l.finish(nil)
}

func (l *ControlLease) finish(cause error) {
	if l == nil {
		return
	}
	l.once.Do(func() {
		l.manager.releaseLease(l, cause)
	})
}

// NewControlManager 创建管理器：确保 control 目录存在且为 0700，并清理
// 目录中遗留的 mux socket。dir 必须是绝对路径。
func NewControlManager(resolver *Resolver, dir string) (*ControlManager, error) {
	if resolver == nil {
		return nil, errors.New("ssh: nil resolver")
	}
	if !ControlMasterSupported() {
		return nil, ErrControlMasterUnsupported
	}
	if dir == "" || !filepath.IsAbs(dir) || strings.ContainsRune(dir, '\x00') {
		return nil, fmt.Errorf("ssh: invalid control directory: %q", dir)
	}
	dir = filepath.Clean(dir)
	if err := platform.EnsurePrivateDir(dir); err != nil {
		return nil, fmt.Errorf("ssh: prepare control directory: %w", err)
	}
	m := &ControlManager{
		resolver: resolver,
		dir:      dir,
		slots:    make(map[string]*controlSlot),
	}
	if _, err := m.CleanupStaleSockets(); err != nil {
		return nil, err
	}
	return m, nil
}

// ActiveSocket 报告请求对应的 ControlMaster 是否已就绪且 mux socket 仍然存活。
// 返回值 path 始终是该请求确定性的 socket 路径（即使尚不活跃）。
// 该查询只检查本管理器已登记的槽位与本地 Unix socket，不发起 SSH 连接。
func (m *ControlManager) ActiveSocket(req ResolveRequest) (path string, active bool, err error) {
	if m == nil || m.resolver == nil {
		return "", false, errors.New("ssh: nil control manager")
	}
	path, err = m.SocketPath(req)
	if err != nil {
		return "", false, err
	}
	m.mu.Lock()
	slot := m.slots[path]
	ready := !m.closed && slot != nil && slot.masterReady
	m.mu.Unlock()
	if !ready {
		return path, false, nil
	}
	return path, m.SocketAlive(path), nil
}

// SocketAlive 报告 path 当前是否是可连接的 Unix domain socket。
// 用于端口转发状态刷新：主连接退出后 socket 被清理或失效，复用它的转发随之停止。
func (m *ControlManager) SocketAlive(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return false
	}
	return muxSocketAlive(path)
}

// Dir 返回 mux socket 目录。
func (m *ControlManager) Dir() string {
	if m == nil {
		return ""
	}
	return m.dir
}

// SocketPath 返回请求对应的确定性 mux socket 路径（不创建/检查 socket）。
// 路径由 target/user/port/规范化 configPath 的 SHA-256 前 8 字节生成，
// 不暴露主机名、用户名或端口。
func (m *ControlManager) SocketPath(req ResolveRequest) (string, error) {
	if m == nil || m.resolver == nil {
		return "", errors.New("ssh: nil control manager")
	}
	configPath, _, err := m.resolver.prepareRequest(req)
	if err != nil {
		return "", err
	}
	key := strings.Join([]string{
		"dockmoor-control-v1",
		req.Target,
		req.User,
		strconv.Itoa(req.Port),
		configPath,
	}, "\x00")
	sum := sha256.Sum256([]byte(key))
	name := controlSocketPrefix + hex.EncodeToString(sum[:controlSocketHashBytes]) + controlSocketSuffix
	path := filepath.Join(m.dir, name)
	if len(path) > maxControlSocketPathBytes {
		return "", fmt.Errorf("%w: %d bytes (max %d)", ErrControlPathTooLong, len(path), maxControlSocketPathBytes)
	}
	return path, nil
}

// Acquire 为请求获取一个 ControlLease：
//   - 已有就绪的主连接时返回从连接租约（立即复用，不新建主连接）；
//   - 没有主连接时成为主连接候选：清理该路径的遗留 socket 后返回主连接租约，
//     调用方负责校验主机密钥并启动 ssh；
//   - 主连接正在建立时等待其就绪（受 ctx 取消约束）；若主连接在就绪前
//     失败，本调用会自动重试并有机会成为新的主连接。
func (m *ControlManager) Acquire(ctx context.Context, req ResolveRequest) (*ControlLease, error) {
	if m == nil || m.resolver == nil {
		return nil, errors.New("ssh: nil control manager")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	path, err := m.SocketPath(req)
	if err != nil {
		return nil, err
	}
	for {
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return nil, ErrControlMasterClosed
		}
		if slot := m.slots[path]; slot != nil {
			if slot.masterReady {
				m.mu.Unlock()
				return &ControlLease{manager: m, slot: slot, role: ControlRoleSlave, socketPath: path}, nil
			}
			ready := slot.ready
			m.mu.Unlock()
			select {
			case <-ready:
				// 主连接就绪则回到循环获取从连接；失败/关闭则槽位已被移除，
				// 回到循环争取成为新的主连接。
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		slot := newControlSlot(path)
		lease := &ControlLease{manager: m, slot: slot, role: ControlRoleMaster, socketPath: path}
		m.slots[path] = slot
		m.mu.Unlock()

		if err := m.prepareMasterSocket(path); err != nil {
			lease.Fail(err)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			return nil, err
		}
		m.mu.Lock()
		closed := m.closed
		m.mu.Unlock()
		if closed {
			lease.Fail(ErrControlMasterClosed)
			return nil, ErrControlMasterClosed
		}
		return lease, nil
	}
}

// prepareMasterSocket 在主连接启动前处理同一路径的遗留 socket：
// 不存在的直接通过；死 socket 删除；仍存活的遗留主进程通过 ssh -O exit
// 结束并等待 socket 消失。绝不删除普通文件。
func (m *ControlManager) prepareMasterSocket(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("ssh: stat control socket: %w", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%w: %s exists and is not a socket", ErrControlMasterBusy, path)
	}
	if muxSocketAlive(path) {
		if err := m.terminateOrphan(path); err != nil {
			return err
		}
	}
	return removeControlSocket(path)
}

// CleanupStaleSockets 扫描 control 目录并清理未登记的 mux socket：
// 死 socket 直接删除；仍存活的遗留主进程发送 ssh -O exit 后删除。
// 正在本管理器中使用的 socket 不受影响。
func (m *ControlManager) CleanupStaleSockets() (int, error) {
	if m == nil {
		return 0, errors.New("ssh: nil control manager")
	}
	if err := platform.EnsurePrivateDir(m.dir); err != nil {
		return 0, fmt.Errorf("ssh: prepare control directory: %w", err)
	}
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return 0, fmt.Errorf("ssh: read control directory: %w", err)
	}
	removed := 0
	var firstErr error
	for _, entry := range entries {
		name := entry.Name()
		if !isControlSocketName(name) {
			continue
		}
		path := filepath.Join(m.dir, name)
		m.mu.Lock()
		_, active := m.slots[path]
		m.mu.Unlock()
		if active {
			continue
		}
		info, statErr := os.Lstat(path)
		if statErr != nil {
			if os.IsNotExist(statErr) {
				continue
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("ssh: stat control socket: %w", statErr)
			}
			continue
		}
		if info.Mode()&os.ModeSocket == 0 {
			continue
		}
		if muxSocketAlive(path) {
			if err := m.terminateOrphan(path); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
		}
		if err := removeControlSocket(path); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed++
	}
	return removed, firstErr
}

// isControlSocketName 匹配最终 mux socket（m-<hash>.sock）及 OpenSSH 启动
// 阶段可能遗留的临时监听文件（m-<hash>.sock.<random>）。调用方仍需确认
// 路径确实是 Unix socket 才会删除。
func isControlSocketName(name string) bool {
	if !strings.HasPrefix(name, controlSocketPrefix) {
		return false
	}
	return strings.HasSuffix(name, controlSocketSuffix) ||
		strings.Contains(name, controlSocketSuffix+".")
}

// Close 关闭管理器：拒绝新的 Acquire，清理所有已登记槽位的 socket 并
// 唤醒等待者。调用方应先关闭会话（ends 子进程），再调用 Close。
func (m *ControlManager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	slots := make([]*controlSlot, 0, len(m.slots))
	for _, slot := range m.slots {
		slots = append(slots, slot)
	}
	m.slots = make(map[string]*controlSlot)
	var firstErr error
	for _, slot := range slots {
		slot.closeDone()
		slot.setReadyLocked(ErrControlMasterClosed)
		if err := removeControlSocket(slot.path); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	m.mu.Unlock()
	return firstErr
}

func (m *ControlManager) releaseLease(l *ControlLease, cause error) {
	if l == nil || l.role != ControlRoleMaster {
		return
	}
	m.mu.Lock()
	slot := l.slot
	slot.closeDone()
	if !slot.masterReady {
		if cause == nil {
			cause = ErrControlMasterClosed
		}
		slot.setReadyLocked(cause)
	}
	if m.slots[slot.path] == slot {
		delete(m.slots, slot.path)
		// 持有 m.mu 删除 socket，避免新主连接在同一路径创建 socket 后被旧
		// 租约的清理动作误删。普通文件绝不删除。
		_ = removeControlSocket(slot.path)
	}
	m.mu.Unlock()
}

func (m *ControlManager) startReadyWatcher(l *ControlLease) {
	slot := l.slot
	go func() {
		ticker := time.NewTicker(controlSocketPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-slot.done:
				return
			default:
			}
			info, err := os.Lstat(slot.path)
			if err == nil {
				if info.Mode()&os.ModeSocket == 0 {
					l.Fail(fmt.Errorf("%w: %s is not a socket", ErrControlMasterBusy, slot.path))
					return
				}
				if err := ensureControlSocketPerm(slot.path); err != nil {
					if os.IsNotExist(err) {
						// master 尚未把 socket 落盘/被替换，继续等待下一次轮询。
					} else {
						l.Fail(err)
						return
					}
				} else {
					m.mu.Lock()
					if m.closed || m.slots[slot.path] != slot {
						m.mu.Unlock()
						return
					}
					slot.setReadyLocked(nil)
					m.mu.Unlock()
					return
				}
			} else if !os.IsNotExist(err) {
				l.Fail(fmt.Errorf("ssh: stat control socket: %w", err))
				return
			}
			select {
			case <-slot.done:
				return
			case <-ticker.C:
			}
		}
	}()
}

// ensureControlSocketPerm 把 mux socket 权限收紧为 0600 并再次校验。
func ensureControlSocketPerm(path string) error {
	if err := os.Chmod(path, controlMuxSocketPerm); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%w: %s is not a socket", ErrControlMasterBusy, path)
	}
	if info.Mode().Perm() != controlMuxSocketPerm {
		return fmt.Errorf("ssh: control socket %s mode = %04o, want %04o", path, info.Mode().Perm(), controlMuxSocketPerm)
	}
	return nil
}

// removeControlSocket 删除确认是 Unix socket 的路径；普通文件/目录不删除。
func removeControlSocket(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("ssh: stat control socket: %w", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%w: refusing to remove non-socket %s", ErrControlMasterBusy, path)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("ssh: remove control socket: %w", err)
	}
	return nil
}

// muxSocketAlive 通过 Unix domain socket 连接判断是否有监听者。
func muxSocketAlive(path string) bool {
	conn, err := net.DialTimeout("unix", path, controlSocketDialTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// terminateOrphan 结束未登记的遗留 ControlMaster 进程（例如上次内核
// 异常退出留下的主连接），并等待其 socket 消失。
func (m *ControlManager) terminateOrphan(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), controlCommandExitTimeout)
	defer cancel()
	// -O exit 只与本地 mux socket 通信，不解析/连接远端；-F /dev/null
	// 避免读取用户 ssh_config 对占位目标的副作用。
	cmd := exec.CommandContext(ctx, m.resolver.sshPath,
		"-F", os.DevNull,
		"-S", path,
		"-O", "exit",
		"--", controlPlaceholderTarget,
	)
	cmd.Env = resolverEnvironment()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: terminate leftover control master: %v: %s",
			ErrControlMasterBusy, err, strings.TrimSpace(string(out)))
	}
	deadline := time.Now().Add(controlSocketOrphanWait)
	for {
		if _, statErr := os.Lstat(path); os.IsNotExist(statErr) {
			return nil
		} else if statErr != nil {
			return fmt.Errorf("ssh: stat control socket: %w", statErr)
		}
		if !muxSocketAlive(path) {
			return removeControlSocket(path)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%w: leftover control master did not exit", ErrControlMasterBusy)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
