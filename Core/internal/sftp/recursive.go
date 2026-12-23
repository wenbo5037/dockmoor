package sftp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	pkgsftp "github.com/pkg/sftp"
)

const (
	// maxTreeDepth 限制递归传输目录树的深度。
	maxTreeDepth = 64
	// maxTreeEntries 限制一次递归传输扫描的目录条目总数。
	maxTreeEntries = 10000
)

type recursiveFile struct {
	rel        string
	remotePath string
	localPath  string
	size       int64
}

// validateLocalDirectoryPath 校验用于递归传输的本地目录路径（拒绝根目录）。
func validateLocalDirectoryPath(raw string) (string, error) {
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
	if cleaned == string(filepath.Separator) {
		return "", fmt.Errorf("%w：不能使用根目录", ErrInvalidLocalPath)
	}
	return cleaned, nil
}

func validTreeEntryName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, "/\x00") || !utf8.ValidString(name) || hasControlCharacter(name) {
		return false
	}
	return true
}

func joinTreeLocalPath(root, rel string) (string, error) {
	p := filepath.Join(root, filepath.FromSlash(rel))
	if len(p) > maxPathBytes {
		return "", fmt.Errorf("%w：路径超过 %d 字节", ErrInvalidLocalPath, maxPathBytes)
	}
	return p, nil
}

// StartDirectoryDownload 递归扫描远端目录并为其中每个普通文件创建一个下载任务。
// 本地目标目录不存在时会按 0700 权限创建；目录内存在符号链接或特殊文件、或扫描超过
// maxTreeDepth / maxTreeEntries 时拒绝启动。overwrite=false 时任一目标文件已存在会在创建
// 任务前返回 ErrTargetExists，不产生部分任务。
func (m *Manager) StartDirectoryDownload(ctx context.Context, sessionID, remotePath, localPath string, overwrite bool) ([]TransferInfo, error) {
	cleanRemote, err := validateOperationPath(remotePath)
	if err != nil {
		return nil, err
	}
	cleanLocal, err := validateLocalDirectoryPath(localPath)
	if err != nil {
		return nil, err
	}
	client, err := m.sessionClient(sessionID)
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	opCtx, cancel := m.operationContext(ctx)
	defer cancel()
	if err := opCtx.Err(); err != nil {
		return nil, wrapOperationError("扫描远端目录", err)
	}

	rootInfo, err := client.Lstat(cleanRemote)
	if err != nil {
		return nil, wrapOperationError("扫描远端目录", err)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w：扫描远端目录：源路径是符号链接，暂不支持递归下载", ErrOperationFailed)
	}
	if !rootInfo.IsDir() {
		return nil, fmt.Errorf("%w：扫描远端目录：源路径不是目录", ErrOperationFailed)
	}

	var dirRel []string
	var files []recursiveFile
	counter := 0
	if err := scanRemoteDownloadTree(opCtx, client, cleanRemote, "", 0, &counter, &dirRel, &files); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, wrapOperationError("扫描远端目录", err)
		}
		return nil, fmt.Errorf("%w：扫描远端目录：%s", ErrOperationFailed, cleanError(err.Error()))
	}

	// 本地目标预检：全部通过后才创建目录与任务。
	rootExists := false
	if info, statErr := os.Lstat(cleanLocal); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w：本地目标是符号链接，拒绝写入", ErrInvalidLocalPath)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%w：本地目标已存在同名非目录项", ErrOperationFailed)
		}
		rootExists = true
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return nil, fmt.Errorf("%w：%s", ErrOperationFailed, cleanError(statErr.Error()))
	} else {
		parentInfo, parentErr := os.Stat(filepath.Dir(cleanLocal))
		if parentErr != nil || !parentInfo.IsDir() {
			return nil, fmt.Errorf("%w：本地目标父目录不存在", ErrOperationFailed)
		}
	}
	for _, rel := range dirRel {
		localDirPath, joinErr := joinTreeLocalPath(cleanLocal, rel)
		if joinErr != nil {
			return nil, joinErr
		}
		if err := checkLocalTreeDirTarget(localDirPath); err != nil {
			return nil, err
		}
	}
	for i := range files {
		localFilePath, joinErr := joinTreeLocalPath(cleanLocal, files[i].rel)
		if joinErr != nil {
			return nil, joinErr
		}
		if err := checkLocalTreeFileTarget(localFilePath, overwrite); err != nil {
			return nil, err
		}
		files[i].localPath = localFilePath
	}

	if !rootExists {
		if err := os.Mkdir(cleanLocal, 0o700); err != nil {
			return nil, fmt.Errorf("%w：创建本地目录失败：%s", ErrOperationFailed, cleanError(err.Error()))
		}
	}
	for _, rel := range dirRel {
		localDirPath, joinErr := joinTreeLocalPath(cleanLocal, rel)
		if joinErr != nil {
			return nil, joinErr
		}
		if err := ensureLocalTreeDir(localDirPath); err != nil {
			return nil, err
		}
	}

	specs := make([]transferSpec, 0, len(files))
	for _, file := range files {
		remoteFilePath := file.remotePath
		localFilePath := file.localPath
		relName := file.rel
		specs = append(specs, transferSpec{
			direction:  DirectionDownload,
			name:       relName,
			remotePath: remoteFilePath,
			localPath:  localFilePath,
			total:      file.size,
			overwrite:  overwrite,
			run: func(job *transfer, client *pkgsftp.Client) error {
				return runDownload(job.ctx, m, job, client, remoteFilePath, localFilePath, overwrite, false)
			},
		})
	}
	return m.registerTransfers(sessionID, specs)
}

