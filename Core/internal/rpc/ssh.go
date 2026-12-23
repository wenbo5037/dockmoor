package rpc

import (
	"context"
	"encoding/json"
	"errors"

	"dockmoor/core/internal/session"
	"dockmoor/core/internal/ssh"
)

func (s *Server) handleSSHConfigPath(req Request) *Response {
	if s.sshResolver == nil {
		return errorResponse(req.ID, CodeInternalError, "ssh config resolver is not available")
	}
	var params SSHConfigPathParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid ssh.configPath params")
	}
	info, err := s.sshResolver.InspectConfigPath(params.ConfigPath)
	if err != nil {
		return sshErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, SSHConfigPathResult{Path: info.Path, Exists: info.Exists})
}

func (s *Server) handleSSHResolve(req Request) *Response {
	if s.sshResolver == nil {
		return errorResponse(req.ID, CodeInternalError, "ssh config resolver is not available")
	}
	var params SSHResolveParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid ssh.resolve params")
	}
	effective, err := s.sshResolver.Resolve(context.Background(), ssh.ResolveRequest{
		Target:     params.Target,
		User:       params.User,
		Port:       params.Port,
		ConfigPath: params.ConfigPath,
	})
	if err != nil {
		return sshErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, SSHResolveResult{
		Target:       effective.Target,
		Hostname:     effective.Hostname,
		User:         effective.User,
		Port:         effective.Port,
		ProxyJump:    effective.ProxyJump,
		ProxyCommand: effective.ProxyCommand,
	})
}

func (s *Server) handleSSHHostKeyCheck(req Request) *Response {
	if s.sessions == nil {
		return errorResponse(req.ID, CodeInternalError, "sessions are not available")
	}
	var params SSHHostKeyCheckParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid ssh.hostKeyCheck params")
	}
	if params.Operation != "sftp" && params.Operation != "forward" {
		return errorResponse(req.ID, CodeInvalidParams, "operation must be sftp or forward")
	}
	info, err := s.sessions.BeginHostKeyCheck(ssh.ResolveRequest{
		Target:     params.Target,
		User:       params.User,
		Port:       params.Port,
		ConfigPath: params.ConfigPath,
	}, params.Operation)
	if err != nil {
		switch {
		case errors.Is(err, session.ErrSSHUnavailable):
			return errorResponse(req.ID, CodeInternalError, "ssh resolver is not available")
		case errors.Is(err, session.ErrInvalidHostKeyOperation):
			return errorResponse(req.ID, CodeInvalidParams, err.Error())
		default:
			return sshErrorResponse(req.ID, err)
		}
	}
	return resultResponse(req.ID, info)
}

func (s *Server) handleSSHHostKeyCheckStatus(req Request) *Response {
	if s.sessions == nil {
		return errorResponse(req.ID, CodeInternalError, "sessions are not available")
	}
	var params SSHHostKeyCheckStatusParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid ssh.hostKeyCheckStatus params")
	}
	if params.JobID == "" {
		return errorResponse(req.ID, CodeInvalidParams, "jobId is required")
	}
	info, err := s.sessions.HostKeyCheckStatus(params.JobID)
	if err != nil {
		if errors.Is(err, session.ErrHostKeyCheckNotFound) {
			return errorResponse(req.ID, CodeHostKeyCheckNotFound, "host key check not found: "+params.JobID)
		}
		return errorResponse(req.ID, CodeInternalError, err.Error())
	}
	return resultResponse(req.ID, info)
}

// requireHostKeyConfirmationPrompter 用于 sftp.open / forward.create 这类阻塞式 RPC：
// 若调用方未先通过 ssh.hostKeyCheck 完成异步预检，遇到首次连接提示时立即返回
// ErrHostKeyConfirmationRequired，而不是在控制连接里长时间阻塞等待 UI。
func requireHostKeyConfirmationPrompter() ssh.HostKeyPrompter {
	return ssh.HostKeyPrompterFunc(func(context.Context, ssh.HostKeyPrompt) (bool, error) {
		return false, ssh.ErrHostKeyConfirmationRequired
	})
}

func hostKeyErrorResponse(id json.RawMessage, err error) (*Response, bool) {
	switch {
	case errors.Is(err, ssh.ErrHostKeyConfirmationRequired):
		return errorResponse(id, CodeHostKeyConfirmationRequired, err.Error()), true
	case errors.Is(err, ssh.ErrHostKeyRejected):
		return errorResponse(id, CodeHostKeyRejected, err.Error()), true
	case errors.Is(err, ssh.ErrHostKeyChanged):
		return errorResponse(id, CodeHostKeyChanged, err.Error()), true
	case errors.Is(err, ssh.ErrHostKeyVerification),
		errors.Is(err, ssh.ErrHostKeyPromptInvalid):
		return errorResponse(id, CodeHostKeyVerificationFailed, err.Error()), true
	default:
		return nil, false
	}
}

func sshErrorResponse(id json.RawMessage, err error) *Response {
	if resp, ok := hostKeyErrorResponse(id, err); ok {
		return resp
	}
	switch {
	case errors.Is(err, ssh.ErrInvalidTarget),
		errors.Is(err, ssh.ErrInvalidUser),
		errors.Is(err, ssh.ErrInvalidPort),
		errors.Is(err, ssh.ErrInvalidConfigPath):
		return errorResponse(id, CodeInvalidParams, err.Error())
	case errors.Is(err, ssh.ErrConfigNotFound):
		return errorResponse(id, CodeSSHConfigNotFound, err.Error())
	case errors.Is(err, ssh.ErrResolveFailed):
		return errorResponse(id, CodeSSHResolveFailed, err.Error())
	default:
		return errorResponse(id, CodeInternalError, err.Error())
	}
}
