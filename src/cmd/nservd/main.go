// nservd follows the games for the Discord bot and the web interface. See docs/how-it-works.md.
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

	"nserv/internal/engine"
	"nserv/internal/games"
	"nserv/internal/nserv"
	"nserv/internal/systemd"
)

// Set at build time by the release workflow.
var version = "dev"

// listen replaces the socket left by a crash, but never the one of a running nservd.
func listen(path string) (net.Listener, error) {
	if conn, err := net.Dial("unix", path); err == nil {
		conn.Close()
		return nil, fmt.Errorf("another nservd already uses %s", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// The folder is already private, this is in case it is not.
	if err := os.Chmod(path, 0o600); err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}

func run() error {
	installDir := cmp.Or(os.Getenv("NSERV_INSTALL_DIR"), "/usr/local/lib/nserv")
	stateDir := cmp.Or(os.Getenv("NSERV_STATE_DIR"), "/var/lib/nserv")
	list, err := games.Load(filepath.Join(installDir, "games"))
	if err != nil {
		return err
	}
	daemon := NewDaemon(&engine.Engine{}, list, stateDir)
	listener, err := listen(filepath.Join(stateDir, nserv.SocketName))
	if err != nil {
		return err
	}
	server := &http.Server{Handler: daemon.Handler(), ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.Info("listening", "socket", listener.Addr().String(), "games", len(list), "version", version)
	// Before the first command: it removes a variable that Podman would use.
	if err := systemd.NotifyReady(); err != nil {
		slog.Error("cannot notify systemd", "error", err)
	}
	go daemon.followStats(ctx)
	go func() {
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.Shutdown(timeout)
	}()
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
