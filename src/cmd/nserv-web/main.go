// nserv-web is a web interface that drives nserv. See docs/web.md.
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
		return fmt.Errorf("WEB_PASSWORD must be set in /etc/nserv/web.env, with at least %d characters", minPasswordLength)
	}
	client, stateDir, err := nserv.NewClient("nserv-web")
	if err != nil {
		return err
	}

	if err := client.CheckDaemon(); err != nil {
		return err
	}

	app, err := NewApp(client, NewAuth(password), stateDir)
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
	if address := cmp.Or(os.Getenv("MONITOR_ADDR"), "1.1.1.1:443"); address != "off" {
		app.metrics.PingAddress = address
	}
	go app.metrics.Run(ctx)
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
