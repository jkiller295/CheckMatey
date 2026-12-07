package db

import (
	"context"
	"database/sql"
	"fmt"
	_ "github.com/mattn/go-sqlite3"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

type DB struct {
	conn *sql.DB
	path string
}

type List struct {
	ID        int64
	Name      string
	CreatedAt time.Time
	ItemCount int
	DoneCount int
}

type Item struct {
	ID              int64
	ListID          int64
	Text            string
	Done            bool
	Notes           string
	CreatedAt       time.Time
	CreatedByName   string
	CompletedByName string
	ModifiedByName  string
}

func Open(path string) (*DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	if filepath.VolumeName(path) != "" {
		uri.Path = "/" + uri.Path
	}
	uri.RawQuery = "_journal_mode=WAL&_foreign_keys=on&_busy_timeout=5000&_txlock=immediate"
	_, statErr := os.Stat(path)
	if statErr != nil && !os.IsNotExist(statErr) {
		return nil, statErr
	}
	conn, err := sql.Open("sqlite3", uri.String())
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	d := &DB{conn: conn, path: path}
	if err := d.migrate(statErr == nil); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return d, nil
}

func (d *DB) Close() error { return d.conn.Close() }

func (d *DB) Ping(ctx context.Context) error { return d.conn.PingContext(ctx) }

func (d *DB) migrate(existing bool) error {
	var version int
	if err := d.conn.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 2 {
		return nil
	}
	if version < 0 || version > 2 {
		return fmt.Errorf("unsupported schema version %d", version)
	}
	if existing {
		snapshot, err := os.CreateTemp(filepath.Dir(d.path), "checklist-before-migration-*.db")
		if err != nil {
			return err
		}
		if err := snapshot.Close(); err != nil {
			return err
		}
		if _, err := d.conn.Exec("VACUUM INTO ?", snapshot.Name()); err != nil {
			os.Remove(snapshot.Name())
			return fmt.Errorf("migration backup: %w", err)
		}
	}
	tx, err := d.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Another process may have migrated while the snapshot was being made.
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 2 {
		return nil
	}
	if version < 0 || version > 2 {
		return fmt.Errorf("unsupported schema version %d", version)
	}
	if version == 0 {
		if err := migrateLists(tx); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`
  CREATE TABLE family_members (
   id INTEGER PRIMARY KEY AUTOINCREMENT,
   name TEXT NOT NULL,
   name_key TEXT NOT NULL UNIQUE,
   selection_key TEXT NOT NULL UNIQUE,
   palette TEXT NOT NULL,
   appearance TEXT NOT NULL,
   font_size TEXT NOT NULL,
   density TEXT NOT NULL,
   language TEXT NOT NULL,
   avatar_colour TEXT NOT NULL,
   created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
  );
  ALTER TABLE items ADD COLUMN created_by INTEGER REFERENCES family_members(id);
  ALTER TABLE items ADD COLUMN completed_by INTEGER REFERENCES family_members(id);
  ALTER TABLE items ADD COLUMN completed_at DATETIME;
  ALTER TABLE items ADD COLUMN modified_by INTEGER REFERENCES family_members(id);
  ALTER TABLE items ADD COLUMN modified_at DATETIME;
  PRAGMA user_version = 2;
 `); err != nil {
		return err
	}
	return tx.Commit()
}

func migrateLists(tx *sql.Tx) error {
	if _, err := tx.Exec(`
  CREATE TABLE IF NOT EXISTS lists (
   id INTEGER PRIMARY KEY AUTOINCREMENT,
   name TEXT NOT NULL,
   created_at DATETIME DEFAULT CURRENT_TIMESTAMP
  );
  CREATE TABLE IF NOT EXISTS items (
   id INTEGER PRIMARY KEY AUTOINCREMENT,
   list_id INTEGER NOT NULL REFERENCES lists(id) ON DELETE CASCADE,
   text TEXT NOT NULL,
   done INTEGER NOT NULL DEFAULT 0,
   created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
   notes TEXT NOT NULL DEFAULT ''
  );
 `); err != nil {
		return err
	}
	var hasNotes bool
	if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM pragma_table_info('items') WHERE name = 'notes')").Scan(&hasNotes); err != nil {
		return err
	}
	if !hasNotes {
		if _, err := tx.Exec("ALTER TABLE items ADD COLUMN notes TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`
  CREATE INDEX IF NOT EXISTS items_list_done_text ON items (list_id, done, text);
 `); err != nil {
		return err
	}
	return nil
}

// Lists

func (d *DB) GetLists() ([]List, error) {
	rows, err := d.conn.Query(`
		SELECT l.id, l.name, l.created_at,
		       COUNT(i.id) as item_count,
		       SUM(CASE WHEN i.done=1 THEN 1 ELSE 0 END) as done_count
		FROM lists l
		LEFT JOIN items i ON i.list_id = l.id
		GROUP BY l.id
		ORDER BY l.created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var lists []List
	for rows.Next() {
		var l List
		var doneCount sql.NullInt64
		if err := rows.Scan(&l.ID, &l.Name, &l.CreatedAt, &l.ItemCount, &doneCount); err != nil {
			return nil, err
		}
		l.DoneCount = int(doneCount.Int64)
		lists = append(lists, l)
	}
	return lists, rows.Err()
}

func (d *DB) GetList(id int64) (*List, error) {
	var l List
	var doneCount sql.NullInt64
	err := d.conn.QueryRow(`
		SELECT l.id, l.name, l.created_at,
		       COUNT(i.id) as item_count,
		       SUM(CASE WHEN i.done=1 THEN 1 ELSE 0 END) as done_count
		FROM lists l
		LEFT JOIN items i ON i.list_id = l.id
		WHERE l.id = ?
		GROUP BY l.id
	`, id).Scan(&l.ID, &l.Name, &l.CreatedAt, &l.ItemCount, &doneCount)
	if err != nil {
		return nil, err
	}
	l.DoneCount = int(doneCount.Int64)
	return &l, nil
}

func (d *DB) CreateList(name string) (*List, error) {
	res, err := d.conn.Exec(`INSERT INTO lists (name) VALUES (?)`, name)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return d.GetList(id)
}

func (d *DB) RenameList(id int64, name string) error {
	result, err := d.conn.Exec(`UPDATE lists SET name=? WHERE id=?`, name, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (d *DB) DeleteList(id int64) error {
	result, err := d.conn.Exec(`DELETE FROM lists WHERE id=?`, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// Items

const itemQuery = `
 SELECT i.id, i.list_id, i.text, i.done, i.notes, i.created_at,
        COALESCE(creator.name, ''), COALESCE(completer.name, ''), COALESCE(editor.name, '')
 FROM items i
 LEFT JOIN family_members creator ON creator.id = i.created_by
 LEFT JOIN family_members completer ON completer.id = i.completed_by
 LEFT JOIN family_members editor ON editor.id = i.modified_by
`

func scanItem(row interface{ Scan(...any) error }) (Item, error) {
	var item Item
	var done int
	err := row.Scan(&item.ID, &item.ListID, &item.Text, &done, &item.Notes, &item.CreatedAt, &item.CreatedByName, &item.CompletedByName, &item.ModifiedByName)
	item.Done = done == 1
	return item, err
}

func (d *DB) GetItems(listID int64) ([]Item, error) {
	rows, err := d.conn.Query(itemQuery+" WHERE i.list_id = ? ORDER BY i.done, i.text", listID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Item
	for rows.Next() {
		item, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// Read the item and current attribution after the write, inside the same transaction.
func (d *DB) writeItem(member Member, query string, args ...any) (*Item, error) {
	tx, err := d.conn.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := checkMember(tx, member); err != nil {
		return nil, err
	}
	var id int64
	if err := tx.QueryRow(query, args...).Scan(&id); err != nil {
		return nil, err
	}
	item, err := scanItem(tx.QueryRow(itemQuery+" WHERE i.id = ?", id))
	if err != nil {
		return nil, err
	}
	return &item, tx.Commit()
}

func (d *DB) CreateItem(listID int64, text string, member Member) (*Item, error) {
	return d.writeItem(member, "INSERT INTO items (list_id, text, created_by) VALUES (?, ?, ?) RETURNING id", listID, text, member.ID)
}

const completionUpdate = `
 UPDATE items
 SET completed_by = CASE WHEN ?1 = 0 THEN NULL WHEN done <> 1 THEN ?2 ELSE completed_by END,
     completed_at = CASE WHEN ?1 = 0 THEN NULL WHEN done <> 1 THEN CURRENT_TIMESTAMP ELSE completed_at END,
     done = ?1
`

func (d *DB) SetItemDone(id int64, done bool, member Member) (*Item, error) {
	return d.writeItem(member, completionUpdate+" WHERE id = ?3 RETURNING id", done, member.ID, id)
}

func (d *DB) UpdateItem(id int64, text string, member Member) (*Item, error) {
	return d.writeItem(member, "UPDATE items SET text=?, modified_by=?, modified_at=CURRENT_TIMESTAMP WHERE id=? RETURNING id", text, member.ID, id)
}

func (d *DB) UpdateItemNotes(id int64, notes string, member Member) (*Item, error) {
	return d.writeItem(member, "UPDATE items SET notes=?, modified_by=?, modified_at=CURRENT_TIMESTAMP WHERE id=? RETURNING id", notes, member.ID, id)
}

func (d *DB) DeleteItem(id int64) error {
	_, err := d.conn.Exec(`DELETE FROM items WHERE id=?`, id)
	return err
}

func (d *DB) ClearChecked(listID int64) error {
	_, err := d.conn.Exec(`DELETE FROM items WHERE list_id=? AND done=1`, listID)
	return err
}

func (d *DB) SetListDone(listID int64, done bool, member Member) error {
	tx, err := d.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkMember(tx, member); err != nil {
		return err
	}
	if _, err := tx.Exec(completionUpdate+" WHERE list_id = ?3", done, member.ID, listID); err != nil {
		return err
	}
	return tx.Commit()
}
