package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestShutdownDrainsActiveRequest(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	started := make(chan struct{})
	finish := make(chan struct{})
	shutdownStarted := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-finish:
			_, _ = io.WriteString(w, "saved")
		case <-r.Context().Done():
		}
	})}
	defer server.Close()
	server.RegisterOnShutdown(func() { close(shutdownStarted) })

	stopped := make(chan error, 1)
	go func() { stopped <- serveUntilShutdown(ctx, server, listener) }()
	client := &http.Client{Timeout: 5 * time.Second}
	response := make(chan string, 1)
	go func() {
		res, err := client.Get("http://" + listener.Addr().String())
		if err != nil {
			response <- err.Error()
			return
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			response <- err.Error()
			return
		}
		response <- string(body)
	}()
	select {
	case <-started:
	case got := <-response:
		t.Fatalf("request did not start: %s", got)
	}

	stop()
	select {
	case <-shutdownStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not start")
	}
	select {
	case err := <-stopped:
		t.Fatalf("server exited during active request: %v", err)
	default:
	}
	close(finish)
	if got := <-response; got != "saved" {
		t.Fatalf("request did not finish: %s", got)
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
}
