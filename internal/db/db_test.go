package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSchemaMigration(t *testing.T) {
	for _, fixture := range []string{"fresh", "before-notes", "with-notes", "phase-1"} {
		t.Run(fixture, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "check list #1.db")
			if fixture != "fresh" {
				conn, err := sql.Open("sqlite3", path)
				if err != nil {
					t.Fatal(err)
				}
				_, err = conn.Exec(`
     CREATE TABLE lists (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, created_at DATETIME DEFAULT CURRENT_TIMESTAMP);
     CREATE TABLE items (id INTEGER PRIMARY KEY AUTOINCREMENT, list_id INTEGER NOT NULL REFERENCES lists(id) ON DELETE CASCADE, text TEXT NOT NULL, done INTEGER NOT NULL DEFAULT 0, created_at DATETIME DEFAULT CURRENT_TIMESTAMP);
     INSERT INTO lists VALUES (7, 'Home', '2024-01-02 03:04:05');
     INSERT INTO items VALUES (9, 7, 'Milk', 1, '2024-01-02 03:04:06');
    `)
				if err != nil {
					conn.Close()
					t.Fatal(err)
				}
				if fixture == "with-notes" || fixture == "phase-1" {
					_, err = conn.Exec("ALTER TABLE items ADD COLUMN notes TEXT NOT NULL DEFAULT ''; UPDATE items SET notes='Oat' WHERE id=9")
					if err != nil {
						conn.Close()
						t.Fatal(err)
					}
				}
				if fixture == "phase-1" {
					if _, err := conn.Exec("CREATE INDEX items_list_done_text ON items (list_id, done, text); PRAGMA user_version=1"); err != nil {
						conn.Close()
						t.Fatal(err)
					}
				}
				if err := conn.Close(); err != nil {
					t.Fatal(err)
				}
			}
			for attempt := 0; attempt < 2; attempt++ {
				d, err := Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer d.Close()
				for pragma, want := range map[string]string{"user_version": "2", "journal_mode": "wal", "foreign_keys": "1", "busy_timeout": "5000"} {
					var got string
					if err := d.conn.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
						t.Fatalf("%s: got %q, want %q (%v)", pragma, got, want, err)
					}
				}
				if fixture != "fresh" {
					items, err := d.GetItems(7)
					wantNote := ""
					if fixture == "with-notes" || fixture == "phase-1" {
						wantNote = "Oat"
					}
					if err != nil || len(items) != 1 || items[0].ID != 9 || !items[0].Done || items[0].Notes != wantNote || items[0].CreatedByName != "" || items[0].CompletedByName != "" || items[0].CreatedAt.Format("2006-01-02 15:04:05") != "2024-01-02 03:04:06" {
						t.Fatalf("legacy item: %+v, %v", items, err)
					}
				}
				var id, parent, unused int
				var plan string
				err = d.conn.QueryRow("EXPLAIN QUERY PLAN SELECT id, list_id, text, done, notes, created_at FROM items WHERE list_id=? ORDER BY done ASC, text ASC", 7).Scan(&id, &parent, &unused, &plan)
				if err != nil || !strings.Contains(plan, "items_list_done_text") {
					t.Fatalf("query plan: %q, %v", plan, err)
				}
				t.Log(plan)
				if err := d.Close(); err != nil {
					t.Fatal(err)
				}
			}
			snapshots, err := filepath.Glob(filepath.Join(filepath.Dir(path), "checklist-before-migration-*.db"))
			want := 1
			if fixture == "fresh" {
				want = 0
			}
			if err != nil || len(snapshots) != want {
				t.Fatalf("migration snapshots: %v, %v", snapshots, err)
			}
			if want == 1 {
				snapshot, err := sql.Open("sqlite3", snapshots[0])
				if err != nil {
					t.Fatal(err)
				}
				defer snapshot.Close()
				wantVersion := 0
				if fixture == "phase-1" {
					wantVersion = 1
				}
				var version int
				if err := snapshot.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != wantVersion {
					t.Fatalf("migration snapshot schema: %d, %v", version, err)
				}
				var text string
				if err := snapshot.QueryRow("SELECT text FROM items WHERE id=9").Scan(&text); err != nil || text != "Milk" {
					t.Fatalf("migration snapshot item: %q, %v", text, err)
				}
			}
		})
	}
}

