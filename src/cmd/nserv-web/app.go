package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nserv/internal/metrics"
	"nserv/internal/nserv"
)

const (
	readTimeout  = time.Minute
	writeTimeout = 15 * time.Minute
	outputLines  = 12
	maxFormSize  = 1 << 20
)

//go:embed templates static
var files embed.FS

// Operation is what the pages show of an operation: one of nservd, or a command on the saves started from the
// interface.
type Operation struct {
	Nservd   string // its ID in nservd, empty for a command on the saves
	Label    string
	Step     string
	Author   string // empty if it was started from the interface
	Result   string // once it ended without an error
	Running  bool
	Error    string
	Hints    []nserv.Hint
	Output   string
	finished time.Time
}

// ID tells two failures apart in the page, which keeps the one it already shows.
func (o Operation) ID() int64 { return o.finished.UnixMilli() }

type App struct {
	nserv     *nserv.Client
	auth      *Auth
	uploadDir string
	templates *template.Template
	assets    string // hash of the static files, so that browsers never mix two versions

	metrics *metrics.Collector
	// The sidebar must not wait for the container engine.
	lastKnown atomic.Pointer[nserv.Snapshot]

	operationMu sync.Mutex
	operation   Operation // the last command on the saves
	dismissed   string    // ID of the operation of nservd whose failure is hidden

	saveMu      sync.Mutex
	activeSaves map[string]cachedSave
}

func NewApp(client *nserv.Client, auth *Auth, uploadDir string) (*App, error) {
	app := &App{nserv: client, auth: auth, uploadDir: uploadDir, activeSaves: make(map[string]cachedSave)}
	app.metrics = metrics.NewCollector(app.findGame)
	hash := sha256.New()
	err := fs.WalkDir(files, "static", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := files.ReadFile(path)
		hash.Write(content)
		return err
	})
	if err != nil {
		return nil, err
	}
	app.assets = hex.EncodeToString(hash.Sum(nil))[:12]
	app.templates, err = template.New("").Funcs(template.FuncMap{
		"assets": func() string { return app.assets },
		"title":  title,
		"label":  app.label,
		"phase":  phaseLabel,
		"class":  func(label string) string { return strings.ToLower(strings.ReplaceAll(label, " ", "-")) },
		"dot": func(game nserv.Game, active string, swap bool) Dot {
			return Dot{Game: game, Active: game.Name == active, Swap: swap}
		},
		"actions": func(live Live, game nserv.Game, page string) Actions {
			return Actions{Game: game.Name, Active: live.Active, Busy: live.Busy, Page: page}
		},
	}).ParseFS(files, "templates/*.html")
	return app, err
}

func title(name string) string {
	if name == "" {
		return ""
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

// label is the name of a game shown to people.
func (a *App) label(game string) string {
	if snap := a.lastKnown.Load(); snap != nil {
		if found, ok := snap.Find(game); ok && found.Label != "" {
			return found.Label
		}
	}
	return title(game)
}

func phaseLabel(phase nserv.Phase) string {
	switch phase {
	case nserv.PhaseStarting:
		return "Starting"
	case nserv.PhaseReady:
		return "Running"
	case nserv.PhaseUnresponsive:
		return "Not responding"
	case nserv.PhaseCrashed:
		return "Crashed"
	}
	return "Stopped"
}

func (a *App) Handler() http.Handler {
	private := http.NewServeMux()
	private.HandleFunc("GET /{$}", a.home)
	private.HandleFunc("GET /live", a.live)
	private.HandleFunc("GET /monitoring", a.monitoring)
	private.HandleFunc("POST /logout", a.logout)
	private.HandleFunc("POST /stop", a.stop)
	private.HandleFunc("POST /restart", a.restart)
	private.HandleFunc("POST /update", a.update)
	private.HandleFunc("POST /cancel", a.cancel)
	private.HandleFunc("POST /dismiss", a.dismiss)
	private.HandleFunc("GET /games/{game}", a.game)
	private.HandleFunc("GET /games/{game}/cover", a.image(func(g nserv.Game) string { return g.Cover }))
	private.HandleFunc("GET /games/{game}/icon", a.image(func(g nserv.Game) string { return g.Icon }))
	private.HandleFunc("POST /games/{game}/start", a.startGame)
	private.HandleFunc("GET /games/{game}/{tab}", a.game)
	private.HandleFunc("POST /games/{game}/backup", a.backup)
	private.HandleFunc("POST /games/{game}/saves/new", a.newSave)
	private.HandleFunc("POST /games/{game}/saves/import", a.importSave)
	private.HandleFunc("POST /games/{game}/saves/{save}/use", a.useSave)
	private.HandleFunc("POST /games/{game}/saves/{save}/restore", a.restoreSave)
	private.HandleFunc("POST /games/{game}/saves/{save}/rename", a.renameSave)
	private.HandleFunc("POST /games/{game}/saves/{save}/delete", a.deleteSave)
	private.HandleFunc("GET /games/{game}/saves/{save}/export", a.exportSave)

	mux := http.NewServeMux()
	static := http.FileServerFS(files)
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("v") == a.assets {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		static.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /login", a.loginPage)
	mux.HandleFunc("POST /login", a.login)
	mux.Handle("/", a.requireLogin(private))
	return securityHeaders(http.NewCrossOriginProtection().Handler(mux))
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy",
			"default-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; object-src 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		if isHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case a.auth.LoggedIn(r):
			next.ServeHTTP(w, r)
		case isHTMX(r):
			w.Header().Set("HX-Redirect", "/login")
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		}
	})
}

