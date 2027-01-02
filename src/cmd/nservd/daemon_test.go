package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"nserv/internal/engine"
	"nserv/internal/games"
	"nserv/internal/nserv"
)

// fakeDocker lists the containers of the "containers" file, one line of JSON each.
const fakeDocker = `#!/bin/sh
cd "$(dirname "$0")"
echo "$*" >>calls
case "$*" in
"compose version") [ ! -e down ] ;;
"ps --all --quiet --filter label=com.docker.compose.project") grep -n . containers | cut -d: -f1 | sed 's/^/id/' ;;
"inspect --format "*) cat containers ;;
"logs --timestamps id1") echo "2027-01-02T11:10:52Z first"; echo "2027-01-02T11:10:53Z second" >&2 ;;
"logs --timestamps --since "*" id1") echo "2027-01-02T11:10:53Z second"; [ ! -e cut ] ;;
"exec --interactive id1 curl "*) cat >stdin; echo '{"currentplayernum":1,"maxplayernum":4,"days":12,"serverfps":57.4}' ;;
*) echo "unexpected: $*" >&2; exit 1 ;;
esac
`

const (
	palworld = `{"project":"game-palworld","env":["PLAYERS=8","ADMIN_PASSWORD=sec=ret"],"status":"running","restarts":2,"pid":42,` +
		`"started":"2027-01-02T10:00:00.123456789Z","health":"healthy"}`
	proxy = `{"project":"nserv-proxy","env":null,"status":"running","restarts":0,"pid":7,"started":"2027-01-02T10:00:00Z","health":""}`
)

type machine struct {
	t      *testing.T
	dir    string
	daemon *Daemon
	client *nserv.Client
}