func scanRemoteDownloadTree(
	ctx context.Context,
	client *pkgsftp.Client,
	remoteDir, relDir string,
	depth int,
	counter *int,
	dirs *[]string,
	files *[]recursiveFile,
) error {
	if depth > maxTreeDepth {
		return fmt.Errorf("目录层级超过上限 %d", maxTreeDepth)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	infos, err := client.ReadDirContext(ctx, remoteDir)
	if err != nil {
		return err
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name() < infos[j].Name() })
	for _, fi := range infos {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := fi.Name()
		if !validTreeEntryName(name) {
			return fmt.Errorf("目录中包含非法条目名")
		}
		*counter++
		if *counter > maxTreeEntries {
			return fmt.Errorf("目录条目超过上限 %d", maxTreeEntries)
		}
		child := path.Join(remoteDir, name)
		rel := name
		if relDir != "" {
			rel = relDir + "/" + name
		}
		info, statErr := client.Lstat(child)
		if statErr != nil {
			return statErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("目录中包含符号链接 %s，暂不支持递归传输", rel)
		}
		if info.IsDir() {
			*dirs = append(*dirs, rel)
			if err := scanRemoteDownloadTree(ctx, client, child, rel, depth+1, counter, dirs, files); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("目录中包含不支持的条目类型 %s", rel)
		}
		*files = append(*files, recursiveFile{
			rel:        rel,
			remotePath: child,
			size:       info.Size(),
		})
	}
	return nil
}

