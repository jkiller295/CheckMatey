package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type BackupFile struct {
	Version    int          `json:"version"`
	ExportedAt string       `json:"exportedAt"`
	Lists      []BackupList `json:"lists"`
	Items      []BackupItem `json:"items"`
	Members    []Member     `json:"members"`
}

type BackupList struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt"`
}

type BackupItem struct {
	ID          int64      `json:"id"`
	ListID      int64      `json:"listId"`
	Text        string     `json:"text"`
	Done        bool       `json:"done"`
	Notes       string     `json:"notes"`
	CreatedAt   string     `json:"createdAt"`
	CreatedBy   *int64     `json:"createdBy"`
	CompletedBy *int64     `json:"completedBy"`
	CompletedAt *time.Time `json:"completedAt"`
	ModifiedBy  *int64     `json:"modifiedBy"`
	ModifiedAt  *time.Time `json:"modifiedAt"`
}

func (d *DB) ExportBackup() (*BackupFile, error) {
	tx, err := d.conn.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return exportBackup(tx)
}

func exportBackup(tx *sql.Tx) (*BackupFile, error) {
	listRows, err := tx.Query(`
		SELECT id, name, created_at
		FROM lists
		ORDER BY created_at DESC, id DESC
	`)
	if err != nil {
		return nil, err
	}
	defer listRows.Close()

	var lists []BackupList
	for listRows.Next() {
		var list BackupList
		var createdAt time.Time

		if err := listRows.Scan(&list.ID, &list.Name, &createdAt); err != nil {
			return nil, err
		}

		list.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
		lists = append(lists, list)
	}

	if err := listRows.Err(); err != nil {
		return nil, err
	}

	itemRows, err := tx.Query(`
		SELECT id, list_id, text, done, notes, created_at, created_by, completed_by, completed_at, modified_by, modified_at
		FROM items
		ORDER BY list_id ASC, done ASC, text ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer itemRows.Close()

	var items []BackupItem
	for itemRows.Next() {
		var item BackupItem
		var done int
		var createdAt time.Time

		if err := itemRows.Scan(&item.ID, &item.ListID, &item.Text, &done, &item.Notes, &createdAt, &item.CreatedBy, &item.CompletedBy, &item.CompletedAt, &item.ModifiedBy, &item.ModifiedAt); err != nil {
			return nil, err
		}

		item.Done = done == 1
		item.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
		items = append(items, item)
	}

	if err := itemRows.Err(); err != nil {
		return nil, err
	}

	members, err := readMembers(tx)
	if err != nil {
		return nil, err
	}
	return &BackupFile{
		Version:    2,
		Members:    members,
		ExportedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Lists:      lists,
		Items:      items,
	}, nil
}

const MaxBackupBytes = 32 << 20

var ErrBackupTooLarge = errors.New("backup exceeds 32 MiB")

// Downloads and pre-restore exports use the same size limit as uploads.
func EncodeBackup(backup *BackupFile) ([]byte, error) {
	data, err := json.Marshal(backup)
	if err == nil && len(data) > MaxBackupBytes {
		return nil, ErrBackupTooLarge
	}
	return data, err
}

func decodeBackup(data []byte) (BackupFile, error) {
	var backup BackupFile
	if len(data) > MaxBackupBytes {
		return backup, ErrBackupTooLarge
	}
	if err := json.Unmarshal(data, &backup); err != nil {
		return backup, err
	}
	if backup.Version != 1 && backup.Version != 2 {
		return backup, fmt.Errorf("unsupported backup version %d", backup.Version)
	}
	// Older exports use null for an empty collection.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return backup, err
	}
	if fields["lists"] == nil || fields["items"] == nil || (backup.Version == 2 && fields["members"] == nil) {
		return backup, errors.New("missing backup collections")
	}
	members := make(map[int64]bool, len(backup.Members))
	names := make(map[string]bool, len(backup.Members))
	for i := range backup.Members {
		m := &backup.Members[i]
		m.Palette = CanonicalPalette(m.Palette)
		name, key, err := memberName(m.Name)
		if backup.Version != 2 || err != nil || name != m.Name || m.ID <= 0 || m.CreatedAt.IsZero() || !m.Preferences.Valid() ||
			members[m.ID] || names[key] {
			return backup, errors.New("invalid backup member")
		}
		members[m.ID] = true
		names[key] = true
	}
	lists := make(map[int64]bool, len(backup.Lists))
	for _, list := range backup.Lists {
		if _, err := time.Parse(time.RFC3339, list.CreatedAt); err != nil || list.ID <= 0 || list.Name == "" || lists[list.ID] {
			return backup, errors.New("invalid backup list")
		}
		lists[list.ID] = true
	}
	items := make(map[int64]bool, len(backup.Items))
	for _, item := range backup.Items {
		if _, err := time.Parse(time.RFC3339, item.CreatedAt); err != nil || item.ID <= 0 || !lists[item.ListID] || item.Text == "" || items[item.ID] {
			return backup, errors.New("invalid backup item")
		}
		items[item.ID] = true
		for _, id := range []*int64{item.CreatedBy, item.CompletedBy, item.ModifiedBy} {
			if id != nil && !members[*id] {
				return backup, errors.New("invalid backup attribution")
			}
		}
		if (item.CompletedBy == nil) != (item.CompletedAt == nil) || (item.ModifiedBy == nil) != (item.ModifiedAt == nil) ||
			(!item.Done && item.CompletedBy != nil) || (backup.Version == 1 && (item.CompletedAt != nil || item.ModifiedAt != nil)) {
			return backup, errors.New("invalid backup attribution")
		}
	}
	return backup, nil
}

func (d *DB) RestoreBackup(data []byte) error {
	backup, err := decodeBackup(data)
	if err != nil {
		return err
	}

	tx, err := d.conn.Begin()
	if err != nil {
		return err
	}

	defer tx.Rollback()
	previous, err := exportBackup(tx)
	if err != nil {
		return err
	}
	encoded, err := EncodeBackup(previous)
	if err != nil {
		return err
	}
	snapshot, err := os.CreateTemp(filepath.Dir(d.path), "checklist-before-restore-*.json")
	if err != nil {
		return err
	}
	_, err = snapshot.Write(encoded)
	if err == nil {
		err = snapshot.Sync()
	}
	closeErr := snapshot.Close()
	if err != nil || closeErr != nil {
		os.Remove(snapshot.Name())
		return fmt.Errorf("restore backup: %w", errors.Join(err, closeErr))
	}

	_, err = tx.Exec(`DELETE FROM items`)
	if err != nil {
		return err
	}

	_, err = tx.Exec(`DELETE FROM lists`)
	if err != nil {
		return err
	}

	// Version 1 has no profile data. Retain the current family profiles and preferences.
	if backup.Version == 2 {
		if _, err := tx.Exec("DELETE FROM family_members"); err != nil {
			return err
		}
		for _, m := range backup.Members {
			_, key, _ := memberName(m.Name)
			// A backup can contain a different person at the same numeric ID.
			if _, err := tx.Exec(`
    INSERT INTO family_members (id,name,name_key,selection_key,palette,appearance,font_size,density,language,avatar_colour,created_at)
    VALUES (?,?,?,?,?,?,?,?,?,?,?)
   `, m.ID, m.Name, key, rand.Text(), m.Palette, m.Appearance, m.FontSize, m.Density, m.Language, m.AvatarColour, m.CreatedAt.UTC()); err != nil {
				return err
			}
		}
	}

	for _, list := range backup.Lists {
		createdAt, _ := time.Parse(time.RFC3339, list.CreatedAt)
		_, err = tx.Exec(`
			INSERT INTO lists (id, name, created_at)
			VALUES (?, ?, ?)
		`, list.ID, list.Name, createdAt.UTC())
		if err != nil {
			return err
		}
	}

	for _, item := range backup.Items {
		createdAt, _ := time.Parse(time.RFC3339, item.CreatedAt)
		if _, err := tx.Exec(`
   INSERT INTO items (id,list_id,text,done,notes,created_at,created_by,completed_by,completed_at,modified_by,modified_at)
   VALUES (?,?,?,?,?,?,?,?,?,?,?)
  `, item.ID, item.ListID, item.Text, item.Done, item.Notes, createdAt.UTC(), item.CreatedBy, item.CompletedBy, item.CompletedAt, item.ModifiedBy, item.ModifiedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}