func isHTMX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

// render builds the page first: a failure never sends half of it.
func (a *App) render(w http.ResponseWriter, code int, name string, data any) {
	var page bytes.Buffer
	if err := a.templates.ExecuteTemplate(&page, name, data); err != nil {
		slog.Error("cannot render", "template", name, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	page.WriteTo(w)
}

// Nav is the sidebar. Current is "games", "monitoring", a game after "game:", or nothing.
type Nav struct {
	Current string
	Games   []nserv.Game
	Active  string
}

func (a *App) nav(current string) Nav {
	nav := Nav{Current: current}
	if snap := a.lastKnown.Load(); snap != nil {
		nav.Games, nav.Active = snap.Games, snap.ActiveName
	}
	return nav
}

// Dot is the state of a game in the sidebar. Swap is set in the answers to htmx.
type Dot struct {
	Game   nserv.Game
	Active bool
	Swap   bool
}

type ErrorPage struct {
	Nav  Nav
	Text string
}

func (a *App) renderError(w http.ResponseWriter, code int, text string) {
	a.render(w, code, "error", ErrorPage{a.nav(""), text})
}

func (a *App) snapshot(ctx context.Context) (nserv.Snapshot, error) {
	snap, err := a.nserv.Status(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("cannot read the state", "error", err)
		}
		return snap, err
	}
	before := a.lastKnown.Swap(&snap)
	// An operation makes a backup, wherever it was started.
	if snap.Last != nil && (before == nil || before.Last == nil || before.Last.ID != snap.Last.ID) {
		a.forgetSaves()
	}
	return snap, nil
}

// unavailable tells why the state cannot be read.
func unavailable(err error) string { return "The state of the games is unavailable. " + message(err) }

// read runs a command that prints JSON.
func (a *App) read(ctx context.Context, into any, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	var out bytes.Buffer
	if err := a.nserv.Run(ctx, nil, &out, args...); err != nil {
		return err
	}
	return json.Unmarshal(out.Bytes(), into)
}

// write runs a command that changes something: it goes on even if the visitor leaves.
func (a *App) write(ctx context.Context, stdin io.Reader, args ...string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	defer a.forgetSaves()
	return a.nserv.Run(ctx, stdin, io.Discard, args...)
}

// start launches a long command on the saves, followed in the "live" part of the pages.
func (a *App) start(label string, args ...string) error {
	a.operationMu.Lock()
	defer a.operationMu.Unlock()
	err := a.nserv.Start(func(err error) {
		a.forgetSaves()
		a.operationMu.Lock()
		defer a.operationMu.Unlock()
		a.operation.Running = false
		a.operation.finished = time.Now()
		if err != nil {
			slog.Error("operation failed", "operation", label, "error", err)
			a.operation.Error = message(err)
			var failure *nserv.OperationError
			if errors.As(err, &failure) {
				a.operation.Hints = failure.Hints
			}
		}
	}, args...)
	if err != nil {
		return err
	}
	a.operation = Operation{Label: label, Running: true}
	return nil
}

const (
	// doneShown is how long a success stays in the pages.
	doneShown = 20 * time.Second
	// failureShown is for the failures of nservd: they stay there after a restart of the interface.
	failureShown = 24 * time.Hour
)

// lastSaveCommand is false if there is nothing to show any more.
func (a *App) lastSaveCommand() (Operation, bool) {
	a.operationMu.Lock()
	defer a.operationMu.Unlock()
	operation := a.operation
	// A failure stays until the next operation.
	if operation.Label == "" ||
		(!operation.Running && operation.Error == "" && time.Since(operation.finished) > doneShown) {
		return Operation{}, false
	}
	if operation.Running || operation.Error != "" {
		content, _ := os.ReadFile(a.nserv.LogPath)
		operation.Output = tail(string(content), outputLines)
	}
	operation.Result = "Done"
	return operation, true
}

// currentOperation is the one to show: in progress, or the last one for a while.
func (a *App) currentOperation(ctx context.Context, snap nserv.Snapshot) *Operation {
	own, hasOwn := a.lastSaveCommand()
	if hasOwn && own.Running {
		return &own
	}
	if snap.Busy {
		if snap.Operation == nil || snap.Operation.ID == "" {
			return nil
		}
		operation := a.describe(*snap.Operation)
		operation.Running = true
		operation.Output = a.output(ctx, operation.Nservd)
		return &operation
	}
	if last := snap.Last; last != nil && (!hasOwn || last.Ended.After(own.finished)) {
		if operation, ok := a.ended(ctx, *last); ok {
			return &operation
		}
	}
	if hasOwn {
		return &own
	}
	return nil
}

// ended is false if the operation is not worth showing any more. What was cut is told by Live.Interrupted.
func (a *App) ended(ctx context.Context, record nserv.Record) (Operation, bool) {
	a.operationMu.Lock()
	dismissed := a.dismissed == record.ID
	a.operationMu.Unlock()
	age := time.Since(record.Ended)
	operation := a.describe(record.Operation)
	operation.finished = record.Ended
	switch record.Result {
	case nserv.ResultFailed:
		if dismissed || age > failureShown {
			return operation, false
		}
		operation.Error, operation.Hints = message(record.Err()), record.Hints
		operation.Output = a.output(ctx, record.ID)
		return operation, true
	case nserv.ResultCancelled:
		operation.Result = "Cancelled"
	case nserv.ResultSkipped:
		operation.Result = "Skipped, someone is playing"
	case nserv.ResultDone:
		operation.Result = "Done"
	default:
		return operation, false
	}
	return operation, age <= doneShown
}

func (a *App) describe(operation nserv.Operation) Operation {
	shown := Operation{Nservd: operation.ID, Label: "Another operation", Step: operation.Step.Text(), Author: operation.Author}
	if text, ok := operationTexts[operation.Name]; ok {
		shown.Label = strings.TrimSpace(text.running + " " + a.label(operation.Game))
	}
	if shown.Author == webAuthor {
		shown.Author = ""
	}
	return shown
}

// output is not worth an error: the rest of the page tells what happens.
func (a *App) output(ctx context.Context, id string) string {
	output, err := a.nserv.Output(ctx, id)
	if err != nil {
		return ""
	}
	return tail(output, outputLines)
}

func tail(content string, count int) string {
	lines := strings.Split(strings.TrimSpace(cleanOutput(content)), "\n")
	return strings.Join(lines[max(0, len(lines)-count):], "\n")
}

// cleanOutput keeps the last state of the lines that a progress bar rewrites.
func cleanOutput(s string) string {
	lines := strings.Split(strings.ReplaceAll(nserv.StripANSI(s), "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = line[strings.LastIndex(line, "\r")+1:]
	}
	return strings.Join(lines, "\n")
}

// message is what the visitor sees, with one error per line.
func message(err error) string {
	var failure *nserv.OperationError
	switch {
	case errors.Is(err, nserv.ErrBusy):
		return "Another operation is already running."
	case errors.As(err, &failure) && len(failure.Messages) > 0:
		return strings.Join(failure.Messages, "\n")
	}
	slog.Error("unexpected error", "error", err)
	return fmt.Sprintf("nserv failed: %v", err)
}
