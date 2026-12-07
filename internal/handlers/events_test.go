package handlers

import (
	"bufio"
	"checklist/internal/db"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBroadcaster(t *testing.T) {
	var b broadcaster
	fast, unsubscribe := b.subscribe()
	defer unsubscribe()
	slow, _ := b.subscribe()
	for i := range 17 {
		b.publish(changeEvent{Kind: "item", ItemID: int64(i)})
		<-fast
	}
	b.mu.Lock()
	count := len(b.subscribers)
	b.mu.Unlock()
	if count != 1 {
		t.Fatalf("slow subscriber retained: %d", count)
	}
	for range 16 {
		<-slow
	}
	if _, ok := <-slow; ok {
		t.Fatal("slow subscriber queue remained open")
	}
	var workers sync.WaitGroup
	for range 20 {
		workers.Go(func() { b.publish(changeEvent{Kind: "list"}) })
	}
	workers.Wait()
	b.close()
	if events, remove := b.subscribe(); events != nil {
		remove()
		t.Fatal("subscriber registered after shutdown")
	}
}

func TestSSEDisconnectAndHeartbeat(t *testing.T) {
	s := &Server{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.handleEvents(w, r.WithContext(context.WithValue(r.Context(), selectedMemberKey{}, db.Member{ID: 1})))
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(response.Body)
	line, err := reader.ReadString('\n')
	if err != nil || line != "event: ready\n" {
		t.Fatalf("ready event: %q, %v", line, err)
	}
	if response.Header.Get("Content-Type") != "text/event-stream" ||
		!strings.Contains(response.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("stream headers: %v", response.Header)
	}
	for line != ": heartbeat\n" {
		line, err = reader.ReadString('\n')
		if err != nil {
			t.Fatalf("heartbeat: %v", err)
		}
	}
	cancel()
	response.Body.Close()
	deadline := time.After(time.Second)
	for {
		s.events.mu.Lock()
		count := len(s.events.subscribers)
		s.events.mu.Unlock()
		if count == 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("subscriber leaked after disconnect")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	s.CloseEvents()
}

func TestSSETenClientsAndShutdown(t *testing.T) {
	s := &Server{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.handleEvents(w, r.WithContext(context.WithValue(r.Context(), selectedMemberKey{}, db.Member{ID: 1})))
	}))
	defer server.Close()
	type client struct {
		body   *http.Response
		cancel context.CancelFunc
		reader *bufio.Reader
	}
	clients := make([]client, 0, 10)
	defer func() {
		for _, c := range clients {
			c.cancel()
			c.body.Body.Close()
		}
	}()
	for range 10 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
		resp, err := server.Client().Do(req)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		reader := bufio.NewReader(resp.Body)
		if line, err := reader.ReadString('\n'); err != nil || line != "event: ready\n" {
			cancel()
			resp.Body.Close()
			t.Fatalf("ready: %q, %v", line, err)
		}
		clients = append(clients, client{resp, cancel, reader})
	}
	s.events.publish(changeEvent{Kind: "item", ListID: 1, ItemID: 2})
	for _, c := range clients {
		for {
			line, err := c.reader.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if line == "event: change\n" {
				break
			}
		}
	}
	s.CloseEvents()
	for _, c := range clients {
		for {
			_, err := c.reader.ReadString('\n')
			if err != nil {
				break
			}
		}
	}
	s.events.mu.Lock()
	count := len(s.events.subscribers)
	s.events.mu.Unlock()
	if count != 0 {
		t.Fatalf("subscribers after shutdown: %d", count)
	}
}

func TestFailedMutationDoesNotPublish(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	s := &Server{DB: database}
	events, remove := s.events.subscribe()
	defer remove()
	request := httptest.NewRequest(http.MethodPut, "/lists/999", strings.NewReader("name=Missing"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.SetPathValue("id", "999")
	_ = request.ParseForm()
	response := httptest.NewRecorder()
	s.handleRenameList(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("failed mutation status: %d", response.Code)
	}
	select {
	case event := <-events:
		t.Fatalf("failed mutation published %+v", event)
	default:
	}
}
