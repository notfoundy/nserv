package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"nserv/internal/engine"
	"nserv/internal/games"
	"nserv/internal/nserv"
)

const (
	// The bot and every open page ask for the state: this spares the container engine.
	containersCache = 2 * time.Second
	engineTimeout   = 20 * time.Second

	statsInterval = 15 * time.Second
	statsTimeout  = 10 * time.Second
	// Older numbers are unknown rather than wrong.
	statsKeep = time.Minute
)

// Config holds the folders of ./install.sh, and what the tests change.
type Config struct {
	InstallDir string // definitions of the games
	ConfigDir  string // settings and passwords
	DataDir    string // files of the games
	BackupDir  string
	StateDir   string

	BackupKeep   int           // per save
	StartCheck   time.Duration // how long a game is watched after its start
	TrafficCheck time.Duration // how long the traffic is measured, to guess if someone is playing
}

type Daemon struct {
	base    context.Context // ends with nservd
	engine  *engine.Engine
	games   []games.Game
	config  Config
	journal journal
	running sync.WaitGroup // operations

	mu         sync.Mutex
	containers []engine.Container
	readAt     time.Time
	readDuring state // the state at that time: the containers are read again once it changes

	stats atomic.Pointer[gameStats]
}

// gameStats is the last answer of a game.
type gameStats struct {
	game  string
	at    time.Time
	stats nserv.Stats
}

// NewDaemon returns a Daemon whose operations stop with the context. Call resume next.
func NewDaemon(ctx context.Context, e *engine.Engine, list []games.Game, config Config) (*Daemon, error) {
	d := &Daemon{base: ctx, engine: e, games: list, config: config}
	d.journal.dir, d.journal.resuming = filepath.Join(config.StateDir, nserv.OperationsDir), true
	return d, d.journal.open()
}

// read returns what nserv was asked to run, and the containers that exist.
func (d *Daemon) read(ctx context.Context) (state, []engine.Container, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	current, err := readState(d.config.StateDir)
	if err != nil {
		return current, nil, err
	}
	if time.Since(d.readAt) < containersCache && current.busy == d.readDuring.busy &&
		current.modified.Equal(d.readDuring.modified) {
		return current, d.containers, nil
	}
	// The result is shared, so one client leaving must not cancel it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), engineTimeout)
	defer cancel()
	containers, err := d.engine.Containers(ctx)
	if err != nil {
		return current, nil, err
	}
	d.containers, d.readAt, d.readDuring = containers, time.Now(), current
	return current, containers, nil
}

func containersOf(game string, all []engine.Container) []engine.Container {
	var found []engine.Container
	for _, c := range all {
		if c.Project == "game-"+game {
			found = append(found, c)
		}
	}
	return found
}

func (d *Daemon) find(name string) (games.Game, bool) {
	i := slices.IndexFunc(d.games, func(g games.Game) bool { return g.Name == name })
	if i < 0 {
		return games.Game{}, false
	}
	return d.games[i], true
}

// Snapshot includes the stopped containers: "nserv stop" removes them, so one that is still there but not
// running has crashed or was stopped by other means.
func (d *Daemon) Snapshot(ctx context.Context) (nserv.Snapshot, error) {
	current, containers, err := d.read(ctx)
	if err != nil {
		return nserv.Snapshot{}, err
	}
	snap := nserv.Snapshot{Busy: current.busy, Operation: current.operation, Games: []nserv.Game{}}
	running := ""
	for _, game := range d.games {
		own := containersOf(game.Name, containers)
		described := describe(game, own)
		if described.State == "running" {
			described.Stats = d.recentStats(game, described, own)
			if running == "" {
				running = game.Name
			}
		}
		snap.Games = append(snap.Games, described)
	}

	// Before the first command that writes the state, the active game is the one that runs.
	snap.ActiveName = running
	if current.written {
		snap.ActiveName = current.wanted
	}
	if _, ok := snap.Active(); !ok {
		snap.ActiveName = ""
	}
	if snap.Operation != nil {
		if _, ok := snap.Find(snap.Operation.Game); !ok {
			snap.Operation = &nserv.Operation{Name: snap.Operation.Name}
		}
	}
	d.journal.describe(&snap)
	return snap, nil
}

