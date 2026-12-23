package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	store, err := Open(filepath.Join(dir, "hosts.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return store
}

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return info.Mode().Perm()
}

func tableColumns(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	rows, err := db.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		t.Fatalf("table_info(%s): %v", table, err)
	}
	defer rows.Close()
	columns := make([]string, 0)
	for rows.Next() {
		var (
			cid       int
			name      string
			columnTyp string
			notNull   int
			defaultV  sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &columnTyp, &notNull, &defaultV, &pk); err != nil {
			t.Fatalf("scan table_info(%s): %v", table, err)
		}
		columns = append(columns, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate table_info(%s): %v", table, err)
	}
	return columns
}

func TestOpenCreatesPrivateDatabaseAndSchema(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	path := filepath.Join(dir, "hosts.db")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	if got := modeOf(t, dir); got != 0o700 {
		t.Fatalf("data dir mode = %o, want 0700", got)
	}
	if got := modeOf(t, path); got != 0o600 {
		t.Fatalf("database file mode = %o, want 0600", got)
	}
	if store.Path() != path {
		t.Fatalf("Path() = %q, want %q", store.Path(), path)
	}
	version, err := store.SchemaVersion()
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if version != CurrentSchemaVersion {
		t.Fatalf("SchemaVersion = %d, want %d", version, CurrentSchemaVersion)
	}

	// 表结构：不包含任何密码 / 密钥类字段。
	forbidden := []string{"password", "passwd", "secret", "passphrase", "token", "privatekey", "private_key"}
	tables := map[string][]string{
		"hosts": {
			"id", "name", "hostname", "port", "username",
			"rdp_port", "rdp_username", "rdp_domain",
			"vnc_remote_host", "vnc_remote_port", "favorite", "last_used_at",
			"group_id", "notes", "created_at", "updated_at",
		},
		"host_groups": {"id", "name", "created_at", "updated_at"},
		"tags":        {"id", "name", "created_at"},
		"host_tags":   {"host_id", "tag_id"},
		"sftp_transfers": {
			"seq", "id", "session_id", "direction", "name", "remote_path", "local_path", "state",
			"bytes_transferred", "total_bytes", "error", "created_at", "finished_at", "overwrite",
			"resume", "interrupted", "target",
		},
	}
	for table, required := range tables {
		columns := tableColumns(t, store.db, table)
		columnSet := make(map[string]bool, len(columns))
		for _, column := range columns {
			lower := strings.ToLower(column)
			columnSet[column] = true
			for _, banned := range forbidden {
				if strings.Contains(lower, banned) {
					t.Fatalf("table %s has forbidden credential column %q", table, column)
				}
			}
		}
		for _, want := range required {
			if !columnSet[want] {
				t.Fatalf("table %s missing column %q (got %v)", table, want, columns)
			}
		}
	}

	var appliedName string
	var appliedCount int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&appliedCount); err != nil {
		t.Fatalf("read schema_migrations: %v", err)
	}
	if appliedCount != len(migrations) {
		t.Fatalf("schema_migrations count = %d, want %d", appliedCount, len(migrations))
	}
	if err := store.db.QueryRow(`SELECT name FROM schema_migrations ORDER BY version DESC LIMIT 1`).Scan(&appliedName); err != nil {
		t.Fatalf("read latest migration: %v", err)
	}
	if appliedName != migrations[len(migrations)-1].name {
		t.Fatalf("migration name = %q, want %q", appliedName, migrations[len(migrations)-1].name)
	}

	// 迁移完成后只有 hosts.db 一个文件，不残留 journal / wal / shm。
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "hosts.db" {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("data dir entries = %v, want [hosts.db]", names)
	}
}

