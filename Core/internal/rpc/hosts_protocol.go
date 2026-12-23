package rpc

import "dockmoor/core/internal/storage"

// GroupListResult 是 group.list 响应结果。
type GroupListResult struct {
	Groups []storage.Group `json:"groups"`
}

// GroupCreateParams 是 group.create 请求参数。
type GroupCreateParams struct {
	Name string `json:"name"`
}

// GroupUpdateParams 是 group.update 请求参数。
type GroupUpdateParams struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// GroupDeleteParams 是 group.delete 请求参数。
type GroupDeleteParams struct {
	ID int64 `json:"id"`
}

// TagListResult 是 tag.list 响应结果。
type TagListResult struct {
	Tags []storage.Tag `json:"tags"`
}

// TagCreateParams 是 tag.create 请求参数。
type TagCreateParams struct {
	Name string `json:"name"`
}

// TagUpdateParams 是 tag.update 请求参数。
type TagUpdateParams struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// TagDeleteParams 是 tag.delete 请求参数。
type TagDeleteParams struct {
	ID int64 `json:"id"`
}

// HostListParams 是 host.list 请求参数（全部可选）。
type HostListParams struct {
	Search  string `json:"search,omitempty"`
	GroupID *int64 `json:"groupId,omitempty"`
	SortBy  string `json:"sortBy,omitempty"`
	SortDir string `json:"sortDir,omitempty"`
}

// HostListResult 是 host.list 响应结果。
type HostListResult struct {
	Hosts []storage.Host `json:"hosts"`
}

// HostGetParams 是 host.get 请求参数。
type HostGetParams struct {
	ID int64 `json:"id"`
}

// HostCreateParams 是 host.create 请求参数。
type HostCreateParams struct {
	Name          string   `json:"name"`
	Hostname      string   `json:"hostname"`
	Port          int      `json:"port,omitempty"`
	Username      string   `json:"username,omitempty"`
	RDPPort       int      `json:"rdpPort,omitempty"`
	RDPUsername   string   `json:"rdpUsername,omitempty"`
	RDPDomain     string   `json:"rdpDomain,omitempty"`
	VNCRemoteHost string   `json:"vncRemoteHost,omitempty"`
	VNCRemotePort int      `json:"vncRemotePort,omitempty"`
	Favorite      bool     `json:"favorite,omitempty"`
	GroupID       *int64   `json:"groupId,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Notes         string   `json:"notes,omitempty"`
}

func (p HostCreateParams) input() storage.HostInput {
	return storage.HostInput{
		Name:          p.Name,
		Hostname:      p.Hostname,
		Port:          p.Port,
		Username:      p.Username,
		RDPPort:       p.RDPPort,
		RDPUsername:   p.RDPUsername,
		RDPDomain:     p.RDPDomain,
		VNCRemoteHost: p.VNCRemoteHost,
		VNCRemotePort: p.VNCRemotePort,
		Favorite:      p.Favorite,
		GroupID:       p.GroupID,
		Tags:          p.Tags,
		Notes:         p.Notes,
	}
}

// HostUpdateParams 是 host.update 请求参数。
type HostUpdateParams struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	Hostname      string   `json:"hostname"`
	Port          int      `json:"port,omitempty"`
	Username      string   `json:"username,omitempty"`
	RDPPort       int      `json:"rdpPort,omitempty"`
	RDPUsername   string   `json:"rdpUsername,omitempty"`
	RDPDomain     string   `json:"rdpDomain,omitempty"`
	VNCRemoteHost string   `json:"vncRemoteHost,omitempty"`
	VNCRemotePort int      `json:"vncRemotePort,omitempty"`
	Favorite      bool     `json:"favorite,omitempty"`
	GroupID       *int64   `json:"groupId,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Notes         string   `json:"notes,omitempty"`
}

func (p HostUpdateParams) input() storage.HostInput {
	return storage.HostInput{
		Name:          p.Name,
		Hostname:      p.Hostname,
		Port:          p.Port,
		Username:      p.Username,
		RDPPort:       p.RDPPort,
		RDPUsername:   p.RDPUsername,
		RDPDomain:     p.RDPDomain,
		VNCRemoteHost: p.VNCRemoteHost,
		VNCRemotePort: p.VNCRemotePort,
		Favorite:      p.Favorite,
		GroupID:       p.GroupID,
		Tags:          p.Tags,
		Notes:         p.Notes,
	}
}

// HostDeleteParams 是 host.delete 请求参数。
type HostDeleteParams struct {
	ID int64 `json:"id"`
}

// HostMarkUsedParams 是 host.markUsed 请求参数。
type HostMarkUsedParams struct {
	ID int64 `json:"id"`
}
