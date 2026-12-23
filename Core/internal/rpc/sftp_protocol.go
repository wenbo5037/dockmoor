package rpc

import "dockmoor/core/internal/sftp"

// SFTPOpenParams 是 sftp.open 请求参数。
// 连接参数 target/user/port/configPath 与 ssh.resolve / session.create(kind:ssh) 一致。
type SFTPOpenParams struct {
	Target     string `json:"target"`
	User       string `json:"user,omitempty"`
	Port       int    `json:"port,omitempty"`
	ConfigPath string `json:"configPath,omitempty"`
	// HostID 可选：指定时由内核从系统钥匙串读取该主机保存的密码，通过 fd 3 askpass
	// 注入独立 ssh 进程（ControlMaster 复用模式忽略）。密码不经过 RPC。
	HostID int64 `json:"hostId,omitempty"`
	// AutoRetry 为 true 时，会话建立后自动重试同目标的历史中断传输。
	AutoRetry bool `json:"autoRetry,omitempty"`
}

// SFTPListParams 是 sftp.list 请求参数；path 省略时使用会话初始工作目录。
type SFTPListParams struct {
	ID   string `json:"id"`
	Path string `json:"path,omitempty"`
}

// SFTPCloseParams 是 sftp.close 请求参数。
type SFTPCloseParams struct {
	ID string `json:"id"`
}

// SFTPOpenResult 是 sftp.open 响应结果。
type SFTPOpenResult = sftp.Info

// SFTPListResult 是 sftp.list 响应结果。
type SFTPListResult = sftp.Listing

// SFTPDownloadParams 是 sftp.download 请求参数：把远端 remotePath 下载到本地 localPath。
type SFTPDownloadParams struct {
	ID         string `json:"id"`
	RemotePath string `json:"remotePath"`
	LocalPath  string `json:"localPath"`
	Overwrite  bool   `json:"overwrite,omitempty"`
	Resume     bool   `json:"resume,omitempty"`
}

// SFTPUploadParams 是 sftp.upload 请求参数：把本地 localPath 上传到远端 remotePath。
type SFTPUploadParams struct {
	ID         string `json:"id"`
	LocalPath  string `json:"localPath"`
	RemotePath string `json:"remotePath"`
	Overwrite  bool   `json:"overwrite,omitempty"`
	Resume     bool   `json:"resume,omitempty"`
}

// SFTPDownloadDirParams 是 sftp.downloadDir 请求参数：递归下载远端目录到本地目录。
type SFTPDownloadDirParams struct {
	ID         string `json:"id"`
	RemotePath string `json:"remotePath"`
	LocalPath  string `json:"localPath"`
	Overwrite  bool   `json:"overwrite,omitempty"`
}

// SFTPUploadDirParams 是 sftp.uploadDir 请求参数：递归上传本地目录到远端目录。
type SFTPUploadDirParams struct {
	ID         string `json:"id"`
	LocalPath  string `json:"localPath"`
	RemotePath string `json:"remotePath"`
	Overwrite  bool   `json:"overwrite,omitempty"`
}

// SFTPTransfersParams 是 sftp.transfers 请求参数；id 省略时返回全部会话的任务。
type SFTPTransfersParams struct {
	ID string `json:"id,omitempty"`
}

// SFTPTransferCancelParams 是 sftp.transferCancel 请求参数。
type SFTPTransferCancelParams struct {
	TransferID string `json:"transferId"`
}

// SFTPTransferDismissParams 是 sftp.transferDismiss 请求参数。
type SFTPTransferDismissParams struct {
	TransferID string `json:"transferId"`
}

// SFTPTransferRetryParams 是 sftp.transferRetry 请求参数。
type SFTPTransferRetryParams struct {
	TransferID string `json:"transferId"`
	// SessionID 是重试历史中断任务时使用的当前 SFTP 会话；实时任务可省略。
	SessionID string `json:"sessionId,omitempty"`
}

// SFTPTransferResult 是 sftp.download / sftp.upload / sftp.transferRetry 响应结果。
type SFTPTransferResult = sftp.TransferInfo

// SFTPTransferListResult 是 sftp.transfers 响应结果。
type SFTPTransferListResult struct {
	Transfers []sftp.TransferInfo `json:"transfers"`
}

// SFTPTransferBatchResult 是 sftp.downloadDir / sftp.uploadDir 响应结果。
type SFTPTransferBatchResult struct {
	Transfers []sftp.TransferInfo `json:"transfers"`
}

// SFTPMkdirParams 是 sftp.mkdir 请求参数。
type SFTPMkdirParams struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

// SFTPRenameParams 是 sftp.rename 请求参数。
type SFTPRenameParams struct {
	ID      string `json:"id"`
	OldPath string `json:"oldPath"`
	NewPath string `json:"newPath"`
}

// SFTPRemoveParams 是 sftp.remove 请求参数；recursive 为 true 时递归删除目录内容。
type SFTPRemoveParams struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Recursive bool   `json:"recursive,omitempty"`
}
