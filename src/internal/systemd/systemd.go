// Package systemd talks to the service manager.
package systemd

import (
	"net"
	"os"
)

// NotifyReady tells systemd that the service works, so that "systemctl restart" fails if it doesn't.
func NotifyReady() error {
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" {
		return nil
	}
	// Podman, started by nserv, would otherwise use it too.
	os.Unsetenv("NOTIFY_SOCKET")
	conn, err := net.Dial("unixgram", socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write([]byte("READY=1"))
	return err
}
