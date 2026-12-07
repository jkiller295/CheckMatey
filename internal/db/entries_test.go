package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestPhase4Entries(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "phase4.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	m, err := d.CreateMember("Alex", "en")
	if err != nil {
		t.Fatal(err)
	}
	list, err := d.CreateList("Friday % Groceries")
	if err != nil {
		t.Fatal(err)
	}
	entries := []Entry{{Text: "Milk", Notes: "Aisle 4"}, {Text: "MILK"}}
	items, duplicates, err := d.AddEntries(list.ID, m, entries, nil)
	if err != nil || len(items) != 0 || len(duplicates) != 1 {
		t.Fatalf("intra-batch duplicate: %v %v %v", items, duplicates, err)
	}
	stored, err := d.GetItems(list.ID)
	if err != nil || len(stored) != 0 {
		t.Fatalf("partial batch: %v %v", stored, err)
	}
	items, duplicates, err = d.AddEntries(list.ID, m, entries, duplicates)
	if err != nil || len(duplicates) != 0 || len(items) != 2 || items[0].CreatedByName != "Alex" {
		t.Fatalf("approved batch: %v %v %v", items, duplicates, err)
	}
	item := items[0]
	if _, err := d.conn.Exec(`CREATE TRIGGER refuse_entry BEFORE INSERT ON items
		WHEN NEW.text='Refused' BEGIN SELECT RAISE(ABORT,'test rollback'); END`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.AddEntries(list.ID, m, []Entry{{Text: "First"}, {Text: "Refused"}}, nil); err == nil {
		t.Fatal("batch accepted a failed insert")
	}
	stored, err = d.GetItems(list.ID)
	if err != nil || len(stored) != 2 {
		t.Fatalf("failed insert left a partial batch: %v %v", stored, err)
	}
	third, err := d.CreateItem(list.ID, "Lemons", m)
	if err != nil {
		t.Fatal(err)
	}
	if renamed, duplicate, err := d.RenameItem(third.ID, "mIlK", m, nil); err != nil || !duplicate || renamed != nil {
		t.Fatalf("rename should warn: %v %v %v", renamed, duplicate, err)
	}
	if renamed, duplicate, err := d.RenameItem(third.ID, "mIlK", m, []string{"mIlK"}); err != nil || duplicate || renamed.Text != "mIlK" {
		t.Fatalf("approved rename failed: %v %v %v", renamed, duplicate, err)
	}
	if err := d.DeleteItem(third.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SetItemDone(item.ID, true, m); err != nil {
		t.Fatal(err)
	}
	_, duplicates, err = d.AddEntries(list.ID, m, []Entry{{Text: "milk"}}, nil)
	if err != nil || len(duplicates) != 1 {
		t.Fatalf("existing duplicate: %v %v", duplicates, err)
	}

	suggestions, err := d.Suggestions(context.Background(), "mil")
	if err != nil || len(suggestions) != 1 || suggestions[0].Notes != "Aisle 4" {
		t.Fatalf("suggestions: %v %v", suggestions, err)
	}
	for _, q := range []string{"Aisle 4", "%"} {
		result, err := d.Search(context.Background(), q)
		if err != nil || len(result) != 1 || result[0].ListID != list.ID {
			t.Fatalf("search %q: %v %v", q, result, err)
		}
	}
	another, err := d.CreateMember("Mai", "vi")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.DuplicateList(list.ID, "Friday copy", another); err != nil {
		t.Fatal(err)
	}
	lists, err := d.GetLists()
	if err != nil {
		t.Fatal(err)
	}
	var copied []Item
	for _, l := range lists {
		if l.Name == "Friday copy" {
			copied, err = d.GetItems(l.ID)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(copied) != 2 {
		t.Fatalf("copied items: %v", copied)
	}
	for _, it := range copied {
		if it.Done || it.CompletedByName != "" || it.CreatedByName != "Mai" || it.ID == item.ID {
			t.Fatalf("copy attribution: %v", it)
		}
		if it.Text == "Milk" && it.Notes != "Aisle 4" {
			t.Fatalf("copy notes: %v", it)
		}
	}

	if _, err := d.UpdateNotesFrom(item.ID, "draft", "stale", m); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("stale note accepted: %v", err)
	}
	if _, err := d.UpdateNotesFrom(item.ID, "next", "Aisle 4", m); err != nil {
		t.Fatal(err)
	}
	deleted, err := d.TakeItem(item.ID, m)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := d.RestoreItem(deleted, m)
	if err != nil || restored.ID != item.ID || restored.Notes != "next" || !restored.Done || restored.CompletedByName != "Alex" || restored.CreatedByName != "Alex" || !restored.CreatedAt.Equal(item.CreatedAt) {
		t.Fatalf("undo: %v %v", restored, err)
	}
}
