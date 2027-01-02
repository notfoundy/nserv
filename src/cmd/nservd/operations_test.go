package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"nserv/internal/engine"
	"nserv/internal/games"
	"nserv/internal/nserv"
)

// fakeEngine runs the scripts of nservd for real, in the data folder. A game runs while up/<game> exists, which
// holds its number of restarts. Files change what happens:
//
//	fail-<step>, fail-<step>-<game>   the step fails
//	pause-<step>                      the step waits until this file is gone, and creates "paused"
//	crash-<game>                      the game crashes in a loop
//	packets                           added to the network traffic each time it is read
const fakeEngine = `#!/bin/sh
cd "$(dirname "$0")"
root="$PWD"
echo "$*" >>calls
step() {
	if [ -e "pause-$1" ]; then
		touch paused
		while [ -e "pause-$1" ]; do sleep 0.02; done
	fi
	[ ! -e "fail-$1" ] && [ ! -e "fail-$1-$2" ] || { echo "$1 failed" >&2; exit 1; }
}
[ ! -e down ] || exit 1
case "$*" in
"compose version") exit ;;
"compose --project-name game-"*) game="${3#game-}"; shift 7 ;;
esac
case "$*" in
"config --quiet") step config $game ;;
"pull") step pull $game; cp remote local ;;
"down") step down $game; rm -f "up/$game" ;;
"up --detach") step up $game; [ -e "up/$game" ] || echo 0 >"up/$game" ;;
"logs --tail 30") echo "password=hunter2" ;;
"ps --all --quiet "*) ls up | sed 's/^/id-/' ;;
"inspect --format "*)
	shift 3
	for id; do
		game="${id#id-}"
		[ ! -e "crash-$game" ] || echo $(($(cat "up/$game") + 1)) >"up/$game"
		echo '{"project":"game-'$game'","env":[],"status":"running","restarts":'$(cat "up/$game")',"pid":1,"started":"2027-01-02T10:00:00Z","health":""}'
	done ;;
"image inspect --format "*) cat local ;;
"image inspect "*) ;;
"image rm "*) ;;
"exec --interactive id-"*" cat /proc/net/dev")
	step traffic
	echo $(($(cat total) + $(cat packets))) >total
	printf 'Inter-| Receive\n face |bytes packets\n    lo: 9 %s000\n  eth0:9 %s 0\n' $(cat total) $(cat total) ;;
"exec --interactive id-palworld curl "*) step players; echo '{"currentplayernum":'$(cat players)',"maxplayernum":4}' ;;
"run "*)
	while [ "$1" != sh ]; do
		if [ "$1" = --volume ]; then data="${2%:/data:*}"; fi
		shift
	done
	step run "$(basename "$data")"
	[ ! -e corrupt ] || { echo junk; exit; }
	cd "$data" && exec "$@" ;;
*) echo "unexpected: $*" >&2; exit 1 ;;
esac
`

// lab is a server with the games a, b and palworld.
type lab struct {
	t      *testing.T
	dir    string
	config Config
	daemon *Daemon
	client *nserv.Client
	halt   func() // stops nservd like systemd does
}

func newLab(t *testing.T) *lab {
	t.Helper()
	t.Parallel()
	dir, err := os.MkdirTemp("", "nservd")
	if err != nil {
		t.Fatal(err)
	}
	l := &lab{t: t, dir: dir, config: Config{
		InstallDir: dir + "/app", ConfigDir: dir + "/etc", DataDir: dir + "/data", BackupDir: dir + "/backups", StateDir: dir,
		BackupKeep: 3, StartCheck: 30 * time.Millisecond, TrafficCheck: 100 * time.Millisecond,
	}}
	l.write("docker", fakeEngine)
	l.write("local", "sha256:v1")
	l.write("remote", "sha256:v1")
	l.write("total", "0")
	os.Mkdir(dir+"/up", 0o755)
	for _, game := range []string{"a", "b", "palworld"} {
		l.write("app/games/"+game+"/compose.yml", "services:\n  game:\n    image: example/"+game+"\n")
		l.write("app/games/"+game+"/game.toml", `label = "`+game+`"`)
		l.write("app/games/"+game+"/icon.jpg", "")
		l.write("app/games/"+game+"/cover.jpg", "")
		l.write("app/games/"+game+"/backup-paths", "# comment\nsaved/my world\n")
		l.write("etc/games/"+game+".env", "")
		l.write("data/"+game+"/saved/my world", "world of "+game)
		l.write("data/"+game+"/password", "secret")
	}
	script, err := os.ReadFile("../../../cli/lib/loading.sh")
	if err != nil {
		t.Fatal(err)
	}
	l.write("app/lib/loading.sh", string(script))
	l.boot()
	t.Cleanup(func() {
		l.halt()
		os.RemoveAll(dir)
	})
	return l
}

