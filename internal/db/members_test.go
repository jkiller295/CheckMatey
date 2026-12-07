package db

import (
	"bytes"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func TestAttributionAndProfileBackup(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "profiles.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	alice, err := d.CreateMember("  Alice  ", "en")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := d.CreateMember("Bình", "vi")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateMember(" BÌNH ", "en"); !errors.Is(err, ErrDuplicateMember) {
		t.Fatalf("duplicate: %v", err)
	}
	if err := d.RenameMember(alice, "bình"); !errors.Is(err, ErrDuplicateMember) {
		t.Fatalf("duplicate rename: %v", err)
	}
	p := Preferences{Palette: "graphite", Appearance: "dark", FontSize: "large", Density: "compact", Language: "vi", AvatarColour: "#674EA7"}
	if err := d.SavePreferences(alice, p); err != nil {
		t.Fatal(err)
	}
	list, err := d.CreateList("Test")
	if err != nil {
		t.Fatal(err)
	}
	item, err := d.CreateItem(list.ID, "Coffee", alice)
	if err != nil {
		t.Fatal(err)
	}
	second, err := d.CreateItem(list.ID, "Milk", bob)
	if err != nil {
		t.Fatal(err)
	}
	if edited, err := d.UpdateItemNotes(item.ID, "Keep this note", alice); err != nil || edited.ModifiedByName != "Alice" {
		t.Fatalf("note editor: %+v (%v)", edited, err)
	}
	// Pin this item's completion time to verify redundant completion keeps it.
	if _, err := d.SetItemDone(item.ID, true, bob); err != nil {
		t.Fatal(err)
	}
	if _, err := d.conn.Exec("UPDATE items SET completed_at='2025-01-01 00:00:00' WHERE id=?", item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SetItemDone(item.ID, true, alice); err != nil {
		t.Fatal(err)
	}
	if err := d.SetListDone(list.ID, true, alice); err != nil {
		t.Fatal(err)
	}
	if err := d.RenameMember(alice, "Alicia"); err != nil {
		t.Fatal(err)
	}
	items, err := d.GetItems(list.ID)
	if err != nil || len(items) != 2 || items[0].CreatedByName != "Alicia" || items[0].CompletedByName != "Bình" ||
		items[1].ID != second.ID || items[1].CompletedByName != "Alicia" {
		t.Fatalf("attributed items: %+v (%v)", items, err)
	}
	backup, err := d.ExportBackup()
	if err != nil {
		t.Fatal(err)
	}
	stored := backup.Items[0]
	if stored.CreatedBy == nil || *stored.CreatedBy != alice.ID || stored.CompletedBy == nil ||
		*stored.CompletedBy != bob.ID || stored.CompletedAt == nil || stored.CompletedAt.Year() != 2025 ||
		stored.ModifiedBy == nil || *stored.ModifiedBy != alice.ID || stored.ModifiedAt == nil {
		t.Fatalf("attribution: %+v", stored)
	}
	if result, err := d.SetItemDone(item.ID, false, alice); err != nil || result.Done || result.CompletedByName != "" || result.CreatedByName != "Alicia" {
		t.Fatalf("reopened: %+v (%v)", result, err)
	}
	if err := d.SetListDone(list.ID, false, bob); err != nil {
		t.Fatal(err)
	}
	reset, err := d.ExportBackup()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range reset.Items {
		if it.Done || it.CompletedAt != nil || it.CompletedBy != nil || it.CreatedBy == nil {
			t.Fatalf("reset item: %+v", it)
		}
	}
	data, err := EncodeBackup(backup)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(alice.SelectionKey)) {
		t.Fatal("selection key leaked into export")
	}
	if _, err := d.conn.Exec(`CREATE TRIGGER reject_restore BEFORE INSERT ON items
		WHEN NEW.text = 'Coffee' BEGIN SELECT RAISE(ABORT, 'test restore failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := d.RestoreBackup(data); err == nil {
		t.Fatal("restore did not report the failed insert")
	}
	afterFailure, err := d.ExportBackup()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reset.Lists, afterFailure.Lists) || !reflect.DeepEqual(reset.Items, afterFailure.Items) ||
		!reflect.DeepEqual(reset.Members, afterFailure.Members) {
		t.Fatal("failed restore changed current data or profile selections")
	}
	if _, err := d.conn.Exec("DROP TRIGGER reject_restore"); err != nil {
		t.Fatal(err)
	}
	invalidID := int64(999)
	backup.Items[0].CreatedBy = &invalidID
	invalid, err := EncodeBackup(backup)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.RestoreBackup(invalid); err == nil {
		t.Fatal("restore accepted missing attribution reference")
	}
	if err := d.RestoreBackup(data); err != nil {
		t.Fatal(err)
	}
	if _, err := d.MemberBySelection(alice.SelectionKey); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("old selection survived restore: %v", err)
	}
	if _, err := d.SetItemDone(item.ID, false, alice); !errors.Is(err, ErrStaleMember) {
		t.Fatalf("stale actor write: %v", err)
	}
	restored, err := d.MemberByID(alice.ID)
	if err != nil || restored.Name != "Alicia" || restored.Preferences != p {
		t.Fatalf("restored member: %+v (%v)", restored, err)
	}
	actual, err := d.ExportBackup()
	if err != nil {
		t.Fatal(err)
	}
	expected, err := decodeBackup(data)
	if err != nil {
		t.Fatal(err)
	}
	for i := range actual.Members {
		actual.Members[i].SelectionKey = ""
	}
	if !reflect.DeepEqual(expected.Members, actual.Members) || !reflect.DeepEqual(expected.Items, actual.Items) ||
		!reflect.DeepEqual(expected.Lists, actual.Lists) {
		t.Fatalf("round trip changed data: %+v", actual)
	}
}

func TestAvatarColourValidation(t *testing.T) {
	p := Preferences{Palette: "fresh-mint", Appearance: "system", FontSize: "normal", Density: "comfortable", Language: "en"}
	for _, colour := range []string{"", "red", "#ABC", "#0123456789", "#00Z000", "#1e5fcd"} {
		p.AvatarColour = colour
		if p.Valid() != (colour == "#1e5fcd") {
			t.Errorf("unexpected validation result for %q", colour)
		}
	}
}

func TestRetiredPalettesAndProfileSave(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "retired.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	member, err := d.CreateMember("My Nguyen", "en")
	if err != nil {
		t.Fatal(err)
	}
	for _, palette := range []string{"peach-blossom", "warm-sand", "forest-green", "coral-sunset"} {
		if _, err := d.conn.Exec("UPDATE family_members SET palette=? WHERE id=?", palette, member.ID); err != nil {
			t.Fatal(err)
		}
		current, err := d.MemberBySelection(member.SelectionKey)
		if err != nil || current.Palette != "fresh-mint" {
			t.Fatalf("stored palette %q: %+v, %v", palette, current, err)
		}
		exported, err := d.ExportBackup()
		if err != nil {
			t.Fatal(err)
		}
		exported.Members[0].Palette = palette
		data, err := EncodeBackup(exported)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.RestoreBackup(data); err != nil {
			t.Fatal(err)
		}
		member, err = d.MemberByID(member.ID)
		if err != nil || member.Palette != "fresh-mint" || member.Initials() != "MN" {
			t.Fatalf("restored member: %+v, %v", member, err)
		}
	}
	if err := d.SaveProfile(member, "Mai Nguyen", "vi", "graphite"); err != nil {
		t.Fatal(err)
	}
	saved, err := d.MemberBySelection(member.SelectionKey)
	if err != nil || saved.ID != member.ID || saved.Name != "Mai Nguyen" || saved.Language != "vi" || saved.Palette != "graphite" {
		t.Fatalf("profile save: %+v, %v", saved, err)
	}
}

func TestDefaultPaletteAndInvalidFallback(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "defaults.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	member, err := d.CreateMember("Ocean Default", "en")
	if err != nil || member.Palette != "ocean-blue" || member.AvatarColour != "#175B9C" {
		t.Fatalf("new member defaults: %+v, %v", member, err)
	}
	if _, err := d.conn.Exec("UPDATE family_members SET palette='' WHERE id=?", member.ID); err != nil {
		t.Fatal(err)
	}
	member, err = d.MemberByID(member.ID)
	if err != nil || member.Palette != "ocean-blue" {
		t.Fatalf("invalid palette fallback: %+v, %v", member, err)
	}
}
