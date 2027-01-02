// nservd follows the games and runs the operations, for the nserv command, the Discord bot and the web interface.
// See docs/how-it-works.md.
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
	"strconv"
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

// configFromEnv has the same variables and folders as cli/lib/paths.sh.
func configFromEnv() (Config, error) {
	config := Config{
		InstallDir:   cmp.Or(os.Getenv("NSERV_INSTALL_DIR"), "/usr/local/lib/nserv"),
		ConfigDir:    cmp.Or(os.Getenv("NSERV_CONFIG_DIR"), "/etc/nserv"),
		DataDir:      cmp.Or(os.Getenv("NSERV_DATA_DIR"), "/srv/nserv/data"),
		BackupDir:    cmp.Or(os.Getenv("NSERV_BACKUP_DIR"), "/srv/nserv/backups"),
		StateDir:     cmp.Or(os.Getenv("NSERV_STATE_DIR"), "/var/lib/nserv"),
		TrafficCheck: 30 * time.Second,
	}
	var seconds int
	for _, number := range []struct {
		name  string
		value *int
		usual int
	}{
		{"BACKUP_KEEP", &config.BackupKeep, 7},
		{"START_CHECK_SECONDS", &seconds, 15},
	} {
		*number.value = number.usual
		if text := os.Getenv(number.name); text != "" {
			value, err := strconv.Atoi(text)
			if err != nil || value < 0 {
				return config, fmt.Errorf("%s must be a number", number.name)
			}
			*number.value = value
		}
	}
	config.StartCheck = time.Duration(seconds) * time.Second
	return config, nil
}

func serve() error {
	config, err := configFromEnv()
	if err != nil {
		return err
	}
	list, err := games.Load(filepath.Join(config.InstallDir, "games"))
	if err != nil {
		return err
	}
	// Before anything is read: another nservd may be running.
	listener, err := listen(filepath.Join(config.StateDir, nserv.SocketName))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	daemon, err := NewDaemon(ctx, &engine.Engine{}, list, config)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: daemon.Handler(), ReadHeaderTimeout: 10 * time.Second}

	slog.Info("listening", "socket", listener.Addr().String(), "games", len(list), "version", version)
	// Before the first command: it removes a variable that Podman would use.
	if err := systemd.NotifyReady(); err != nil {
		slog.Error("cannot notify systemd", "error", err)
	}
	go daemon.followStats(ctx)
	go daemon.resume()
	go func() {
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.Shutdown(timeout)
	}()
	err = server.Serve(listener)
	// An operation that is cut writes where it was.
	daemon.running.Wait()
	if !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func main() {
	if err := serve(); err != nil {
		slog.Error("stopping", "error", err)
		os.Exit(1)
	}
}