func (l *lab) engine() *engine.Engine { return &engine.Engine{Candidates: []string{l.dir + "/docker"}} }

// boot starts nservd, which repairs what was cut.
func (l *lab) boot() {
	l.t.Helper()
	list, err := games.Load(l.config.InstallDir + "/games")
	if err != nil {
		l.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if l.daemon, err = NewDaemon(ctx, l.engine(), list, l.config); err != nil {
		l.t.Fatal(err)
	}
	l.client = &nserv.Client{Socket: filepath.Join(l.dir, nserv.SocketName)}
	listener, err := listen(l.client.Socket)
	if err != nil {
		l.t.Fatal(err)
	}
	server := &http.Server{Handler: l.daemon.Handler()}
	go server.Serve(listener)
	daemon := l.daemon
	l.halt = func() {
		cancel()
		daemon.running.Wait()
		server.Close()
		listener.Close() // in case the server had no time to start
	}
	l.daemon.resume()
	l.daemon.running.Wait()
}

func (l *lab) write(name, content string) {
	l.t.Helper()
	path := filepath.Join(l.dir, name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o755)); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lab) remove(name string) {
	l.t.Helper()
	if err := os.Remove(filepath.Join(l.dir, name)); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lab) launch(name, game string) nserv.Record {
	l.t.Helper()
	record, err := l.client.Launch(l.t.Context(), nserv.Request{Name: name, Game: game, Author: "test"})
	if err != nil {
		l.t.Fatal(err)
	}
	return record
}

func (l *lab) follow(id string) nserv.Record {
	l.t.Helper()
	record, err := l.client.Follow(l.t.Context(), id, &strings.Builder{})
	if err != nil {
		l.t.Fatal(err)
	}
	return record
}

// do runs an operation to its end.
func (l *lab) do(name, game string, want nserv.Result) nserv.Record {
	l.t.Helper()
	os.Remove(filepath.Join(l.dir, "calls"))
	record := l.follow(l.launch(name, game).ID)
	if record.Result != want {
		output, _ := l.client.Output(l.t.Context(), record.ID)
		l.t.Fatalf("%s %s: got %q, want %q\n%s", name, game, record.Result, want, output)
	}
	return record
}

// pausedAt launches an operation and waits until it reaches a step of the engine.
func (l *lab) pausedAt(step, name, game string) nserv.Record {
	l.t.Helper()
	os.Remove(filepath.Join(l.dir, "paused"))
	l.write("pause-"+step, "")
	record := l.launch(name, game)
	for range 500 {
		if _, err := os.Stat(filepath.Join(l.dir, "paused")); err == nil {
			return record
		}
		time.Sleep(10 * time.Millisecond)
	}
	l.t.Fatalf("%s never reaches %s", name, step)
	return record
}

func (l *lab) called(command string) bool {
	content, _ := os.ReadFile(filepath.Join(l.dir, "calls"))
	return strings.Contains(string(content), command)
}

// is checks the games that run and the state file.
func (l *lab) is(up, wanted, operation, target string) {
	l.t.Helper()
	files, _ := filepath.Glob(filepath.Join(l.dir, "up", "*"))
	for i := range files {
		files[i] = filepath.Base(files[i])
	}
	if got := strings.Join(files, " "); got != up {
		l.t.Errorf("running: got %q, want %q", got, up)
	}
	want := fmt.Sprintf("wanted=%s\noperation=%s\ntarget=%s\n", wanted, operation, target)
	if got, _ := os.ReadFile(filepath.Join(l.dir, "state")); string(got) != want {
		l.t.Errorf("state: got %q, want %q", got, want)
	}
}

func (l *lab) backups(game string) []string {
	files, _ := filepath.Glob(filepath.Join(l.dir, "backups", game, "default", "*"))
	return files
}