func newMachine(t *testing.T) *machine {
	t.Helper()
	// Not t.TempDir: the path of a socket is limited to 108 characters.
	dir, err := os.MkdirTemp("", "nservd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	m := &machine{t: t, dir: dir}
	m.write("docker", fakeDocker)
	m.write("containers", palworld+"\n"+proxy+"\n")
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("GAME_ENGINE", "docker")

	list, err := games.Load("../../../games")
	if err != nil {
		t.Fatal(err)
	}
	if m.daemon, err = NewDaemon(t.Context(), &engine.Engine{}, list, Config{StateDir: dir}); err != nil {
		t.Fatal(err)
	}
	m.daemon.resume()
	m.client = &nserv.Client{Socket: filepath.Join(dir, nserv.SocketName)}
	listener, err := listen(m.client.Socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: m.daemon.Handler()}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return m
}

func (m *machine) write(name, content string) {
	m.t.Helper()
	if err := os.WriteFile(filepath.Join(m.dir, name), []byte(content), 0o755); err != nil {
		m.t.Fatal(err)
	}
}

func (m *machine) calls(prefix string) int {
	content, _ := os.ReadFile(filepath.Join(m.dir, "calls"))
	return strings.Count("\n"+string(content), "\n"+prefix)
}

// status reads the containers again.
func (m *machine) status() nserv.Snapshot {
	m.t.Helper()
	m.daemon.mu.Lock()
	m.daemon.readAt = time.Time{}
	m.daemon.mu.Unlock()
	snap, err := m.client.Status(context.Background())
	if err != nil {
		m.t.Fatal(err)
	}
	return snap
}

func TestStatus(t *testing.T) {
	m := newMachine(t)
	snap := m.status()
	active, ok := snap.Active()
	if !ok || active.Name != "palworld" || snap.Busy || snap.Operation != nil || len(snap.Games) != 6 {
		t.Fatalf("got %+v", snap)
	}
	if active.Label != "Palworld" || active.Restarts != 2 || active.PID != 42 || active.Phase() != nserv.PhaseReady ||
		!active.Started.Equal(time.Date(2027, 1, 2, 10, 0, 0, 123456789, time.UTC)) {
		t.Errorf("got %+v", active)
	}
	if _, err := os.Stat(active.Cover); err != nil {
		t.Error(err)
	}
	if other, _ := snap.Find("vrising"); other.State != "absent" || other.Stats != nil || other.QueryPort != 9877 {
		t.Errorf("got %+v", other)
	}

	// The active game is the one of the state file, even if it crashed.
	m.write("state", "wanted=vrising\noperation=switch\ntarget=palworld\n")
	snap = m.status()
	if snap.ActiveName != "vrising" || snap.Operation == nil || *snap.Operation != (nserv.Operation{Name: "start", Game: "palworld"}) {
		t.Errorf("got %+v", snap)
	}
	m.write("state", "wanted=\noperation=\ntarget=\n")
	if snap = m.status(); snap.ActiveName != "" || snap.Operation != nil {
		t.Errorf("no game is wanted: %+v", snap)
	}
	m.write("state", "wanted=gone\noperation=stop\ntarget=gone\n")
	if snap = m.status(); snap.ActiveName != "" || snap.Operation.Game != "" {
		t.Errorf("the game is not installed any more: %+v", snap)
	}
}

func TestContainersAreReadAgainAfterAnOperation(t *testing.T) {
	m := newMachine(t)
	read := func() nserv.Snapshot {
		t.Helper()
		snap, err := m.client.Status(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	m.status()
	read()
	if got := m.calls("inspect"); got != 1 {
		t.Errorf("the containers were read %d times", got)
	}
	m.write("state", "wanted=palworld\noperation=\ntarget=\n")
	read()
	if got := m.calls("inspect"); got != 2 {
		t.Errorf("after a new state, the containers were read %d times", got)
	}

	lock, err := os.Create(filepath.Join(m.dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if !read().Busy || m.calls("inspect") != 3 {
		t.Error("the operation is not seen")
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if read().Busy || m.calls("inspect") != 4 {
		t.Error("the end of the operation is not seen")
	}
	// nservd must not keep the lock.
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Error(err)
	}
}

func TestWorstContainerWins(t *testing.T) {
	running := engine.Container{Status: "running", Health: "healthy", PID: 1, Restarts: 1}
	for _, tt := range []struct {
		other         engine.Container
		state, health string
	}{
		{engine.Container{Status: "running"}, "running", "healthy"},
		{engine.Container{Status: "exited"}, "exited", "healthy"},
		{engine.Container{Status: "running", Health: "starting"}, "running", "starting"},
		{engine.Container{Status: "running", Health: "unhealthy"}, "running", "unhealthy"},
	} {
		for _, containers := range [][]engine.Container{{running, tt.other}, {tt.other, running}} {
			got := describe(games.Game{}, containers)
			if got.State != tt.state || got.Health != tt.health || got.PID != 1 || got.Restarts != 1 {
				t.Errorf("%+v: got %+v", tt.other, got)
			}
		}
	}
}

func TestStats(t *testing.T) {
	m := newMachine(t)
	stats := func() *nserv.Stats {
		game, _ := m.status().Find("palworld")
		return game.Stats
	}
	if got := stats(); got.Players != nil || got.Max == nil || *got.Max != 8 {
		t.Errorf("before the first answer: got %+v", got)
	}
	if err := m.daemon.readStats(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := stats(); got.Players == nil || *got.Players != 1 || *got.Max != 4 || got.Extra[0].Value != "Day 12 · 57 FPS" {
		t.Errorf("got %+v", got)
	}
	if stdin, _ := os.ReadFile(filepath.Join(m.dir, "stdin")); string(stdin) != "user = \"admin:sec=ret\"\n" {
		t.Errorf("got %q", stdin)
	}
	if calls, _ := os.ReadFile(filepath.Join(m.dir, "calls")); strings.Contains(string(calls), "sec=ret") {
		t.Error("the password is in the process list")
	}

	old := *m.daemon.stats.Load()
	old.at = time.Now().Add(-2 * statsKeep)
	m.daemon.stats.Store(&old)
	if got := stats(); got.Players != nil {
		t.Errorf("an old answer is still shown: %+v", got)
	}
	// Restarted since the answer.
	old.at = time.Now()
	m.daemon.stats.Store(&old)
	m.write("containers", strings.Replace(palworld, "2027-01-02T10:00:00.123456789Z", time.Now().Add(time.Minute).Format(time.RFC3339Nano), 1))
	if got := stats(); got.Players != nil {
		t.Errorf("the answer is older than the game: %+v", got)
	}
	m.write("containers", strings.Replace(palworld, `"running"`, `"exited"`, 1))
	if got := stats(); got != nil {
		t.Errorf("a stopped game has no stats: %+v", got)
	}
}

func TestLogs(t *testing.T) {
	m := newMachine(t)
	ctx := context.Background()
	if got, err := m.client.Logs(ctx, "palworld", time.Time{}); err != nil ||
		got != "2027-01-02T11:10:52Z first\n2027-01-02T11:10:53Z second\n" {
		t.Errorf("got %q, %v", got, err)
	}
	since := time.Date(2027, 1, 2, 11, 10, 53, 0, time.UTC)
	if got, err := m.client.Logs(ctx, "palworld", since); err != nil || got != "2027-01-02T11:10:53Z second\n" {
		t.Errorf("got %q, %v", got, err)
	}
	if got, err := m.client.Logs(ctx, "vrising", time.Time{}); err != nil || got != "" {
		t.Errorf("without a container: got %q, %v", got, err)
	}
	if _, err := m.client.Logs(ctx, "--help", time.Time{}); err == nil {
		t.Error("an unknown game should be an error")
	}
	m.write("cut", "")
	if _, err := m.client.Logs(ctx, "palworld", since); err == nil {
		t.Error("incomplete logs should be an error")
	}
}

func TestEngineDown(t *testing.T) {
	m := newMachine(t)
	m.write("down", "")
	if _, err := m.client.Status(context.Background()); err == nil || !strings.Contains(err.Error(), "docker compose") {
		t.Errorf("got %v", err)
	}
	// It is found again without a restart.
	os.Remove(filepath.Join(m.dir, "down"))
	m.status()
}

func TestSocket(t *testing.T) {
	m := newMachine(t)
	if info, err := os.Stat(m.client.Socket); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("got %v, %v", info.Mode(), err)
	}
	if _, err := listen(m.client.Socket); err == nil {
		t.Error("the socket of a running nservd was replaced")
	}
	// Left by a crash.
	path := filepath.Join(m.dir, "left.sock")
	m.write("left.sock", "")
	listener, err := listen(path)
	if err != nil {
		t.Fatal(err)
	}
	listener.Close()
}