// describe sums up the containers of a game: the one in the worst shape wins.
func describe(game games.Game, containers []engine.Container) nserv.Game {
	g := nserv.Game{
		Name: game.Name, Label: game.Label, Icon: game.Icon, Cover: game.Cover, QueryPort: game.SteamPort,
		State: "absent", Health: "none",
	}
	for _, c := range containers {
		g.Restarts += c.Restarts
		if g.PID == 0 {
			g.PID = c.PID
		}
		if g.Started.IsZero() {
			g.Started = c.Started
		}
		if g.State == "absent" || c.Status != "running" {
			g.State = c.Status
		}
		switch {
		case c.Health == "unhealthy",
			c.Health == "starting" && g.Health != "unhealthy",
			c.Health == "healthy" && g.Health == "none":
			g.Health = c.Health
		}
	}
	return g
}

// recentStats only has the limit of the settings if the game did not answer lately, or not since it started.
func (d *Daemon) recentStats(game games.Game, described nserv.Game, containers []engine.Container) *nserv.Stats {
	var stats nserv.Stats
	last := d.stats.Load()
	if last != nil && last.game == game.Name && time.Since(last.at) <= statsKeep && !last.at.Before(described.Started) {
		stats = last.stats
	}
	if stats.Max == nil {
		stats.Max = game.Limit(containers[0].Env)
	}
	return &stats
}

// followStats is apart from the requests, which never wait for the game.
func (d *Daemon) followStats(ctx context.Context) {
	ticker := time.NewTicker(statsInterval)
	defer ticker.Stop()
	failing := false
	for {
		err := d.readStats(ctx)
		if err != nil && !failing && ctx.Err() == nil {
			slog.Warn("cannot read the stats of the game", "error", err)
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (d *Daemon) readStats(ctx context.Context) error {
	snap, err := d.Snapshot(ctx)
	if err != nil {
		return err
	}
	active, _ := snap.Active()
	game, ok := d.find(active.Name)
	if !ok || !game.HasStats() || active.Phase() != nserv.PhaseReady {
		return nil
	}
	_, containers, err := d.read(ctx)
	if err != nil {
		return err
	}
	own := containersOf(game.Name, containers)
	if len(own) == 0 {
		return nil
	}
	at := time.Now()
	stats, err := d.ask(ctx, game, own[0])
	if err != nil {
		return err
	}
	d.stats.Store(&gameStats{game.Name, at, stats})
	return nil
}

func (d *Daemon) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", d.status)
	mux.HandleFunc("GET /v1/games/{game}/logs", d.logs)
	mux.HandleFunc("POST /v1/operations", d.postOperation)
	mux.HandleFunc("GET /v1/operations", d.history)
	mux.HandleFunc("GET /v1/operations/{id}", d.getOperation)
	mux.HandleFunc("GET /v1/operations/{id}/output", d.output)
	mux.HandleFunc("POST /v1/operations/{id}/cancel", d.cancelOperation)
	return mux
}

func (d *Daemon) status(w http.ResponseWriter, r *http.Request) {
	snap, err := d.Snapshot(r.Context())
	if err != nil {
		slog.Error("cannot read the state", "error", err)
		answerError(w, http.StatusServiceUnavailable, err)
		return
	}
	answer(w, http.StatusOK, snap)
}

func answer(w http.ResponseWriter, code int, content any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(content)
}

func answerError(w http.ResponseWriter, code int, err error) {
	answer(w, code, map[string]string{"error": err.Error()})
}

// started remembers if something was sent.
type started struct {
	http.ResponseWriter
	yes bool
}

func (s *started) Write(p []byte) (int, error) {
	s.yes = true
	return s.ResponseWriter.Write(p)
}

// logs is empty for a game without a container.
func (d *Daemon) logs(w http.ResponseWriter, r *http.Request) {
	game, ok := d.find(r.PathValue("game"))
	if !ok {
		answerError(w, http.StatusNotFound, errors.New("unknown game"))
		return
	}
	since := r.URL.Query().Get("since")
	if since != "" {
		// Anything else could be taken for an option of the engine.
		if _, err := time.Parse(time.RFC3339Nano, since); err != nil {
			answerError(w, http.StatusBadRequest, errors.New("since must be a date"))
			return
		}
	}
	_, containers, err := d.read(r.Context())
	if err != nil {
		slog.Error("cannot read the state", "error", err)
		answerError(w, http.StatusServiceUnavailable, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	out := &started{ResponseWriter: w}
	for _, c := range containersOf(game.Name, containers) {
		if err := d.engine.Logs(r.Context(), c.ID, since, out); err != nil {
			if r.Context().Err() != nil {
				return
			}
			slog.Error("cannot read the logs", "game", game.Name, "error", err)
			if out.yes {
				// Breaks the connection: the client must not take these logs for complete ones.
				panic(http.ErrAbortHandler)
			}
			answerError(w, http.StatusServiceUnavailable, errors.New("the container engine does not give the logs"))
			return
		}
	}
}
