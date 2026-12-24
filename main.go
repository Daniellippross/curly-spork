// Command curly-spork tracks the ingredients you have at home, suggests recipes
// that use them, and lists what is missing for the recipes you pick.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/daniellippross/curly-spork/internal/catalog"
	"github.com/daniellippross/curly-spork/internal/server"
	"github.com/daniellippross/curly-spork/internal/store"
)

func main() {
	addr := flag.String("addr", "localhost:8080", "address to listen on; \":8080\" lets other devices on your network connect")
	db := flag.String("db", "", "database file (default: curly-spork/pantry.db in your user config directory)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *addr, *db); err != nil {
		fmt.Fprintln(os.Stderr, "curly-spork:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, addr, dbPath string) error {
	if dbPath == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return fmt.Errorf("no place for the database, choose one with -db: %w", err)
		}
		dbPath = filepath.Join(dir, "curly-spork", "pantry.db")
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return err
	}
	recipes, err := catalog.Load()
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Sync(ctx, recipes); err != nil {
		return fmt.Errorf("load recipes: %w", err)
	}

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           server.New(st, slog.Default()),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
	}
	slog.Info("ready", "address", "http://"+listener.Addr().String(), "database", dbPath, "recipes", len(recipes.Recipes))

	stopped := make(chan error, 1)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		stopped <- srv.Shutdown(shutdownCtx)
	}()
	if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-stopped
}