func TestStartStopRestart(t *testing.T) {
	l := newLab(t)
	l.do(nserv.Update, "", nserv.ResultDone) // no active game
	l.do(nserv.Start, "a", nserv.ResultDone)
	l.is("a", "a", "", "")
	if len(l.backups("a")) != 0 {
		t.Error("nothing had to be backed up")
	}

	l.do(nserv.Start, "b", nserv.ResultDone)
	l.is("b", "b", "", "")
	if got := l.backups("a"); len(got) != 1 || !strings.HasSuffix(got[0], ".tar.gz") {
		t.Errorf("got %q", got)
	}

	l.do(nserv.Start, "b", nserv.ResultDone)
	if l.called(" pull") || l.called(" down") {
		t.Error("an active game was started again")
	}

	l.do(nserv.Restart, "", nserv.ResultDone)
	if l.called(" pull") || !l.called(" down") || !l.called(" up --detach") {
		t.Error("restart should only stop and start")
	}
	l.is("b", "b", "", "")

	// Started without nserv.
	l.write("up/a", "0")
	record := l.do(nserv.Stop, "", nserv.ResultDone)
	l.is("", "", "", "")
	if record.Author != "test" || record.Ended.IsZero() {
		t.Errorf("got %+v", record)
	}
	if len(l.backups("a")) != 2 && len(l.backups("b")) == 0 {
		t.Error("both games should be backed up")
	}
	l.do(nserv.Stop, "", nserv.ResultDone)

	l.do(nserv.Start, "a", nserv.ResultDone)
	l.remove("up/a")
	l.do(nserv.Start, "a", nserv.ResultDone) // after a crash
	l.is("a", "a", "", "")
	if l.do(nserv.Stop, "b", nserv.ResultFailed); !l.called("ps") || l.called(" down") {
		t.Error("another game was stopped")
	}

	history, err := l.client.History(t.Context())
	if err != nil || len(history) != 10 || history[0].Name != nserv.Stop || history[9].Name != nserv.Update {
		t.Errorf("got %v, %+v", err, history)
	}
}

func TestNothingIsStoppedBeforeTheGameIsReady(t *testing.T) {
	l := newLab(t)
	l.do(nserv.Start, "a", nserv.ResultDone)
	for _, file := range []string{"fail-pull", "fail-config"} {
		l.write(file, "")
		for _, operation := range [][2]string{{nserv.Start, "b"}, {nserv.Update, ""}} {
			l.do(operation[0], operation[1], nserv.ResultFailed)
			if l.called(" down") {
				t.Errorf("%s: %s stopped the game", file, operation[0])
			}
		}
		l.remove(file)
	}
	l.remove("etc/games/b.env")
	record := l.do(nserv.Start, "b", nserv.ResultFailed)
	if len(record.Hints) != 2 || record.Hints[0].Command != fmt.Sprintf("install -m 600 %[1]s/app/games/b/.env.example %[1]s/etc/games/b.env", l.dir) {
		t.Errorf("got %+v", record)
	}
	// A game that cannot be backed up must not be stopped.
	l.write("etc/games/b.env", "")
	for _, paths := range []string{"# nothing\n", "/etc\n", "x/../../y\n", "--help\n"} {
		l.write("app/games/a/backup-paths", paths)
		l.do(nserv.Start, "b", nserv.ResultFailed)
		l.do(nserv.Stop, "", nserv.ResultFailed)
		if l.called(" down") {
			t.Errorf("%q: the game was stopped", paths)
		}
	}
	l.is("a", "a", "", "")
}

func TestFailures(t *testing.T) {
	l := newLab(t)
	l.do(nserv.Start, "a", nserv.ResultDone)

	for _, cause := range []string{"crash-b", "fail-up-b", "fail-down-a", "fail-run-a", "corrupt"} {
		l.write(cause, "")
		record := l.do(nserv.Start, "b", nserv.ResultFailed)
		l.is("a", "a", "", "")
		if got := strings.Join(record.Messages, "\n"); !strings.Contains(got, "a is active again") || strings.Contains(got, "hunter2") {
			t.Errorf("%s: got %q", cause, got)
		}
		l.remove(cause)
	}
	if got := l.backups("a"); slices.ContainsFunc(got, func(name string) bool { return strings.HasSuffix(name, ".part") }) {
		t.Errorf("an incomplete archive is left: %q", got)
	}

	l.write("corrupt", "")
	l.do(nserv.Update, "", nserv.ResultFailed)
	l.is("a", "a", "", "")
	l.do(nserv.Backup, "", nserv.ResultFailed)
	l.do(nserv.Stop, "", nserv.ResultFailed)
	l.is("", "", "", "")
	l.remove("corrupt")

	l.write("crash-b", "")
	l.do(nserv.Start, "b", nserv.ResultFailed)
	l.is("", "", "", "")
	l.do(nserv.Backup, "", nserv.ResultFailed) // no active game

	// The engine stops first during a shutdown: this is not a failure of the game.
	l.remove("crash-b")
	l.do(nserv.Start, "a", nserv.ResultDone)
	l.pausedAt("down", nserv.Update, "")
	l.write("down", "")
	l.write("fail-down", "")
	l.remove("pause-down")
	l.daemon.running.Wait()
	l.is("a", "a", "update", "a")
	l.halt()
	l.remove("down")
	l.remove("fail-down")
	l.boot()
	l.is("a", "a", "", "")
}

