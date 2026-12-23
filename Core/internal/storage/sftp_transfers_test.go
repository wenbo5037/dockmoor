package storage

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestSFTPTransfersCRUDAndOrdering(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts.db")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	rec1 := SFTPTransferRecord{
		ID: "transfer-1", SessionID: "sftp-1", Direction: "upload", Name: "a.txt",
		RemotePath: "/tmp/a.txt", LocalPath: "/tmp/local/a.txt", State: "running",
		BytesTransferred: 3, TotalBytes: 10, CreatedAt: 1000, Overwrite: true,
		Resume: true, Target: "host.example",
	}
	rec2 := SFTPTransferRecord{
		ID: "transfer-2", SessionID: "sftp-1", Direction: "download", Name: "b.txt",
		RemotePath: "/tmp/b.txt", LocalPath: "/tmp/local/b.txt", State: "queued",
		CreatedAt: 1001,
	}
	if err := store.SaveSFTPTransfer(rec1); err != nil {
		t.Fatalf("Save rec1: %v", err)
	}
	if err := store.SaveSFTPTransfer(rec2); err != nil {
		t.Fatalf("Save rec2: %v", err)
	}
	// 更新 rec1 不应改变顺序，且字段完整持久化。
	rec1.State = "completed"
	rec1.BytesTransferred = 10
	rec1.FinishedAt = 2000
	rec1.Error = "done"
	if err := store.SaveSFTPTransfer(rec1); err != nil {
		t.Fatalf("Update rec1: %v", err)
	}
	list, err := store.ListSFTPTransfers()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 || list[0].ID != "transfer-1" || list[1].ID != "transfer-2" {
		t.Fatalf("List order = %+v", list)
	}
	if list[0].State != "completed" || list[0].BytesTransferred != 10 || list[0].FinishedAt != 2000 || !list[0].Overwrite || list[0].Error != "done" || !list[0].Resume || list[0].Target != "host.example" || list[0].Interrupted {
		t.Fatalf("updated rec1 = %+v", list[0])
	}
	if list[1].State != "queued" || list[1].Overwrite {
		t.Fatalf("rec2 = %+v", list[1])
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	list, err = reopened.ListSFTPTransfers()
	if err != nil || len(list) != 2 || list[0].BytesTransferred != 10 {
		t.Fatalf("List after reopen = (%+v, %v)", list, err)
	}
	if err := reopened.DeleteSFTPTransfer("transfer-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	// 删除不存在的记录视为成功。
	if err := reopened.DeleteSFTPTransfer("transfer-404"); err != nil {
		t.Fatalf("Delete missing: %v", err)
	}
	list, err = reopened.ListSFTPTransfers()
	if err != nil || len(list) != 1 || list[0].ID != "transfer-2" {
		t.Fatalf("List after delete = (%+v, %v)", list, err)
	}
}

func TestSFTPTransferRecordValidation(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "hosts.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()
	valid := SFTPTransferRecord{
		ID: "transfer-1", SessionID: "sftp-1", Direction: "upload", Name: "a",
		RemotePath: "/a", LocalPath: "/a", State: "queued", CreatedAt: 1,
	}
	cases := []func(*SFTPTransferRecord){
		func(r *SFTPTransferRecord) { r.ID = " " },
		func(r *SFTPTransferRecord) { r.SessionID = "" },
		func(r *SFTPTransferRecord) { r.Direction = "move" },
		func(r *SFTPTransferRecord) { r.State = "paused" },
		func(r *SFTPTransferRecord) { r.RemotePath = "" },
		func(r *SFTPTransferRecord) { r.LocalPath = "" },
		func(r *SFTPTransferRecord) { r.BytesTransferred = -1 },
		func(r *SFTPTransferRecord) { r.CreatedAt = -1 },
		func(r *SFTPTransferRecord) { r.Target = strings.Repeat("x", 1025) },
	}
	for i, mutate := range cases {
		rec := valid
		mutate(&rec)
		if err := store.SaveSFTPTransfer(rec); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("case %d error = %v, want ErrInvalidInput", i, err)
		}
	}
	if err := store.DeleteSFTPTransfer(""); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Delete empty id error = %v", err)
	}
}