func TestOpenTightensPermissionsAndIsIdempotent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "loose")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	_ = os.Chmod(dir, 0o755)
	path := filepath.Join(dir, "hosts.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	_ = os.Chmod(path, 0o644)

	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := modeOf(t, dir); got != 0o700 {
		t.Fatalf("data dir mode = %o, want 0700", got)
	}
	if got := modeOf(t, path); got != 0o600 {
		t.Fatalf("database file mode = %o, want 0600", got)
	}
	host, err := store.CreateHost(HostInput{Name: "persist", Hostname: "example.com"})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	version, err := reopened.SchemaVersion()
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if version != CurrentSchemaVersion {
		t.Fatalf("SchemaVersion = %d, want %d", version, CurrentSchemaVersion)
	}
	var migrationCount int
	if err := reopened.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&migrationCount); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if migrationCount != len(migrations) {
		t.Fatalf("migrations re-applied: count = %d, want %d", migrationCount, len(migrations))
	}
	got, err := reopened.GetHost(host.ID)
	if err != nil {
		t.Fatalf("GetHost after reopen: %v", err)
	}
	if got.Name != "persist" || got.Hostname != "example.com" {
		t.Fatalf("unexpected host after reopen: %+v", got)
	}
}

func TestOpenRejectsInvalidPathAndFutureSchema(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Fatal("Open(\"\") returned nil error")
	}
	if _, err := Open("relative/hosts.db"); err == nil {
		t.Fatal("Open(relative path) returned nil error")
	}

	path := filepath.Join(t.TempDir(), "hosts.db")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`, 99, "future", nowUTC()); err != nil {
		t.Fatalf("insert future migration: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("raw close: %v", err)
	}

	futureStore, err := Open(path)
	if err == nil {
		_ = futureStore.Close()
		t.Fatal("Open(database with newer schema) returned nil error")
	}
	if !strings.Contains(err.Error(), "newer than supported") {
		t.Fatalf("Open error = %v, want newer schema message", err)
	}
}

func TestGroupCRUDAndHostAssignment(t *testing.T) {
	store := openTestStore(t)

	group, err := store.CreateGroup("  工作  ")
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if group.Name != "工作" || group.HostCount != 0 || group.CreatedAt == "" || group.UpdatedAt == "" {
		t.Fatalf("unexpected group: %+v", group)
	}
	if _, err := store.CreateGroup("工作"); !errors.Is(err, ErrGroupNameExists) {
		t.Fatalf("duplicate group error = %v, want ErrGroupNameExists", err)
	}
	prod, err := store.CreateGroup("Prod")
	if err != nil {
		t.Fatalf("CreateGroup(Prod): %v", err)
	}
	if _, err := store.CreateGroup("  prod "); !errors.Is(err, ErrGroupNameExists) {
		t.Fatalf("case-insensitive duplicate error = %v, want ErrGroupNameExists", err)
	}
	if _, err := store.CreateGroup("  "); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty group name error = %v, want ErrInvalidInput", err)
	}

	updated, err := store.UpdateGroup(prod.ID, "Production")
	if err != nil {
		t.Fatalf("UpdateGroup: %v", err)
	}
	if updated.Name != "Production" || updated.ID != prod.ID || updated.CreatedAt != prod.CreatedAt {
		t.Fatalf("unexpected updated group: %+v", updated)
	}
	if _, err := store.UpdateGroup(prod.ID, "工作"); !errors.Is(err, ErrGroupNameExists) {
		t.Fatalf("rename to existing group error = %v, want ErrGroupNameExists", err)
	}
	if _, err := store.UpdateGroup(9999, "Nope"); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("update missing group error = %v, want ErrGroupNotFound", err)
	}

	host, err := store.CreateHost(HostInput{Name: "App", Hostname: "app.example.com", GroupID: &group.ID})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	if host.GroupID == nil || *host.GroupID != group.ID {
		t.Fatalf("host.GroupID = %v, want %d", host.GroupID, group.ID)
	}
	groups, err := store.ListGroups()
	if err != nil {
		t.Fatalf("ListGroups: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("ListGroups len = %d, want 2", len(groups))
	}
	byName := map[string]Group{}
	for _, g := range groups {
		byName[g.Name] = g
	}
	if byName["工作"].HostCount != 1 {
		t.Fatalf("group 工作 HostCount = %d, want 1", byName["工作"].HostCount)
	}
	if byName["Production"].HostCount != 0 {
		t.Fatalf("group Production HostCount = %d, want 0", byName["Production"].HostCount)
	}
	if groups[0].Name != "Production" && groups[1].Name != "Production" {
		t.Fatalf("groups not sorted by name: %+v", groups)
	}

	if err := store.DeleteGroup(group.ID); err != nil {
		t.Fatalf("DeleteGroup: %v", err)
	}
	reloaded, err := store.GetHost(host.ID)
	if err != nil {
		t.Fatalf("GetHost after group delete: %v", err)
	}
	if reloaded.GroupID != nil {
		t.Fatalf("host.GroupID after group delete = %v, want nil", *reloaded.GroupID)
	}
	if err := store.DeleteGroup(group.ID); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("delete missing group error = %v, want ErrGroupNotFound", err)
	}

	if _, err := store.CreateHost(HostInput{Name: "BadGroup", Hostname: "x.example.com", GroupID: &group.ID}); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("create host with missing group error = %v, want ErrGroupNotFound", err)
	}
}

func TestTagCRUDAndHostAssociations(t *testing.T) {
	store := openTestStore(t)

	tag, err := store.CreateTag("  prod ")
	if err != nil {
		t.Fatalf("CreateTag: %v", err)
	}
	if tag.Name != "prod" || tag.HostCount != 0 || tag.CreatedAt == "" {
		t.Fatalf("unexpected tag: %+v", tag)
	}
	if _, err := store.CreateTag("PROD"); !errors.Is(err, ErrTagNameExists) {
		t.Fatalf("duplicate tag error = %v, want ErrTagNameExists", err)
	}
	if _, err := store.CreateTag(""); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty tag error = %v, want ErrInvalidInput", err)
	}

	if _, err := store.CreateHost(HostInput{
		Name:     "Web",
		Hostname: "web.example.com",
		Tags:     []string{"prod", "edge", "  "},
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("whitespace-only tag error = %v, want ErrInvalidInput", err)
	}
	host2, err := store.CreateHost(HostInput{
		Name:     "Web",
		Hostname: "web.example.com",
		Tags:     []string{"prod", "EDGE", "prod"},
	})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	if len(host2.Tags) != 2 || host2.Tags[0] != "EDGE" || host2.Tags[1] != "prod" {
		t.Fatalf("host tags = %v, want sorted deduped [EDGE prod]", host2.Tags)
	}

	tags, err := store.ListTags()
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	if len(tags) != 2 {
		t.Fatalf("ListTags len = %d, want 2", len(tags))
	}
	counts := map[string]int{}
	for _, item := range tags {
		counts[item.Name] = item.HostCount
	}
	if counts["prod"] != 1 || counts["EDGE"] != 1 {
		t.Fatalf("tag host counts = %v, want prod=1 EDGE=1", counts)
	}

	renamed, err := store.UpdateTag(tag.ID, "production")
	if err != nil {
		t.Fatalf("UpdateTag: %v", err)
	}
	if renamed.Name != "production" || renamed.ID != tag.ID || renamed.HostCount != 1 || renamed.CreatedAt != tag.CreatedAt {
		t.Fatalf("unexpected renamed tag: %+v", renamed)
	}
	if _, err := store.UpdateTag(tag.ID, "edge"); !errors.Is(err, ErrTagNameExists) {
		t.Fatalf("rename to existing tag error = %v, want ErrTagNameExists", err)
	}
	if _, err := store.UpdateTag(9999, "x"); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("update missing tag error = %v, want ErrTagNotFound", err)
	}

	reloadedHost, err := store.GetHost(host2.ID)
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}
	if len(reloadedHost.Tags) != 2 || reloadedHost.Tags[0] != "EDGE" || reloadedHost.Tags[1] != "production" {
		t.Fatalf("host tags after rename = %v, want [EDGE production]", reloadedHost.Tags)
	}

	edgeTag := tags[0]
	for _, item := range tags {
		if item.Name == "EDGE" {
			edgeTag = item
		}
	}
	if err := store.DeleteTag(edgeTag.ID); err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}
	reloadedHost, err = store.GetHost(host2.ID)
	if err != nil {
		t.Fatalf("GetHost after tag delete: %v", err)
	}
	if len(reloadedHost.Tags) != 1 || reloadedHost.Tags[0] != "production" {
		t.Fatalf("host tags after delete = %v, want [production]", reloadedHost.Tags)
	}
	if err := store.DeleteTag(edgeTag.ID); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("delete missing tag error = %v, want ErrTagNotFound", err)
	}
}

func TestHostCRUDAndValidation(t *testing.T) {
	store := openTestStore(t)

	group, err := store.CreateGroup("Lab")
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	host, err := store.CreateHost(HostInput{
		Name:     "  Lab Box  ",
		Hostname: " lab.example.com ",
		Port:     2222,
		Username: " alice ",
		GroupID:  &group.ID,
		Tags:     []string{"web", "Prod", "web"},
		Notes:    "line1\nline2",
	})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	if host.ID <= 0 || host.Name != "Lab Box" || host.Hostname != "lab.example.com" ||
		host.Port != 2222 || host.Username != "alice" || host.Notes != "line1\nline2" {
		t.Fatalf("unexpected host: %+v", host)
	}
	if host.GroupID == nil || *host.GroupID != group.ID {
		t.Fatalf("host.GroupID = %v, want %d", host.GroupID, group.ID)
	}
	if host.CreatedAt == "" || host.UpdatedAt == "" || host.CreatedAt != host.UpdatedAt {
		t.Fatalf("unexpected timestamps: created=%q updated=%q", host.CreatedAt, host.UpdatedAt)
	}
	if _, err := time.Parse(time.RFC3339Nano, host.CreatedAt); err != nil {
		t.Fatalf("createdAt is not RFC3339Nano: %q (%v)", host.CreatedAt, err)
	}
	if len(host.Tags) != 2 || host.Tags[0] != "Prod" || host.Tags[1] != "web" {
		t.Fatalf("host.Tags = %v, want [Prod web]", host.Tags)
	}

	defaultHost, err := store.CreateHost(HostInput{Name: "Default Port", Hostname: "default.example.com"})
	if err != nil {
		t.Fatalf("CreateHost(default): %v", err)
	}
	if defaultHost.Port != DefaultSSHPort || defaultHost.Username != "" || defaultHost.GroupID != nil {
		t.Fatalf("unexpected default host: %+v", defaultHost)
	}
	if defaultHost.Tags == nil || len(defaultHost.Tags) != 0 {
		t.Fatalf("default host tags = %#v, want empty non-nil slice", defaultHost.Tags)
	}

	got, err := store.GetHost(host.ID)
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}
	if got.Name != host.Name || got.Port != host.Port || len(got.Tags) != 2 || got.Notes != host.Notes {
		t.Fatalf("GetHost mismatch: %+v", got)
	}

	time.Sleep(2 * time.Millisecond)
	updated, err := store.UpdateHost(host.ID, HostInput{
		Name:     "Lab Box 2",
		Hostname: "lab2.example.com",
		Port:     2200,
		Username: "bob",
		GroupID:  nil,
		Tags:     []string{"db"},
		Notes:    "updated",
	})
	if err != nil {
		t.Fatalf("UpdateHost: %v", err)
	}
	if updated.ID != host.ID || updated.Name != "Lab Box 2" || updated.GroupID != nil ||
		updated.CreatedAt != host.CreatedAt || updated.UpdatedAt == "" || updated.UpdatedAt < host.UpdatedAt {
		t.Fatalf("unexpected updated host: %+v", updated)
	}
	if len(updated.Tags) != 1 || updated.Tags[0] != "db" {
		t.Fatalf("updated tags = %v, want [db]", updated.Tags)
	}

	// 旧标签保留在标签库中（仅解除关联），新标签自动创建。
	tags, err := store.ListTags()
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	tagNames := make([]string, 0, len(tags))
	for _, tag := range tags {
		tagNames = append(tagNames, tag.Name)
	}
	for _, want := range []string{"Prod", "web", "db"} {
		found := false
		for _, name := range tagNames {
			if name == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("tags = %v, missing %q", tagNames, want)
		}
	}

	if err := store.DeleteHost(host.ID); err != nil {
		t.Fatalf("DeleteHost: %v", err)
	}
	if _, err := store.GetHost(host.ID); !errors.Is(err, ErrHostNotFound) {
		t.Fatalf("GetHost after delete error = %v, want ErrHostNotFound", err)
	}
	if err := store.DeleteHost(host.ID); !errors.Is(err, ErrHostNotFound) {
		t.Fatalf("DeleteHost missing error = %v, want ErrHostNotFound", err)
	}
	if _, err := store.UpdateHost(9999, HostInput{Name: "x", Hostname: "x.example.com"}); !errors.Is(err, ErrHostNotFound) {
		t.Fatalf("UpdateHost missing error = %v, want ErrHostNotFound", err)
	}
	if _, err := store.GetHost(9999); !errors.Is(err, ErrHostNotFound) {
		t.Fatalf("GetHost missing error = %v, want ErrHostNotFound", err)
	}

	invalidInputs := []HostInput{
		{Name: "", Hostname: "x.example.com"},
		{Name: "x", Hostname: ""},
		{Name: "x", Hostname: "bad host"},
		{Name: "x", Hostname: "x.example.com", Port: -1},
		{Name: "x", Hostname: "x.example.com", Port: 65536},
		{Name: "x", Hostname: "x.example.com", Username: "bad user"},
		{Name: "x", Hostname: "x.example.com", Tags: []string{"bad\nname"}},
		{Name: "x", Hostname: "x.example.com", Notes: "bad\x00note"},
		{Name: strings.Repeat("a", 129), Hostname: "x.example.com"},
		{Name: "x", Hostname: "x.example.com", GroupID: ptrInt64(0)},
		{Name: "x", Hostname: "x.example.com", GroupID: ptrInt64(12345)},
	}
	for i, input := range invalidInputs {
		if _, err := store.CreateHost(input); !errors.Is(err, ErrInvalidInput) && !errors.Is(err, ErrGroupNotFound) {
			t.Fatalf("invalid input #%d error = %v, want ErrInvalidInput/ErrGroupNotFound", i, err)
		}
	}
	if _, err := store.GetHost(0); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("GetHost(0) error = %v, want ErrInvalidInput", err)
	}
}

func TestHostSearchFilterSort(t *testing.T) {
	store := openTestStore(t)

	groupA, err := store.CreateGroup("A")
	if err != nil {
		t.Fatalf("CreateGroup A: %v", err)
	}
	groupB, err := store.CreateGroup("B")
	if err != nil {
		t.Fatalf("CreateGroup B: %v", err)
	}
	alpha, err := store.CreateHost(HostInput{
		Name:     "Alpha Web",
		Hostname: "web1.example.com",
		Username: "alice",
		GroupID:  &groupA.ID,
		Tags:     []string{"Prod", "edge"},
		Notes:    "边缘 100% 节点",
	})
	if err != nil {
		t.Fatalf("create alpha: %v", err)
	}
	beta, err := store.CreateHost(HostInput{
		Name:     "Beta DB",
		Hostname: "db.example.com",
		Username: "bob",
		GroupID:  &groupB.ID,
		Tags:     []string{"prod"},
		Notes:    "database primary",
	})
	if err != nil {
		t.Fatalf("create beta: %v", err)
	}
	gamma, err := store.CreateHost(HostInput{
		Name:     "Gamma Box",
		Hostname: "10.0.0.5",
		Username: "",
		Notes:    "",
	})
	if err != nil {
		t.Fatalf("create gamma: %v", err)
	}
	_, err = store.CreateHost(HostInput{
		Name:     "under_score",
		Hostname: "u_host",
	})
	if err != nil {
		t.Fatalf("create underscore: %v", err)
	}

	names := func(query HostQuery) []string {
		t.Helper()
		hosts, err := store.ListHosts(query)
		if err != nil {
			t.Fatalf("ListHosts(%+v): %v", query, err)
		}
		result := make([]string, 0, len(hosts))
		for _, host := range hosts {
			result = append(result, host.Name)
		}
		return result
	}

	if got := names(HostQuery{}); strings.Join(got, ",") != "Alpha Web,Beta DB,Gamma Box,under_score" {
		t.Fatalf("default list = %v", got)
	}
	if got := names(HostQuery{SortDir: "desc"}); strings.Join(got, ",") != "under_score,Gamma Box,Beta DB,Alpha Web" {
		t.Fatalf("desc list = %v", got)
	}

	searchCases := []struct {
		search string
		want   string
	}{
		{"web", "Alpha Web"},
		{"example.com", "Alpha Web,Beta DB"},
		{"alice", "Alpha Web"},
		{"边缘", "Alpha Web"},
		{"EDGE", "Alpha Web"},
		{"prod", "Alpha Web,Beta DB"},
		{"%", "Alpha Web"},
		{"_", "under_score"},
		{"no-such", ""},
	}
	for _, tc := range searchCases {
		got := names(HostQuery{Search: tc.search})
		if strings.Join(got, ",") != tc.want {
			t.Fatalf("search %q = %v, want %q", tc.search, got, tc.want)
		}
	}

	if got := names(HostQuery{GroupID: &groupA.ID}); strings.Join(got, ",") != "Alpha Web" {
		t.Fatalf("group A filter = %v", got)
	}
	if got := names(HostQuery{GroupID: &groupB.ID}); strings.Join(got, ",") != "Beta DB" {
		t.Fatalf("group B filter = %v", got)
	}
	missingGroup := int64(999)
	if got := names(HostQuery{GroupID: &missingGroup}); len(got) != 0 {
		t.Fatalf("missing group filter = %v, want empty", got)
	}

	if got := names(HostQuery{SortBy: "hostname"}); strings.Join(got, ",") != "Gamma Box,Beta DB,under_score,Alpha Web" {
		t.Fatalf("sort hostname = %v", got)
	}
	if got := names(HostQuery{SortBy: "username", SortDir: "desc"}); strings.Join(got, ",") != "Beta DB,Alpha Web,under_score,Gamma Box" {
		t.Fatalf("sort username desc = %v", got)
	}

	time.Sleep(2 * time.Millisecond)
	gammaInput := HostInput{Name: gamma.Name, Hostname: gamma.Hostname}
	if _, err := store.UpdateHost(gamma.ID, gammaInput); err != nil {
		t.Fatalf("update gamma: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	alphaInput := HostInput{
		Name:     alpha.Name,
		Hostname: alpha.Hostname,
		Username: alpha.Username,
		GroupID:  &groupA.ID,
		Tags:     alpha.Tags,
		Notes:    alpha.Notes,
	}
	if _, err := store.UpdateHost(alpha.ID, alphaInput); err != nil {
		t.Fatalf("update alpha: %v", err)
	}
	if got := names(HostQuery{SortBy: "updatedAt", SortDir: "desc"}); len(got) == 0 || got[0] != "Alpha Web" || got[1] != "Gamma Box" {
		t.Fatalf("sort updatedAt desc = %v, want Alpha Web,Gamma Box first", got)
	}
	if got := names(HostQuery{SortBy: "createdAt", SortDir: "asc"}); len(got) != 4 || got[0] != "Alpha Web" || got[3] != "under_score" {
		t.Fatalf("sort createdAt asc = %v", got)
	}

	// 搜索结果仍携带完整标签。
	hosts, err := store.ListHosts(HostQuery{Search: "alpha"})
	if err != nil {
		t.Fatalf("ListHosts search: %v", err)
	}
	if len(hosts) != 1 || len(hosts[0].Tags) != 2 || hosts[0].Tags[0] != "edge" || hosts[0].Tags[1] != "Prod" {
		t.Fatalf("search result tags = %+v", hosts)
	}

	if _, err := store.ListHosts(HostQuery{SortBy: "drop table hosts"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid sortBy error = %v, want ErrInvalidInput", err)
	}
	if _, err := store.ListHosts(HostQuery{SortDir: "sideways"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid sortDir error = %v, want ErrInvalidInput", err)
	}
	zero := int64(0)
	if _, err := store.ListHosts(HostQuery{GroupID: &zero}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid groupId error = %v, want ErrInvalidInput", err)
	}
	_ = beta
}

func TestConcurrentHostWrites(t *testing.T) {
	store := openTestStore(t)

	const workers = 20
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := store.CreateHost(HostInput{
				Name:     fmt.Sprintf("host-%02d", index),
				Hostname: fmt.Sprintf("host-%02d.example.com", index),
				Tags:     []string{"batch", fmt.Sprintf("tier-%d", index%3)},
			})
			if err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent CreateHost: %v", err)
	}
	hosts, err := store.ListHosts(HostQuery{})
	if err != nil {
		t.Fatalf("ListHosts: %v", err)
	}
	if len(hosts) != workers {
		t.Fatalf("host count = %d, want %d", len(hosts), workers)
	}
	for _, host := range hosts {
		if len(host.Tags) == 0 {
			t.Fatalf("host %q has no tags", host.Name)
		}
	}
}

func ptrInt64(v int64) *int64 {
	return &v
}

func TestHostProtocolProfilesDefaultsValidationAndUpdate(t *testing.T) {
	store := openTestStore(t)

	host, err := store.CreateHost(HostInput{Name: "默认主机", Hostname: "default.example.com"})
	if err != nil {
		t.Fatalf("CreateHost defaults: %v", err)
	}
	if host.RDPPort != DefaultRDPPort || host.RDPUsername != "" || host.RDPDomain != "" ||
		host.VNCRemoteHost != DefaultVNCRemoteHost || host.VNCRemotePort != DefaultVNCRemotePort ||
		host.Favorite || host.LastUsedAt != "" {
		t.Fatalf("unexpected default protocol profile: %+v", host)
	}

	host, err = store.CreateHost(HostInput{
		Name:          "多协议主机",
		Hostname:      "multi.example.com",
		Port:          2222,
		Username:      "deploy",
		RDPPort:       13389,
		RDPUsername:   "administrator",
		RDPDomain:     "CORP",
		VNCRemoteHost: "10.0.0.5",
		VNCRemotePort: 5901,
		Favorite:      true,
	})
	if err != nil {
		t.Fatalf("CreateHost custom: %v", err)
	}
	if host.RDPPort != 13389 || host.RDPUsername != "administrator" || host.RDPDomain != "CORP" ||
		host.VNCRemoteHost != "10.0.0.5" || host.VNCRemotePort != 5901 || !host.Favorite {
		t.Fatalf("unexpected custom protocol profile: %+v", host)
	}
	got, err := store.GetHost(host.ID)
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}
	if got.RDPPort != 13389 || got.RDPDomain != "CORP" || !got.Favorite {
		t.Fatalf("GetHost profile mismatch: %+v", got)
	}

	// 更新时空值/零值回落默认；布尔与自定义字段整体替换。
	reset, err := store.UpdateHost(host.ID, HostInput{
		Name: "多协议主机", Hostname: "multi.example.com", Port: 2222, Username: "deploy",
		RDPPort: 0, RDPUsername: "", RDPDomain: "", VNCRemoteHost: "", VNCRemotePort: 0, Favorite: false,
	})
	if err != nil {
		t.Fatalf("UpdateHost reset: %v", err)
	}
	if reset.RDPPort != DefaultRDPPort || reset.RDPUsername != "" || reset.RDPDomain != "" ||
		reset.VNCRemoteHost != DefaultVNCRemoteHost || reset.VNCRemotePort != DefaultVNCRemotePort || reset.Favorite {
		t.Fatalf("reset profile = %+v", reset)
	}

	invalid := []HostInput{
		{Name: "bad", Hostname: "x.example.com", RDPPort: -1},
		{Name: "bad", Hostname: "x.example.com", RDPPort: 65536},
		{Name: "bad", Hostname: "x.example.com", RDPUsername: "bad user"},
		{Name: "bad", Hostname: "x.example.com", RDPDomain: "bad domain"},
		{Name: "bad", Hostname: "x.example.com", VNCRemoteHost: "bad host"},
		{Name: "bad", Hostname: "x.example.com", VNCRemoteHost: "-oProxyCommand=evil"},
		{Name: "bad", Hostname: "x.example.com", VNCRemotePort: -1},
		{Name: "bad", Hostname: "x.example.com", VNCRemotePort: 65536},
	}
	for _, in := range invalid {
		if _, err := store.CreateHost(in); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("CreateHost(%+v) error = %v, want ErrInvalidInput", in, err)
		}
	}
}

func TestMarkHostUsedFavoriteAndProtocolSort(t *testing.T) {
	store := openTestStore(t)
	alpha, err := store.CreateHost(HostInput{Name: "Alpha", Hostname: "alpha.example.com"})
	if err != nil {
		t.Fatalf("CreateHost alpha: %v", err)
	}
	beta, err := store.CreateHost(HostInput{Name: "Beta", Hostname: "beta.example.com"})
	if err != nil {
		t.Fatalf("CreateHost beta: %v", err)
	}
	if _, err := store.UpdateHost(beta.ID, HostInput{
		Name: "Beta", Hostname: "beta.example.com", RDPPort: 13389, VNCRemoteHost: "10.0.0.9", Favorite: true,
	}); err != nil {
		t.Fatalf("UpdateHost beta: %v", err)
	}
	if err := store.MarkHostUsed(alpha.ID); err != nil {
		t.Fatalf("MarkHostUsed: %v", err)
	}
	got, err := store.GetHost(alpha.ID)
	if err != nil {
		t.Fatalf("GetHost alpha: %v", err)
	}
	if got.LastUsedAt == "" {
		t.Fatal("lastUsedAt not set by MarkHostUsed")
	}
	if err := store.MarkHostUsed(9999); !errors.Is(err, ErrHostNotFound) {
		t.Fatalf("MarkHostUsed missing error = %v, want ErrHostNotFound", err)
	}
	if err := store.MarkHostUsed(0); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("MarkHostUsed zero error = %v, want ErrInvalidInput", err)
	}

	recent, err := store.ListHosts(HostQuery{SortBy: "lastUsedAt", SortDir: "desc"})
	if err != nil {
		t.Fatalf("ListHosts lastUsedAt: %v", err)
	}
	if len(recent) != 2 || recent[0].ID != alpha.ID {
		t.Fatalf("lastUsedAt desc = %+v", recent)
	}
	favorites, err := store.ListHosts(HostQuery{SortBy: "favorite", SortDir: "desc"})
	if err != nil {
		t.Fatalf("ListHosts favorite: %v", err)
	}
	if len(favorites) != 2 || favorites[0].ID != beta.ID {
		t.Fatalf("favorite desc = %+v", favorites)
	}
	// 列表扫描也包含完整协议字段。
	if favorites[0].RDPPort != 13389 || favorites[0].VNCRemoteHost != "10.0.0.9" || !favorites[0].Favorite {
		t.Fatalf("ListHosts protocol fields = %+v", favorites[0])
	}
}

func TestMigrationV3ToV4PreservesHostsAndRDPPort(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "legacy")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	path := filepath.Join(dir, "hosts.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open raw: %v", err)
	}
	if _, err := raw.Exec(`CREATE TABLE schema_migrations (
		version INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		applied_at TEXT NOT NULL
	)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, m := range migrations[:3] {
		for _, statement := range m.statements {
			if _, err := raw.Exec(statement); err != nil {
				t.Fatalf("legacy migration %d: %v", m.version, err)
			}
		}
		if _, err := raw.Exec(`INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`, m.version, m.name, nowUTC()); err != nil {
			t.Fatalf("record legacy migration %d: %v", m.version, err)
		}
	}
	now := nowUTC()
	if _, err := raw.Exec(`INSERT INTO hosts(id, name, hostname, port, username, notes, created_at, updated_at) VALUES(1, 'SSH22', 'a.example.com', 22, 'u', '', ?, ?)`, now, now); err != nil {
		t.Fatalf("insert legacy host 1: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO hosts(id, name, hostname, port, username, notes, created_at, updated_at) VALUES(2, 'Custom', 'b.example.com', 2222, 'u', '', ?, ?)`, now, now); err != nil {
		t.Fatalf("insert legacy host 2: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw: %v", err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open legacy db: %v", err)
	}
	defer store.Close()
	version, err := store.SchemaVersion()
	if err != nil || version != CurrentSchemaVersion {
		t.Fatalf("schema version = (%d, %v), want %d", version, err, CurrentSchemaVersion)
	}
	a, err := store.GetHost(1)
	if err != nil {
		t.Fatalf("GetHost 1: %v", err)
	}
	if a.RDPPort != DefaultRDPPort || a.VNCRemoteHost != DefaultVNCRemoteHost || a.VNCRemotePort != DefaultVNCRemotePort {
		t.Fatalf("host 1 migrated profile = %+v", a)
	}
	b, err := store.GetHost(2)
	if err != nil {
		t.Fatalf("GetHost 2: %v", err)
	}
	// 旧版 RDP 端口回退规则：SSH 非 22 时沿用 host.port。
	if b.RDPPort != 2222 {
		t.Fatalf("host 2 rdpPort = %d, want 2222 (legacy fallback preserved)", b.RDPPort)
	}
}