func TestOldImageIsRemoved(t *testing.T) {
	l := newLab(t)
	l.do(nserv.Start, "a", nserv.ResultDone)
	if l.do(nserv.Update, "", nserv.ResultDone); l.called("image rm") {
		t.Error("the current image was removed")
	}
	l.write("remote", "sha256:v2")
	if l.do(nserv.Update, "", nserv.ResultDone); !l.called("image rm sha256:v1") {
		t.Error("the old image was kept")
	}
}

func TestBackups(t *testing.T) {
	l := newLab(t)
	for _, name := range []string{"20260101-050000", "20260102-050000", "20260103-050000", "pre-restore-20260101-050000"} {
		l.write("backups/a/default/"+name+".tar.gz", "")
	}
	l.write("backups/a/0123abcd/20260101-050000.tar.gz", "")
	l.do(nserv.Backup, "a", nserv.ResultDone)
	got := l.backups("a")
	if len(got) != 4 || filepath.Base(got[0]) != "20260102-050000.tar.gz" || !strings.Contains(got[3], "pre-restore") {
		t.Errorf("got %q", got)
	}
	if others, _ := filepath.Glob(l.dir + "/backups/a/0123abcd/*"); len(others) != 1 {
		t.Error("the backups of another save were deleted")
	}
	// Without the configuration.
	out := l.dir + "/out"
	os.Mkdir(out, 0o755)
	if err := l.engine().Run(t.Context(), engine.Command{Args: []string{"run", "--volume", out + ":/data:rw", "sh", "-euc", "tar -xzf '" + got[2] + "'"}}); err != nil {
		t.Fatal(err)
	}
	if world, _ := os.ReadFile(out + "/saved/my world"); string(world) != "world of a" {
		t.Errorf("got %q", world)
	}
	if _, err := os.Stat(out + "/password"); err == nil {
		t.Error("the backup holds the configuration")
	}

	l.daemon.config.BackupKeep = 0
	l.do(nserv.Backup, "a", nserv.ResultDone)
	if got := l.backups("a"); len(got) != 2 {
		t.Errorf("the last backup must stay: %q", got)
	}
	// A game that never started.
	os.RemoveAll(l.dir + "/data/b")
	l.do(nserv.Backup, "b", nserv.ResultDone)
	if got := l.backups("b"); len(got) != 0 {
		t.Errorf("got %q", got)
	}
}

func TestCancel(t *testing.T) {
	l := newLab(t)
	l.do(nserv.Start, "a", nserv.ResultDone)
	for _, tt := range []struct{ step, name, game string }{
		{"pull", nserv.Start, "b"},
		{"down", nserv.Start, "b"},
		{"run", nserv.Start, "b"},
		{"pull", nserv.Update, ""},
		{"down", nserv.Update, ""},
		{"run", nserv.Update, ""},
		{"down", nserv.Stop, ""},
		{"run", nserv.Stop, ""},
		{"run", nserv.Backup, ""},
	} {
		os.Remove(filepath.Join(l.dir, "calls"))
		record := l.pausedAt(tt.step, tt.name, tt.game)
		if _, err := l.client.Launch(t.Context(), nserv.Request{Name: nserv.Stop}); !errors.Is(err, nserv.ErrBusy) {
			t.Errorf("a second operation: got %v", err)
		}
		snap, err := l.client.Status(t.Context())
		if err != nil || !snap.Busy || snap.Operation == nil || snap.Operation.ID != record.ID || snap.Operation.Author != "test" {
			t.Errorf("got %+v, %v", snap, err)
		}
		if err := l.client.Cancel(t.Context(), record.ID); err != nil {
			t.Fatal(err)
		}
		l.remove("pause-" + tt.step)
		if record = l.follow(record.ID); record.Result != nserv.ResultCancelled || record.Err() != nil {
			t.Errorf("%s at %s: got %+v", tt.name, tt.step, record)
		}
		l.is("a", "a", "", "")
		if tt.step == "pull" && l.called(" down") {
			t.Errorf("%s: the game was stopped", tt.name)
		}
		if left, _ := filepath.Glob(l.dir + "/backups/*/*/*.part"); len(left) > 0 {
			t.Errorf("%s: incomplete archive: %q", tt.name, left)
		}
	}
	if err := l.client.Cancel(t.Context(), l.do(nserv.Backup, "", nserv.ResultDone).ID); err == nil {
		t.Error("a finished operation was cancelled")
	}
}

