package rpc

import (
	"context"
	"dockmoor/core/internal/credentials"
	"encoding/json"
	"errors"

	"dockmoor/core/internal/forward"
	"dockmoor/core/internal/ssh"
)

func (s *Server) handleForwardCreate(req Request) *Response {
	if s.forwards == nil {
		return errorResponse(req.ID, CodeInternalError, "port forwarding is not available")
	}
	var params ForwardCreateParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid forward.create params")
	}
	if params.HostID < 0 {
		return errorResponse(req.ID, CodeInvalidParams, "hostId must not be negative")
	}
	secret, err := s.savedHostSecret(params.HostID, credentials.PurposeSSH)
	if err != nil {
		return errorResponse(req.ID, CodeCredentialFailed, "failed to read saved credential")
	}
	info, err := s.forwards.CreateWithOptions(context.Background(), ssh.ResolveRequest{
		Target:     params.Target,
		User:       params.User,
		Port:       params.Port,
		ConfigPath: params.ConfigPath,
	}, forward.Spec{
		Kind:       forward.Kind(params.Kind),
		ListenHost: params.ListenHost,
		ListenPort: params.ListenPort,
		DestHost:   params.DestHost,
		DestPort:   params.DestPort,
	}, forward.CreateOptions{
		Secret:          secret,
		HostKeyPrompter: requireHostKeyConfirmationPrompter(),
	})
	if err != nil {
		return forwardErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, info)
}

func (s *Server) handleForwardList(req Request) *Response {
	if s.forwards == nil {
		return errorResponse(req.ID, CodeInternalError, "port forwarding is not available")
	}
	return resultResponse(req.ID, ForwardListResult{Forwardings: s.forwards.List()})
}

func (s *Server) handleForwardCancel(req Request) *Response {
	if s.forwards == nil {
		return errorResponse(req.ID, CodeInternalError, "port forwarding is not available")
	}
	var params ForwardCancelParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid forward.cancel params")
	}
	if params.ID == "" {
		return errorResponse(req.ID, CodeInvalidParams, "id is required")
	}
	if err := s.forwards.Cancel(context.Background(), params.ID); err != nil {
		if errors.Is(err, forward.ErrNotFound) {
			return errorResponse(req.ID, CodeForwardNotFound, "forwarding not found: "+params.ID)
		}
		return errorResponse(req.ID, CodeInternalError, err.Error())
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

func forwardErrorResponse(id json.RawMessage, err error) *Response {
	if resp, ok := hostKeyErrorResponse(id, err); ok {
		return resp
	}
	switch {
	case errors.Is(err, forward.ErrInvalidSpec):
		return errorResponse(id, CodeInvalidParams, err.Error())
	case errors.Is(err, forward.ErrUnavailable):
		return errorResponse(id, CodeInternalError, "port forwarding is not available")
	case errors.Is(err, forward.ErrDuplicate):
		return errorResponse(id, CodeForwardDuplicate, err.Error())
	case errors.Is(err, forward.ErrClosed):
		return errorResponse(id, CodeInternalError, "port forwarding manager is closed")
	case errors.Is(err, ssh.ErrInvalidTarget),
		errors.Is(err, ssh.ErrInvalidUser),
		errors.Is(err, ssh.ErrInvalidPort),
		errors.Is(err, ssh.ErrInvalidConfigPath),
		errors.Is(err, ssh.ErrConfigNotFound),
		errors.Is(err, ssh.ErrInvalidSecret):
		return sshErrorResponse(id, err)
	default:
		return errorResponse(id, CodeInternalError, err.Error())
	}
}