// StartDirectoryUpload 递归扫描本地目录并创建远端目录，然后为每个普通文件创建一个上传任务。
// 目标远端目录不存在时会创建；已存在目录允许合并。overwrite=false 时任一远端目标文件已存在
// 会在创建任务前返回 ErrTargetExists。目录内存在符号链接或特殊文件时拒绝启动。
func (m *Manager) StartDirectoryUpload(ctx context.Context, sessionID, localPath, remotePath string, overwrite bool) ([]TransferInfo, error) {
	cleanLocal, err := validateLocalDirectoryPath(localPath)
	if err != nil {
		return nil, err
	}
	cleanRemote, err := validateOperationPath(remotePath)
	if err != nil {
		return nil, err
	}
	client, err := m.sessionClient(sessionID)
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	opCtx, cancel := m.operationContext(ctx)
	defer cancel()
	if err := opCtx.Err(); err != nil {
		return nil, wrapOperationError("扫描本地目录", err)
	}

	rootInfo, err := os.Lstat(cleanLocal)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w：本地目录不存在", ErrInvalidLocalPath)
		}
		return nil, fmt.Errorf("%w：%s", ErrOperationFailed, cleanError(err.Error()))
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w：本地源路径是符号链接，拒绝递归上传", ErrInvalidLocalPath)
	}
	if !rootInfo.IsDir() {
		return nil, fmt.Errorf("%w：本地源路径不是目录", ErrInvalidLocalPath)
	}

	var dirRel []string
	var files []recursiveFile
	counter := 0
	if err := scanLocalUploadTree(opCtx, cleanLocal, "", 0, &counter, &dirRel, &files); err != nil {
		if errors.Is(err, ErrInvalidLocalPath) || errors.Is(err, ErrOperationFailed) {
			return nil, err
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, wrapOperationError("扫描本地目录", err)
		}
		return nil, fmt.Errorf("%w：扫描本地目录：%s", ErrOperationFailed, cleanError(err.Error()))
	}

	remoteParent := path.Dir(cleanRemote)
	parentInfo, statErr := client.Stat(remoteParent)
	if statErr != nil {
		return nil, fmt.Errorf("%w：远端目标父目录不存在（%s）", ErrOperationFailed, cleanRemoteError(statErr))
	}
	if !parentInfo.IsDir() {
		return nil, fmt.Errorf("%w：远端目标父路径不是目录", ErrOperationFailed)
	}
	if err := checkRemoteTreeDirTarget(client, cleanRemote); err != nil {
		return nil, err
	}
	for _, rel := range dirRel {
		remoteDirPath := path.Join(cleanRemote, rel)
		if len(remoteDirPath) > maxPathBytes {
			return nil, fmt.Errorf("%w：远端路径超过 %d 字节", ErrInvalidPath, maxPathBytes)
		}
		if err := checkRemoteTreeDirTarget(client, remoteDirPath); err != nil {
			return nil, err
		}
	}
	for i := range files {
		remoteFilePath, joinErr := joinTreeRemotePath(cleanRemote, files[i].rel)
		if joinErr != nil {
			return nil, joinErr
		}
		if err := checkRemoteTreeFileTarget(client, remoteFilePath, overwrite); err != nil {
			return nil, err
		}
		files[i].remotePath = remoteFilePath
	}

	if err := ensureRemoteTreeDir(client, cleanRemote); err != nil {
		return nil, err
	}
	for _, rel := range dirRel {
		if err := ensureRemoteTreeDir(client, path.Join(cleanRemote, rel)); err != nil {
			return nil, err
		}
	}

	specs := make([]transferSpec, 0, len(files))
	for _, file := range files {
		remoteFilePath := file.remotePath
		localFilePath := file.localPath
		relName := file.rel
		remoteTempPath, tempErr := randomRemoteTempPath(path.Dir(remoteFilePath))
		if tempErr != nil {
			return nil, fmt.Errorf("%w：%s", ErrOperationFailed, cleanError(tempErr.Error()))
		}
		specs = append(specs, transferSpec{
			direction:  DirectionUpload,
			name:       relName,
			remotePath: remoteFilePath,
			localPath:  localFilePath,
			total:      file.size,
			overwrite:  overwrite,
			run: func(job *transfer, client *pkgsftp.Client) error {
				return runUpload(job.ctx, m, job, client, localFilePath, remoteFilePath, remoteTempPath, overwrite, false)
			},
		})
	}
	return m.registerTransfers(sessionID, specs)
}

