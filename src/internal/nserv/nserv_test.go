package nserv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewClient(t *testing.T) {
	dir := t.TempDir()
	command := filepath.Join(dir, "nserv")
	t.Setenv("NSERV_COMMAND", command)
	t.Setenv("NSERV_STATE_DIR", dir)
	if _, _, err := NewClient("demo"); err == nil {
		t.Error("a missing command should be an error")
	}
	if err := os.WriteFile(command, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	client, stateDir, err := NewClient("demo")
	if err != nil {
		t.Fatal(err)
	}
	if client.Path != command || client.LogPath != filepath.Join(dir, "demo.log") || stateDir != dir {
		t.Errorf("unexpected paths: %q, %q, %q", client.Path, client.LogPath, stateDir)
	}
}