func TestMigrationFromV1PreservesHostsAndAddsTransfers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts.db")
	db, err := sql.Open("sqlite", sqliteDSN(path))
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, stmt := range migrations[0].statements {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("apply v1 statement: %v", err)
		}
	}
	if _, err := db.Exec(`INSERT INTO schema_migrations(version, name, applied_at) VALUES(1, ?, ?)`, migrations[0].name, nowUTC()); err != nil {
		t.Fatalf("record v1: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO hosts(name, hostname, port, username, notes, created_at, updated_at) VALUES('legacy','legacy.example',22,'u','','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert legacy host: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close raw: %v", err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open migrated: %v", err)
	}
	defer store.Close()
	version, err := store.SchemaVersion()
	if err != nil || version != CurrentSchemaVersion {
		t.Fatalf("SchemaVersion = (%d, %v), want %d", version, err, CurrentSchemaVersion)
	}
	hosts, err := store.ListHosts(HostQuery{})
	if err != nil || len(hosts) != 1 || hosts[0].Hostname != "legacy.example" {
		t.Fatalf("legacy hosts after migration = (%+v, %v)", hosts, err)
	}
	rec := SFTPTransferRecord{
		ID: "transfer-1", SessionID: "sftp-1", Direction: "upload", Name: "a",
		RemotePath: "/a", LocalPath: "/tmp/a", State: "queued", CreatedAt: 1,
	}
	if err := store.SaveSFTPTransfer(rec); err != nil {
		t.Fatalf("SaveSFTPTransfer after migration: %v", err)
	}
}

func TestMigrationFromV2PreservesTransfersAndAddsRetryMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts.db")
	db, err := sql.Open("sqlite", sqliteDSN(path))
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, mig := range migrations[:2] {
		for _, stmt := range mig.statements {
			if _, err := db.Exec(stmt); err != nil {
				t.Fatalf("apply v%d statement: %v", mig.version, err)
			}
		}
		if _, err := db.Exec(`INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`, mig.version, mig.name, nowUTC()); err != nil {
			t.Fatalf("record v%d: %v", mig.version, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO sftp_transfers(
		id, session_id, direction, name, remote_path, local_path, state,
		bytes_transferred, total_bytes, error, created_at, finished_at, overwrite
	) VALUES('transfer-1','sftp-1','upload','a','/r/a','/l/a','running',5,10,'',100,0,1)`); err != nil {
		t.Fatalf("insert legacy transfer: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close raw: %v", err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open migrated: %v", err)
	}
	defer store.Close()
	version, err := store.SchemaVersion()
	if err != nil || version != CurrentSchemaVersion {
		t.Fatalf("SchemaVersion = (%d, %v), want %d", version, err, CurrentSchemaVersion)
	}
	list, err := store.ListSFTPTransfers()
	if err != nil || len(list) != 1 {
		t.Fatalf("List after v2 migration = (%+v, %v)", list, err)
	}
	rec := list[0]
	if rec.ID != "transfer-1" || rec.State != "running" || !rec.Overwrite || rec.BytesTransferred != 5 {
		t.Fatalf("legacy record changed = %+v", rec)
	}
	if rec.Resume || rec.Interrupted || rec.Target != "" {
		t.Fatalf("legacy retry metadata defaults = %+v", rec)
	}
	rec.Resume = true
	rec.Interrupted = true
	rec.Target = "legacy.example"
	rec.State = "failed"
	if err := store.SaveSFTPTransfer(rec); err != nil {
		t.Fatalf("Save updated record: %v", err)
	}
	list, err = store.ListSFTPTransfers()
	if err != nil || len(list) != 1 || !list[0].Resume || !list[0].Interrupted || list[0].Target != "legacy.example" {
		t.Fatalf("retry metadata not persisted: %+v, err=%v", list, err)
	}
}
