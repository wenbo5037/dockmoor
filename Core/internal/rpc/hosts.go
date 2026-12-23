package rpc

import (
	"context"
	"encoding/json"
	"errors"

	"dockmoor/core/internal/credentials"

	"dockmoor/core/internal/storage"
)

func (s *Server) handleGroupList(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	groups, err := s.hosts.ListGroups()
	if err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, GroupListResult{Groups: groups})
}

func (s *Server) handleGroupCreate(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	var params GroupCreateParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid group.create params")
	}
	group, err := s.hosts.CreateGroup(params.Name)
	if err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, group)
}

func (s *Server) handleGroupUpdate(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	var params GroupUpdateParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid group.update params")
	}
	group, err := s.hosts.UpdateGroup(params.ID, params.Name)
	if err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, group)
}

func (s *Server) handleGroupDelete(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	var params GroupDeleteParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid group.delete params")
	}
	if err := s.hosts.DeleteGroup(params.ID); err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

func (s *Server) handleTagList(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	tags, err := s.hosts.ListTags()
	if err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, TagListResult{Tags: tags})
}

func (s *Server) handleTagCreate(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	var params TagCreateParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid tag.create params")
	}
	tag, err := s.hosts.CreateTag(params.Name)
	if err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, tag)
}

func (s *Server) handleTagUpdate(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	var params TagUpdateParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid tag.update params")
	}
	tag, err := s.hosts.UpdateTag(params.ID, params.Name)
	if err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, tag)
}

func (s *Server) handleTagDelete(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	var params TagDeleteParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid tag.delete params")
	}
	if err := s.hosts.DeleteTag(params.ID); err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

func (s *Server) handleHostList(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	var params HostListParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid host.list params")
	}
	hosts, err := s.hosts.ListHosts(storage.HostQuery{
		Search:  params.Search,
		GroupID: params.GroupID,
		SortBy:  params.SortBy,
		SortDir: params.SortDir,
	})
	if err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, HostListResult{Hosts: hosts})
}

func (s *Server) handleHostGet(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	var params HostGetParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid host.get params")
	}
	host, err := s.hosts.GetHost(params.ID)
	if err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, host)
}

func (s *Server) handleHostCreate(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	var params HostCreateParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid host.create params")
	}
	host, err := s.hosts.CreateHost(params.input())
	if err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, host)
}

func (s *Server) handleHostUpdate(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	var params HostUpdateParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid host.update params")
	}
	host, err := s.hosts.UpdateHost(params.ID, params.input())
	if err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, host)
}

func (s *Server) handleHostDelete(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	var params HostDeleteParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid host.delete params")
	}
	if err := s.hosts.DeleteHost(params.ID); err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	if s.credentials != nil {
		for _, account := range credentials.HostAccounts(params.ID) {
			if err := s.credentials.Delete(context.Background(), account); err != nil {
				s.logger.Printf("warning: delete credential for host %d: %v", params.ID, err)
			}
		}
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

// storageErrorResponse 把存储层错误映射为稳定的 JSON-RPC 错误码。
func (s *Server) storageErrorResponse(id json.RawMessage, err error) *Response {
	return errorResponse(id, storageErrorCode(err), err.Error())
}

func storageErrorCode(err error) int {
	switch {
	case errors.Is(err, storage.ErrInvalidInput):
		return CodeInvalidParams
	case errors.Is(err, storage.ErrHostNotFound):
		return CodeHostNotFound
	case errors.Is(err, storage.ErrGroupNotFound):
		return CodeGroupNotFound
	case errors.Is(err, storage.ErrTagNotFound):
		return CodeTagNotFound
	case errors.Is(err, storage.ErrGroupNameExists):
		return CodeGroupExists
	case errors.Is(err, storage.ErrTagNameExists):
		return CodeTagExists
	default:
		return CodeInternalError
	}
}

func (s *Server) handleHostMarkUsed(req Request) *Response {
	if s.hosts == nil {
		return errorResponse(req.ID, CodeInternalError, "host library is not available")
	}
	var params HostMarkUsedParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid host.markUsed params")
	}
	if err := s.hosts.MarkHostUsed(params.ID); err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	host, err := s.hosts.GetHost(params.ID)
	if err != nil {
		return s.storageErrorResponse(req.ID, err)
	}
	return resultResponse(req.ID, host)
}
