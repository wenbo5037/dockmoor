// Package storage 实现 Dockmoor 的本地主机库（SQLite）。
//
// 约束：
//   - 数据库文件位于应用支持目录（<AppSupportDir>/hosts.db），目录 0700、文件 0600；
//   - 表结构只保存主机连接元数据（名称、主机名、端口、用户名、分组、标签、备注），
//     绝不保存密码、私钥口令、token 等凭据（凭据只存系统凭据库）；
//   - 所有写操作在事务中完成；存储层使用单连接串行化，避免本地多写导致的锁冲突；
//   - 搜索与排序字段使用白名单映射，不拼接用户输入。
package storage

import "errors"

const (
	// CurrentSchemaVersion 是当前代码支持的最高数据库 schema 版本。
	CurrentSchemaVersion = 4
)

var (
	// ErrInvalidInput 表示调用方传入的字段缺失、越界或格式非法。
	ErrInvalidInput = errors.New("storage: invalid input")
	// ErrHostNotFound 表示指定主机不存在。
	ErrHostNotFound = errors.New("storage: host not found")
	// ErrGroupNotFound 表示指定分组不存在。
	ErrGroupNotFound = errors.New("storage: group not found")
	// ErrTagNotFound 表示指定标签不存在。
	ErrTagNotFound = errors.New("storage: tag not found")
	// ErrGroupNameExists 表示分组名称已存在（不区分大小写）。
	ErrGroupNameExists = errors.New("storage: group name already exists")
	// ErrTagNameExists 表示标签名称已存在（不区分大小写）。
	ErrTagNameExists = errors.New("storage: tag name already exists")
)

// DefaultSSHPort 是新建主机未显式指定端口时的默认 SSH 端口。
const DefaultSSHPort = 22

// 多协议连接默认值；主机库只保存元数据，不保存任何凭据。
const (
	DefaultRDPPort       = 3389
	DefaultVNCRemoteHost = "127.0.0.1"
	DefaultVNCRemotePort = 5900
)

// Group 是主机分组。
type Group struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	HostCount int    `json:"hostCount"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// Tag 是主机标签。
type Tag struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	HostCount int    `json:"hostCount"`
	CreatedAt string `json:"createdAt"`
}

// Host 是主机库中的一台主机（只含连接元数据，不含任何密码或凭据）。
type Host struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	Hostname      string   `json:"hostname"`
	Port          int      `json:"port"`
	Username      string   `json:"username"`
	RDPPort       int      `json:"rdpPort"`
	RDPUsername   string   `json:"rdpUsername"`
	RDPDomain     string   `json:"rdpDomain"`
	VNCRemoteHost string   `json:"vncRemoteHost"`
	VNCRemotePort int      `json:"vncRemotePort"`
	Favorite      bool     `json:"favorite"`
	LastUsedAt    string   `json:"lastUsedAt"`
	GroupID       *int64   `json:"groupId"`
	Tags          []string `json:"tags"`
	Notes         string   `json:"notes"`
	CreatedAt     string   `json:"createdAt"`
	UpdatedAt     string   `json:"updatedAt"`
}

// HostInput 是创建或更新主机时的输入。
//
// Port 为 0 时使用默认 22；GroupID 为 nil 表示未分组；
// Tags 传入标签名列表，不存在的标签会自动创建，未列出的旧关联会被移除。
type HostInput struct {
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

// HostQuery 是主机列表的搜索、过滤与排序参数。
//
// Search 对名称、主机名、用户名、备注与标签名做不区分 ASCII 大小写的子串匹配；
// GroupID 非 nil 时只返回该分组主机；SortBy 支持 name（默认）、hostname、
// username、createdAt、updatedAt；SortDir 支持 asc（默认）、desc。
type HostQuery struct {
	Search  string `json:"search,omitempty"`
	GroupID *int64 `json:"groupId,omitempty"`
	SortBy  string `json:"sortBy,omitempty"`
	SortDir string `json:"sortDir,omitempty"`
}
