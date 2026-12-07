package handlers

import (
	"bytes"
	"checklist/internal/db"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type Server struct {
	DB     *db.DB
	Tmpls  *template.Template
	events broadcaster
	undoMu sync.Mutex
	undo   map[string]deletedItem
}

// ─── helpers ────────────────────────────────────────────────────────────────

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	s.renderStatus(w, http.StatusOK, name, data)
}

func (s *Server) renderStatus(w http.ResponseWriter, status int, name string, data any) {
	var page bytes.Buffer
	if err := s.Tmpls.ExecuteTemplate(&page, name, data); err != nil {
		log.Printf("template %s: %v", name, err)
		http.Error(w, "render error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, err := page.WriteTo(w); err != nil {
		log.Printf("write template %s: %v", name, err)
	}
}

func databaseError(w http.ResponseWriter, err error) {
	if errors.Is(err, db.ErrStaleMember) {
		http.Error(w, "profile selection changed", http.StatusConflict)
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	log.Printf("database operation: %v", err)
	http.Error(w, "database operation failed", http.StatusInternalServerError)
}

// ─── routes ──────────────────────────────────────────────────────────────────

func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /events", s.handleEvents)
	mux.HandleFunc("GET /lists/grid", s.renderListGrid)
	mux.HandleFunc("GET /lists/{id}/live", validateRequest(s.renderLiveList))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := s.DB.Ping(ctx); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /profiles", s.handleProfiles)
	mux.HandleFunc("POST /profiles", validateRequest(s.handleCreateMember))
	mux.HandleFunc("POST /profiles/select", validateRequest(s.handleSelectMember))
	mux.HandleFunc("GET /settings/profile", s.handleProfileSettings)
	mux.HandleFunc("POST /settings/profile", validateRequest(s.handleSaveProfile))
	mux.HandleFunc("POST /settings/profile/name", validateRequest(s.handleRenameMember))
	mux.HandleFunc("POST /settings/profile/preferences", validateRequest(s.handlePreferences))
	mux.HandleFunc("POST /lang", validateRequest(s.handleLang))

	mux.HandleFunc("GET /", validateRequest(s.handleHome))
	mux.HandleFunc("POST /lists", validateRequest(s.handleCreateList))
	mux.HandleFunc("DELETE /lists/{id}", validateRequest(s.handleDeleteList))
	mux.HandleFunc("PUT /lists/{id}", validateRequest(s.handleRenameList))

	mux.HandleFunc("POST /lists/{id}/duplicate", validateRequest(s.handleDuplicateList))
	mux.HandleFunc("GET /suggestions", s.handleSuggestions)
	mux.HandleFunc("GET /search", s.handleSearch)

	mux.HandleFunc("GET /lists/{id}", validateRequest(s.handleListPage))
	mux.HandleFunc("GET /lists/{id}/{slug}", validateRequest(s.handleListPage))
	mux.HandleFunc("GET /lists/{id}/stats", validateRequest(s.handleListStats))
	mux.HandleFunc("POST /lists/{id}/items", validateRequest(s.handleEntries))
	mux.HandleFunc("PATCH /items/{id}/completion", validateRequest(s.handleSetItemDone))
	mux.HandleFunc("PUT /items/{id}", validateRequest(s.handleUpdateItem))
	mux.HandleFunc("PATCH /items/{id}/notes", validateRequest(s.handleUpdateItemNotes))
	mux.HandleFunc("DELETE /items/{id}", validateRequest(s.handleDeleteItem))
	mux.HandleFunc("POST /lists/{id}/undo", validateRequest(s.handleUndoItem))
	mux.HandleFunc("DELETE /lists/{id}/checked", validateRequest(s.handleClearChecked))
	mux.HandleFunc("POST /lists/{id}/check-all", validateRequest(s.handleCheckAll))
	mux.HandleFunc("POST /lists/{id}/uncheck-all", validateRequest(s.handleUncheckAll))

	mux.HandleFunc("GET /settings/backups", validateRequest(s.handleBackupRestorePage))
	mux.HandleFunc("GET /backup", validateRequest(s.handleBackup))
	mux.HandleFunc("POST /restore", validateRequest(s.handleRestore))
}

// validateRequest checks route IDs and parses bounded form bodies before handlers read them.
func validateRequest(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if raw := r.PathValue("id"); raw != "" {
			if id, err := strconv.ParseInt(raw, 10, 64); err != nil || id <= 0 {
				http.Error(w, "invalid ID", http.StatusBadRequest)
				return
			}
		}
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if r.URL.Path != "/restore" {
				const maxForm = 128 << 10
				if r.ContentLength > maxForm {
					http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
					return
				}
				if r.ContentLength != 0 {
					mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
					if err != nil || mediaType != "application/x-www-form-urlencoded" || r.Method == http.MethodDelete {
						http.Error(w, "unsupported form body", http.StatusUnsupportedMediaType)
						return
					}
				}
				r.Body = http.MaxBytesReader(w, r.Body, maxForm)
				if err := r.ParseForm(); err != nil {
					var tooLarge *http.MaxBytesError
					if errors.As(err, &tooLarge) {
						http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
					} else {
						http.Error(w, "invalid form", http.StatusBadRequest)
					}
					return
				}
			}
		}
		next(w, r)
	}
}

