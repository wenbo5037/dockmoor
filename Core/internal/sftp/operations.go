package sftp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"unicode/utf8"

	pkgsftp "github.com/pkg/sftp"
)

const (
	// maxRemoveDepth 限制递归删除的目录深度，避免异常目录树造成无限递归。
	maxRemoveDepth = 64
	// maxRemoveEntries 限制一次递归删除遍历的条目总数，防止误删超大目录长时间占用会话。
	maxRemoveEntries = 10000
)

// sessionClient 取回处于 connected 状态的会话 SFTP client。
func (m *Manager) sessionClient(sessionID string) (*pkgsftp.Client, error) {
	if m == nil || m.resolver == nil {
		return nil, ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	s := m.sessions[sessionID]
	if s == nil {
		return nil, ErrNotFound
	}
	if s.info.State != StateConnected || s.client == nil {
		failure := s.info.Error
		if failure == "" {
			failure = "会话已结束"
		}
		return nil, fmt.Errorf("%w：%s", ErrFailed, failure)
	}
	return s.client, nil
}

// validateOperationPath 校验写操作路径：必须是合法绝对路径、不含 "."/".." 段，且不能是根目录。
// 写操作不做静默 Clean，避免通过 /a/../b 这类路径绕过调用方预期。
func validateOperationPath(raw string) (string, error) {
	clean, err := validateRemotePath(raw)
	if err != nil {
		return "", err
	}
	if clean == "/" {
		return "", fmt.Errorf("%w：不能操作根目录", ErrInvalidPath)
	}
	for _, segment := range strings.Split(raw, "/") {
		if segment == "." || segment == ".." {
			return "", fmt.Errorf("%w：路径不能包含 . 或 .. 段", ErrInvalidPath)
		}
	}
	return clean, nil
}

// Mkdir 在指定会话的远端创建单个目录（不递归创建父目录）。
func (m *Manager) Mkdir(ctx context.Context, sessionID, rawPath string) error {
	clean, err := validateOperationPath(rawPath)
	if err != nil {
		return err
	}
	client, err := m.sessionClient(sessionID)
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	opCtx, cancel := m.operationContext(ctx)
	defer cancel()
	if err := opCtx.Err(); err != nil {
		return wrapOperationError("创建目录", err)
	}

	if _, statErr := client.Lstat(clean); statErr == nil {
		return fmt.Errorf("%w：创建目录：目标已存在", ErrOperationFailed)
	} else if !isRemoteNotExist(statErr) {
		return wrapOperationError("创建目录", statErr)
	}
	parent := path.Dir(clean)
	parentInfo, statErr := client.Stat(parent)
	if statErr != nil {
		if isRemoteNotExist(statErr) {
			return fmt.Errorf("%w：创建目录：父目录不存在", ErrOperationFailed)
		}
		return wrapOperationError("创建目录", statErr)
	}
	if !parentInfo.IsDir() {
		return fmt.Errorf("%w：创建目录：父路径不是目录", ErrOperationFailed)
	}
	if err := client.Mkdir(clean); err != nil {
		return wrapOperationError("创建目录", err)
	}
	return nil
}

// Rename 重命名远端文件或目录。拒绝覆盖已存在的目标，也不允许把目录移动到自身内部。
func (m *Manager) Rename(ctx context.Context, sessionID, rawOldPath, rawNewPath string) error {
	oldClean, err := validateOperationPath(rawOldPath)
	if err != nil {
		return err
	}
	newClean, err := validateOperationPath(rawNewPath)
	if err != nil {
		return err
	}
	if oldClean == newClean {
		return fmt.Errorf("%w：新旧路径相同", ErrInvalidPath)
	}
	client, err := m.sessionClient(sessionID)
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	opCtx, cancel := m.operationContext(ctx)
	defer cancel()
	if err := opCtx.Err(); err != nil {
		return wrapOperationError("重命名", err)
	}

	oldInfo, statErr := client.Lstat(oldClean)
	if statErr != nil {
		return wrapOperationError("重命名", statErr)
	}
	if oldInfo.IsDir() && oldInfo.Mode()&os.ModeSymlink == 0 && strings.HasPrefix(newClean, oldClean+"/") {
		return fmt.Errorf("%w：不能把目录移动到自身内部", ErrInvalidPath)
	}
	if _, statErr := client.Lstat(newClean); statErr == nil {
		return fmt.Errorf("%w：重命名：目标已存在", ErrOperationFailed)
	} else if !isRemoteNotExist(statErr) {
		return wrapOperationError("重命名", statErr)
	}
	parent := path.Dir(newClean)
	parentInfo, statErr := client.Stat(parent)
	if statErr != nil {
		if isRemoteNotExist(statErr) {
			return fmt.Errorf("%w：重命名：目标目录不存在", ErrOperationFailed)
		}
		return wrapOperationError("重命名", statErr)
	}
	if !parentInfo.IsDir() {
		return fmt.Errorf("%w：重命名：目标父路径不是目录", ErrOperationFailed)
	}
	if err := client.Rename(oldClean, newClean); err != nil {
		return wrapOperationError("重命名", err)
	}
	return nil
}

// Remove 删除远端文件、符号链接或目录。符号链接只删除链接本身，不跟随目标。
// recursive=false 时目录必须为空；recursive=true 时安全递归删除目录内容（不跟随符号链接，
// 受 maxRemoveDepth 与 maxRemoveEntries 限制）。
func (m *Manager) Remove(ctx context.Context, sessionID, rawPath string, recursive bool) error {
	clean, err := validateOperationPath(rawPath)
	if err != nil {
		return err
	}
	client, err := m.sessionClient(sessionID)
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	opCtx, cancel := m.operationContext(ctx)
	defer cancel()
	if err := opCtx.Err(); err != nil {
		return wrapOperationError("删除", err)
	}

	info, statErr := client.Lstat(clean)
	if statErr != nil {
		return wrapOperationError("删除", statErr)
	}
	isRealDir := info.IsDir() && info.Mode()&os.ModeSymlink == 0
	if !isRealDir {
		if err := client.Remove(clean); err != nil {
			return wrapOperationError("删除", err)
		}
		return nil
	}
	if !recursive {
		if err := client.RemoveDirectory(clean); err != nil {
			return wrapOperationError("删除目录", err)
		}
		return nil
	}
	counter := 0
	if err := removeRemoteTree(opCtx, client, clean, 0, &counter); err != nil {
		return wrapOperationError("删除目录", err)
	}
	return nil
}

func removeRemoteTree(ctx context.Context, client *pkgsftp.Client, dir string, depth int, counter *int) error {
	if depth > maxRemoveDepth {
		return fmt.Errorf("目录层级超过上限 %d", maxRemoveDepth)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	infos, err := client.ReadDirContext(ctx, dir)
	if err != nil {
		return err
	}
	for _, fi := range infos {
		if err := ctx.Err(); err != nil {
			return err
		}
		*counter++
		if *counter > maxRemoveEntries {
			return fmt.Errorf("目录条目超过上限 %d，请改用终端清理", maxRemoveEntries)
		}
		name := fi.Name()
		if name == "" || name == "." || name == ".." ||
			strings.ContainsAny(name, "/\x00") || !utf8.ValidString(name) || hasControlCharacter(name) {
			return fmt.Errorf("目录中包含非法条目名")
		}
		child := path.Join(dir, name)
		// 每次递归前重新 Lstat，确保符号链接不会被当作目录跟随删除。
		info, err := client.Lstat(child)
		if err != nil {
			return err
		}
		if info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			if err := removeRemoteTree(ctx, client, child, depth+1, counter); err != nil {
				return err
			}
			continue
		}
		if err := client.Remove(child); err != nil {
			return err
		}
	}
	return client.RemoveDirectory(dir)
}

// wrapOperationError 把 SFTP 操作错误归类为统一的中文摘要，同时保留 ErrOperationFailed 供 RPC 映射。
func wrapOperationError(action string, err error) error {
	if err == nil {
		return nil
	}
	var detail string
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		detail = "操作超时"
	case errors.Is(err, context.Canceled):
		detail = "操作已取消"
	case errors.Is(err, os.ErrPermission):
		detail = "权限不足"
	case errors.Is(err, os.ErrNotExist), errors.Is(err, pkgsftp.ErrSSHFxNoSuchFile):
		detail = "文件或目录不存在"
	case errors.Is(err, os.ErrExist):
		detail = "目标已存在"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, pkgsftp.ErrSSHFxConnectionLost):
		detail = "连接已断开"
	default:
		var statusErr *pkgsftp.StatusError
		if errors.As(err, &statusErr) {
			switch statusErr.Code {
			case 2: // SSH_FX_NO_SUCH_FILE
				detail = "文件或目录不存在"
			case 3: // SSH_FX_PERMISSION_DENIED
				detail = "权限不足"
			case 4: // SSH_FX_FAILURE
				detail = "远端服务器拒绝操作（权限不足、目标已存在或目录非空）"
			case 8: // SSH_FX_OP_UNSUPPORTED
				detail = "服务器不支持该操作"
			default:
				detail = cleanError(err.Error())
			}
		} else {
			detail = cleanError(err.Error())
		}
	}
	if detail == "" {
		detail = "未知错误"
	}
	return fmt.Errorf("%w：%s：%s", ErrOperationFailed, action, detail)
}
