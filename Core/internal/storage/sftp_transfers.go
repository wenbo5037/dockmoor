package storage

import (
	"errors"
	"fmt"
	"strings"
)

// SFTPTransferRecord 是持久化的 SFTP 传输任务记录（只含远端/本地路径与进度元数据，不含任何凭据）。
type SFTPTransferRecord struct {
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
	Overwrite        bool   `json:"overwrite,omitempty"`
	Resume           bool   `json:"resume,omitempty"`
	// Interrupted 表示该记录由内核退出时的运行中/排队中任务恢复而来，可在匹配主机的当前会话中重试。
	Interrupted bool `json:"interrupted,omitempty"`
	// Target 是创建任务时的 SFTP 会话目标，用于历史任务重试时校验当前会话主机一致。
	Target string `json:"target,omitempty"`
}

func validateSFTPTransferRecord(rec SFTPTransferRecord) error {
	if strings.TrimSpace(rec.ID) == "" || strings.TrimSpace(rec.SessionID) == "" {
		return fmt.Errorf("%w: transfer id and session id are required", ErrInvalidInput)
	}
	if rec.Direction != "download" && rec.Direction != "upload" {
		return fmt.Errorf("%w: unknown transfer direction %q", ErrInvalidInput, rec.Direction)
	}
	switch rec.State {
	case "queued", "running", "completed", "failed", "cancelled":
	default:
		return fmt.Errorf("%w: unknown transfer state %q", ErrInvalidInput, rec.State)
	}
	if strings.TrimSpace(rec.RemotePath) == "" || strings.TrimSpace(rec.LocalPath) == "" {
		return fmt.Errorf("%w: transfer paths are required", ErrInvalidInput)
	}
	if rec.BytesTransferred < 0 || rec.TotalBytes < 0 || rec.CreatedAt < 0 || rec.FinishedAt < 0 {
		return fmt.Errorf("%w: negative transfer counters", ErrInvalidInput)
	}
	if len(rec.Error) > 4096 {
		rec.Error = rec.Error[:4096]
	}
	if len(rec.Target) > 1024 {
		return fmt.Errorf("%w: transfer target is too long", ErrInvalidInput)
	}
	return nil
}

// SaveSFTPTransfer 插入或更新一条传输记录；同一 id 的 seq 顺序保持不变。
func (s *Store) SaveSFTPTransfer(rec SFTPTransferRecord) error {
	if s == nil || s.db == nil {
		return errors.New("storage: store is closed")
	}
	if err := validateSFTPTransferRecord(rec); err != nil {
		return err
	}
	if len(rec.Error) > 4096 {
		rec.Error = rec.Error[:4096]
	}
	overwrite := 0
	if rec.Overwrite {
		overwrite = 1
	}
	resume := 0
	if rec.Resume {
		resume = 1
	}
	interrupted := 0
	if rec.Interrupted {
		interrupted = 1
	}
	_, err := s.db.Exec(`INSERT INTO sftp_transfers (
		id, session_id, direction, name, remote_path, local_path, state,
		bytes_transferred, total_bytes, error, created_at, finished_at, overwrite,
		resume, interrupted, target
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		session_id = excluded.session_id,
		direction = excluded.direction,
		name = excluded.name,
		remote_path = excluded.remote_path,
		local_path = excluded.local_path,
		state = excluded.state,
		bytes_transferred = excluded.bytes_transferred,
		total_bytes = excluded.total_bytes,
		error = excluded.error,
		created_at = excluded.created_at,
		finished_at = excluded.finished_at,
		overwrite = excluded.overwrite,
		resume = excluded.resume,
		interrupted = excluded.interrupted,
		target = excluded.target`,
		rec.ID, rec.SessionID, rec.Direction, rec.Name, rec.RemotePath, rec.LocalPath, rec.State,
		rec.BytesTransferred, rec.TotalBytes, rec.Error, rec.CreatedAt, rec.FinishedAt, overwrite,
		resume, interrupted, rec.Target)
	if err != nil {
		return fmt.Errorf("storage: save sftp transfer: %w", err)
	}
	return nil
}

// ListSFTPTransfers 按首次写入顺序返回全部持久化传输记录。
func (s *Store) ListSFTPTransfers() ([]SFTPTransferRecord, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("storage: store is closed")
	}
	rows, err := s.db.Query(`SELECT id, session_id, direction, name, remote_path, local_path, state,
		bytes_transferred, total_bytes, error, created_at, finished_at, overwrite,
		resume, interrupted, target
		FROM sftp_transfers ORDER BY seq ASC`)
	if err != nil {
		return nil, fmt.Errorf("storage: list sftp transfers: %w", err)
	}
	defer rows.Close()
	out := []SFTPTransferRecord{}
	for rows.Next() {
		var rec SFTPTransferRecord
		var overwrite, resume, interrupted int
		if err := rows.Scan(
			&rec.ID, &rec.SessionID, &rec.Direction, &rec.Name, &rec.RemotePath, &rec.LocalPath, &rec.State,
			&rec.BytesTransferred, &rec.TotalBytes, &rec.Error, &rec.CreatedAt, &rec.FinishedAt, &overwrite,
			&resume, &interrupted, &rec.Target,
		); err != nil {
			return nil, fmt.Errorf("storage: scan sftp transfer: %w", err)
		}
		rec.Overwrite = overwrite != 0
		rec.Resume = resume != 0
		rec.Interrupted = interrupted != 0
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate sftp transfers: %w", err)
	}
	return out, nil
}

// DeleteSFTPTransfer 删除指定 id 的传输记录；记录不存在时视为成功。
func (s *Store) DeleteSFTPTransfer(id string) error {
	if s == nil || s.db == nil {
		return errors.New("storage: store is closed")
	}
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("%w: transfer id is required", ErrInvalidInput)
	}
	if _, err := s.db.Exec(`DELETE FROM sftp_transfers WHERE id = ?`, id); err != nil {
		return fmt.Errorf("storage: delete sftp transfer: %w", err)
	}
	return nil
}
