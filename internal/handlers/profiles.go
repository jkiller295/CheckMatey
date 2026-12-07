package handlers

import (
	"checklist/internal/db"
	"checklist/internal/i18n"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const profileCookie = "checklist_profile"

type selectedMemberKey struct{}

func selected(r *http.Request) db.Member {
	m, _ := r.Context().Value(selectedMemberKey{}).(db.Member)
	return m
}

func preferenceCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

func setSelection(w http.ResponseWriter, r *http.Request, key string) {
	age := 365 * 24 * 60 * 60
	if key == "" {
		age = -1
	}
	preferenceCookie(w, r, profileCookie, key, age)
}

func (s *Server) ProfileMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, "/static/") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if c, err := r.Cookie(profileCookie); err == nil {
			if len(c.Value) > 0 && len(c.Value) <= 128 {
				m, err := s.DB.MemberBySelection(c.Value)
				if err == nil {
					next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), selectedMemberKey{}, m)))
					return
				}
				if !errors.Is(err, sql.ErrNoRows) {
					databaseError(w, err)
					return
				}
			}
			setSelection(w, r, "")
		}
		switch r.URL.Path {
		case "/profiles", "/profiles/select", "/lang":
			next.ServeHTTP(w, r)
		case "/events":
			w.WriteHeader(http.StatusNoContent)
		default:
			redirect(w, r, "/profiles")
		}
	})
}

func redirect(w http.ResponseWriter, r *http.Request, path string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", path)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, path, http.StatusSeeOther)
}

func (s *Server) lang(r *http.Request) string {
	if m := selected(r); m.ID != 0 {
		return m.Language
	}
	if c, err := r.Cookie("lang"); err == nil && i18n.ValidLang(c.Value) {
		return i18n.Normalize(c.Value)
	}
	for part := range strings.SplitSeq(r.Header.Get("Accept-Language"), ",") {
		tag, _, _ := strings.Cut(part, ";")
		if i18n.ValidLang(tag) {
			return i18n.Normalize(tag)
		}
	}
	return "en"
}

func (s *Server) t(r *http.Request, key string) string { return i18n.T(s.lang(r), key) }

func (s *Server) handleProfiles(w http.ResponseWriter, r *http.Request) {
	s.renderProfiles(w, r, http.StatusOK, "")
}

func (s *Server) renderProfiles(w http.ResponseWriter, r *http.Request, status int, message string) {
	members, err := s.DB.Members()
	if err != nil {
		databaseError(w, err)
		return
	}
	s.renderStatus(w, status, "profiles.html", map[string]any{
		"Lang": s.lang(r), "T": func(key string) string { return s.t(r, key) },
		"Member": selected(r), "Members": members, "Error": message,
	})
}

func (s *Server) handleCreateMember(w http.ResponseWriter, r *http.Request) {
	m, err := s.DB.CreateMember(r.PostForm.Get("name"), s.lang(r))
	switch {
	case errors.Is(err, db.ErrMemberName):
		s.renderProfiles(w, r, http.StatusBadRequest, s.t(r, "invalid_member_name"))
	case errors.Is(err, db.ErrDuplicateMember):
		s.renderProfiles(w, r, http.StatusConflict, s.t(r, "duplicate_member_name"))
	case err != nil:
		databaseError(w, err)
	default:
		setSelection(w, r, m.SelectionKey)
		redirect(w, r, "/")
	}
}

func (s *Server) handleSelectMember(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PostForm.Get("member"), 10, 64)
	if err != nil || id <= 0 {
		s.renderProfiles(w, r, http.StatusBadRequest, s.t(r, "unknown_member"))
		return
	}
	m, err := s.DB.MemberByID(id)
	if errors.Is(err, sql.ErrNoRows) {
		s.renderProfiles(w, r, http.StatusNotFound, s.t(r, "unknown_member"))
		return
	}
	if err != nil {
		databaseError(w, err)
		return
	}
	setSelection(w, r, m.SelectionKey)
	redirect(w, r, "/")
}

