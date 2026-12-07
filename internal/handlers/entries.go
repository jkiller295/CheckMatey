package handlers

import (
	"checklist/internal/db"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxEntries = 100

func validText(s string, limit int) bool {
	return s != "" && len(s) <= limit && utf8.ValidString(s)
}

func (s *Server) handleEntries(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var entries []db.Entry
	if r.PostForm.Has("lines") {
		for line := range strings.SplitSeq(r.PostForm.Get("lines"), "\n") {
			text := strings.TrimSpace(line)
			if text == "" {
				continue
			}
			if len(entries) == maxEntries || !validText(text, 1024) {
				http.Error(w, s.t(r, "invalid_entries"), http.StatusBadRequest)
				return
			}
			entries = append(entries, db.Entry{Text: text})
		}
	} else {
		text := strings.TrimSpace(r.PostForm.Get("text"))
		notes := r.PostForm.Get("notes")
		if !validText(text, 1024) || len(notes) > 16<<10 || !utf8.ValidString(notes) {
			http.Error(w, s.t(r, "invalid_entries"), http.StatusBadRequest)
			return
		}
		entries = append(entries, db.Entry{Text: text, Notes: notes})
	}
	if len(entries) == 0 || len(r.PostForm["allow_duplicate"]) > maxEntries {
		http.Error(w, s.t(r, "invalid_entries"), http.StatusBadRequest)
		return
	}
	items, duplicates, err := s.DB.AddEntries(id, selected(r), entries, r.PostForm["allow_duplicate"])
	if err != nil {
		databaseError(w, err)
		return
	}
	if len(duplicates) > 0 {
		writeDuplicates(w, duplicates)
		return
	}
	w.Header().Set("X-Items-Added", strconv.Itoa(len(items)))
	if len(items) == 1 {
		s.publishItem(r, "item", id, items[0].ID)
	} else {
		s.publish(r, "item", id)
	}
	s.render(w, "new-items", map[string]any{"T": func(key string) string { return s.t(r, key) }, "Items": items})
}

func (s *Server) handleDuplicateList(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	name := strings.TrimSpace(r.PostForm.Get("name"))
	if !validText(name, 1024) {
		http.Error(w, s.t(r, "invalid_entries"), http.StatusBadRequest)
		return
	}
	if err := s.DB.DuplicateList(id, name, selected(r)); err != nil {
		databaseError(w, err)
		return
	}
	s.publish(r, "list", 0)
	s.renderListGrid(w, r)
}

func (s *Server) handleSuggestions(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if !validText(query, 1024) {
		http.Error(w, "invalid query", http.StatusBadRequest)
		return
	}
	entries, err := s.DB.Suggestions(r.Context(), query)
	if err != nil {
		databaseError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(entries)
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		return
	}
	if !validText(query, 1024) {
		http.Error(w, "invalid query", http.StatusBadRequest)
		return
	}
	results, err := s.DB.Search(r.Context(), query)
	if err != nil {
		databaseError(w, err)
		return
	}
	s.render(w, "search-results", map[string]any{"T": func(key string) string { return s.t(r, key) }, "Results": results})
}

func writeDuplicates(w http.ResponseWriter, names []string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	_ = json.NewEncoder(w).Encode(names)
}
