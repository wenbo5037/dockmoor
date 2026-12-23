package rpc

import (
	"context"
	"encoding/json"
	"errors"

	"dockmoor/core/internal/credentials"
)

// handleCredentialStatus 只回答该主机是否保存了系统凭据，绝不读出或返回密码。
func (s *Server) handleCredentialStatus(req Request) *Response {
	if s.credentials == nil {
		return errorResponse(req.ID, CodeCredentialFailed, "credential store is not available")
	}
	var params CredentialStatusParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid credential.status params")
	}
	if params.HostID <= 0 {
		return errorResponse(req.ID, CodeInvalidParams, "hostId must be positive")
	}
	if s.hosts != nil {
		if _, err := s.hosts.GetHost(params.HostID); err != nil {
			return s.storageErrorResponse(req.ID, err)
		}
	}
	purpose, err := credentials.ParseHostPurpose(params.Purpose)
	if err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid credential purpose")
	}
	account := credentials.HostAccountFor(params.HostID, purpose)
	configured, err := s.credentials.Has(context.Background(), account)
	if err != nil {
		return s.credentialErrorResponse(req.ID, err)
	}
	legacy := false
	if !configured {
		// 兼容旧版 host:<id> 通用密码：仅在该用途没有独立密码时回退。
		legacy, err = s.credentials.Has(context.Background(), credentials.HostAccount(params.HostID))
		if err != nil {
			return s.credentialErrorResponse(req.ID, err)
		}
		configured = legacy
	}
	return resultResponse(req.ID, CredentialStatusResult{
		Configured: configured,
		Purpose:    string(purpose),
		Legacy:     legacy,
	})
}

// handleCredentialSet 把密码写入系统钥匙串（单向写入）；响应不含密码。
func (s *Server) handleCredentialSet(req Request) *Response {
	if s.credentials == nil {
		return errorResponse(req.ID, CodeCredentialFailed, "credential store is not available")
	}
	var params CredentialSetParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid credential.set params")
	}
	if params.HostID <= 0 {
		return errorResponse(req.ID, CodeInvalidParams, "hostId must be positive")
	}
	if err := credentials.ValidateSecret(params.Password); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid credential")
	}
	if s.hosts != nil {
		if _, err := s.hosts.GetHost(params.HostID); err != nil {
			return s.storageErrorResponse(req.ID, err)
		}
	}
	purpose, err := credentials.ParseHostPurpose(params.Purpose)
	if err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid credential purpose")
	}
	if err := s.credentials.Set(context.Background(), credentials.HostAccountFor(params.HostID, purpose), params.Password); err != nil {
		return s.credentialErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, CredentialStatusResult{Configured: true, Purpose: string(purpose)})
}

// handleCredentialDelete 删除该主机的系统凭据；不存在视为成功。
func (s *Server) handleCredentialDelete(req Request) *Response {
	if s.credentials == nil {
		return errorResponse(req.ID, CodeCredentialFailed, "credential store is not available")
	}
	var params CredentialDeleteParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid credential.delete params")
	}
	if params.HostID <= 0 {
		return errorResponse(req.ID, CodeInvalidParams, "hostId must be positive")
	}
	if s.hosts != nil {
		if _, err := s.hosts.GetHost(params.HostID); err != nil {
			return s.storageErrorResponse(req.ID, err)
		}
	}
	purpose, err := credentials.ParseHostPurpose(params.Purpose)
	if err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid credential purpose")
	}
	ctx := context.Background()
	account := credentials.HostAccountFor(params.HostID, purpose)
	hadSpecific, err := s.credentials.Has(ctx, account)
	if err != nil {
		return s.credentialErrorResponse(req.ID, err)
	}
	if err := s.credentials.Delete(ctx, account); err != nil {
		return s.credentialErrorResponse(req.ID, err)
	}
	if !hadSpecific {
		// 该用途当时只依赖旧版通用密码：清除操作同时移除旧账户，确保状态确实变为未配置。
		if err := s.credentials.Delete(ctx, credentials.HostAccount(params.HostID)); err != nil {
			return s.credentialErrorResponse(req.ID, err)
		}
	}
	return resultResponse(req.ID, CredentialStatusResult{Configured: false, Purpose: string(purpose)})
}

// credentialErrorResponse 把凭据存储错误映射为稳定错误码；不返回任何密码或钥匙串原始输出。
func (s *Server) credentialErrorResponse(id json.RawMessage, err error) *Response {
	switch {
	case errors.Is(err, credentials.ErrInvalidAccount), errors.Is(err, credentials.ErrInvalidSecret), errors.Is(err, credentials.ErrInvalidPurpose):
		return errorResponse(id, CodeInvalidParams, "invalid credential")
	case errors.Is(err, credentials.ErrNotFound):
		return errorResponse(id, CodeCredentialFailed, "credential not found")
	default:
		return errorResponse(id, CodeCredentialFailed, "credential store operation failed")
	}
}
