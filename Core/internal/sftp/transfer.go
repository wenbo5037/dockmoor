package sftp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	pkgsftp "github.com/pkg/sftp"

	"dockmoor/core/internal/platform"
	"dockmoor/core/internal/security"
	"dockmoor/core/internal/storage"
)

const (
	transferBufferBytes      = 32 * 1024
	transferWaitTime         = 3 * time.Second
	transferCancelGrace      = 600 * time.Millisecond
	maxConcurrentTransfers   = 2
	transferProgressInterval = 80 * time.Millisecond
)

// 传输方向。
const (
	DirectionDownload = "download"
	DirectionUpload   = "upload"
)

// 传输状态。
const (
	TransferQueued    = "queued"
	TransferRunning   = "running"
	TransferCompleted = "completed"
	TransferFailed    = "failed"
	TransferCancelled = "cancelled"
)

var (
	// ErrInvalidLocalPath 表示本地路径不合法（为空、非绝对路径、过长或含控制字符/非法文件名）。
	ErrInvalidLocalPath = errors.New("本地路径无效")
	// ErrTargetExists 表示下载或上传的目标文件已存在且未允许覆盖。
	ErrTargetExists = errors.New("目标文件已存在")
	// ErrTransferNotFound 表示指定 ID 的传输任务不存在。
	ErrTransferNotFound = errors.New("SFTP 传输任务不存在")
	// ErrTransferActive 表示传输任务仍在进行中，暂时不能移除。
	ErrTransferActive = errors.New("SFTP 传输仍在进行中")
)

// TransferOptions 控制单文件传输的覆盖与断点续传行为。
// Resume=true 时取消或失败会保留临时文件，后续同目标传输或重试会从已传输位置继续。
type TransferOptions struct {
	Overwrite bool
	Resume    bool
}

// TransferInfo 是上传/下载任务的只读状态。
type TransferInfo struct {
	ID               string `json:"id"`
	SessionID        string `json:"sessionId"`
	Direction        string `json:"direction"`
	Name             string `json:"name"`
	RemotePath       string `json:"remotePath"`
	LocalPath        string `json:"localPath"`
	State            string `json:"state"`
	BytesTransferred int64  `json:"bytesTransferred"`
	TotalBytes       int64  `json:"totalBytes"`
	Error            string `json:"error,omitempty"`
	CreatedAt        int64  `json:"createdAt"`
	FinishedAt       int64  `json:"finishedAt,omitempty"`
	// Restored 表示该记录由内核重启后从持久化历史恢复。
	Restored bool `json:"restored,omitempty"`
	// Interrupted 表示该历史任务在内核退出时仍处于运行/排队状态，可在匹配主机的当前会话中重试。
	Interrupted bool `json:"interrupted,omitempty"`
	// Resume 表示任务启用断点续传；历史中断任务重试时会沿用该设置自动续传。
	Resume bool `json:"resume,omitempty"`
	// Target 是任务所属 SFTP 会话的目标主机，用于历史任务重试时校验当前会话主机一致。
	Target string `json:"target,omitempty"`
}

type transfer struct {
	info           TransferInfo
	ctx            context.Context
	cancel         context.CancelFunc
	done           chan struct{}
	started        bool
	overwrite      bool
	resume         bool
	lastProgressAt time.Time
	run            func(job *transfer, client *pkgsftp.Client) error
	restored       bool
	interrupted    bool
}

// TransferStore 是 SFTP 传输历史的持久化接口，由 storage.Store 实现。
type TransferStore interface {
	SaveSFTPTransfer(rec storage.SFTPTransferRecord) error
	ListSFTPTransfers() ([]storage.SFTPTransferRecord, error)
	DeleteSFTPTransfer(id string) error
}

// AttachTransferStore 挂载传输历史存储并恢复上次内核运行留下的记录。
// 重启时仍处于 queued / running 的任务会被标记为 failed、Interrupted=true 并写入中断原因；
// 所有恢复的记录都标记为 Restored。只有 Interrupted=true 的历史任务可在匹配主机的新会话中重试。
func (m *Manager) AttachTransferStore(store TransferStore) error {
	if m == nil || store == nil {
		return fmt.Errorf("SFTP 传输存储不可用")
	}
	records, err := store.ListSFTPTransfers()
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	m.transferStore = store
	if m.transfers == nil {
		m.transfers = make(map[string]*transfer)
	}
	now := time.Now().UnixMilli()
	var firstErr error
	for _, rec := range records {
		if n := parseTransferIDNumber(rec.ID); n > m.nextTransferID {
			m.nextTransferID = n
		}
		if _, exists := m.transfers[rec.ID]; exists {
			continue
		}
		info := TransferInfo{
			ID:               rec.ID,
			SessionID:        rec.SessionID,
			Direction:        rec.Direction,
			Name:             rec.Name,
			RemotePath:       rec.RemotePath,
			LocalPath:        rec.LocalPath,
			State:            rec.State,
			BytesTransferred: rec.BytesTransferred,
			TotalBytes:       rec.TotalBytes,
			Error:            rec.Error,
			CreatedAt:        rec.CreatedAt,
			FinishedAt:       rec.FinishedAt,
			Restored:         true,
			Interrupted:      rec.Interrupted,
			Resume:           rec.Resume,
			Target:           rec.Target,
		}
		switch rec.State {
		case TransferQueued, TransferRunning:
			info.State = TransferFailed
			info.Error = "内核已重启，传输已中断，请重新发起"
			info.Interrupted = true
			info.FinishedAt = now
			rec.State = info.State
			rec.Error = info.Error
			rec.Interrupted = true
			rec.FinishedAt = now
			if saveErr := store.SaveSFTPTransfer(rec); saveErr != nil && firstErr == nil {
				firstErr = saveErr
			}
		case TransferCompleted, TransferFailed, TransferCancelled:
			if info.FinishedAt <= 0 {
				info.FinishedAt = info.CreatedAt
			}
		default:
			info.State = TransferFailed
			info.Error = "无法识别的传输状态"
			info.Interrupted = false
			info.FinishedAt = now
			rec.State = info.State
			rec.Error = info.Error
			rec.Interrupted = false
			rec.FinishedAt = now
			if saveErr := store.SaveSFTPTransfer(rec); saveErr != nil && firstErr == nil {
				firstErr = saveErr
			}
		}
		job := &transfer{
			info:        info,
			done:        make(chan struct{}),
			overwrite:   rec.Overwrite,
			resume:      rec.Resume,
			restored:    true,
			interrupted: rec.Interrupted,
		}
		close(job.done)
		m.transfers[info.ID] = job
		m.transferOrder = append(m.transferOrder, info.ID)
	}
	return firstErr
}