// ─── lists ───────────────────────────────────────────────────────────────────

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	lists, err := s.DB.GetLists()
	if err != nil {
		databaseError(w, err)
		return
	}
	s.render(w, "home-page", map[string]any{
		"Member":   selected(r),
		"Overview": true,
		"T":        func(k string) string { return s.t(r, k) },
		"Lang":     s.lang(r),
		"Lists":    lists,
	})
}

func (s *Server) handleCreateList(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PostForm.Get("name"))
	if name == "" || len(name) > 1024 || !utf8.ValidString(name) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	list, err := s.DB.CreateList(name)
	if err != nil {
		databaseError(w, err)
		return
	}
	s.publish(r, "list", list.ID)
	s.renderListGrid(w, r)
}

func (s *Server) renderListGrid(w http.ResponseWriter, r *http.Request) {
	lists, err := s.DB.GetLists()
	if err != nil {
		databaseError(w, err)
		return
	}

	s.render(w, "list-grid.html", map[string]any{
		"T":     func(k string) string { return s.t(r, k) },
		"Lang":  s.lang(r),
		"Lists": lists,
	})
}

func (s *Server) handleDeleteList(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.DB.DeleteList(id); err != nil {
		databaseError(w, err)
		return
	}
	s.publish(r, "list", id)
	s.renderListGrid(w, r)
}

func (s *Server) handleRenameList(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	name := strings.TrimSpace(r.PostForm.Get("name"))
	if name == "" || len(name) > 1024 || !utf8.ValidString(name) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if err := s.DB.RenameList(id, name); err != nil {
		databaseError(w, err)
		return
	}
	s.publish(r, "list", id)
	list, err := s.DB.GetList(id)
	if err != nil {
		databaseError(w, err)
		return
	}
	s.render(w, "list-card.html", map[string]any{
		"T":    func(k string) string { return s.t(r, k) },
		"Lang": s.lang(r),
		"List": list,
	})
}

// ─── items ────────────────────────────────────────────────────────────────────

func (s *Server) handleListPage(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	list, err := s.DB.GetList(id)
	if err != nil {
		databaseError(w, err)
		return
	}
	items, err := s.DB.GetItems(id)
	if err != nil {
		databaseError(w, err)
		return
	}
	s.render(w, "list-page", map[string]any{
		"DraftScope": fmt.Sprintf("%x", sha256.Sum256([]byte(selected(r).SelectionKey))),
		"Member":     selected(r),
		"T":          func(k string) string { return s.t(r, k) },
		"Lang":       s.lang(r),
		"List":       list,
		"Items":      items,
	})
}

func (s *Server) handleSetItemDone(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	done := r.PostForm.Get("done")
	if done != "0" && done != "1" {
		http.Error(w, "invalid completion state", http.StatusBadRequest)
		return
	}
	item, err := s.DB.SetItemDone(id, done == "1", selected(r))
	if err != nil {
		databaseError(w, err)
		return
	}
	s.publishItem(r, "item", item.ListID, item.ID)
	s.render(w, "item-row.html", map[string]any{
		"T":    func(k string) string { return s.t(r, k) },
		"Lang": s.lang(r),
		"Item": item,
	})
}

func (s *Server) handleUpdateItem(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	text := strings.TrimSpace(r.PostForm.Get("text"))
	if text == "" || len(text) > 1024 || !utf8.ValidString(text) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	item, duplicate, err := s.DB.RenameItem(id, text, selected(r), r.PostForm["allow_duplicate"])
	if duplicate {
		writeDuplicates(w, []string{text})
		return
	}
	if err != nil {
		databaseError(w, err)
		return
	}
	s.publishItem(r, "item", item.ListID, item.ID)
	s.render(w, "item-row.html", map[string]any{
		"T":    func(k string) string { return s.t(r, k) },
		"Lang": s.lang(r),
		"Item": item,
	})
}

