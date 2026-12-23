package storage

import (
	"database/sql"
	"errors"
	"fmt"
)

// CreateGroup 创建主机分组；名称去除首尾空白后不能为空，且不区分大小写唯一。
func (s *Store) CreateGroup(rawName string) (Group, error) {
	name, err := normalizeGroupName(rawName)
	if err != nil {
		return Group{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Group{}, fmt.Errorf("storage: begin create group: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var existingID int64
	err = tx.QueryRow(`SELECT id FROM host_groups WHERE name = ? COLLATE NOCASE`, name).Scan(&existingID)
	if err == nil {
		return Group{}, ErrGroupNameExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Group{}, fmt.Errorf("storage: check group name: %w", err)
	}

	now := nowUTC()
	res, err := tx.Exec(
		`INSERT INTO host_groups(name, created_at, updated_at) VALUES(?, ?, ?)`,
		name,
		now,
		now,
	)
	if err != nil {
		return Group{}, fmt.Errorf("storage: insert group: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Group{}, fmt.Errorf("storage: group id: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Group{}, fmt.Errorf("storage: commit group: %w", err)
	}
	return Group{ID: id, Name: name, HostCount: 0, CreatedAt: now, UpdatedAt: now}, nil
}

// UpdateGroup 重命名分组。
func (s *Store) UpdateGroup(id int64, rawName string) (Group, error) {
	if err := validatePositiveID("groupId", id); err != nil {
		return Group{}, err
	}
	name, err := normalizeGroupName(rawName)
	if err != nil {
		return Group{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Group{}, fmt.Errorf("storage: begin update group: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var createdAt string
	if err := tx.QueryRow(`SELECT created_at FROM host_groups WHERE id = ?`, id).Scan(&createdAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Group{}, ErrGroupNotFound
		}
		return Group{}, fmt.Errorf("storage: read group: %w", err)
	}

	var otherID int64
	err = tx.QueryRow(
		`SELECT id FROM host_groups WHERE name = ? COLLATE NOCASE AND id != ?`,
		name,
		id,
	).Scan(&otherID)
	if err == nil {
		return Group{}, ErrGroupNameExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Group{}, fmt.Errorf("storage: check group name: %w", err)
	}

	now := nowUTC()
	if _, err := tx.Exec(
		`UPDATE host_groups SET name = ?, updated_at = ? WHERE id = ?`,
		name,
		now,
		id,
	); err != nil {
		return Group{}, fmt.Errorf("storage: update group: %w", err)
	}
	var hostCount int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM hosts WHERE group_id = ?`, id).Scan(&hostCount); err != nil {
		return Group{}, fmt.Errorf("storage: count group hosts: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Group{}, fmt.Errorf("storage: commit group: %w", err)
	}
	return Group{
		ID:        id,
		Name:      name,
		HostCount: hostCount,
		CreatedAt: createdAt,
		UpdatedAt: now,
	}, nil
}

// DeleteGroup 删除分组；该分组下的主机保留并将 group_id 置空（ON DELETE SET NULL）。
func (s *Store) DeleteGroup(id int64) error {
	if err := validatePositiveID("groupId", id); err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM host_groups WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("storage: delete group: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("storage: delete group rows: %w", err)
	}
	if affected == 0 {
		return ErrGroupNotFound
	}
	return nil
}

// ListGroups 按名称（不区分 ASCII 大小写）排序列出全部分组及主机数量。
func (s *Store) ListGroups() ([]Group, error) {
	rows, err := s.db.Query(`
		SELECT g.id, g.name, g.created_at, g.updated_at,
		       (SELECT COUNT(*) FROM hosts h WHERE h.group_id = g.id)
		FROM host_groups g
		ORDER BY g.name COLLATE NOCASE, g.id
	`)
	if err != nil {
		return nil, fmt.Errorf("storage: list groups: %w", err)
	}
	defer rows.Close()

	groups := make([]Group, 0)
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name, &g.CreatedAt, &g.UpdatedAt, &g.HostCount); err != nil {
			return nil, fmt.Errorf("storage: scan group: %w", err)
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate groups: %w", err)
	}
	return groups, nil
}

// CreateTag 创建标签；名称去除首尾空白后不能为空，且不区分大小写唯一。
func (s *Store) CreateTag(rawName string) (Tag, error) {
	name, err := normalizeTagName(rawName)
	if err != nil {
		return Tag{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Tag{}, fmt.Errorf("storage: begin create tag: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var existingID int64
	err = tx.QueryRow(`SELECT id FROM tags WHERE name = ? COLLATE NOCASE`, name).Scan(&existingID)
	if err == nil {
		return Tag{}, ErrTagNameExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Tag{}, fmt.Errorf("storage: check tag name: %w", err)
	}

	now := nowUTC()
	res, err := tx.Exec(`INSERT INTO tags(name, created_at) VALUES(?, ?)`, name, now)
	if err != nil {
		return Tag{}, fmt.Errorf("storage: insert tag: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Tag{}, fmt.Errorf("storage: tag id: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Tag{}, fmt.Errorf("storage: commit tag: %w", err)
	}
	return Tag{ID: id, Name: name, HostCount: 0, CreatedAt: now}, nil
}

// UpdateTag 重命名标签。
func (s *Store) UpdateTag(id int64, rawName string) (Tag, error) {
	if err := validatePositiveID("tagId", id); err != nil {
		return Tag{}, err
	}
	name, err := normalizeTagName(rawName)
	if err != nil {
		return Tag{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Tag{}, fmt.Errorf("storage: begin update tag: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var createdAt string
	if err := tx.QueryRow(`SELECT created_at FROM tags WHERE id = ?`, id).Scan(&createdAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Tag{}, ErrTagNotFound
		}
		return Tag{}, fmt.Errorf("storage: read tag: %w", err)
	}

	var otherID int64
	err = tx.QueryRow(
		`SELECT id FROM tags WHERE name = ? COLLATE NOCASE AND id != ?`,
		name,
		id,
	).Scan(&otherID)
	if err == nil {
		return Tag{}, ErrTagNameExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Tag{}, fmt.Errorf("storage: check tag name: %w", err)
	}

	if _, err := tx.Exec(`UPDATE tags SET name = ? WHERE id = ?`, name, id); err != nil {
		return Tag{}, fmt.Errorf("storage: update tag: %w", err)
	}
	var hostCount int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM host_tags WHERE tag_id = ?`, id).Scan(&hostCount); err != nil {
		return Tag{}, fmt.Errorf("storage: count tag hosts: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Tag{}, fmt.Errorf("storage: commit tag: %w", err)
	}
	return Tag{ID: id, Name: name, HostCount: hostCount, CreatedAt: createdAt}, nil
}

// DeleteTag 删除标签；host_tags 中的关联随外键级联删除。
func (s *Store) DeleteTag(id int64) error {
	if err := validatePositiveID("tagId", id); err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM tags WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("storage: delete tag: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("storage: delete tag rows: %w", err)
	}
	if affected == 0 {
		return ErrTagNotFound
	}
	return nil
}

// ListTags 按名称（不区分 ASCII 大小写）排序列出全部标签及关联主机数量。
func (s *Store) ListTags() ([]Tag, error) {
	rows, err := s.db.Query(`
		SELECT t.id, t.name, t.created_at,
		       (SELECT COUNT(*) FROM host_tags ht WHERE ht.tag_id = t.id)
		FROM tags t
		ORDER BY t.name COLLATE NOCASE, t.id
	`)
	if err != nil {
		return nil, fmt.Errorf("storage: list tags: %w", err)
	}
	defer rows.Close()

	tags := make([]Tag, 0)
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.Name, &t.CreatedAt, &t.HostCount); err != nil {
			return nil, fmt.Errorf("storage: scan tag: %w", err)
		}
		tags = append(tags, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate tags: %w", err)
	}
	return tags, nil
}