func parseTransferIDNumber(id string) uint64 {
	if !strings.HasPrefix(id, "transfer-") {
		return 0
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(id, "transfer-"), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func (m *Manager) persistJobLocked(job *transfer) {
	if m.transferStore == nil || job == nil {
		return
	}
	info := job.info
	_ = m.transferStore.SaveSFTPTransfer(storage.SFTPTransferRecord{
		ID:               info.ID,
		SessionID:        info.SessionID,
		Direction:        info.Direction,
		Name:             info.Name,
		RemotePath:       info.RemotePath,
		LocalPath:        info.LocalPath,
		State:            info.State,
		BytesTransferred: info.BytesTransferred,
		TotalBytes:       info.TotalBytes,
		Error:            info.Error,
		CreatedAt:        info.CreatedAt,
		FinishedAt:       info.FinishedAt,
		Overwrite:        job.overwrite,
		Resume:           job.resume,
		Interrupted:      job.interrupted,
		Target:           info.Target,
	})
}

func (m *Manager) deleteTransferRecordLocked(id string) {
	if m.transferStore == nil {
		return
	}
	_ = m.transferStore.DeleteSFTPTransfer(id)
}

// StartDownload 校验参数并启动异步下载任务：把远端 remotePath 写到本地 localPath。
// overwrite=false 时若本地目标已存在返回 ErrTargetExists；下载先写入同目录临时文件，
// 成功后再原子提交，取消或失败不会破坏既有目标文件。
func (m *Manager) StartDownload(ctx context.Context, sessionID, remotePath, localPath string, overwrite bool) (TransferInfo, error) {
	return m.StartDownloadWithOptions(ctx, sessionID, remotePath, localPath, TransferOptions{Overwrite: overwrite})
}

// StartDownloadWithOptions 与 StartDownload 相同，但可选择断点续传。
func (m *Manager) StartDownloadWithOptions(ctx context.Context, sessionID, remotePath, localPath string, options TransferOptions) (TransferInfo, error) {
	if m == nil || m.resolver == nil {
		return TransferInfo{}, ErrUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cleanRemote, err := validateRemotePath(remotePath)
	if err != nil {
		return TransferInfo{}, err
	}
	cleanLocal, err := validateLocalPath(localPath)
	if err != nil {
		return TransferInfo{}, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return TransferInfo{}, ErrClosed
	}
	s := m.sessions[sessionID]
	if s == nil {
		m.mu.Unlock()
		return TransferInfo{}, ErrNotFound
	}
	state := s.info.State
	failure := s.info.Error
	client := s.client
	m.mu.Unlock()
	if state != StateConnected || client == nil {
		if failure == "" {
			failure = "会话已结束"
		}
		return TransferInfo{}, fmt.Errorf("%w：%s", ErrFailed, failure)
	}

	// 本地目标预检：拒绝目录与符号链接；未允许覆盖时已存在返回 ErrTargetExists。
	if info, statErr := os.Lstat(cleanLocal); statErr == nil {
		if info.IsDir() {
			return TransferInfo{}, fmt.Errorf("%w：本地目标是目录", ErrInvalidLocalPath)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return TransferInfo{}, fmt.Errorf("%w：本地目标是符号链接，拒绝写入", ErrInvalidLocalPath)
		}
		if !options.Overwrite {
			return TransferInfo{}, ErrTargetExists
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return TransferInfo{}, fmt.Errorf("%w：%s", ErrOperationFailed, cleanError(statErr.Error()))
	}
	parent := filepath.Dir(cleanLocal)
	parentInfo, statErr := os.Stat(parent)
	if statErr != nil || !parentInfo.IsDir() {
		return TransferInfo{}, fmt.Errorf("%w：本地目录不存在", ErrOperationFailed)
	}

	remoteInfo, statErr := client.Stat(cleanRemote)
	if statErr != nil {
		return TransferInfo{}, fmt.Errorf("%w：%s", ErrOperationFailed, cleanRemoteError(statErr))
	}
	if remoteInfo.IsDir() {
		return TransferInfo{}, fmt.Errorf("%w：远端目标是目录", ErrOperationFailed)
	}

	infos, err := m.registerTransfers(sessionID, []transferSpec{{
		direction:  DirectionDownload,
		name:       path.Base(cleanRemote),
		remotePath: cleanRemote,
		localPath:  cleanLocal,
		total:      remoteInfo.Size(),
		overwrite:  options.Overwrite,
		resume:     options.Resume,
		run: func(job *transfer, client *pkgsftp.Client) error {
			return runDownload(job.ctx, m, job, client, cleanRemote, cleanLocal, options.Overwrite, options.Resume)
		},
	}})
	if err != nil {
		return TransferInfo{}, err
	}
	if len(infos) == 0 {
		return TransferInfo{}, ErrClosed
	}
	return infos[0], nil
}

// StartUpload 校验参数并启动异步上传任务：把本地 localPath 写到远端 remotePath。
// 上传先写入远端同目录临时文件，成功后再重命名到目标；取消或失败不会破坏既有远端文件。
func (m *Manager) StartUpload(ctx context.Context, sessionID, localPath, remotePath string, overwrite bool) (TransferInfo, error) {
	return m.StartUploadWithOptions(ctx, sessionID, localPath, remotePath, TransferOptions{Overwrite: overwrite})
}

// StartUploadWithOptions 与 StartUpload 相同，但可选择断点续传；续传使用确定性的远端临时文件与元数据文件。
func (m *Manager) StartUploadWithOptions(ctx context.Context, sessionID, localPath, remotePath string, options TransferOptions) (TransferInfo, error) {
	if m == nil || m.resolver == nil {
		return TransferInfo{}, ErrUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cleanLocal, err := validateLocalPath(localPath)
	if err != nil {
		return TransferInfo{}, err
	}
	cleanRemote, err := validateRemotePath(remotePath)
	if err != nil {
		return TransferInfo{}, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return TransferInfo{}, ErrClosed
	}
	s := m.sessions[sessionID]
	if s == nil {
		m.mu.Unlock()
		return TransferInfo{}, ErrNotFound
	}
	state := s.info.State
	failure := s.info.Error
	client := s.client
	m.mu.Unlock()
	if state != StateConnected || client == nil {
		if failure == "" {
			failure = "会话已结束"
		}
		return TransferInfo{}, fmt.Errorf("%w：%s", ErrFailed, failure)
	}

	localInfo, statErr := os.Stat(cleanLocal)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return TransferInfo{}, fmt.Errorf("%w：本地文件不存在", ErrInvalidLocalPath)
		}
		return TransferInfo{}, fmt.Errorf("%w：%s", ErrOperationFailed, cleanError(statErr.Error()))
	}
	if localInfo.IsDir() {
		return TransferInfo{}, fmt.Errorf("%w：本地目标是目录，无法上传", ErrInvalidLocalPath)
	}
	if !localInfo.Mode().IsRegular() {
		return TransferInfo{}, fmt.Errorf("%w：仅支持上传普通文件", ErrInvalidLocalPath)
	}

	remoteDir := path.Dir(cleanRemote)
	dirInfo, statErr := client.Stat(remoteDir)
	if statErr != nil {
		return TransferInfo{}, fmt.Errorf("%w：远端目录不存在（%s）", ErrOperationFailed, cleanRemoteError(statErr))
	}
	if !dirInfo.IsDir() {
		return TransferInfo{}, fmt.Errorf("%w：远端父路径不是目录", ErrOperationFailed)
	}
	if targetInfo, statErr := client.Lstat(cleanRemote); statErr == nil {
		if targetInfo.IsDir() {
			return TransferInfo{}, fmt.Errorf("%w：远端目标是目录", ErrOperationFailed)
		}
		if targetInfo.Mode()&os.ModeSymlink != 0 {
			return TransferInfo{}, fmt.Errorf("%w：远端目标是符号链接，拒绝覆盖", ErrOperationFailed)
		}
		if !options.Overwrite {
			return TransferInfo{}, ErrTargetExists
		}
	} else if !isRemoteNotExist(statErr) {
		return TransferInfo{}, fmt.Errorf("%w：%s", ErrOperationFailed, cleanRemoteError(statErr))
	}

	var remoteTempPath string
	if options.Resume {
		remoteTempPath, _ = uploadResumePaths(remoteDir, cleanRemote)
	} else {
		remoteTempPath, err = randomRemoteTempPath(remoteDir)
		if err != nil {
			return TransferInfo{}, fmt.Errorf("%w：%s", ErrOperationFailed, cleanError(err.Error()))
		}
	}
	infos, err := m.registerTransfers(sessionID, []transferSpec{{
		direction:  DirectionUpload,
		name:       path.Base(cleanRemote),
		remotePath: cleanRemote,
		localPath:  cleanLocal,
		total:      localInfo.Size(),
		overwrite:  options.Overwrite,
		resume:     options.Resume,
		run: func(job *transfer, client *pkgsftp.Client) error {
			return runUpload(job.ctx, m, job, client, cleanLocal, cleanRemote, remoteTempPath, options.Overwrite, options.Resume)
		},
	}})
	if err != nil {
		return TransferInfo{}, err
	}
	if len(infos) == 0 {
		return TransferInfo{}, ErrClosed
	}
	return infos[0], nil
}

// ListTransfers 返回传输任务列表；sessionID 非空时只返回该 SFTP 会话的任务。
func (m *Manager) ListTransfers(sessionID string) []TransferInfo {
	if m == nil {
		return []TransferInfo{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]TransferInfo, 0, len(m.transferOrder))
	for _, id := range m.transferOrder {
		job := m.transfers[id]
		if job == nil {
			continue
		}
		if sessionID != "" && job.info.SessionID != sessionID && !job.restored {
			continue
		}
		out = append(out, job.info)
	}
	return out
}

// CancelTransfer 请求取消一条排队中或运行中的传输任务；任务已结束或不存在时按幂等处理。
func (m *Manager) CancelTransfer(transferID string) error {
	if m == nil {
		return ErrTransferNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.transfers[transferID]
	if job == nil {
		return ErrTransferNotFound
	}
	if job.info.State == TransferRunning || job.info.State == TransferQueued {
		m.cancelJobLocked(job)
	}
	return nil
}

// DismissTransfer 移除一条已结束的传输任务；排队中或运行中的任务需先取消或等待完成。
func (m *Manager) DismissTransfer(transferID string) error {
	if m == nil {
		return ErrTransferNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.transfers[transferID]
	if job == nil {
		return ErrTransferNotFound
	}
	if job.info.State == TransferRunning || job.info.State == TransferQueued {
		return ErrTransferActive
	}
	delete(m.transfers, transferID)
	m.removeTransferOrderLocked(transferID)
	m.deleteTransferRecordLocked(transferID)
	return nil
}

// RetryTransfer 为失败或取消的任务按原方向和参数创建一个新的传输任务（新任务 ID）。
// 实时任务沿用原会话；恢复的历史中断任务必须通过 RetryTransferInSession 指定当前会话。
func (m *Manager) RetryTransfer(ctx context.Context, transferID string) (TransferInfo, error) {
	return m.RetryTransferInSession(ctx, transferID, "")
}

// RetryTransferInSession 重试失败/取消的实时任务，或在指定当前 SFTP 会话中重试内核重启
// 中断的历史任务。历史任务必须处于 Interrupted+failed 状态、当前会话目标与历史记录一致，
// 并自动沿用原 overwrite 与 resume 设置（若原任务启用断点续传则继续已有部分文件）。
func (m *Manager) RetryTransferInSession(ctx context.Context, transferID, sessionID string) (TransferInfo, error) {
	if m == nil {
		return TransferInfo{}, ErrTransferNotFound
	}
	m.mu.Lock()
	job := m.transfers[transferID]
	if job == nil {
		m.mu.Unlock()
		return TransferInfo{}, ErrTransferNotFound
	}
	state := job.info.State
	originalSessionID := job.info.SessionID
	direction := job.info.Direction
	remotePath := job.info.RemotePath
	localPath := job.info.LocalPath
	overwrite := job.overwrite
	resume := job.resume
	restored := job.restored
	interrupted := job.interrupted
	target := job.info.Target
	m.mu.Unlock()

	if restored {
		if state == TransferCompleted {
			return TransferInfo{}, fmt.Errorf("%w：已完成的任务无需重试", ErrOperationFailed)
		}
		if state != TransferFailed || !interrupted {
			return TransferInfo{}, fmt.Errorf("%w：该历史传输记录不是可重试的中断任务，请重新发起传输", ErrOperationFailed)
		}
		if sessionID == "" {
			return TransferInfo{}, fmt.Errorf("%w：重试历史传输需要指定当前 SFTP 会话", ErrOperationFailed)
		}
		m.mu.Lock()
		s := m.sessions[sessionID]
		if s == nil {
			m.mu.Unlock()
			return TransferInfo{}, ErrNotFound
		}
		currentTarget := s.info.Target
		currentState := s.info.State
		failure := s.info.Error
		m.mu.Unlock()
		if currentState != StateConnected {
			if failure == "" {
				failure = "会话已结束"
			}
			return TransferInfo{}, fmt.Errorf("%w：%s", ErrFailed, failure)
		}
		if target == "" {
			return TransferInfo{}, fmt.Errorf("%w：历史记录缺少主机信息，请重新发起传输", ErrOperationFailed)
		}
		if currentTarget != target {
			return TransferInfo{}, fmt.Errorf("%w：历史任务属于主机 %q，当前会话为 %q，拒绝重试", ErrOperationFailed, target, currentTarget)
		}
		return m.startRetryTransfer(ctx, direction, sessionID, remotePath, localPath, overwrite, resume)
	}

	if sessionID != "" && sessionID != originalSessionID {
		return TransferInfo{}, fmt.Errorf("%w：指定会话与传输任务所属会话不一致", ErrOperationFailed)
	}
	switch state {
	case TransferRunning, TransferQueued:
		return TransferInfo{}, ErrTransferActive
	case TransferFailed, TransferCancelled:
	default:
		return TransferInfo{}, fmt.Errorf("%w：已完成的任务无需重试", ErrOperationFailed)
	}
	return m.startRetryTransfer(ctx, direction, originalSessionID, remotePath, localPath, overwrite, resume)
}

func (m *Manager) startRetryTransfer(ctx context.Context, direction, sessionID, remotePath, localPath string, overwrite, resume bool) (TransferInfo, error) {
	if direction == DirectionDownload {
		return m.StartDownloadWithOptions(ctx, sessionID, remotePath, localPath, TransferOptions{Overwrite: overwrite, Resume: resume})
	}
	if direction == DirectionUpload {
		return m.StartUploadWithOptions(ctx, sessionID, localPath, remotePath, TransferOptions{Overwrite: overwrite, Resume: resume})
	}
	return TransferInfo{}, fmt.Errorf("%w：未知的传输方向", ErrOperationFailed)
}

const maxAutoRetryPerSession = 16

// autoRetryRestoredForSession 在开启自动重试的新 SFTP 会话建立后，为本进程内尚未自动尝试过
// 且目标主机一致的历史中断任务各创建一次重试任务；尝试失败会保留历史记录供手动重试。
func (m *Manager) autoRetryRestoredForSession(sessionID, target string) {
	if m == nil || sessionID == "" || target == "" {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	if m.autoRetried == nil {
		m.autoRetried = make(map[string]bool)
	}
	ids := make([]string, 0)
	for _, id := range m.transferOrder {
		job := m.transfers[id]
		if job == nil || !job.restored || !job.interrupted || job.info.State != TransferFailed {
			continue
		}
		if job.info.Target == "" || job.info.Target != target || m.autoRetried[id] {
			continue
		}
		m.autoRetried[id] = true
		ids = append(ids, id)
		if len(ids) >= maxAutoRetryPerSession {
			break
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		_, _ = m.RetryTransferInSession(context.Background(), id, sessionID)
	}
}

type transferSpec struct {
	direction  string
	name       string
	remotePath string
	localPath  string
	total      int64
	overwrite  bool
	resume     bool
	run        func(job *transfer, client *pkgsftp.Client) error
}

func (m *Manager) registerTransfer(
	sessionID, direction, name, remotePath, localPath string,
	total int64,
	overwrite bool,
	run func(job *transfer, client *pkgsftp.Client) error,
) (TransferInfo, error) {
	infos, err := m.registerTransfers(sessionID, []transferSpec{{
		direction:  direction,
		name:       name,
		remotePath: remotePath,
		localPath:  localPath,
		total:      total,
		overwrite:  overwrite,
		run:        run,
	}})
	if err != nil {
		return TransferInfo{}, err
	}
	if len(infos) == 0 {
		return TransferInfo{}, ErrClosed
	}
	return infos[0], nil
}

// registerTransfers 在同一个锁区间内创建一批传输任务并统一派发；任一前置检查失败时不会创建任何任务。
func (m *Manager) registerTransfers(sessionID string, specs []transferSpec) ([]TransferInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	if s := m.sessions[sessionID]; s == nil {
		return nil, ErrNotFound
	}
	if len(specs) == 0 {
		return []TransferInfo{}, nil
	}
	if m.transfers == nil {
		m.transfers = make(map[string]*transfer)
	}
	target := ""
	if s := m.sessions[sessionID]; s != nil {
		target = s.info.Target
	}
	out := make([]TransferInfo, 0, len(specs))
	for _, spec := range specs {
		ctx, cancel := context.WithCancel(context.Background())
		m.nextTransferID++
		id := fmt.Sprintf("transfer-%d", m.nextTransferID)
		job := &transfer{
			info: TransferInfo{
				ID:         id,
				SessionID:  sessionID,
				Direction:  spec.direction,
				Name:       spec.name,
				RemotePath: spec.remotePath,
				LocalPath:  spec.localPath,
				State:      TransferQueued,
				TotalBytes: spec.total,
				CreatedAt:  time.Now().UnixMilli(),
				Resume:     spec.resume,
				Target:     target,
			},
			ctx:       ctx,
			cancel:    cancel,
			done:      make(chan struct{}),
			overwrite: spec.overwrite,
			resume:    spec.resume,
			run:       spec.run,
		}
		m.transfers[id] = job
		m.transferOrder = append(m.transferOrder, id)
		out = append(out, job.info)
	}
	m.dispatchTransfersLocked()
	for i := range out {
		if job := m.transfers[out[i].ID]; job != nil {
			out[i] = job.info
			m.persistJobLocked(job)
		}
	}
	return out, nil
}

// dispatchTransfersLocked 在持有 m.mu 时按创建顺序启动排队任务，最多同时运行 maxConcurrentTransfers 个。
func (m *Manager) dispatchTransfersLocked() {
	if m.closed {
		return
	}
	running := 0
	for _, id := range m.transferOrder {
		if job := m.transfers[id]; job != nil && job.info.State == TransferRunning {
			running++
		}
	}
	if running >= maxConcurrentTransfers {
		return
	}
	for _, id := range m.transferOrder {
		job := m.transfers[id]
		if job == nil || job.info.State != TransferQueued {
			continue
		}
		if job.ctx.Err() != nil {
			m.finishQueuedLocked(job, TransferCancelled, "")
			continue
		}
		s := m.sessions[job.info.SessionID]
		if s == nil || s.info.State != StateConnected || s.client == nil {
			detail := "SFTP 会话已断开"
			if s != nil && s.info.Error != "" {
				detail = s.info.Error
			}
			m.finishQueuedLocked(job, TransferFailed, detail)
			continue
		}
		if running >= maxConcurrentTransfers {
			break
		}
		job.started = true
		job.info.State = TransferRunning
		m.persistJobLocked(job)
		client := s.client
		running++
		go m.runTransferJob(job, client)
	}
}

func (m *Manager) runTransferJob(job *transfer, client *pkgsftp.Client) {
	defer close(job.done)
	err := job.run(job, client)
	m.finishTransfer(job, err)
}

// finishQueuedLocked 直接结束尚未启动的排队任务并关闭 done；必须持有 m.mu。
func (m *Manager) finishQueuedLocked(job *transfer, state, message string) {
	if job == nil || job.started || job.info.State != TransferQueued {
		return
	}
	job.info.State = state
	job.info.Error = message
	job.info.FinishedAt = time.Now().UnixMilli()
	m.persistJobLocked(job)
	close(job.done)
}

// cancelJobLocked 取消任务：排队中的任务立即转为 cancelled；运行中的任务由复制循环观察 ctx 后收尾。
func (m *Manager) cancelJobLocked(job *transfer) {
	if job == nil {
		return
	}
	switch job.info.State {
	case TransferQueued:
		job.cancel()
		m.finishQueuedLocked(job, TransferCancelled, "")
	case TransferRunning:
		job.cancel()
	}
}

func (m *Manager) finishTransfer(job *transfer, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if current := m.transfers[job.info.ID]; current == job {
		job.info.FinishedAt = time.Now().UnixMilli()
		if errors.Is(job.ctx.Err(), context.Canceled) {
			job.info.State = TransferCancelled
			job.info.Error = ""
		} else if err != nil {
			job.info.State = TransferFailed
			job.info.Error = cleanTransferError(err)
		} else {
			if job.info.Direction == DirectionDownload && job.info.TotalBytes <= 0 {
				job.info.TotalBytes = job.info.BytesTransferred
			}
			job.info.State = TransferCompleted
			job.info.Error = ""
		}
		m.persistJobLocked(job)
	}
	// 槽位释放后继续调度排队任务，即使当前任务所属会话已被关闭。
	m.dispatchTransfersLocked()
}

func (m *Manager) setTransferProgress(job *transfer, bytes int64, force bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if current := m.transfers[job.info.ID]; current != job || job.info.State != TransferRunning {
		return
	}
	now := time.Now()
	if !force && !job.lastProgressAt.IsZero() && now.Sub(job.lastProgressAt) < transferProgressInterval {
		return
	}
	job.info.BytesTransferred = bytes
	job.lastProgressAt = now
}

// collectSessionTransfersLocked 移除某会话的全部传输任务（取消运行中与排队中的任务）。
func (m *Manager) collectSessionTransfersLocked(sessionID string) []*transfer {
	if len(m.transfers) == 0 {
		return nil
	}
	var jobs []*transfer
	keptOrder := m.transferOrder[:0]
	for _, id := range m.transferOrder {
		job := m.transfers[id]
		if job == nil {
			continue
		}
		if job.restored {
			keptOrder = append(keptOrder, id)
			continue
		}
		if job.info.SessionID == sessionID {
			m.cancelJobLocked(job)
			jobs = append(jobs, job)
			delete(m.transfers, id)
			m.deleteTransferRecordLocked(id)
			continue
		}
		keptOrder = append(keptOrder, id)
	}
	m.transferOrder = keptOrder
	return jobs
}

// collectAllTransfersLocked 移除内存中的全部传输任务（取消运行中与排队中的任务）。
// 与 CloseSession 不同，内核关闭时保留持久化记录：运行中/排队中的任务保持原状态写入
// 存储，下次启动 AttachTransferStore 时会恢复并标记为中断失败。
func (m *Manager) collectAllTransfersLocked() []*transfer {
	jobs := make([]*transfer, 0, len(m.transferOrder))
	for _, id := range m.transferOrder {
		job := m.transfers[id]
		if job == nil || job.restored {
			continue
		}
		job.cancel()
		if job.info.State == TransferQueued && !job.started {
			close(job.done)
		}
		jobs = append(jobs, job)
	}
	m.transfers = make(map[string]*transfer)
	m.transferOrder = nil
	return jobs
}

func (m *Manager) removeTransferOrderLocked(transferID string) {
	for i, id := range m.transferOrder {
		if id == transferID {
			m.transferOrder = append(m.transferOrder[:i], m.transferOrder[i+1:]...)
			return
		}
	}
}

func waitForTransfers(jobs []*transfer, timeout time.Duration) {
	if len(jobs) == 0 {
		return
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for _, job := range jobs {
		select {
		case <-job.done:
		case <-deadline.C:
			return
		}
	}
}

func runDownload(ctx context.Context, m *Manager, job *transfer, client *pkgsftp.Client, remotePath, localPath string, overwrite, resume bool) error {
	remote, err := client.Open(remotePath)
	if err != nil {
		return fmt.Errorf("打开远端文件失败：%s", cleanRemoteError(err))
	}
	remoteClosed := false
	defer func() {
		if !remoteClosed {
			_ = remote.Close()
		}
	}()

	var temp *os.File
	tempPath := ""
	metaPath := ""
	cleanupPartial := true
	var written int64
	var expectedSize int64 = -1

	if resume {
		remoteInfo, statErr := client.Stat(remotePath)
		if statErr != nil {
			return fmt.Errorf("读取远端文件信息失败：%s", cleanRemoteError(statErr))
		}
		if remoteInfo.IsDir() {
			return fmt.Errorf("远端目标是目录")
		}
		expectedSize = remoteInfo.Size()
		partPath := downloadPartPath(localPath)
		metaPath = downloadMetaPath(partPath)
		tempPath = partPath
		meta := downloadResumeMeta{
			RemotePath:    remotePath,
			RemoteSize:    expectedSize,
			RemoteModTime: remoteInfo.ModTime().UnixNano(),
		}
		matched := false
		if existing, ok := readDownloadResumeMeta(metaPath); ok &&
			existing.RemotePath == meta.RemotePath &&
			existing.RemoteSize == meta.RemoteSize &&
			existing.RemoteModTime == meta.RemoteModTime {
			if file, openErr := platform.OpenPrivateFileNoFollow(partPath, os.O_WRONLY, 0o600); openErr == nil {
				if info, statErr := file.Stat(); statErr == nil && info.Mode().IsRegular() && info.Size() >= 0 && info.Size() <= expectedSize {
					temp = file
					written = info.Size()
					matched = true
				} else {
					_ = file.Close()
				}
			}
		}
		if !matched {
			removeDownloadPartial(partPath)
			file, openErr := platform.OpenPrivateFileNoFollow(partPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if openErr != nil {
				return fmt.Errorf("创建本地临时文件失败：%s", cleanError(openErr.Error()))
			}
			temp = file
			written = 0
			if metaErr := writeDownloadResumeMeta(metaPath, meta); metaErr != nil {
				_ = temp.Close()
				temp = nil
				removeDownloadPartial(partPath)
				return fmt.Errorf("写入断点信息失败：%s", cleanError(metaErr.Error()))
			}
		}
		if _, seekErr := temp.Seek(written, io.SeekStart); seekErr != nil {
			_ = temp.Close()
			temp = nil
			removeDownloadPartial(partPath)
			return fmt.Errorf("定位本地临时文件失败：%s", cleanError(seekErr.Error()))
		}
		if _, seekErr := remote.Seek(written, io.SeekStart); seekErr != nil {
			_ = temp.Close()
			temp = nil
			removeDownloadPartial(partPath)
			return fmt.Errorf("定位远端文件失败：%s", cleanRemoteError(seekErr))
		}
		cleanupPartial = false
		if written > 0 {
			m.setTransferProgress(job, written, true)
		}
	} else {
		dir := filepath.Dir(localPath)
		temp, err = os.CreateTemp(dir, ".dockmoor-download-*.part")
		if err != nil {
			return fmt.Errorf("创建本地临时文件失败：%s", cleanError(err.Error()))
		}
		tempPath = temp.Name()
	}

	tempClosed := false
	defer func() {
		if !tempClosed && temp != nil {
			_ = temp.Close()
		}
		if cleanupPartial {
			_ = os.Remove(tempPath)
			if metaPath != "" {
				_ = os.Remove(metaPath)
			}
		}
	}()

	buf := make([]byte, transferBufferBytes)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := remote.Read(buf)
		if n > 0 {
			if err := writeAll(temp, buf[:n]); err != nil {
				return fmt.Errorf("写入本地文件失败：%s", cleanError(err.Error()))
			}
			written += int64(n)
			m.setTransferProgress(job, written, false)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("读取远端文件失败：%s", cleanRemoteError(readErr))
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if resume && expectedSize >= 0 && written != expectedSize {
		return fmt.Errorf("远端文件在传输期间发生变化（预期 %d 字节，实际 %d 字节）", expectedSize, written)
	}
	if err := temp.Close(); err != nil {
		tempClosed = true
		return fmt.Errorf("关闭本地临时文件失败：%s", cleanError(err.Error()))
	}
	tempClosed = true
	remoteClosed = true
	if err := remote.Close(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("关闭远端文件失败：%s", cleanRemoteError(err))
	}
	if err := commitDownloadedFile(tempPath, localPath, overwrite); err != nil {
		return err
	}
	cleanupPartial = false
	if resume {
		_ = os.Remove(metaPath)
	}
	m.setTransferProgress(job, written, true)
	return nil
}

func runUpload(ctx context.Context, m *Manager, job *transfer, client *pkgsftp.Client, localPath, remotePath, remoteTempPath string, overwrite, resume bool) error {
	local, err := platform.OpenPrivateFileNoFollow(localPath, os.O_RDONLY, 0)
	if err != nil {
		return fmt.Errorf("打开本地文件失败：%s", cleanError(err.Error()))
	}
	defer local.Close()

	localInfo, err := local.Stat()
	if err != nil {
		return fmt.Errorf("读取本地文件信息失败：%s", cleanError(err.Error()))
	}
	if !localInfo.Mode().IsRegular() {
		return fmt.Errorf("%w：仅支持上传普通文件", ErrInvalidLocalPath)
	}
	localSize := localInfo.Size()
	localMod := localInfo.ModTime().UnixNano()

	metaPath := ""
	if resume {
		metaPath = remoteTempPath + ".meta"
	}
	var remote *pkgsftp.File
	var written int64
	cleanupRemote := true

	if resume {
		meta := uploadResumeMeta{
			RemotePath:   remotePath,
			LocalSize:    localSize,
			LocalModTime: localMod,
		}
		matched := false
		if existing, ok := readUploadResumeMeta(client, metaPath); ok && existing == meta {
			if info, statErr := client.Lstat(remoteTempPath); statErr == nil && info.Mode().IsRegular() && info.Size() >= 0 && info.Size() <= localSize {
				written = info.Size()
				matched = true
			}
		}
		if matched {
			remote, err = client.OpenFile(remoteTempPath, os.O_WRONLY)
			if err != nil {
				matched = false
				written = 0
				remote = nil
				removeUploadPartial(client, remoteTempPath, metaPath)
			}
		}
		if !matched {
			removeUploadPartial(client, remoteTempPath, metaPath)
			remote, err = client.OpenFile(remoteTempPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
			if err != nil {
				return fmt.Errorf("创建远端临时文件失败：%s", cleanRemoteError(err))
			}
			if metaErr := writeUploadResumeMeta(client, metaPath, meta); metaErr != nil {
				_ = remote.Close()
				remote = nil
				removeUploadPartial(client, remoteTempPath, metaPath)
				return fmt.Errorf("写入断点信息失败：%s", cleanRemoteError(metaErr))
			}
		}
		if _, seekErr := remote.Seek(written, io.SeekStart); seekErr != nil {
			_ = remote.Close()
			remote = nil
			return fmt.Errorf("定位远端临时文件失败：%s", cleanRemoteError(seekErr))
		}
		if _, seekErr := local.Seek(written, io.SeekStart); seekErr != nil {
			_ = remote.Close()
			remote = nil
			return fmt.Errorf("定位本地文件失败：%s", cleanError(seekErr.Error()))
		}
		cleanupRemote = false
		if written > 0 {
			m.setTransferProgress(job, written, true)
		}
	} else {
		remote, err = client.OpenFile(remoteTempPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			return fmt.Errorf("创建远端临时文件失败：%s", cleanRemoteError(err))
		}
	}

	remoteClosed := false
	defer func() {
		if !remoteClosed && remote != nil {
			_ = remote.Close()
		}
		if cleanupRemote {
			_ = client.Remove(remoteTempPath)
			if metaPath != "" {
				_ = client.Remove(metaPath)
			}
		}
	}()

	buf := make([]byte, transferBufferBytes)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := local.Read(buf)
		if n > 0 {
			if err := writeAllRemote(remote, buf[:n]); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return fmt.Errorf("写入远端文件失败：%s", cleanRemoteError(err))
			}
			written += int64(n)
			m.setTransferProgress(job, written, false)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("读取本地文件失败：%s", cleanError(readErr.Error()))
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if resume {
		if written != localSize {
			return fmt.Errorf("本地文件在传输期间发生变化（预期 %d 字节，实际 %d 字节）", localSize, written)
		}
		after, statErr := local.Stat()
		if statErr != nil || after.Size() != localSize || after.ModTime().UnixNano() != localMod {
			return fmt.Errorf("本地文件在传输期间发生变化，请重试")
		}
	}
	if err := remote.Close(); err != nil {
		remoteClosed = true
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("关闭远端临时文件失败：%s", cleanRemoteError(err))
	}
	remoteClosed = true
	if err := commitUploadedFile(client, remoteTempPath, remotePath, overwrite); err != nil {
		return err
	}
	cleanupRemote = false
	if resume {
		_ = client.Remove(metaPath)
	}
	m.setTransferProgress(job, written, true)
	return nil
}

func commitDownloadedFile(tempPath, localPath string, overwrite bool) error {
	if info, err := os.Lstat(localPath); err == nil {
		if info.IsDir() {
			return fmt.Errorf("%w：本地目标是目录", ErrInvalidLocalPath)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w：本地目标是符号链接，拒绝写入", ErrInvalidLocalPath)
		}
		if !overwrite {
			return ErrTargetExists
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("检查本地目标失败：%s", cleanError(err.Error()))
	}

	if !overwrite {
		if err := os.Link(tempPath, localPath); err != nil {
			if errors.Is(err, os.ErrExist) {
				return ErrTargetExists
			}
			return fmt.Errorf("提交本地文件失败：%s", cleanError(err.Error()))
		}
		_ = os.Remove(tempPath)
		return nil
	}
	if err := os.Rename(tempPath, localPath); err != nil {
		return fmt.Errorf("提交本地文件失败：%s", cleanError(err.Error()))
	}
	return nil
}

func commitUploadedFile(client *pkgsftp.Client, remoteTempPath, remotePath string, overwrite bool) error {
	if !overwrite {
		if _, err := client.Lstat(remotePath); err == nil {
			return ErrTargetExists
		} else if !isRemoteNotExist(err) {
			return fmt.Errorf("检查远端目标失败：%s", cleanRemoteError(err))
		}
		if err := client.Rename(remoteTempPath, remotePath); err != nil {
			return fmt.Errorf("提交远端文件失败：%s", cleanRemoteError(err))
		}
		return nil
	}
	if err := client.PosixRename(remoteTempPath, remotePath); err == nil {
		return nil
	}
	// 部分 SFTP 服务端不支持 posix-rename 扩展：先删除旧目标再普通重命名。
	if err := client.Remove(remotePath); err != nil && !isRemoteNotExist(err) {
		return fmt.Errorf("替换远端文件失败：%s", cleanRemoteError(err))
	}
	if err := client.Rename(remoteTempPath, remotePath); err != nil {
		return fmt.Errorf("提交远端文件失败：%s", cleanRemoteError(err))
	}
	return nil
}

func writeAll(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

func writeAllRemote(f *pkgsftp.File, p []byte) error {
	for len(p) > 0 {
		n, err := f.Write(p)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

func randomRemoteTempPath(dir string) (string, error) {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return path.Join(dir, ".dockmoor-upload-"+hex.EncodeToString(random[:])+".part"), nil
}

func validateLocalPath(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%w：路径为空", ErrInvalidLocalPath)
	}
	if len(raw) > maxPathBytes {
		return "", fmt.Errorf("%w：路径超过 %d 字节", ErrInvalidLocalPath, maxPathBytes)
	}
	if !utf8.ValidString(raw) || hasControlCharacter(raw) {
		return "", fmt.Errorf("%w：路径包含控制字符或无效 UTF-8", ErrInvalidLocalPath)
	}
	if !filepath.IsAbs(raw) {
		return "", fmt.Errorf("%w：必须为绝对路径", ErrInvalidLocalPath)
	}
	cleaned := filepath.Clean(raw)
	if cleaned == string(filepath.Separator) || filepath.Base(cleaned) == "." || filepath.Base(cleaned) == "" {
		return "", fmt.Errorf("%w：必须是文件路径", ErrInvalidLocalPath)
	}
	return cleaned, nil
}

func isRemoteNotExist(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, pkgsftp.ErrSSHFxNoSuchFile) {
		return true
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "no such file") || strings.Contains(message, "not exist")
}

func cleanRemoteError(err error) string {
	if err == nil {
		return "未知错误"
	}
	if isRemoteNotExist(err) {
		return "远端文件或目录不存在"
	}
	return truncateBytes(strings.TrimSpace(security.Redact(err.Error())), maxErrorDetailBytes)
}

func cleanTransferError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return ""
	}
	if errors.Is(err, ErrTargetExists) {
		return "目标文件已存在"
	}
	return truncateBytes(strings.TrimSpace(security.Redact(err.Error())), maxErrorDetailBytes)
}
