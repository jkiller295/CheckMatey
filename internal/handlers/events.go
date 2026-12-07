package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type changeEvent struct {
	Kind   string `json:"kind"`
	ListID int64  `json:"list"`
	ItemID int64  `json:"item,omitempty"`
	Origin string `json:"origin,omitempty"`
}

type broadcaster struct {
	mu          sync.Mutex
	subscribers map[chan changeEvent]struct{}
	closed      bool
}

func (b *broadcaster) subscribe() (<-chan changeEvent, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, func() {}
	}
	if b.subscribers == nil {
		b.subscribers = make(map[chan changeEvent]struct{})
	}
	ch := make(chan changeEvent, 16)
	b.subscribers[ch] = struct{}{}
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.subscribers[ch]; ok {
			delete(b.subscribers, ch)
			close(ch)
		}
	}
}

func (b *broadcaster) publish(change changeEvent) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subscribers {
		select {
		case ch <- change:
		default:
			delete(b.subscribers, ch)
			close(ch)
		}
	}
}

func (b *broadcaster) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for ch := range b.subscribers {
		delete(b.subscribers, ch)
		close(ch)
	}
}

func (s *Server) publish(r *http.Request, kind string, listID int64) {
	s.publishItem(r, kind, listID, 0)
}

func (s *Server) publishItem(r *http.Request, kind string, listID, itemID int64) {
	origin := r.Header.Get("X-Client-ID")
	if len(origin) > 64 {
		origin = ""
	}
	s.events.publish(changeEvent{Kind: kind, ListID: listID, ItemID: itemID, Origin: origin})
}

func (s *Server) CloseEvents() { s.events.close() }

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if selected(r).ID == 0 {
		http.Error(w, "profile required", http.StatusForbidden)
		return
	}
	events, unsubscribe := s.events.subscribe()
	if events == nil {
		http.Error(w, "shutting down", http.StatusServiceUnavailable)
		return
	}
	defer unsubscribe()
	controller := http.NewResponseController(w)
	if err := controller.SetWriteDeadline(time.Time{}); err != nil {
		http.Error(w, "streaming unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Connection", "keep-alive")
	_, _ = fmt.Fprint(w, "event: ready\ndata: {}\n\n")
	if err := controller.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return
	}
	if err := controller.Flush(); err != nil {
		return
	}
	_ = controller.SetWriteDeadline(time.Time{})
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case event, ok := <-events:
			if !ok {
				return
			}
			data, _ := json.Marshal(event)
			_, _ = fmt.Fprintf(w, "event: change\ndata: %s\n\n", data)
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": heartbeat\n\n")
		case <-r.Context().Done():
			return
		}
		if err := controller.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return
		}
		if err := controller.Flush(); err != nil {
			return
		}
		_ = controller.SetWriteDeadline(time.Time{})
	}
}

func (s *Server) renderLiveList(w http.ResponseWriter, r *http.Request) {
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
	s.render(w, "live-list", map[string]any{
		"T": func(key string) string { return s.t(r, key) }, "Lang": s.lang(r),
		"List": list, "Items": items,
	})
}
