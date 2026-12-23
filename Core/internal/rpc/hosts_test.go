package rpc

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dockmoor/core/internal/storage"
)

func startHostTestServer(t *testing.T) (*testServer, *storage.Store) {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "hosts.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	ts := startTestServerWith(t, func(srv *Server) {
		srv.hosts = store
	})
	return ts, store
}

func connectHostClient(t *testing.T, ts *testServer) *Client {
	t.Helper()
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() {
		_ = client.Close()
	})
	if _, err := client.Handshake("host-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	return client
}

func TestHostLibraryRPCFlow(t *testing.T) {
	ts, _ := startHostTestServer(t)
	client := connectHostClient(t, ts)

	// --- 分组 ---
	var group storage.Group
	if err := client.Call(MethodGroupCreate, GroupCreateParams{Name: " Work "}, &group); err != nil {
		t.Fatalf("group.create: %v", err)
	}
	if group.ID <= 0 || group.Name != "Work" || group.HostCount != 0 {
		t.Fatalf("unexpected group: %+v", group)
	}
	requireRPCError(t, client.Call(MethodGroupCreate, GroupCreateParams{Name: "work"}, nil), CodeGroupExists)
	requireRPCError(t, client.Call(MethodGroupCreate, GroupCreateParams{Name: "  "}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodGroupUpdate, GroupUpdateParams{ID: 9999, Name: "X"}, nil), CodeGroupNotFound)
	requireRPCError(t, client.Call(MethodGroupDelete, GroupDeleteParams{ID: 9999}, nil), CodeGroupNotFound)

	// --- 标签 ---
	var prod storage.Tag
	if err := client.Call(MethodTagCreate, TagCreateParams{Name: "prod"}, &prod); err != nil {
		t.Fatalf("tag.create: %v", err)
	}
	if prod.ID <= 0 || prod.Name != "prod" || prod.HostCount != 0 {
		t.Fatalf("unexpected tag: %+v", prod)
	}
	requireRPCError(t, client.Call(MethodTagCreate, TagCreateParams{Name: "PROD"}, nil), CodeTagExists)
	requireRPCError(t, client.Call(MethodTagCreate, TagCreateParams{Name: ""}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodTagUpdate, TagUpdateParams{ID: 9999, Name: "x"}, nil), CodeTagNotFound)
	requireRPCError(t, client.Call(MethodTagDelete, TagDeleteParams{ID: 9999}, nil), CodeTagNotFound)

	// --- 主机创建 ---
	var created storage.Host
	err := client.Call(MethodHostCreate, HostCreateParams{
		Name:     "Web",
		Hostname: "web.example.com",
		Username: "deploy",
		GroupID:  &group.ID,
		Tags:     []string{"prod", "edge", "prod"},
		Notes:    "primary web",
	}, &created)
	if err != nil {
		t.Fatalf("host.create: %v", err)
	}
	if created.ID <= 0 || created.Name != "Web" || created.Hostname != "web.example.com" ||
		created.Port != storage.DefaultSSHPort || created.Username != "deploy" || created.Notes != "primary web" {
		t.Fatalf("unexpected created host: %+v", created)
	}
	if created.GroupID == nil || *created.GroupID != group.ID {
		t.Fatalf("created host groupId = %v, want %d", created.GroupID, group.ID)
	}
	if len(created.Tags) != 2 || created.Tags[0] != "edge" || created.Tags[1] != "prod" {
		t.Fatalf("created host tags = %v, want [edge prod]", created.Tags)
	}

	// --- 查询 / 搜索 / 过滤 / 排序 ---
	var got storage.Host
	if err := client.Call(MethodHostGet, HostGetParams{ID: created.ID}, &got); err != nil {
		t.Fatalf("host.get: %v", err)
	}
	if got.ID != created.ID || got.Name != "Web" || len(got.Tags) != 2 {
		t.Fatalf("host.get mismatch: %+v", got)
	}
	requireRPCError(t, client.Call(MethodHostGet, HostGetParams{ID: 9999}, nil), CodeHostNotFound)
	requireRPCError(t, client.Call(MethodHostGet, HostGetParams{ID: 0}, nil), CodeInvalidParams)

	var list HostListResult
	if err := client.Call(MethodHostList, HostListParams{Search: "example"}, &list); err != nil {
		t.Fatalf("host.list search: %v", err)
	}
	if len(list.Hosts) != 1 || list.Hosts[0].ID != created.ID || len(list.Hosts[0].Tags) != 2 {
		t.Fatalf("host.list search result = %+v", list.Hosts)
	}
	list = HostListResult{}
	if err := client.Call(MethodHostList, HostListParams{GroupID: &group.ID, SortBy: "name", SortDir: "desc"}, &list); err != nil {
		t.Fatalf("host.list group filter: %v", err)
	}
	if len(list.Hosts) != 1 || list.Hosts[0].ID != created.ID {
		t.Fatalf("host.list group filter result = %+v", list.Hosts)
	}
	list = HostListResult{}
	if err := client.Call(MethodHostList, nil, &list); err != nil {
		t.Fatalf("host.list default: %v", err)
	}
	if len(list.Hosts) != 1 {
		t.Fatalf("host.list default len = %d, want 1", len(list.Hosts))
	}
	requireRPCError(t, client.Call(MethodHostList, HostListParams{SortBy: "evil"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodHostList, HostListParams{SortDir: "up"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodHostList, map[string]any{"groupId": "not-a-number"}, nil), CodeInvalidParams)

	// --- 标签列表与计数、重命名 ---
	var tags TagListResult
	if err := client.Call(MethodTagList, nil, &tags); err != nil {
		t.Fatalf("tag.list: %v", err)
	}
	if len(tags.Tags) != 2 {
		t.Fatalf("tag.list len = %d, want 2 (%+v)", len(tags.Tags), tags.Tags)
	}
	counts := map[string]int{}
	for _, tag := range tags.Tags {
		counts[tag.Name] = tag.HostCount
	}
	if counts["prod"] != 1 || counts["edge"] != 1 {
		t.Fatalf("tag counts = %v, want prod=1 edge=1", counts)
	}
	var renamed storage.Tag
	if err := client.Call(MethodTagUpdate, TagUpdateParams{ID: prod.ID, Name: "production"}, &renamed); err != nil {
		t.Fatalf("tag.update: %v", err)
	}
	if renamed.Name != "production" || renamed.HostCount != 1 {
		t.Fatalf("renamed tag = %+v", renamed)
	}
	var edgeTag storage.Tag
	if err := client.Call(MethodTagCreate, TagCreateParams{Name: "db"}, &edgeTag); err != nil {
		t.Fatalf("tag.create db: %v", err)
	}
	requireRPCError(t, client.Call(MethodTagUpdate, TagUpdateParams{ID: edgeTag.ID, Name: "production"}, nil), CodeTagExists)

	// --- 分组重命名、主机更新 ---
	var renamedGroup storage.Group
	if err := client.Call(MethodGroupUpdate, GroupUpdateParams{ID: group.ID, Name: "Work Prod"}, &renamedGroup); err != nil {
		t.Fatalf("group.update: %v", err)
	}
	if renamedGroup.Name != "Work Prod" || renamedGroup.HostCount != 1 {
		t.Fatalf("renamed group = %+v", renamedGroup)
	}
	var groups GroupListResult
	if err := client.Call(MethodGroupList, nil, &groups); err != nil {
		t.Fatalf("group.list: %v", err)
	}
	if len(groups.Groups) != 1 || groups.Groups[0].HostCount != 1 {
		t.Fatalf("group.list = %+v", groups.Groups)
	}

	var updated storage.Host
	err = client.Call(MethodHostUpdate, HostUpdateParams{
		ID:            created.ID,
		Name:          "Web 2",
		Hostname:      "web2.example.com",
		Port:          2200,
		Username:      "ops",
		RDPPort:       13389,
		RDPUsername:   "administrator",
		RDPDomain:     "CORP",
		VNCRemoteHost: "10.0.0.5",
		VNCRemotePort: 5901,
		Favorite:      true,
		GroupID:       nil,
		Tags:          []string{"production", "db"},
		Notes:         "updated",
	}, &updated)
	if err != nil {
		t.Fatalf("host.update: %v", err)
	}
	if updated.ID != created.ID || updated.Name != "Web 2" || updated.Port != 2200 || updated.GroupID != nil {
		t.Fatalf("updated host = %+v", updated)
	}
	if updated.RDPPort != 13389 || updated.RDPUsername != "administrator" || updated.RDPDomain != "CORP" ||
		updated.VNCRemoteHost != "10.0.0.5" || updated.VNCRemotePort != 5901 || !updated.Favorite {
		t.Fatalf("updated protocol profile = %+v", updated)
	}
	if len(updated.Tags) != 2 || updated.Tags[0] != "db" || updated.Tags[1] != "production" {
		t.Fatalf("updated host tags = %v, want [db production]", updated.Tags)
	}
	if updated.CreatedAt != created.CreatedAt {
		t.Fatalf("createdAt changed: %q -> %q", created.CreatedAt, updated.CreatedAt)
	}
	requireRPCError(t, client.Call(MethodHostUpdate, HostUpdateParams{ID: 9999, Name: "x", Hostname: "x.example.com"}, nil), CodeHostNotFound)
	requireRPCError(t, client.Call(MethodHostCreate, HostCreateParams{Name: "broken"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodHostCreate, HostCreateParams{Name: "x", Hostname: "bad host"}, nil), CodeInvalidParams)
	missingGroup := int64(999)
	requireRPCError(t, client.Call(MethodHostCreate, HostCreateParams{Name: "x", Hostname: "x.example.com", GroupID: &missingGroup}, nil), CodeGroupNotFound)

	// --- 删除分组后主机保留且变为未分组 ---
	if err := client.Call(MethodGroupDelete, GroupDeleteParams{ID: group.ID}, nil); err != nil {
		t.Fatalf("group.delete: %v", err)
	}
	got = storage.Host{}
	if err := client.Call(MethodHostGet, HostGetParams{ID: created.ID}, &got); err != nil {
		t.Fatalf("host.get after group delete: %v", err)
	}
	if got.GroupID != nil {
		t.Fatalf("host groupId after group delete = %v, want nil", *got.GroupID)
	}
	groups = GroupListResult{}
	if err := client.Call(MethodGroupList, nil, &groups); err != nil {
		t.Fatalf("group.list after delete: %v", err)
	}
	if len(groups.Groups) != 0 {
		t.Fatalf("groups after delete = %+v, want empty", groups.Groups)
	}

	// --- 删除标签后主机标签关联被清理 ---
	if err := client.Call(MethodTagDelete, TagDeleteParams{ID: prod.ID}, nil); err != nil {
		t.Fatalf("tag.delete: %v", err)
	}
	got = storage.Host{}
	if err := client.Call(MethodHostGet, HostGetParams{ID: created.ID}, &got); err != nil {
		t.Fatalf("host.get after tag delete: %v", err)
	}
	if len(got.Tags) != 1 || got.Tags[0] != "db" {
		t.Fatalf("host tags after tag delete = %v, want [db]", got.Tags)
	}

	// --- 删除主机 ---
	if err := client.Call(MethodHostDelete, HostDeleteParams{ID: created.ID}, nil); err != nil {
		t.Fatalf("host.delete: %v", err)
	}
	requireRPCError(t, client.Call(MethodHostGet, HostGetParams{ID: created.ID}, nil), CodeHostNotFound)
	requireRPCError(t, client.Call(MethodHostDelete, HostDeleteParams{ID: created.ID}, nil), CodeHostNotFound)
}

func TestHostRPCRequiresHandshakeAndLibrary(t *testing.T) {
	ts, _ := startHostTestServer(t)
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	requireRPCError(t, client.Call(MethodHostList, nil, nil), CodeHandshakeRequired)
	requireRPCError(t, client.Call(MethodGroupList, nil, nil), CodeHandshakeRequired)
	if _, err := client.Handshake("host-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	if err := client.Call(MethodHostList, nil, &HostListResult{}); err != nil {
		t.Fatalf("host.list after handshake: %v", err)
	}

	// 未注入主机库的服务器返回 internal error。
	noLib := startTestServer(t)
	client2 := connectHostClient(t, noLib)
	requireRPCError(t, client2.Call(MethodHostList, nil, nil), CodeInternalError)
	requireRPCError(t, client2.Call(MethodGroupList, nil, nil), CodeInternalError)
	requireRPCError(t, client2.Call(MethodHostCreate, HostCreateParams{Name: "x", Hostname: "x.example.com"}, nil), CodeInternalError)
}

func TestHostRPCDoesNotStoreOrExposeCredentials(t *testing.T) {
	ts, store := startHostTestServer(t)
	client := connectHostClient(t, ts)

	const secret = "hunter2-super-secret"
	var raw map[string]any
	err := client.Call(MethodHostCreate, map[string]any{
		"name":       "Secret Test",
		"hostname":   "secret.example.com",
		"password":   secret,
		"passphrase": secret,
		"token":      secret,
	}, &raw)
	if err != nil {
		t.Fatalf("host.create with extra fields: %v", err)
	}
	for key := range raw {
		lower := strings.ToLower(key)
		for _, banned := range []string{"password", "passphrase", "secret", "token"} {
			if strings.Contains(lower, banned) {
				t.Fatalf("host.create result exposes credential-like field %q", key)
			}
		}
	}
	idFloat, ok := raw["id"].(float64)
	if !ok || idFloat <= 0 {
		t.Fatalf("host.create result missing id: %v", raw)
	}
	raw = nil
	if err := client.Call(MethodHostGet, HostGetParams{ID: int64(idFloat)}, &raw); err != nil {
		t.Fatalf("host.get: %v", err)
	}
	for key := range raw {
		lower := strings.ToLower(key)
		for _, banned := range []string{"password", "passphrase", "secret", "token"} {
			if strings.Contains(lower, banned) {
				t.Fatalf("host.get result exposes credential-like field %q", key)
			}
		}
	}

	databaseBytes, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatalf("read database file: %v", err)
	}
	if bytes.Contains(databaseBytes, []byte(secret)) {
		t.Fatal("database file contains credential-like value passed in unknown JSON field")
	}
}

func TestHostStorageErrorMapping(t *testing.T) {
	cases := []struct {
		err  error
		code int
	}{
		{storage.ErrInvalidInput, CodeInvalidParams},
		{storage.ErrHostNotFound, CodeHostNotFound},
		{storage.ErrGroupNotFound, CodeGroupNotFound},
		{storage.ErrTagNotFound, CodeTagNotFound},
		{storage.ErrGroupNameExists, CodeGroupExists},
		{storage.ErrTagNameExists, CodeTagExists},
		{errors.New("boom"), CodeInternalError},
	}
	for _, tc := range cases {
		if got := storageErrorCode(tc.err); got != tc.code {
			t.Fatalf("storageErrorCode(%v) = %d, want %d", tc.err, got, tc.code)
		}
		// 包装后的 sentinel error 也必须映射到同一错误码。
		wrapped := errors.Join(tc.err, errors.New("context"))
		if got := storageErrorCode(wrapped); got != tc.code {
			t.Fatalf("storageErrorCode(wrapped %v) = %d, want %d", tc.err, got, tc.code)
		}
	}
}

func TestHostProtocolProfilesMarkUsedSortAndValidationRPC(t *testing.T) {
	ts, _ := startHostTestServer(t)
	client := connectHostClient(t, ts)

	var first, second storage.Host
	err := client.Call(MethodHostCreate, HostCreateParams{
		Name: "First", Hostname: "first.example.com",
		RDPPort: 13389, RDPUsername: "admin", RDPDomain: "LAB",
		VNCRemoteHost: "10.0.0.5", VNCRemotePort: 5901, Favorite: true,
	}, &first)
	if err != nil {
		t.Fatalf("host.create first: %v", err)
	}
	if first.RDPPort != 13389 || first.RDPUsername != "admin" || first.RDPDomain != "LAB" ||
		first.VNCRemoteHost != "10.0.0.5" || first.VNCRemotePort != 5901 || !first.Favorite {
		t.Fatalf("created first profile = %+v", first)
	}
	if err := client.Call(MethodHostCreate, HostCreateParams{Name: "Second", Hostname: "second.example.com"}, &second); err != nil {
		t.Fatalf("host.create second: %v", err)
	}
	if second.RDPPort != storage.DefaultRDPPort || second.VNCRemoteHost != storage.DefaultVNCRemoteHost ||
		second.VNCRemotePort != storage.DefaultVNCRemotePort || second.Favorite {
		t.Fatalf("created second defaults = %+v", second)
	}

	var used storage.Host
	if err := client.Call(MethodHostMarkUsed, HostMarkUsedParams{ID: second.ID}, &used); err != nil {
		t.Fatalf("host.markUsed: %v", err)
	}
	if used.ID != second.ID || used.LastUsedAt == "" {
		t.Fatalf("markUsed result = %+v", used)
	}
	requireRPCError(t, client.Call(MethodHostMarkUsed, HostMarkUsedParams{ID: 9999}, nil), CodeHostNotFound)
	requireRPCError(t, client.Call(MethodHostMarkUsed, HostMarkUsedParams{ID: 0}, nil), CodeInvalidParams)

	var list HostListResult
	if err := client.Call(MethodHostList, HostListParams{SortBy: "favorite", SortDir: "desc"}, &list); err != nil {
		t.Fatalf("host.list favorite: %v", err)
	}
	if len(list.Hosts) != 2 || list.Hosts[0].ID != first.ID {
		t.Fatalf("favorite sort = %+v", list.Hosts)
	}
	if err := client.Call(MethodHostList, HostListParams{SortBy: "lastUsedAt", SortDir: "desc"}, &list); err != nil {
		t.Fatalf("host.list lastUsedAt: %v", err)
	}
	if len(list.Hosts) != 2 || list.Hosts[0].ID != second.ID {
		t.Fatalf("lastUsedAt sort = %+v", list.Hosts)
	}

	requireRPCError(t, client.Call(MethodHostCreate, HostCreateParams{Name: "bad", Hostname: "x.example.com", RDPPort: 70000}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodHostCreate, HostCreateParams{Name: "bad", Hostname: "x.example.com", RDPDomain: "bad domain"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodHostCreate, HostCreateParams{Name: "bad", Hostname: "x.example.com", VNCRemoteHost: "-oProxyCommand=x"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodHostCreate, HostCreateParams{Name: "bad", Hostname: "x.example.com", VNCRemotePort: 0x10000}, nil), CodeInvalidParams)
}
