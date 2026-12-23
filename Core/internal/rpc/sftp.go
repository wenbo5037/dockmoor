package rpc

import (
	"context"
	"dockmoor/core/internal/credentials"
	"encoding/json"
	"errors"
	"time"

	"dockmoor/core/internal/sftp"
	"dockmoor/core/internal/ssh"
)

const sftpRPCTimeout = 20 * time.Second

func (s *Server) handleSFTPOpen(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPOpenParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.open params")
	}
	if params.HostID < 0 {
		return errorResponse(req.ID, CodeInvalidParams, "hostId must not be negative")
	}
	secret, err := s.savedHostSecret(params.HostID, credentials.PurposeSSH)
	if err != nil {
		return errorResponse(req.ID, CodeCredentialFailed, "failed to read saved credential")
	}
	ctx, cancel := context.WithTimeout(context.Background(), sftpRPCTimeout)
	defer cancel()
	info, err := s.sftp.OpenWithOptions(ctx, ssh.ResolveRequest{
		Target:     params.Target,
		User:       params.User,
		Port:       params.Port,
		ConfigPath: params.ConfigPath,
	}, sftp.OpenOptions{
		AutoRetry:       params.AutoRetry,
		Secret:          secret,
		HostKeyPrompter: requireHostKeyConfirmationPrompter(),
	})
	if err != nil {
		return sftpErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, SFTPOpenResult(info))
}

