package nserv

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestNewOperationError(t *testing.T) {
	failure := newOperationError("» Starting a\n$ not a hint\n\x1b[1;31m✗\x1b[0m a fails to start. Last logs:\npassword=hunter2\n"+
		"✗ Cancelled.\n\x1b[1;33m→\x1b[0m Create it:\n  $ install x y\n", errors.New("exit status 1"))
	if want := []string{"a fails to start.", "Cancelled."}; !slices.Equal(failure.Messages, want) {
		t.Errorf("unexpected messages: %q", failure.Messages)
	}
	if want := []Hint{{"Create it:", "install x y"}}; !slices.Equal(failure.Hints, want) {
		t.Errorf("unexpected hints: %q", failure.Hints)
	}
}

func TestDaemonDown(t *testing.T) {
	client := &Client{Socket: filepath.Join(t.TempDir(), "nothing")}
	_, err := client.Status(t.Context())
	for _, err := range []error{err, client.CheckDaemon()} {
		var failure *OperationError
		if !errors.As(err, &failure) || len(failure.Messages) != 1 || len(failure.Hints) != 1 {
			t.Errorf("got %v", err)
		}
	}
}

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
	if client.Path != command || client.LogPath != filepath.Join(dir, "demo.log") || client.Socket != filepath.Join(dir, SocketName) || stateDir != dir {
		t.Errorf("unexpected paths: %q, %q, %q", client.Path, client.LogPath, stateDir)
	}
}

func TestInterrupted(t *testing.T) {
	for _, tt := range []struct {
		name, game string
		busy       bool
		repair     Repair
		ok         bool
	}{
		{"switch", "b", false, RepairPick, true},
		{"switch", "a", false, RepairStart, true},
		{"update", "a", false, RepairStart, true},
		{"stop", "b", false, RepairBackup, true},
		{"restore", "b", false, RepairBackup, true},
		{"stop", "", false, RepairPick, true},
		{"update", "a", true, RepairPick, false},
	} {
		// Without an active game, an unknown game must not look like the active one.
		active := "a"
		if tt.game == "" {
			active = ""
		}
		snap := Snapshot{Busy: tt.busy, ActiveName: active, Operation: &Operation{Name: tt.name, Game: tt.game}}
		if _, repair, ok := snap.Interrupted(); repair != tt.repair || ok != tt.ok {
			t.Errorf("%+v: got %v, %v", tt, repair, ok)
		}
	}
	if _, _, ok := (Snapshot{}).Interrupted(); ok {
		t.Error("nothing was interrupted")
	}
}