// nservd stops in the middle of each operation, then starts again.
func TestResume(t *testing.T) {
	for _, tt := range []struct {
		step, name, game string
		up, wanted       string
		backup           bool // of a, before nservd is done
	}{
		{"pull", nserv.Start, "b", "a", "a", false},
		{"down", nserv.Start, "b", "a", "a", false},
		{"run", nserv.Start, "b", "a", "a", false},
		{"up", nserv.Start, "b", "a", "a", true},
		{"pull", nserv.Update, "", "a", "a", false},
		{"down", nserv.Update, "", "a", "a", true},
		{"run", nserv.Update, "", "a", "a", true},
		{"up", nserv.Restart, "", "a", "a", true},
		{"down", nserv.Stop, "", "", "", true},
		{"run", nserv.Stop, "", "", "", true},
		{"run", nserv.Backup, "", "a", "a", false},
	} {
		t.Run(tt.name+" at "+tt.step, func(t *testing.T) {
			l := newLab(t)
			l.do(nserv.Start, "a", nserv.ResultDone)
			cut := l.pausedAt(tt.step, tt.name, tt.game)
			l.halt()
			l.write("backups/a/default/20270101-000000.tar.gz.part", "")
			l.remove("pause-" + tt.step)
			l.boot()
			l.is(tt.up, tt.wanted, "", "")
			if record, err := l.client.Operation(t.Context(), cut.ID); err != nil || record.Result != nserv.ResultInterrupted {
				t.Errorf("got %+v, %v", record, err)
			}
			if got := l.backups("a"); tt.backup != (len(got) == 1) || len(got) > 1 || tt.backup && strings.HasSuffix(got[0], ".part") {
				t.Errorf("got %q", got)
			}
		})
	}
}

func TestResumeFromTheStateFile(t *testing.T) {
	for _, tt := range []struct {
		name              string
		up, state         string
		wantUp, wantState string
	}{
		{"the new game runs", "b", "a start b", "b", "b  "},
		{"both run", "a b", "a start b", "a", "a  "},
		{"written by an older version", "", "a switch b", "a", "a  "},
		{"first game", "", " start b", "", "  "},
		{"change of save", "", "a save a", "a", "a  "},
		{"save of a stopped game", "a", "a restore b", "a", "a  "},
		{"update, already running", "a", "a update a", "a", "a  "},
		{"game gone", "a", "a stop gone", "a", "a stop gone"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := newLab(t)
			l.halt()
			for _, game := range strings.Fields(tt.up) {
				l.write("up/"+game, "0")
			}
			state := strings.Split(tt.state, " ")
			l.write("state", fmt.Sprintf("wanted=%s\noperation=%s\ntarget=%s\n", state[0], state[1], state[2]))
			l.boot()
			state = strings.Split(tt.wantState, " ")
			l.is(tt.wantUp, state[0], state[1], state[2])
		})
	}
}

// A repair that fails must not be forgotten.
func TestResumeFails(t *testing.T) {
	l := newLab(t)
	l.halt()
	l.write("state", "wanted=a\noperation=update\ntarget=a\n")
	l.write("fail-up", "")
	l.boot()
	l.is("", "a", "update", "a")
	snap, err := l.client.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, repair, ok := snap.Interrupted(); !ok || repair != nserv.RepairStart || snap.Last == nil || snap.Last.Result != nserv.ResultFailed {
		t.Errorf("got %+v", snap)
	}
	l.remove("fail-up")
	// It does not lose the interrupted update either.
	l.do(nserv.Backup, "a", nserv.ResultDone)
	l.is("", "a", "update", "a")
	l.do(nserv.Start, "a", nserv.ResultDone)
	l.is("a", "a", "", "")

	l.halt()
	os.Remove(l.dir + "/up/a")
	l.write("state", "wanted=\noperation=stop\ntarget=a\n")
	l.write("fail-run", "")
	l.boot()
	l.is("", "", "stop", "a")
	l.remove("fail-run")
	l.do(nserv.Backup, "a", nserv.ResultDone)
	l.is("", "", "", "")
}

