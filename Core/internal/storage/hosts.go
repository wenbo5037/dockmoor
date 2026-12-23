package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// CreateHost 创建主机并按名称创建/关联标签（不存在的标签自动创建）。
func (s *Store) CreateHost(in HostInput) (Host, error) {
	input, err := normalizeHostInput(in)
	if err != nil {
		return Host{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Host{}, fmt.Errorf("storage: begin create host: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := ensureGroupExistsTx(tx, input.GroupID); err != nil {
		return Host{}, err
	}

	now := nowUTC()
	res, err := tx.Exec(
		`INSERT INTO hosts(
			name, hostname, port, username,
			rdp_port, rdp_username, rdp_domain,
			vnc_remote_host, vnc_remote_port, favorite,
			group_id, notes, created_at, updated_at
		 )
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		input.Name,
		input.Hostname,
		input.Port,
		input.Username,
		input.RDPPort,
		input.RDPUsername,
		input.RDPDomain,
		input.VNCRemoteHost,
		input.VNCRemotePort,
		boolToInt(input.Favorite),
		nullableInt64(input.GroupID),
		input.Notes,
		now,
		now,
	)
	if err != nil {
		return Host{}, fmt.Errorf("storage: insert host: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Host{}, fmt.Errorf("storage: host id: %w", err)
	}
	if err := syncHostTagsTx(tx, id, input.Tags, now); err != nil {
		return Host{}, err
	}
	tags, err := hostTagsTx(tx, id)
	if err != nil {
		return Host{}, err
	}
	if err := tx.Commit(); err != nil {
		return Host{}, fmt.Errorf("storage: commit host: %w", err)
	}
	return Host{
		ID:            id,
		Name:          input.Name,
		Hostname:      input.Hostname,
		Port:          input.Port,
		Username:      input.Username,
		RDPPort:       input.RDPPort,
		RDPUsername:   input.RDPUsername,
		RDPDomain:     input.RDPDomain,
		VNCRemoteHost: input.VNCRemoteHost,
		VNCRemotePort: input.VNCRemotePort,
		Favorite:      input.Favorite,
		GroupID:       input.GroupID,
		Tags:          tags,
		Notes:         input.Notes,
		CreatedAt:     now,
		UpdatedAt:     now,
	}, nil
}

// UpdateHost 更新主机元数据、分组与标签（标签列表整体替换）。
func (s *Store) UpdateHost(id int64, in HostInput) (Host, error) {
	if err := validatePositiveID("id", id); err != nil {
		return Host{}, err
	}
	input, err := normalizeHostInput(in)
	if err != nil {
		return Host{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Host{}, fmt.Errorf("storage: begin update host: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var createdAt string
	if err := tx.QueryRow(`SELECT created_at FROM hosts WHERE id = ?`, id).Scan(&createdAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Host{}, ErrHostNotFound
		}
		return Host{}, fmt.Errorf("storage: read host: %w", err)
	}
	if err := ensureGroupExistsTx(tx, input.GroupID); err != nil {
		return Host{}, err
	}

	now := nowUTC()
	if _, err := tx.Exec(
		`UPDATE hosts
		 SET name = ?, hostname = ?, port = ?, username = ?,
		     rdp_port = ?, rdp_username = ?, rdp_domain = ?,
		     vnc_remote_host = ?, vnc_remote_port = ?, favorite = ?,
		     group_id = ?, notes = ?, updated_at = ?
		 WHERE id = ?`,
		input.Name,
		input.Hostname,
		input.Port,
		input.Username,
		input.RDPPort,
		input.RDPUsername,
		input.RDPDomain,
		input.VNCRemoteHost,
		input.VNCRemotePort,
		boolToInt(input.Favorite),
		nullableInt64(input.GroupID),
		input.Notes,
		now,
		id,
	); err != nil {
		return Host{}, fmt.Errorf("storage: update host: %w", err)
	}
	if err := syncHostTagsTx(tx, id, input.Tags, now); err != nil {
		return Host{}, err
	}
	tags, err := hostTagsTx(tx, id)
	if err != nil {
		return Host{}, err
	}
	if err := tx.Commit(); err != nil {
		return Host{}, fmt.Errorf("storage: commit host: %w", err)
	}
	return Host{
		ID:            id,
		Name:          input.Name,
		Hostname:      input.Hostname,
		Port:          input.Port,
		Username:      input.Username,
		RDPPort:       input.RDPPort,
		RDPUsername:   input.RDPUsername,
		RDPDomain:     input.RDPDomain,
		VNCRemoteHost: input.VNCRemoteHost,
		VNCRemotePort: input.VNCRemotePort,
		Favorite:      input.Favorite,
		GroupID:       input.GroupID,
		Tags:          tags,
		Notes:         input.Notes,
		CreatedAt:     createdAt,
		UpdatedAt:     now,
	}, nil
}

// DeleteHost 删除主机（标签关联随外键级联删除，标签本身保留在标签库）。
func (s *Store) DeleteHost(id int64) error {
	if err := validatePositiveID("id", id); err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM hosts WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("storage: delete host: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("storage: delete host rows: %w", err)
	}
	if affected == 0 {
		return ErrHostNotFound
	}
	return nil
}

// GetHost 按 ID 读取主机及其标签。
func (s *Store) GetHost(id int64) (Host, error) {
	if err := validatePositiveID("id", id); err != nil {
		return Host{}, err
	}
	row := s.db.QueryRow(
		`SELECT `+hostSelectColumns+` FROM hosts WHERE id = ?`,
		id,
	)
	host, err := scanHost(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Host{}, ErrHostNotFound
		}
		return Host{}, fmt.Errorf("storage: read host: %w", err)
	}
	tags, err := s.hostTags(id)
	if err != nil {
		return Host{}, err
	}
	host.Tags = tags
	return host, nil
}

// ListHosts 按搜索、分组过滤与排序条件返回主机列表（附带标签）。
func (s *Store) ListHosts(query HostQuery) ([]Host, error) {
	orderColumn, err := hostOrderColumn(query.SortBy)
	if err != nil {
		return nil, err
	}
	dir, err := hostSortDirection(query.SortDir)
	if err != nil {
		return nil, err
	}
	if query.GroupID != nil && *query.GroupID <= 0 {
		return nil, invalidf("groupId must be a positive integer")
	}

	clauses := make([]string, 0, 2)
	args := make([]any, 0, 6)

	if search := strings.TrimSpace(query.Search); search != "" {
		pattern := "%" + escapeLike(search) + "%"
		clauses = append(clauses, `(
			h.name LIKE ? ESCAPE '\' OR
			h.hostname LIKE ? ESCAPE '\' OR
			h.username LIKE ? ESCAPE '\' OR
			h.notes LIKE ? ESCAPE '\' OR
			EXISTS (
				SELECT 1 FROM host_tags ht
				JOIN tags t ON t.id = ht.tag_id
				WHERE ht.host_id = h.id AND t.name LIKE ? ESCAPE '\'
			)
		)`)
		for i := 0; i < 5; i++ {
			args = append(args, pattern)
		}
	}
	if query.GroupID != nil {
		clauses = append(clauses, `h.group_id = ?`)
		args = append(args, *query.GroupID)
	}

	var builder strings.Builder
	builder.WriteString(`SELECT ` + hostSelectColumnsAliased + ` FROM hosts h`)
	if len(clauses) > 0 {
		builder.WriteString(` WHERE `)
		builder.WriteString(strings.Join(clauses, ` AND `))
	}
	builder.WriteString(` ORDER BY `)
	builder.WriteString(orderColumn)
	builder.WriteByte(' ')
	builder.WriteString(dir)
	builder.WriteString(`, h.id `)
	builder.WriteString(dir)

	rows, err := s.db.Query(builder.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("storage: list hosts: %w", err)
	}
	hosts := make([]Host, 0)
	for rows.Next() {
		host, err := scanHost(rows)
		if err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("storage: scan host: %w", err)
		}
		hosts = append(hosts, host)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("storage: iterate hosts: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("storage: close hosts: %w", err)
	}
	if err := s.attachTags(hosts); err != nil {
		return nil, err
	}
	return hosts, nil
}

// attachTags 一次性读取所有主机-标签关联并填入 host.Tags（结果已按标签名排序）。
func (s *Store) attachTags(hosts []Host) error {
	if len(hosts) == 0 {
		return nil
	}
	rows, err := s.db.Query(`
		SELECT ht.host_id, t.name
		FROM host_tags ht
		JOIN tags t ON t.id = ht.tag_id
		ORDER BY t.name COLLATE NOCASE, t.name
	`)
	if err != nil {
		return fmt.Errorf("storage: list host tags: %w", err)
	}
	defer rows.Close()

	byHost := make(map[int64][]string)
	for rows.Next() {
		var hostID int64
		var tagName string
		if err := rows.Scan(&hostID, &tagName); err != nil {
			return fmt.Errorf("storage: scan host tag: %w", err)
		}
		byHost[hostID] = append(byHost[hostID], tagName)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("storage: iterate host tags: %w", err)
	}
	for i := range hosts {
		if tags, ok := byHost[hosts[i].ID]; ok {
			hosts[i].Tags = tags
		}
	}
	return nil
}

func (s *Store) hostTags(hostID int64) ([]string, error) {
	rows, err := s.db.Query(`
		SELECT t.name
		FROM host_tags ht
		JOIN tags t ON t.id = ht.tag_id
		WHERE ht.host_id = ?
		ORDER BY t.name COLLATE NOCASE, t.name
	`, hostID)
	if err != nil {
		return nil, fmt.Errorf("storage: read host tags: %w", err)
	}
	defer rows.Close()

	tags := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("storage: scan host tag: %w", err)
		}
		tags = append(tags, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate host tags: %w", err)
	}
	return tags, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

const hostSelectColumns = `id, name, hostname, port, username,
	rdp_port, rdp_username, rdp_domain, vnc_remote_host, vnc_remote_port,
	favorite, last_used_at, group_id, notes, created_at, updated_at`

const hostSelectColumnsAliased = `h.id, h.name, h.hostname, h.port, h.username,
	h.rdp_port, h.rdp_username, h.rdp_domain, h.vnc_remote_host, h.vnc_remote_port,
	h.favorite, h.last_used_at, h.group_id, h.notes, h.created_at, h.updated_at`

func scanHost(scanner rowScanner) (Host, error) {
	var (
		h        Host
		groupID  sql.NullInt64
		favorite int
	)
	if err := scanner.Scan(
		&h.ID,
		&h.Name,
		&h.Hostname,
		&h.Port,
		&h.Username,
		&h.RDPPort,
		&h.RDPUsername,
		&h.RDPDomain,
		&h.VNCRemoteHost,
		&h.VNCRemotePort,
		&favorite,
		&h.LastUsedAt,
		&groupID,
		&h.Notes,
		&h.CreatedAt,
		&h.UpdatedAt,
	); err != nil {
		return Host{}, err
	}
	if groupID.Valid {
		id := groupID.Int64
		h.GroupID = &id
	}
	h.Favorite = favorite != 0
	h.Tags = make([]string, 0)
	return h, nil
}

// MarkHostUsed 记录主机最近一次实际发起连接的时间（仅更新 last_used_at）。
func (s *Store) MarkHostUsed(id int64) error {
	if err := validatePositiveID("id", id); err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE hosts SET last_used_at = ? WHERE id = ?`, nowUTC(), id)
	if err != nil {
		return fmt.Errorf("storage: mark host used: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("storage: mark host used rows: %w", err)
	}
	if affected == 0 {
		return ErrHostNotFound
	}
	return nil
}

func ensureGroupExistsTx(tx *sql.Tx, groupID *int64) error {
	if groupID == nil {
		return nil
	}
	var id int64
	err := tx.QueryRow(`SELECT id FROM host_groups WHERE id = ?`, *groupID).Scan(&id)
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return ErrGroupNotFound
	}
	return fmt.Errorf("storage: check group: %w", err)
}

func syncHostTagsTx(tx *sql.Tx, hostID int64, tagNames []string, now string) error {
	if _, err := tx.Exec(`DELETE FROM host_tags WHERE host_id = ?`, hostID); err != nil {
		return fmt.Errorf("storage: clear host tags: %w", err)
	}
	for _, name := range tagNames {
		tagID, err := ensureTagTx(tx, name, now)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO host_tags(host_id, tag_id) VALUES(?, ?)`,
			hostID,
			tagID,
		); err != nil {
			return fmt.Errorf("storage: link host tag: %w", err)
		}
	}
	return nil
}

func ensureTagTx(tx *sql.Tx, name, now string) (int64, error) {
	var tagID int64
	err := tx.QueryRow(`SELECT id FROM tags WHERE name = ? COLLATE NOCASE`, name).Scan(&tagID)
	if err == nil {
		return tagID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("storage: find tag: %w", err)
	}
	res, err := tx.Exec(`INSERT INTO tags(name, created_at) VALUES(?, ?)`, name, now)
	if err != nil {
		return 0, fmt.Errorf("storage: create tag: %w", err)
	}
	tagID, err = res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("storage: tag id: %w", err)
	}
	return tagID, nil
}

func hostTagsTx(tx *sql.Tx, hostID int64) ([]string, error) {
	rows, err := tx.Query(`
		SELECT t.name
		FROM host_tags ht
		JOIN tags t ON t.id = ht.tag_id
		WHERE ht.host_id = ?
		ORDER BY t.name COLLATE NOCASE, t.name
	`, hostID)
	if err != nil {
		return nil, fmt.Errorf("storage: read host tags: %w", err)
	}
	defer rows.Close()

	tags := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("storage: scan host tag: %w", err)
		}
		tags = append(tags, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate host tags: %w", err)
	}
	return tags, nil
}

func hostOrderColumn(sortBy string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "", "name":
		return "h.name COLLATE NOCASE", nil
	case "hostname":
		return "h.hostname COLLATE NOCASE", nil
	case "username":
		return "h.username COLLATE NOCASE", nil
	case "createdat":
		return "h.created_at", nil
	case "updatedat":
		return "h.updated_at", nil
	case "favorite":
		return "h.favorite", nil
	case "lastusedat":
		return "h.last_used_at", nil
	default:
		return "", invalidf("unsupported sortBy %q (want name, hostname, username, createdAt, updatedAt, favorite or lastUsedAt)", sortBy)
	}
}

func hostSortDirection(sortDir string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(sortDir)) {
	case "", "asc":
		return "ASC", nil
	case "desc":
		return "DESC", nil
	default:
		return "", invalidf("unsupported sortDir %q (want asc or desc)", sortDir)
	}
}

func escapeLike(value string) string {
	var builder strings.Builder
	builder.Grow(len(value) + 4)
	for _, r := range value {
		switch r {
		case '\\', '%', '_':
			builder.WriteByte('\\')
			builder.WriteRune(r)
		default:
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func nullableInt64(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