func (s *Server) handleProfileSettings(w http.ResponseWriter, r *http.Request) {
	s.renderProfileSettings(w, r, http.StatusOK, "")
}

func (s *Server) renderProfileSettings(w http.ResponseWriter, r *http.Request, status int, message string) {
	s.renderStatus(w, status, "profile-settings.html", map[string]any{
		"Lang": s.lang(r), "T": func(key string) string { return s.t(r, key) },
		"Member": selected(r), "Error": message,
		"Palettes": db.Palettes, "Languages": db.Languages,
	})
}

func (s *Server) handleSaveProfile(w http.ResponseWriter, r *http.Request) {
	oldName := selected(r).Name
	language, palette := r.PostForm.Get("language"), r.PostForm.Get("palette")
	if !slices.Contains(db.Languages, language) || !slices.Contains(db.Palettes, palette) {
		s.renderProfileSettings(w, r, http.StatusBadRequest, s.t(r, "invalid_preferences"))
		return
	}
	err := s.DB.SaveProfile(selected(r), r.PostForm.Get("name"), language, palette)
	switch {
	case errors.Is(err, db.ErrMemberName):
		s.renderProfileSettings(w, r, http.StatusBadRequest, s.t(r, "invalid_member_name"))
	case errors.Is(err, db.ErrDuplicateMember):
		s.renderProfileSettings(w, r, http.StatusConflict, s.t(r, "duplicate_member_name"))
	case err != nil:
		databaseError(w, err)
	default:
		if oldName != strings.TrimSpace(r.PostForm.Get("name")) {
			s.publish(r, "profile", 0)
		}
		redirect(w, r, "/settings/profile")
	}
}

func (s *Server) handleRenameMember(w http.ResponseWriter, r *http.Request) {
	err := s.DB.RenameMember(selected(r), r.PostForm.Get("name"))
	switch {
	case errors.Is(err, db.ErrMemberName):
		s.renderProfileSettings(w, r, http.StatusBadRequest, s.t(r, "invalid_member_name"))
	case errors.Is(err, db.ErrDuplicateMember):
		s.renderProfileSettings(w, r, http.StatusConflict, s.t(r, "duplicate_member_name"))
	case err != nil:
		databaseError(w, err)
	default:
		s.publish(r, "profile", 0)
		redirect(w, r, "/settings/profile")
	}
}

func (s *Server) handlePreferences(w http.ResponseWriter, r *http.Request) {
	p := db.Preferences{Palette: r.PostForm.Get("palette"), Appearance: r.PostForm.Get("appearance"),
		FontSize: r.PostForm.Get("font_size"), Density: r.PostForm.Get("density"), Language: r.PostForm.Get("language"),
		AvatarColour: strings.ToUpper(r.PostForm.Get("avatar_colour"))}
	if !p.Valid() {
		s.renderProfileSettings(w, r, http.StatusBadRequest, s.t(r, "invalid_preferences"))
		return
	}
	if err := s.DB.SavePreferences(selected(r), p); err != nil {
		databaseError(w, err)
		return
	}
	redirect(w, r, "/settings/profile")
}

func (s *Server) handleLang(w http.ResponseWriter, r *http.Request) {
	lang := r.PostForm.Get("lang")
	if lang != "en" && lang != "vi" {
		http.Error(w, "invalid language", http.StatusBadRequest)
		return
	}
	if m := selected(r); m.ID != 0 {
		if err := s.DB.SaveLanguage(m, lang); err != nil {
			databaseError(w, err)
			return
		}
	} else {
		preferenceCookie(w, r, "lang", lang, 365*24*60*60)
	}
	path := "/profiles"
	if from, err := url.Parse(r.Referer()); err == nil && from.Host == r.Host &&
		strings.HasPrefix(from.EscapedPath(), "/") && !strings.HasPrefix(from.EscapedPath(), "//") {
		path = from.EscapedPath()
	}
	redirect(w, r, path)
}