func (s *Server) handleSFTPList(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPListParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.list params")
	}
	if params.ID == "" {
		return errorResponse(req.ID, CodeInvalidParams, "id is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), sftpRPCTimeout)
	defer cancel()
	listing, err := s.sftp.List(ctx, params.ID, params.Path)
	if err != nil {
		return sftpErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, SFTPListResult(listing))
}

func (s *Server) handleSFTPClose(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPCloseParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.close params")
	}
	if params.ID == "" {
		return errorResponse(req.ID, CodeInvalidParams, "id is required")
	}
	if err := s.sftp.CloseSession(params.ID); err != nil {
		if errors.Is(err, sftp.ErrNotFound) {
			return errorResponse(req.ID, CodeSFTPNotFound, err.Error()+": "+params.ID)
		}
		return errorResponse(req.ID, CodeInternalError, err.Error())
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

func sftpErrorResponse(id json.RawMessage, err error) *Response {
	if resp, ok := hostKeyErrorResponse(id, err); ok {
		return resp
	}
	switch {
	case errors.Is(err, sftp.ErrInvalidPath), errors.Is(err, sftp.ErrInvalidLocalPath):
		return errorResponse(id, CodeInvalidParams, err.Error())
	case errors.Is(err, ssh.ErrInvalidTarget),
		errors.Is(err, ssh.ErrInvalidUser),
		errors.Is(err, ssh.ErrInvalidPort),
		errors.Is(err, ssh.ErrInvalidConfigPath),
		errors.Is(err, ssh.ErrConfigNotFound),
		errors.Is(err, ssh.ErrInvalidSecret):
		return sshErrorResponse(id, err)
	case errors.Is(err, sftp.ErrUnavailable):
		return errorResponse(id, CodeInternalError, err.Error())
	case errors.Is(err, sftp.ErrClosed):
		return errorResponse(id, CodeInternalError, err.Error())
	case errors.Is(err, sftp.ErrNotFound):
		return errorResponse(id, CodeSFTPNotFound, err.Error())
	case errors.Is(err, sftp.ErrTransferNotFound):
		return errorResponse(id, CodeSFTPTransferNotFound, err.Error())
	case errors.Is(err, sftp.ErrTargetExists):
		return errorResponse(id, CodeSFTPTargetExists, err.Error())
	case errors.Is(err, sftp.ErrTransferActive):
		return errorResponse(id, CodeSFTPTransferActive, err.Error())
	case errors.Is(err, sftp.ErrOpenFailed),
		errors.Is(err, sftp.ErrOperationFailed),
		errors.Is(err, sftp.ErrFailed):
		return errorResponse(id, CodeSFTPFailed, err.Error())
	default:
		return errorResponse(id, CodeSFTPFailed, err.Error())
	}
}

func (s *Server) handleSFTPDownload(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPDownloadParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.download params")
	}
	if params.ID == "" || params.RemotePath == "" || params.LocalPath == "" {
		return errorResponse(req.ID, CodeInvalidParams, "id, remotePath and localPath are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), sftpRPCTimeout)
	defer cancel()
	info, err := s.sftp.StartDownloadWithOptions(ctx, params.ID, params.RemotePath, params.LocalPath, sftp.TransferOptions{
		Overwrite: params.Overwrite,
		Resume:    params.Resume,
	})
	if err != nil {
		return sftpErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, SFTPTransferResult(info))
}

func (s *Server) handleSFTPUpload(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPUploadParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.upload params")
	}
	if params.ID == "" || params.LocalPath == "" || params.RemotePath == "" {
		return errorResponse(req.ID, CodeInvalidParams, "id, localPath and remotePath are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), sftpRPCTimeout)
	defer cancel()
	info, err := s.sftp.StartUploadWithOptions(ctx, params.ID, params.LocalPath, params.RemotePath, sftp.TransferOptions{
		Overwrite: params.Overwrite,
		Resume:    params.Resume,
	})
	if err != nil {
		return sftpErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, SFTPTransferResult(info))
}

func (s *Server) handleSFTPDownloadDir(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPDownloadDirParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.downloadDir params")
	}
	if params.ID == "" || params.RemotePath == "" || params.LocalPath == "" {
		return errorResponse(req.ID, CodeInvalidParams, "id, remotePath and localPath are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), sftpRPCTimeout)
	defer cancel()
	transfers, err := s.sftp.StartDirectoryDownload(ctx, params.ID, params.RemotePath, params.LocalPath, params.Overwrite)
	if err != nil {
		return sftpErrorResponse(req.ID, err)
	}
	if transfers == nil {
		transfers = []sftp.TransferInfo{}
	}
	return resultResponse(req.ID, SFTPTransferBatchResult{Transfers: transfers})
}

func (s *Server) handleSFTPUploadDir(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPUploadDirParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.uploadDir params")
	}
	if params.ID == "" || params.LocalPath == "" || params.RemotePath == "" {
		return errorResponse(req.ID, CodeInvalidParams, "id, localPath and remotePath are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), sftpRPCTimeout)
	defer cancel()
	transfers, err := s.sftp.StartDirectoryUpload(ctx, params.ID, params.LocalPath, params.RemotePath, params.Overwrite)
	if err != nil {
		return sftpErrorResponse(req.ID, err)
	}
	if transfers == nil {
		transfers = []sftp.TransferInfo{}
	}
	return resultResponse(req.ID, SFTPTransferBatchResult{Transfers: transfers})
}

func (s *Server) handleSFTPTransfers(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPTransfersParams
	if req.Params != nil && len(req.Params) > 0 {
		if err := decodeParams(req.Params, &params); err != nil {
			return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.transfers params")
		}
	}
	transfers := s.sftp.ListTransfers(params.ID)
	if transfers == nil {
		transfers = []sftp.TransferInfo{}
	}
	return resultResponse(req.ID, SFTPTransferListResult{Transfers: transfers})
}

func (s *Server) handleSFTPTransferCancel(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPTransferCancelParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.transferCancel params")
	}
	if params.TransferID == "" {
		return errorResponse(req.ID, CodeInvalidParams, "transferId is required")
	}
	if err := s.sftp.CancelTransfer(params.TransferID); err != nil {
		return sftpErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

func (s *Server) handleSFTPTransferDismiss(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPTransferDismissParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.transferDismiss params")
	}
	if params.TransferID == "" {
		return errorResponse(req.ID, CodeInvalidParams, "transferId is required")
	}
	if err := s.sftp.DismissTransfer(params.TransferID); err != nil {
		return sftpErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

func (s *Server) handleSFTPMkdir(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPMkdirParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.mkdir params")
	}
	if params.ID == "" || params.Path == "" {
		return errorResponse(req.ID, CodeInvalidParams, "id and path are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), sftpRPCTimeout)
	defer cancel()
	if err := s.sftp.Mkdir(ctx, params.ID, params.Path); err != nil {
		return sftpErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

func (s *Server) handleSFTPRename(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPRenameParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.rename params")
	}
	if params.ID == "" || params.OldPath == "" || params.NewPath == "" {
		return errorResponse(req.ID, CodeInvalidParams, "id, oldPath and newPath are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), sftpRPCTimeout)
	defer cancel()
	if err := s.sftp.Rename(ctx, params.ID, params.OldPath, params.NewPath); err != nil {
		return sftpErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

func (s *Server) handleSFTPRemove(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPRemoveParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.remove params")
	}
	if params.ID == "" || params.Path == "" {
		return errorResponse(req.ID, CodeInvalidParams, "id and path are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), sftpRPCTimeout)
	defer cancel()
	if err := s.sftp.Remove(ctx, params.ID, params.Path, params.Recursive); err != nil {
		return sftpErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

func (s *Server) handleSFTPTransferRetry(req Request) *Response {
	if s.sftp == nil {
		return errorResponse(req.ID, CodeInternalError, "SFTP is not available")
	}
	var params SFTPTransferRetryParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid sftp.transferRetry params")
	}
	if params.TransferID == "" {
		return errorResponse(req.ID, CodeInvalidParams, "transferId is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), sftpRPCTimeout)
	defer cancel()
	info, err := s.sftp.RetryTransferInSession(ctx, params.TransferID, params.SessionID)
	if err != nil {
		return sftpErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, SFTPTransferResult(info))
}