func TestInterruptedLoadingIsFinished(t *testing.T) {
	l := newLab(t)
	l.halt()
	l.write("data/a/.nserv-loading/files/saved/my world", "new world")
	l.write("data/a/.nserv-loading/save", "0123abcd")
	l.write("state", "wanted=a\noperation=save\ntarget=a\n")
	// As long as it cannot be finished, the game neither starts nor is backed up.
	l.write("fail-run", "")
	l.boot()
	l.is("", "a", "save", "a")
	l.do(nserv.Start, "a", nserv.ResultFailed)
	l.do(nserv.Backup, "a", nserv.ResultFailed)
	if l.called(" up --detach") || len(l.backups("a")) > 0 {
		t.Error("a half-loaded save was used")
	}
	l.remove("fail-run")
	l.do(nserv.Start, "a", nserv.ResultDone)
	if world, _ := os.ReadFile(l.dir + "/data/a/saved/my world"); string(world) != "new world" {
		t.Errorf("got %q", world)
	}
	l.do(nserv.Backup, "a", nserv.ResultDone)
	if got, _ := filepath.Glob(l.dir + "/backups/a/0123abcd/*.tar.gz"); len(got) != 1 {
		t.Error("the backup is not in the new save")
	}
}

func TestNightlyUpdate(t *testing.T) {
	l := newLab(t)
	update := func(want nserv.Result) {
		t.Helper()
		os.Remove(l.dir + "/calls")
		record, err := l.client.Launch(t.Context(), nserv.Request{Name: nserv.Update, IfEmpty: true})
		if err != nil {
			t.Fatal(err)
		}
		if record = l.follow(record.ID); record.Result != want {
			t.Errorf("got %+v, want %q", record, want)
		}
		if l.called(" down") != (want == nserv.ResultDone) {
			t.Errorf("%s: unexpected stop, or none", want)
		}
	}
	l.do(nserv.Start, "a", nserv.ResultDone) // does not tell its players
	l.write("packets", "60")
	update(nserv.ResultSkipped)
	l.write("packets", "0")
	update(nserv.ResultDone)
	l.write("fail-traffic", "")
	update(nserv.ResultFailed)
	l.remove("up/a")
	update(nserv.ResultDone) // crashed
	l.remove("fail-traffic")

	l.do(nserv.Start, "palworld", nserv.ResultDone)
	l.write("packets", "60")
	l.write("players", "0")
	update(nserv.ResultDone)
	l.write("packets", "0")
	l.write("players", "2")
	update(nserv.ResultSkipped)
	l.write("fail-players", "")
	update(nserv.ResultDone)
	l.is("palworld", "palworld", "", "")
}

func TestHistoryIsLimited(t *testing.T) {
	l := newLab(t)
	l.halt()
	for i := range historySize {
		id := fmt.Sprintf("20260101-%06d.000-0000", i)
		l.write("operations/"+id+".json", `{"id":"`+id+`","name":"stop","result":"done"}`)
		l.write("operations/"+id+".log", "")
	}
	l.boot()
	l.do(nserv.Stop, "", nserv.ResultDone)
	l.do(nserv.Stop, "", nserv.ResultDone)
	if files, _ := filepath.Glob(l.dir + "/operations/*"); len(files) != 2*historySize {
		t.Errorf("got %d files", len(files))
	}
	l.halt()
	l.boot()
	if history, err := l.client.History(t.Context()); err != nil || len(history) != historySize {
		t.Errorf("got %d, %v", len(history), err)
	}
}

func TestRefusedRequests(t *testing.T) {
	l := newLab(t)
	for _, request := range []nserv.Request{{Name: "restore"}, {Name: nserv.Start}, {Name: nserv.Start, Game: "../x"}, {Name: nserv.Stop, Game: "gone"}} {
		if _, err := l.client.Launch(t.Context(), request); err == nil {
			t.Errorf("%+v was accepted", request)
		}
	}
	// A command in Bash is running.
	lock, err := takeLock(l.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err := l.client.Launch(t.Context(), nserv.Request{Name: nserv.Stop}); !errors.Is(err, nserv.ErrBusy) {
		t.Errorf("got %v", err)
	}
	if got := cleanAuthor("A\x1b[1m\n" + strings.Repeat("é", 100)); strings.ContainsAny(got, "\x1b\n") || len([]rune(got)) != 60 {
		t.Errorf("got %q", got)
	}
}
