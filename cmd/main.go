package main

import (
	"checklist/internal/db"
	"checklist/internal/handlers"
	"context"
	"fmt"
	"html/template"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "/data/checklist.db"
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	database, err := db.Open(dbPath)
	if err != nil {
		return fmt.Errorf("open db: %w", err)
	}
	defer database.Close()

	worker, assets, err := pwaAssets(os.DirFS("static"))
	if err != nil {
		return fmt.Errorf("read PWA assets: %w", err)
	}
	funcMap := template.FuncMap{
		"asset": assets.url,
		"slug":  handlers.ListSlug,
		"dict": func(values ...any) (map[string]any, error) {
			m := make(map[string]any, len(values)/2)
			for i := 0; i+1 < len(values); i += 2 {
				key, ok := values[i].(string)
				if !ok {
					continue
				}
				m[key] = values[i+1]
			}
			return m, nil
		},
		"not": func(v any) bool {
			if v == nil {
				return true
			}
			switch val := v.(type) {
			case bool:
				return !val
			case int:
				return val == 0
			case string:
				return val == ""
			case []db.List:
				return len(val) == 0
			case []db.Item:
				return len(val) == 0
			}
			return false
		},
		"subtract": func(a, b int) int { return a - b },
		"percent": func(done, total int) int {
			if total == 0 {
				return 0
			}
			return (done*100 + total/2) / total
		},
	}

	tmpls := template.New("").Funcs(funcMap)

	tmpls, err = tmpls.ParseGlob("templates/*.html")
	if err != nil {
		return fmt.Errorf("parse templates: %w", err)
	}

	tmpls, err = tmpls.ParseGlob("templates/icons/*.html")
	if err != nil {
		return fmt.Errorf("parse icon templates: %w", err)
	}

	srv := &handlers.Server{
		DB:    database,
		Tmpls: tmpls,
	}

	mux := http.NewServeMux()
	mux.Handle("GET /static/", assets)
	mux.HandleFunc("GET /service-worker.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(worker)
	})
	srv.RegisterRoutes(mux)

	server := &http.Server{
		Handler:           http.NewCrossOriginProtection().Handler(srv.ProfileMiddleware(mux)),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      45 * time.Second,
		IdleTimeout:       60 * time.Second,
		// Streaming handlers can override the response deadline.
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listener, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return err
	}
	log.Printf("listening on %s", listener.Addr())
	go func() {
		<-ctx.Done()
		srv.CloseEvents()
	}()
	return serveUntilShutdown(ctx, server, listener)
}

func serveUntilShutdown(ctx context.Context, server *http.Server, listener net.Listener) error {
	serving := make(chan error, 1)
	go func() { serving <- server.Serve(listener) }()

	select {
	case err := <-serving:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			server.Close()
			return fmt.Errorf("shut down HTTP server: %w", err)
		}
		return nil
	}
}
