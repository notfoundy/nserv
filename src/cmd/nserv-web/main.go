// nserv-web is a web interface that drives nserv. See web/README.md.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"nserv/internal/nserv"
	"nserv/internal/systemd"
)

// Set at build time by the release workflow.
var version = "dev"

const minPasswordLength = 12

func run() error {
	password := os.Getenv("WEB_PASSWORD")
	if len(password) < minPasswordLength {
		return fmt.Errorf("WEB_PASSWORD must be set in web/.env, with at least %d characters", minPasswordLength)
	}
	// The binary lives in web/, next to nserv's own files.
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(executable)
	client := &nserv.Client{
		Path:    filepath.Join(dir, "..", "nserv"),
		LogPath: filepath.Join(dir, "last-run.log"),
	}
	if _, err := os.Stat(client.Path); err != nil {
		return fmt.Errorf("the program must stay in the web/ folder of nserv: %w", err)
	}

	app, err := NewApp(client, NewAuth(password), dir)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", cmp.Or(os.Getenv("WEB_ADDR"), "127.0.0.1:8090"))
	if err != nil {
		return err
	}
	// No global timeout: saves and mods can take minutes to transfer.
	server := &http.Server{Handler: app.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.Shutdown(timeout)
	}()

	slog.Info("listening", "address", listener.Addr().String(), "version", version)
	if err := systemd.NotifyReady(); err != nil {
		slog.Error("cannot notify systemd", "error", err)
	}
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		slog.Error("stopping", "error", err)
		os.Exit(1)
	}
}
