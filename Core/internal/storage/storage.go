package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"dockmoor/core/internal/platform"

	_ "modernc.org/sqlite" // 纯 Go SQLite 驱动（跨平台，无 cgo）
)

// Store 是主机库句柄，可并发调用（底层 database/sql 单连接串行化）。
type Store struct {
	db   *sql.DB
	path string
}

type migration struct {
	version    int
	name       string
	statements []string
}

var migrations = []migration{
	{
		version: 1,
		name:    "initial_host_library",
		statements: []string{
			`CREATE TABLE host_groups (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				name TEXT NOT NULL COLLATE NOCASE UNIQUE,
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			)`,
			`CREATE TABLE hosts (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				name TEXT NOT NULL,
				hostname TEXT NOT NULL,
				port INTEGER NOT NULL DEFAULT 22 CHECK (port BETWEEN 1 AND 65535),
				username TEXT NOT NULL DEFAULT '',
				group_id INTEGER REFERENCES host_groups(id) ON DELETE SET NULL,
				notes TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			)`,
			`CREATE INDEX idx_hosts_name ON hosts(name COLLATE NOCASE)`,
			`CREATE INDEX idx_hosts_hostname ON hosts(hostname COLLATE NOCASE)`,
			`CREATE INDEX idx_hosts_group_id ON hosts(group_id)`,
			`CREATE TABLE tags (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				name TEXT NOT NULL COLLATE NOCASE UNIQUE,
				created_at TEXT NOT NULL
			)`,
			`CREATE TABLE host_tags (
				host_id INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
				tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
				PRIMARY KEY (host_id, tag_id)
			)`,
			`CREATE INDEX idx_host_tags_tag_id ON host_tags(tag_id)`,
		},
	},
	{
		version: 2,
		name:    "sftp_transfer_history",
		statements: []string{
			`CREATE TABLE sftp_transfers (
				seq INTEGER PRIMARY KEY AUTOINCREMENT,
				id TEXT NOT NULL UNIQUE,
				session_id TEXT NOT NULL,
				direction TEXT NOT NULL,
				name TEXT NOT NULL,
				remote_path TEXT NOT NULL,
				local_path TEXT NOT NULL,
				state TEXT NOT NULL,
				bytes_transferred INTEGER NOT NULL DEFAULT 0,
				total_bytes INTEGER NOT NULL DEFAULT 0,
				error TEXT NOT NULL DEFAULT '',
				created_at INTEGER NOT NULL,
				finished_at INTEGER NOT NULL DEFAULT 0,
				overwrite INTEGER NOT NULL DEFAULT 0
			)`,
			`CREATE INDEX idx_sftp_transfers_state ON sftp_transfers(state)`,
			`CREATE INDEX idx_sftp_transfers_session_id ON sftp_transfers(session_id)`,
		},
	},
	{
		version: 3,
		name:    "sftp_transfer_retry_metadata",
		statements: []string{
			`ALTER TABLE sftp_transfers ADD COLUMN resume INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE sftp_transfers ADD COLUMN interrupted INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE sftp_transfers ADD COLUMN target TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		version: 4,
		name:    "host_protocol_profiles",
		statements: []string{
			`ALTER TABLE hosts ADD COLUMN rdp_port INTEGER NOT NULL DEFAULT 3389 CHECK (rdp_port BETWEEN 1 AND 65535)`,
			`ALTER TABLE hosts ADD COLUMN rdp_username TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE hosts ADD COLUMN rdp_domain TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE hosts ADD COLUMN vnc_remote_host TEXT NOT NULL DEFAULT '127.0.0.1'`,
			`ALTER TABLE hosts ADD COLUMN vnc_remote_port INTEGER NOT NULL DEFAULT 5900 CHECK (vnc_remote_port BETWEEN 1 AND 65535)`,
			`ALTER TABLE hosts ADD COLUMN favorite INTEGER NOT NULL DEFAULT 0 CHECK (favorite IN (0, 1))`,
			`ALTER TABLE hosts ADD COLUMN last_used_at TEXT NOT NULL DEFAULT ''`,
			// 旧版 RDP 入口在 SSH 端口不是 22 时直接沿用 host.port；迁移时保留这一历史行为。
			`UPDATE hosts SET rdp_port = CASE WHEN port <> 22 THEN port ELSE 3389 END`,
		},
	},
}

// Open 打开（不存在则创建）主机库，收紧目录与文件权限并执行未应用的迁移。
//
// path 必须是绝对路径；父目录以 0700 创建/收紧，数据库文件以 0600 创建/收紧。
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("storage: empty database path")
	}
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("storage: database path must be absolute: %q", path)
	}
	dir := filepath.Dir(path)
	if err := platform.EnsurePrivateDir(dir); err != nil {
		return nil, fmt.Errorf("storage: prepare database directory: %w", err)
	}
	if err := platform.EnsurePrivateFile(path); err != nil {
		return nil, fmt.Errorf("storage: prepare database file: %w", err)
	}

	db, err := sql.Open("sqlite", sqliteDSN(path))
	if err != nil {
		return nil, fmt.Errorf("storage: open database: %w", err)
	}
	// 单连接：所有读写串行化，避免本地 SQLite 并发写锁冲突，也让 PRAGMA 稳定生效。
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	store := &Store{db: db, path: path}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("storage: ping database: %w", err)
	}
	if err := verifyForeignKeys(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	// SQLite 创建/写入文件后再次收紧权限，确保固定为 0600。
	if err := platform.EnsurePrivateFile(path); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("storage: tighten database permissions: %w", err)
	}
	return store, nil
}

// sqliteDSN 构造带每连接 PRAGMA 的 SQLite file URI。
func sqliteDSN(path string) string {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	q := u.Query()
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = q.Encode()
	return u.String()
}

func verifyForeignKeys(db *sql.DB) error {
	var enabled int
	if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&enabled); err != nil {
		return fmt.Errorf("storage: read foreign_keys pragma: %w", err)
	}
	if enabled != 1 {
		return errors.New("storage: foreign_keys pragma is not enabled")
	}
	return nil
}

func migrate(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return fmt.Errorf("storage: create schema_migrations: %w", err)
	}

	rows, err := db.Query(`SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("storage: read applied migrations: %w", err)
	}
	applied := make(map[int]bool)
	maxApplied := 0
	for rows.Next() {
		var version int
		if err := rows.Scan(&version); err != nil {
			_ = rows.Close()
			return fmt.Errorf("storage: scan applied migration: %w", err)
		}
		applied[version] = true
		if version > maxApplied {
			maxApplied = version
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("storage: iterate applied migrations: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("storage: close applied migrations: %w", err)
	}

	supported := migrations[len(migrations)-1].version
	if maxApplied > supported {
		return fmt.Errorf(
			"storage: database schema version %d is newer than supported version %d",
			maxApplied,
			supported,
		)
	}

	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		tx, err := db.Begin()
		if err != nil {
			return fmt.Errorf("storage: begin migration %d: %w", m.version, err)
		}
		for _, statement := range m.statements {
			if _, err := tx.Exec(statement); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("storage: migration %d (%s): %w", m.version, m.name, err)
			}
		}
		if _, err := tx.Exec(
			`INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`,
			m.version,
			m.name,
			nowUTC(),
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("storage: record migration %d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("storage: commit migration %d: %w", m.version, err)
		}
	}
	return nil
}

// Close 关闭数据库连接。
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Path 返回数据库文件路径。
func (s *Store) Path() string {
	return s.path
}

// SchemaVersion 返回当前数据库已应用的最高迁移版本（无记录时为 0）。
func (s *Store) SchemaVersion() (int, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("storage: store is closed")
	}
	var version sql.NullInt64
	if err := s.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		return 0, fmt.Errorf("storage: read schema version: %w", err)
	}
	if !version.Valid {
		return 0, nil
	}
	return int(version.Int64), nil
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}
