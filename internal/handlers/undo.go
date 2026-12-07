package handlers

import (
	"checklist/internal/db"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type deletedItem struct {
	item    db.BackupItem
	profile string
	expires time.Time
}

func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	member := selected(r)
	s.undoMu.Lock()
	defer s.undoMu.Unlock()
	item, err := s.DB.TakeItem(id, member)
	if err != nil {
		databaseError(w, err)
		return
	}
	s.publishItem(r, "item", item.ListID, item.ID)
	now := time.Now()
	if s.undo == nil {
		s.undo = make(map[string]deletedItem)
	}
	var oldest string
	for key, saved := range s.undo {
		if !now.Before(saved.expires) {
			delete(s.undo, key)
			continue
		}
		if oldest == "" || saved.expires.Before(s.undo[oldest].expires) {
			oldest = key
		}
	}
	if len(s.undo) >= 64 {
		delete(s.undo, oldest)
	}
	key := rand.Text()
	s.undo[key] = deletedItem{item: item, profile: member.SelectionKey, expires: now.Add(5 * time.Second)}
	event, _ := json.Marshal(map[string]map[string]string{"item-deleted": {"key": key, "name": url.QueryEscape(item.Text)}})
	w.Header().Set("HX-Trigger", string(event))
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleUndoItem(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	key := r.PostForm.Get("key")
	member := selected(r)
	s.undoMu.Lock()
	defer s.undoMu.Unlock()
	deleted, ok := s.undo[key]
	if !ok || deleted.profile != member.SelectionKey || deleted.item.ListID != id || !time.Now().Before(deleted.expires) {
		http.Error(w, "undo unavailable", http.StatusNotFound)
		return
	}
	item, err := s.DB.RestoreItem(deleted.item, member)
	if err != nil {
		databaseError(w, err)
		return
	}
	delete(s.undo, key)
	s.publishItem(r, "item", id, item.ID)
	s.render(w, "item-row.html", map[string]any{"T": func(key string) string { return s.t(r, key) }, "Item": item})
}