func TestCRUDAndLegacyRestore(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "checklist.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	member, err := d.CreateMember("Test", "en")
	if err != nil {
		t.Fatal(err)
	}
	list, err := d.CreateList("Home")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.RenameList(list.ID, "Shopping"); err != nil {
		t.Fatal(err)
	}
	item, err := d.CreateItem(list.ID, "Milk", member)
	if err != nil {
		t.Fatal(err)
	}
	item, err = d.UpdateItem(item.ID, "Oat milk", member)
	if err != nil {
		t.Fatal(err)
	}
	item, err = d.UpdateItemNotes(item.ID, "Aisle 4", member)
	if err != nil {
		t.Fatal(err)
	}
	item, err = d.SetItemDone(item.ID, true, member)
	if err != nil || !item.Done {
		t.Fatalf("complete: %+v, %v", item, err)
	}
	if err := d.SetListDone(list.ID, false, member); err != nil {
		t.Fatal(err)
	}
	list, err = d.GetList(list.ID)
	if err != nil || list.Name != "Shopping" || list.ItemCount != 1 || list.DoneCount != 0 {
		t.Fatalf("list: %+v, %v", list, err)
	}
	if err := d.SetListDone(list.ID, true, member); err != nil {
		t.Fatal(err)
	}
	before, err := d.ExportBackup()
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Items) != 1 || before.Items[0].Text != "Oat milk" || before.Items[0].Notes != "Aisle 4" || !before.Items[0].Done {
		t.Fatalf("export: %+v", before.Items)
	}

	legacy := `{"version":1,"lists":[{"id":27,"name":"Restored","createdAt":"2024-01-02T03:04:05Z"}],"items":[{"id":39,"listId":27,"text":"Rice","done":true,"createdAt":"2024-01-02T03:04:06Z"}]}`
	if err := d.RestoreBackup([]byte(legacy)); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(filepath.Dir(d.path), "checklist-before-restore-*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("restore snapshot: %v, %v", files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var snapshot BackupFile
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snapshot.Items, before.Items) || !reflect.DeepEqual(snapshot.Lists, before.Lists) {
		t.Fatalf("incorrect restore snapshot: %+v", snapshot)
	}
	if err := d.RestoreBackup([]byte(strings.Replace(legacy, `"listId":27`, `"listId":28`, 1))); err == nil {
		t.Fatal("orphan should fail restore")
	}
	if err := d.RestoreBackup([]byte(`{"version":1}`)); err == nil {
		t.Fatal("missing collections should fail restore")
	}
	items, err := d.GetItems(27)
	if err != nil || len(items) != 1 || items[0].ID != 39 || items[0].Text != "Rice" || items[0].Notes != "" || !items[0].Done || items[0].CreatedAt.Format("2006-01-02T15:04:05Z") != "2024-01-02T03:04:06Z" {
		t.Fatalf("restored: %+v, %v", items, err)
	}
	if err := d.ClearChecked(27); err != nil {
		t.Fatal(err)
	}
	item, err = d.CreateItem(27, "Tea", member)
	if err != nil || item.ID <= 39 {
		t.Fatalf("item after restore: %+v, %v", item, err)
	}
	if err := d.DeleteItem(item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateItem(27, "Coffee", member); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteList(27); err != nil {
		t.Fatal(err)
	}
	if items, err := d.GetItems(27); err != nil || len(items) != 0 {
		t.Fatalf("cascade: %+v, %v", items, err)
	}
	if err := d.RestoreBackup(raw); err != nil {
		t.Fatal(err)
	}
	after, err := d.ExportBackup()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.Lists, after.Lists) || !reflect.DeepEqual(before.Items, after.Items) {
		t.Fatalf("round trip changed data: %+v", after)
	}
}

func BenchmarkListRead(b *testing.B) {
	d, err := Open(filepath.Join(b.TempDir(), "benchmark.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer d.Close()
	member, err := d.CreateMember("Benchmark", "en")
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		l, err := d.CreateList(fmt.Sprint(i))
		if err != nil {
			b.Fatal(err)
		}
		for j := 0; j < 100; j++ {
			if _, err := d.CreateItem(l.ID, fmt.Sprint(j), member); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := d.GetItems(1); err != nil {
			b.Fatal(err)
		}
	}
}
