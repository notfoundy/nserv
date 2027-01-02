// Package nservtest replaces nservd in the tests.
package nservtest

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// Serve returns the socket of a fake nservd.
func Serve(t *testing.T, handler http.Handler) (socket string) {
	t.Helper()
	// Not t.TempDir: the path of a socket is limited to 108 characters.
	dir, err := os.MkdirTemp("", "nserv")
	if err != nil {
		t.Fatal(err)
	}
	socket = filepath.Join(dir, "socket")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go server.Serve(listener)
	t.Cleanup(func() {
		server.Close()
		os.RemoveAll(dir)
	})
	return socket
}

// Status returns the socket of a nservd with this state, in JSON, or an error if it is empty.
func Status(t *testing.T, status string) (socket string) {
	t.Helper()
	return Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"error":"oops"}`))
			return
		}
		w.Write([]byte(status))
	}))
}
