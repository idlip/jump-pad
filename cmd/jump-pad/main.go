// Command jump-pad runs the redirector and pastebin HTTP server.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // zone names work on a system with no zone files

	"jump-pad/internal/config"
	"jump-pad/internal/httpserver"
	"jump-pad/internal/paste"
	"jump-pad/internal/redirect"
	"jump-pad/internal/sqlite"
)

func main() {
	flags := registerFlags(flag.CommandLine)
	configPath := flag.String("config", "", "path to a key=value config file")
	flag.Parse()

	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	if err := applyFlags(&cfg, flags); err != nil {
		log.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		log.Fatal(err)
	}

	db, err := openDB(cfg.DBPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	srv := httpserver.New(db, cfg)
	stopSignal, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("jump-pad listening on %s, admin routes enabled: %t", cfg.Addr, cfg.AdminToken != "")
	if err := serve(stopSignal, newHTTPServer(cfg.Addr, srv.Routes())); err != nil {
		log.Fatal(err)
	}
	log.Print("jump-pad stopped")
}

// shutdownGrace is how long open requests get to finish after a stop
// signal. systemd waits 90 s by default before it kills the process.
const shutdownGrace = 10 * time.Second

// newHTTPServer sets the timeouts that stop a slow client from holding a
// connection forever. There is no WriteTimeout, because it would cut a long
// stream. A handler that needs a deadline sets it with
// http.ResponseController.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

// serve runs server until stopSignal is done, then gives open requests
// shutdownGrace to finish. A clean stop returns nil, so systemd sees exit
// status 0.
func serve(stopSignal context.Context, server *http.Server) error {
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()

	select {
	case err := <-failed:
		return err
	case <-stopSignal.Done():
	}

	log.Print("jump-pad stopping")
	grace, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	return server.Shutdown(grace)
}

// loadConfig starts from the defaults, then layers an optional file.
func loadConfig(path string) (config.Config, error) {
	cfg := config.Defaults()
	if path == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	return cfg.WithFile(string(data))
}

// applyFlags sets every non-empty flag on cfg through the same parser as the
// file, so a flag wins over the file.
func applyFlags(cfg *config.Config, flags map[string]*string) error {
	for key, value := range flags {
		if *value == "" {
			continue
		}
		if err := cfg.Set(key, *value); err != nil {
			return fmt.Errorf("flag for %s: %w", key, err)
		}
	}
	return nil
}

// openDB opens the database file and runs the migration of every feature.
func openDB(path string) (*sql.DB, error) {
	db, err := sqlite.Open(path)
	if err != nil {
		return nil, err
	}
	if err := sqlite.Migrate(db, redirect.Migrate, paste.Migrate); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// registerFlags adds one flag for every configuration key to set, and
// returns the flag values by key.
func registerFlags(set *flag.FlagSet) map[string]*string {
	return map[string]*string{
		"addr":            set.String("addr", "", "listen address, e.g. :8080"),
		"base_url":        set.String("base-url", "", "public address, e.g. https://jp.example; required"),
		"db_path":         set.String("db", "", "sqlite file path"),
		"auth_token":      set.String("token", "", "secret required on the create routes"),
		"admin_token":     set.String("admin-token", "", "secret required on the admin routes; empty removes them"),
		"web_dir":         set.String("web-dir", "", "on-disk frontend override dir"),
		"redirect_prefix": set.String("redirect-prefix", "", `path prefix before a redirect slug, e.g. "/r/"`),
		"paste_prefix":    set.String("paste-prefix", "", `path prefix before a raw paste id, e.g. "/p/"`),
		"create_limit":    set.String("create-limit", "", "creates a minute for one client; 0 turns the limit off"),
		"trusted_proxies": set.String("trusted-proxies", "", "proxy addresses or CIDR blocks whose X-Forwarded-For is believed"),
	}
}
