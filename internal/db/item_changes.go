package db

import "time"

func (d *DB) TakeItem(id int64, member Member) (BackupItem, error) {
	tx, err := d.conn.Begin()
	if err != nil {
		return BackupItem{}, err
	}
	defer tx.Rollback()
	if err := checkMember(tx, member); err != nil {
		return BackupItem{}, err
	}
	var item BackupItem
	var createdAt time.Time
	err = tx.QueryRow(`
	 DELETE FROM items WHERE id=?
	 RETURNING id,list_id,text,done,notes,created_at,created_by,completed_by,completed_at,modified_by,modified_at
	`, id).Scan(&item.ID, &item.ListID, &item.Text, &item.Done, &item.Notes, &createdAt, &item.CreatedBy, &item.CompletedBy, &item.CompletedAt, &item.ModifiedBy, &item.ModifiedAt)
	if err != nil {
		return BackupItem{}, err
	}
	item.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
	return item, tx.Commit()
}

func (d *DB) RestoreItem(item BackupItem, member Member) (*Item, error) {
	createdAt, err := time.Parse(time.RFC3339Nano, item.CreatedAt)
	if err != nil {
		return nil, err
	}
	return d.writeItem(member, `
	 INSERT INTO items (id,list_id,text,done,notes,created_at,created_by,completed_by,completed_at,modified_by,modified_at)
	 VALUES (?,?,?,?,?,?,?,?,?,?,?) RETURNING id
	`, item.ID, item.ListID, item.Text, item.Done, item.Notes, createdAt, item.CreatedBy, item.CompletedBy, item.CompletedAt, item.ModifiedBy, item.ModifiedAt)
}

func (d *DB) UpdateNotesFrom(id int64, notes, previous string, member Member) (*Item, error) {
	return d.writeItem(member, `
	 UPDATE items SET notes=?,modified_by=?,modified_at=CURRENT_TIMESTAMP
	 WHERE id=? AND notes=? RETURNING id
	`, notes, member.ID, id, previous)
}

func (d *DB) ItemNotes(id int64) (string, error) {
	var notes string
	err := d.conn.QueryRow("SELECT notes FROM items WHERE id=?", id).Scan(&notes)
	return notes, err
}
