package handlers

import (
	"bytes"
	"checklist/internal/db"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestFoundationRequests(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	member, err := database.CreateMember("Test", "en")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: database}
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)
	handler := http.NewCrossOriginProtection().Handler(s.ProfileMiddleware(mux))
	for _, tc := range []struct {
		method, path, body, origin string
		want                       int
	}{
		{"GET", "/healthz", "", "", 204},
		{"POST", "/lists", "name=No", "https://other.example", 403},
		{"GET", "/lists/not-a-number", "", "", 400},
		{"DELETE", "/items/0", "", "", 400},
		{"POST", "/lists", "name=%xx", "", 400},
		{"PATCH", "/items/1/notes", "", "", 400},
		{"POST", "/lists", "name=" + strings.Repeat("x", 128<<10), "", 413},
		{"POST", "/lists", "name=" + strings.Repeat("x", 1025), "", 400},
		{"POST", "/restore", strings.Repeat("x", 5<<20), "", 400},
	} {
		r := httptest.NewRequest(tc.method, "http://checklist.test"+tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", tc.origin)
		if tc.path != "/healthz" {
			r.AddCookie(&http.Cookie{Name: profileCookie, Value: member.SelectionKey})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %s: got %d, want %d (%s)", tc.method, tc.path, w.Code, tc.want, w.Body)
		}
	}

	var upload bytes.Buffer
	form := multipart.NewWriter(&upload)
	file, err := form.CreateFormFile("backup", "oversized.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(make([]byte, db.MaxBackupBytes+1)); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/restore", &upload)
	r.Header.Set("Content-Type", form.FormDataContentType())
	r.AddCookie(&http.Cookie{Name: profileCookie, Value: member.SelectionKey})
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload: got %d, want 413", w.Code)
	}
}

func TestProfileSelectionAndLargeRestore(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "profiles.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	s := &Server{DB: database}
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)
	handler := http.NewCrossOriginProtection().Handler(s.ProfileMiddleware(mux))
	request := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://checklist.test"+path, strings.NewReader(body))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	assertRedirect := func(w *httptest.ResponseRecorder, path string) {
		t.Helper()
		if w.Code != 303 || w.Header().Get("Location") != path {
			t.Fatalf("redirect to %s: %d %v", path, w.Code, w.Header())
		}
	}
	assertRedirect(request("GET", "/", "", nil), "/profiles")
	first := request("POST", "/profiles", "name=Ngoc", nil)
	assertRedirect(first, "/")
	cookies := first.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != profileCookie || !cookies[0].HttpOnly || !cookies[0].Secure ||
		cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].MaxAge <= 0 {
		t.Fatalf("profile cookie: %+v", cookies)
	}
	alice := cookies[0]
	m, err := database.MemberBySelection(alice.Value)
	if err != nil {
		t.Fatal(err)
	}
	assertRedirect(request("POST", "/settings/profile/name", "name=Mai", alice), "/settings/profile")
	assertRedirect(request("POST", "/settings/profile/preferences", "palette=graphite&appearance=dark&font_size=large&density=compact&language=vi&avatar_colour=%23674ea7", alice), "/settings/profile")
	second := request("POST", "/profiles", "name=Minh", alice)
	assertRedirect(second, "/")
	bob := second.Result().Cookies()[0]
	switchBack := request("POST", "/profiles/select", "member="+strconv.FormatInt(m.ID, 10), bob)
	assertRedirect(switchBack, "/")
	if switchBack.Result().Cookies()[0].Value != alice.Value {
		t.Fatal("switch failed to recover original selection")
	}
	profile, err := database.MemberBySelection(alice.Value)
	if err != nil || profile.Name != "Mai" || profile.Language != "vi" || profile.Palette != "graphite" || profile.AvatarColour != "#674EA7" {
		t.Fatalf("prefs: %+v (%v)", profile, err)
	}
	assertRedirect(request("POST", "/settings/profile", "name=Mai+Nguyen&language=en&palette=ocean-blue", alice), "/settings/profile")
	profile, err = database.MemberBySelection(alice.Value)
	if err != nil || profile.ID != m.ID || profile.Name != "Mai Nguyen" || profile.Language != "en" ||
		profile.Palette != "ocean-blue" || profile.AvatarColour != "#674EA7" {
		t.Fatalf("combined profile save: %+v (%v)", profile, err)
	}
	for _, cookie := range []*http.Cookie{{Name: "session", Value: "ok"}, {Name: profileCookie, Value: "stale"}} {
		assertRedirect(request("GET", "/", "", cookie), "/profiles")
	}
	restore := func(data []byte) *httptest.ResponseRecorder {
		t.Helper()
		var upload bytes.Buffer
		form := multipart.NewWriter(&upload)
		file, err := form.CreateFormFile("backup", "backup.json")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/restore", &upload)
		r.Header.Set("Content-Type", form.FormDataContentType())
		r.AddCookie(alice)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	legacy := `{"version":1,"lists":[{"id":2,"name":"House","createdAt":"2024-01-02T03:04:05Z"}],"items":[{"id":3,"listId":2,"text":"Legacy","notes":"` +
		strings.Repeat("a", 5<<20) + `","done":true,"createdAt":"2024-01-02T03:04:06Z"}]}`
	assertRedirect(restore([]byte(legacy)), "/")
	download := request("GET", "/backup", "", alice)
	if download.Code != 200 || download.Body.Len() <= 4<<20 {
		t.Fatalf("backup: %d, %d bytes", download.Code, download.Body.Len())
	}
	assertRedirect(restore(download.Body.Bytes()), "/profiles")
	assertRedirect(request("GET", "/", "", alice), "/profiles")
	assertRedirect(request("GET", "/", "", bob), "/profiles")
	items, err := database.GetItems(2)
	if err != nil || len(items) != 1 || len(items[0].Notes) != 5<<20 || !items[0].Done || items[0].CreatedByName != "" {
		t.Fatalf("restored items: %d (%v)", len(items), err)
	}
}
