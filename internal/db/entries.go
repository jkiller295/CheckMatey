package db

import (
	"context"
	"database/sql"
	"slices"
	"strings"
)

type Entry struct {
	Text  string
	Notes string
}

// AddEntries checks all proposed names before writing any items.
func (d *DB) AddEntries(listID int64, member Member, entries []Entry, approved []string) ([]Item, []string, error) {
	tx, err := d.conn.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	if err := checkMember(tx, member); err != nil {
		return nil, nil, err
	}
	seen, err := entryNames(tx, listID, 0)
	if err != nil {
		return nil, nil, err
	}
	allowed := make(map[string]bool, len(approved))
	for _, name := range approved {
		allowed[entryName(name)] = true
	}

	var duplicates []string
	for _, entry := range entries {
		key := entryName(entry.Text)
		if seen[key] && !allowed[key] {
			duplicates = append(duplicates, entry.Text)
			allowed[key] = true
		}
		seen[key] = true
	}
	if len(duplicates) > 0 {
		return nil, duplicates, nil
	}

	items := make([]Item, 0, len(entries))
	for _, entry := range entries {
		var id int64
		err := tx.QueryRow("INSERT INTO items (list_id,text,notes,created_by) VALUES (?,?,?,?) RETURNING id",
			listID, entry.Text, entry.Notes, member.ID).Scan(&id)
		if err != nil {
			return nil, nil, err
		}
		item, err := scanItem(tx.QueryRow(itemQuery+" WHERE i.id=?", id))
		if err != nil {
			return nil, nil, err
		}
		items = append(items, item)
	}
	return items, nil, tx.Commit()
}

func entryName(text string) string { return strings.ToLower(strings.TrimSpace(text)) }

func entryNames(tx *sql.Tx, listID, except int64) (map[string]bool, error) {
	rows, err := tx.Query("SELECT text FROM items WHERE list_id=? AND id<>?", listID, except)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := make(map[string]bool)
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		names[entryName(text)] = true
	}
	return names, rows.Err()
}

func (d *DB) RenameItem(id int64, text string, member Member, approved []string) (*Item, bool, error) {
	tx, err := d.conn.Begin()
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	if err := checkMember(tx, member); err != nil {
		return nil, false, err
	}
	var listID int64
	var previous string
	if err := tx.QueryRow("SELECT list_id,text FROM items WHERE id=?", id).Scan(&listID, &previous); err != nil {
		return nil, false, err
	}
	key := entryName(text)
	if key != entryName(previous) {
		names, err := entryNames(tx, listID, id)
		if err != nil {
			return nil, false, err
		}
		if names[key] && !slices.ContainsFunc(approved, func(name string) bool { return entryName(name) == key }) {
			return nil, true, nil
		}
	}
	if _, err := tx.Exec("UPDATE items SET text=?, modified_by=?, modified_at=CURRENT_TIMESTAMP WHERE id=?", text, member.ID, id); err != nil {
		return nil, false, err
	}
	item, err := scanItem(tx.QueryRow(itemQuery+" WHERE i.id=?", id))
	if err != nil {
		return nil, false, err
	}
	return &item, false, tx.Commit()
}

func (d *DB) DuplicateList(id int64, name string, member Member) error {
	tx, err := d.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkMember(tx, member); err != nil {
		return err
	}
	var copyID int64
	if err := tx.QueryRow("INSERT INTO lists(name) SELECT ? FROM lists WHERE id=? RETURNING id", name, id).Scan(&copyID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
	 INSERT INTO items (list_id,text,notes,created_by)
	 SELECT ?,text,notes,? FROM items WHERE list_id=? ORDER BY id
	`, copyID, member.ID, id); err != nil {
		return err
	}
	return tx.Commit()
}

func likeLiteral(query string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(query)
}

func (d *DB) Suggestions(ctx context.Context, query string) ([]Entry, error) {
	pattern := likeLiteral(query)
	rows, err := d.conn.QueryContext(ctx, `
	 SELECT trim(text), COALESCE(MAX(CASE WHEN length(CAST(notes AS BLOB)) <= 16384 THEN NULLIF(notes,'') END),'')
	 FROM items WHERE length(CAST(text AS BLOB)) <= 1024 AND trim(text) LIKE ? ESCAPE '\'
	 GROUP BY lower(trim(text))
	 ORDER BY (trim(text)=? COLLATE NOCASE) DESC, (trim(text) LIKE ? ESCAPE '\') DESC, COUNT(*) DESC, lower(trim(text))
	 LIMIT 8
	`, "%"+pattern+"%", query, pattern+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		var entry Entry
		if err := rows.Scan(&entry.Text, &entry.Notes); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

type SearchResult struct {
	ListID int64
	ItemID sql.NullInt64
	Name   string
	Text   string
}

func (d *DB) Search(ctx context.Context, query string) ([]SearchResult, error) {
	pattern := "%" + likeLiteral(query) + "%"
	rows, err := d.conn.QueryContext(ctx, `
	 SELECT id,NULL,name,'' FROM lists WHERE name LIKE ?1 ESCAPE '\'
	 UNION ALL
	 SELECT l.id,i.id,l.name,i.text FROM items i JOIN lists l ON l.id=i.list_id
	 WHERE i.text LIKE ?1 ESCAPE '\' OR i.notes LIKE ?1 ESCAPE '\'
	 ORDER BY 2 NULLS FIRST, 1
	 LIMIT 30
	`, pattern)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var results []SearchResult
	for rows.Next() {
		var result SearchResult
		if err := rows.Scan(&result.ListID, &result.ItemID, &result.Name, &result.Text); err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, rows.Err()
}
