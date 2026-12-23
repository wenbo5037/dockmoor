package rpc

import (
	"context"
	"encoding/json"
	"errors"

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

func sshErrorResponse(id json.RawMessage, err error) *Response {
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