func scanLocalUploadTree(
	ctx context.Context,
	localDir, relDir string,
	depth int,
	counter *int,
	dirs *[]string,
	files *[]recursiveFile,
) error {
	if depth > maxTreeDepth {
		return fmt.Errorf("目录层级超过上限 %d", maxTreeDepth)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(localDir)
	if err != nil {
		return fmt.Errorf("%w：读取本地目录失败：%s", ErrOperationFailed, cleanError(err.Error()))
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		if !validTreeEntryName(name) {
			return fmt.Errorf("%w：本地目录中包含非法条目名", ErrOperationFailed)
		}
		*counter++
		if *counter > maxTreeEntries {
			return fmt.Errorf("%w：本地目录条目超过上限 %d", ErrOperationFailed, maxTreeEntries)
		}
		childLocal := filepath.Join(localDir, name)
		rel := name
		if relDir != "" {
			rel = relDir + "/" + name
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return fmt.Errorf("%w：读取本地条目失败：%s", ErrOperationFailed, cleanError(infoErr.Error()))
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w：本地目录中包含符号链接 %s，暂不支持递归传输", ErrOperationFailed, rel)
		}
		if info.IsDir() {
			*dirs = append(*dirs, rel)
			if err := scanLocalUploadTree(ctx, childLocal, rel, depth+1, counter, dirs, files); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w：本地目录中包含特殊文件 %s，暂不支持递归传输", ErrOperationFailed, rel)
		}
		if len(childLocal) > maxPathBytes {
			return fmt.Errorf("%w：本地路径超过 %d 字节", ErrInvalidLocalPath, maxPathBytes)
		}
		*files = append(*files, recursiveFile{
			rel:       rel,
			localPath: childLocal,
			size:      info.Size(),
		})
	}
	return nil
}

func joinTreeRemotePath(root, rel string) (string, error) {
	p := path.Join(root, rel)
	if len(p) > maxPathBytes {
		return "", fmt.Errorf("%w：远端路径超过 %d 字节", ErrInvalidPath, maxPathBytes)
	}
	return p, nil
}

func checkLocalTreeDirTarget(p string) error {
	info, err := os.Lstat(p)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w：本地目标路径是符号链接：%s", ErrInvalidLocalPath, p)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w：本地目标路径已存在同名文件：%s", ErrOperationFailed, p)
		}
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("%w：%s", ErrOperationFailed, cleanError(err.Error()))
}

func checkLocalTreeFileTarget(p string, overwrite bool) error {
	info, err := os.Lstat(p)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w：本地目标是符号链接，拒绝写入", ErrInvalidLocalPath)
		}
		if info.IsDir() {
			return fmt.Errorf("%w：本地目标路径已存在同名目录：%s", ErrOperationFailed, p)
		}
		if !overwrite {
			return ErrTargetExists
		}
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("%w：%s", ErrOperationFailed, cleanError(err.Error()))
}

func ensureLocalTreeDir(p string) error {
	info, err := os.Lstat(p)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w：本地目标路径是符号链接：%s", ErrInvalidLocalPath, p)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w：本地目标路径已存在同名文件：%s", ErrOperationFailed, p)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w：%s", ErrOperationFailed, cleanError(err.Error()))
	}
	if mkErr := os.Mkdir(p, 0o700); mkErr != nil {
		return fmt.Errorf("%w：创建本地目录失败：%s", ErrOperationFailed, cleanError(mkErr.Error()))
	}
	return nil
}

func checkRemoteTreeDirTarget(client *pkgsftp.Client, p string) error {
	info, err := client.Lstat(p)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w：远端目标路径是符号链接：%s", ErrOperationFailed, p)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w：远端目标路径已存在同名文件：%s", ErrOperationFailed, p)
		}
		return nil
	}
	if isRemoteNotExist(err) {
		return nil
	}
	return fmt.Errorf("%w：%s", ErrOperationFailed, cleanRemoteError(err))
}

func checkRemoteTreeFileTarget(client *pkgsftp.Client, p string, overwrite bool) error {
	info, err := client.Lstat(p)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w：远端目标是符号链接，拒绝覆盖", ErrOperationFailed)
		}
		if info.IsDir() {
			return fmt.Errorf("%w：远端目标路径已存在同名目录：%s", ErrOperationFailed, p)
		}
		if !overwrite {
			return ErrTargetExists
		}
		return nil
	}
	if isRemoteNotExist(err) {
		return nil
	}
	return fmt.Errorf("%w：%s", ErrOperationFailed, cleanRemoteError(err))
}

func ensureRemoteTreeDir(client *pkgsftp.Client, p string) error {
	info, err := client.Lstat(p)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w：远端目标路径是符号链接：%s", ErrOperationFailed, p)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w：远端目标路径已存在同名文件：%s", ErrOperationFailed, p)
		}
		return nil
	}
	if !isRemoteNotExist(err) {
		return fmt.Errorf("%w：%s", ErrOperationFailed, cleanRemoteError(err))
	}
	if mkErr := client.Mkdir(p); mkErr != nil {
		return wrapOperationError("创建远端目录", mkErr)
	}
	return nil
}
