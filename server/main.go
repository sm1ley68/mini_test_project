package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/jackc/pgx/v5/pgxpool"
)

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	password := os.Getenv("MANAGER_PASSWORD")
	demoAccess := os.Getenv("DEMO_NO_AUTH") == "true" && password == ""
	if demoAccess && (os.Getenv("CRM_MCP_DEMO") != "true" || os.Getenv("CRM_MCP_URL") != "") {
		return errors.New("DEMO_NO_AUTH requires the local demo CRM")
	}
	if !demoAccess && len(password) < 10 {
		return errors.New("MANAGER_PASSWORD must contain at least 10 characters")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" && os.Getenv("PGHOST") == "" {
		return errors.New("DATABASE_URL or PGHOST is required")
	}
	location, err := time.LoadLocation(env("BUSINESS_TZ", "Europe/Moscow"))
	if err != nil {
		return err
	}
	var secret [32]byte
	if key := os.Getenv("SESSION_SECRET"); key != "" {
		if len(key) < 32 {
			return errors.New("SESSION_SECRET must contain at least 32 characters")
		}
		secret = sha256.Sum256([]byte(key))
	} else {
		rand.Read(secret[:])
	}
	ctx, shutdown := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer shutdown()
	connect, cancel := context.WithTimeout(ctx, 15*time.Second)
	store, err := openStore(connect, dsn)
	cancel()
	if err != nil {
		return err
	}
	defer store.db.Close()

	app := &App{
		store: store, location: location, password: sha256.Sum256([]byte(password)), sessionKey: secret[:],
		demoAccess: demoAccess, secureCookies: os.Getenv("SECURE_COOKIES") == "true", logger: log, aiSlots: make(chan struct{}, 4),
	}
	if demoAccess {
		log.Info("Passwordless manager access enabled for the local demo")
	}
	if endpoint := os.Getenv("CRM_MCP_URL"); endpoint != "" {
		target, err := url.Parse(endpoint)
		if err != nil || target.Host == "" || target.User != nil || (target.Scheme != "https" && target.Scheme != "http") {
			return errors.New("CRM_MCP_URL must be an absolute HTTP or HTTPS endpoint")
		}
		app.crm = newCRM(endpoint, os.Getenv("CRM_MCP_TOKEN"))
		log.Info("External CRM MCP enabled")
	} else if os.Getenv("CRM_MCP_DEMO") == "true" {
		demoDB, err := pgxpool.New(ctx, dsn)
		if err != nil {
			return err
		}
		defer demoDB.Close()
		crm, demoServer, err := startDemoCRM(&Store{db: demoDB}, location)
		if err != nil {
			return err
		}
		defer demoServer.Close()
		app.crm = crm
		app.demo = true
		log.Info("Demo CRM MCP enabled")
	}
	if key := os.Getenv("POLZA_API_KEY"); key != "" {
		app.ai = Polza{
			Key: key, URL: "https://polza.ai/api/v1/chat/completions",
			Model: env("POLZA_MODEL", "anthropic/claude-haiku-5.5"), Client: &http.Client{Timeout: 12 * time.Second},
		}
		log.Info("Polza enabled", "model", app.ai.(Polza).Model)
	} else {
		log.Info("Local extraction enabled")
	}

	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			if err := store.expireAnalyses(ctx); err != nil && ctx.Err() == nil {
				log.Warn("Could not expire analyses", "error", err)
			}
			if err := store.expireAgentChats(ctx); err != nil && ctx.Err() == nil {
				log.Warn("Could not expire agent chats", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	srv := &http.Server{
		Addr: env("LISTEN_ADDR", "127.0.0.1:8766"), Handler: app.routes(spa(env("WEB_DIR", "dist"))),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second,
		WriteTimeout: 25 * time.Second, IdleTimeout: 60 * time.Second,
	}
	go func() {
		<-ctx.Done()
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(closeCtx)
	}()
	log.Info("Listening", "addr", srv.Addr)
	err = srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func spa(dir string) http.Handler {
	static := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		path := r.URL.Path
		if path == "/" || path == "/manager" || path == "/settings" || path == "/schedule" || path == "/automation" || (strings.HasPrefix(path, "/request/") || strings.HasPrefix(path, "/estimate/")) {
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		static.ServeHTTP(w, r)
	})
}