func (s *Server) handleUpdateItemNotes(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	notes := r.PostForm.Get("notes")
	if !r.PostForm.Has("notes") || len(notes) > 16<<10 || !utf8.ValidString(notes) {
		http.Error(w, "invalid notes", http.StatusBadRequest)
		return
	}
	var item *db.Item
	var err error
	if r.PostForm.Has("previous") {
		item, err = s.DB.UpdateNotesFrom(id, notes, r.PostForm.Get("previous"), selected(r))
		if errors.Is(err, sql.ErrNoRows) {
			current, readErr := s.DB.ItemNotes(id)
			if readErr != nil {
				databaseError(w, readErr)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]string{"notes": current})
			return
		}
	} else {
		item, err = s.DB.UpdateItemNotes(id, notes, selected(r))
	}
	if err != nil {
		databaseError(w, err)
		return
	}
	s.publishItem(r, "item", item.ListID, item.ID)
	if r.Header.Get("Accept") == "application/json" {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]string{"editor": item.ModifiedByName}); err != nil {
			log.Printf("write note attribution: %v", err)
		}
		return
	}

	s.render(w, "item-row.html", map[string]any{
		"T":    func(k string) string { return s.t(r, k) },
		"Lang": s.lang(r),
		"Item": item,
	})
}

func (s *Server) handleClearChecked(w http.ResponseWriter, r *http.Request) {
	listID, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.DB.ClearChecked(listID); err != nil {
		databaseError(w, err)
		return
	}
	s.publish(r, "item", listID)
	// Return updated item list
	items, err := s.DB.GetItems(listID)
	if err != nil {
		databaseError(w, err)
		return
	}
	list, err := s.DB.GetList(listID)
	if err != nil {
		databaseError(w, err)
		return
	}
	s.render(w, "item-list.html", map[string]any{
		"T":     func(k string) string { return s.t(r, k) },
		"Lang":  s.lang(r),
		"List":  list,
		"Items": items,
	})
}

func (s *Server) handleListStats(w http.ResponseWriter, r *http.Request) {
	listID, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	list, err := s.DB.GetList(listID)
	if err != nil {
		databaseError(w, err)
		return
	}
	s.render(w, "list-stats-update", map[string]any{
		"T":    func(k string) string { return s.t(r, k) },
		"Lang": s.lang(r),
		"List": list,
	})
}

func (s *Server) handleCheckAll(w http.ResponseWriter, r *http.Request) {
	s.setListDone(w, r, true)
}

func (s *Server) handleUncheckAll(w http.ResponseWriter, r *http.Request) {
	s.setListDone(w, r, false)
}

func (s *Server) setListDone(w http.ResponseWriter, r *http.Request, done bool) {
	listID, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.DB.SetListDone(listID, done, selected(r)); err != nil {
		databaseError(w, err)
		return
	}
	list, err := s.DB.GetList(listID)
	if err != nil {
		databaseError(w, err)
		return
	}
	s.publish(r, "item", listID)
	data := map[string]any{"T": func(k string) string { return s.t(r, k) }, "Lang": s.lang(r), "List": list}
	if r.PostForm.Get("view") == "card" {
		s.render(w, "list-card.html", data)
		return
	}
	items, err := s.DB.GetItems(listID)
	if err != nil {
		databaseError(w, err)
		return
	}
	data["Items"] = items
	s.render(w, "item-list.html", data)
}

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	backup, err := s.DB.ExportBackup()
	if err != nil {
		databaseError(w, err)
		return
	}

	data, err := db.EncodeBackup(backup)
	if errors.Is(err, db.ErrBackupTooLarge) {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if err != nil {
		databaseError(w, err)
		return
	}
	filename := "checklist-backup-" + time.Now().Format("20060102-150405") + ".json"
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	if _, err = w.Write(data); err != nil {
		log.Printf("write backup: %v", err)
	}
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	const maxBackup = db.MaxBackupBytes
	r.Body = http.MaxBytesReader(w, r.Body, maxBackup+(64<<10))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "upload too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid upload", http.StatusBadRequest)
		}
		return
	}
	defer r.MultipartForm.RemoveAll()
	file, _, err := r.FormFile("backup")
	if err != nil {
		http.Error(w, "missing backup file", http.StatusBadRequest)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBackup+1))
	if err != nil {
		http.Error(w, "failed to read upload", http.StatusBadRequest)
		return
	}
	if len(data) > maxBackup {
		http.Error(w, "upload too large", http.StatusRequestEntityTooLarge)
		return
	}
	s.undoMu.Lock()
	err = s.DB.RestoreBackup(data)
	if err == nil {
		clear(s.undo)
	}
	s.undoMu.Unlock()
	if err != nil {
		log.Printf("restore: %v", err)
		http.Error(w, "restore failed", http.StatusBadRequest)
		return
	}
	s.publish(r, "restore", 0)

	// Version 2 restores rotate browser selections, including when IDs are reused.
	if _, err := s.DB.MemberBySelection(selected(r).SelectionKey); errors.Is(err, sql.ErrNoRows) {
		setSelection(w, r, "")
		redirect(w, r, "/profiles")
		return
	}
	redirect(w, r, "/")
}
func (s *Server) handleBackupRestorePage(w http.ResponseWriter, r *http.Request) {
	s.render(w, "backup-restore", map[string]any{
		"Member": selected(r),
		"T":      func(k string) string { return s.t(r, k) },
		"Lang":   s.lang(r),
	})
}
