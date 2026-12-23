package sftp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"

	pkgsftp "github.com/pkg/sftp"

	"dockmoor/core/internal/platform"
)

// maxResumeMetaBytes 限制断点元数据文件大小，避免读取异常远端文件时占用过多内存。
const maxResumeMetaBytes = 4096

// downloadResumeMeta 记录下载断点对应的远端文件身份（路径、大小、修改时间）。
type downloadResumeMeta struct {
	RemotePath    string `json:"remotePath"`
	RemoteSize    int64  `json:"remoteSize"`
	RemoteModTime int64  `json:"remoteModTime"`
}

// uploadResumeMeta 记录上传断点对应的本地源文件身份（远端目标、大小、修改时间）。
type uploadResumeMeta struct {
	RemotePath   string `json:"remotePath"`
	LocalSize    int64  `json:"localSize"`
	LocalModTime int64  `json:"localModTime"`
}

func shortResumeHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:8])
}

// downloadPartPath 返回下载目标的确定性临时文件路径，用于跨任务/重启发现未完成的部分文件。
func downloadPartPath(localPath string) string {
	return filepath.Join(filepath.Dir(localPath), ".dockmoor-download-"+shortResumeHash(localPath)+".part")
}

func downloadMetaPath(partPath string) string {
	return partPath + ".meta"
}

// uploadResumePaths 返回上传目标的确定性远端临时文件与元数据路径。
func uploadResumePaths(remoteDir, remotePath string) (partPath, metaPath string) {
	name := ".dockmoor-upload-" + shortResumeHash(remotePath) + ".part"
	partPath = path.Join(remoteDir, name)
	return partPath, partPath + ".meta"
}

func readDownloadResumeMeta(metaPath string) (downloadResumeMeta, bool) {
	var meta downloadResumeMeta
	file, err := platform.OpenPrivateFileNoFollow(metaPath, os.O_RDONLY, 0)
	if err != nil {
		return meta, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxResumeMetaBytes {
		return meta, false
	}
	data, err := io.ReadAll(io.LimitReader(file, maxResumeMetaBytes+1))
	if err != nil || len(data) > maxResumeMetaBytes {
		return meta, false
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return downloadResumeMeta{}, false
	}
	return meta, true
}

func writeDownloadResumeMeta(metaPath string, meta downloadResumeMeta) error {
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	file, err := platform.OpenPrivateFileNoFollow(metaPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := writeAll(file, data); err != nil {
		_ = file.Close()
		_ = os.Remove(metaPath)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(metaPath)
		return err
	}
	return nil
}

func removeDownloadPartial(partPath string) {
	if partPath == "" {
		return
	}
	_ = os.Remove(partPath)
	_ = os.Remove(downloadMetaPath(partPath))
}

func readUploadResumeMeta(client *pkgsftp.Client, metaPath string) (uploadResumeMeta, bool) {
	var meta uploadResumeMeta
	file, err := client.Open(metaPath)
	if err != nil {
		return meta, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() <= 0 || info.Size() > maxResumeMetaBytes {
		return uploadResumeMeta{}, false
	}
	data := make([]byte, info.Size())
	if _, err := file.ReadAt(data, 0); err != nil {
		return uploadResumeMeta{}, false
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return uploadResumeMeta{}, false
	}
	return meta, true
}

func writeUploadResumeMeta(client *pkgsftp.Client, metaPath string, meta uploadResumeMeta) error {
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	file, err := client.OpenFile(metaPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	if err := writeAllRemote(file, data); err != nil {
		_ = file.Close()
		_ = client.Remove(metaPath)
		return err
	}
	if err := file.Close(); err != nil {
		_ = client.Remove(metaPath)
		return err
	}
	return nil
}

func removeUploadPartial(client *pkgsftp.Client, partPath, metaPath string) {
	if partPath != "" {
		_ = client.Remove(partPath)
	}
	if metaPath != "" {
		_ = client.Remove(metaPath)
	}
}
