package main

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nserv/internal/nserv"
)

// Notice is the answer to an action.
type Notice struct {
	Text  string
	Error bool
}

func failed(err error) *Notice { return &Notice{Text: message(err), Error: true} }

// Live is the part of every page that refreshes itself. Game is empty on the home page.
type Live struct {
	Game      *nserv.Game
	Games     []nserv.Game
	Active    string
	Busy      bool
	Operation *Operation
	Notice    *Notice
	Error     string
}

// Actions are the buttons of a game.
type Actions struct {
	Game   string
	Active string
	Busy   bool
	Page   string
}

func (a Actions) IsActive() bool { return a.Game == a.Active }

type Page struct {
	Game   string
	Tab    string
	Tabs   []string
	Live   Live
	Notice *Notice
	Error  string

	Saves []Save
	Logs  string
}

func (a *App) liveData(r *http.Request, game string, notice *Notice) Live {
	live := Live{Notice: notice}
	if operation, ok := a.lastOperation(); ok {
		live.Operation = &operation
	}
	snap, err := a.snapshot(r.Context())
	if err != nil {
		live.Error = "The state of the games is unavailable."
		return live
	}
	live.Busy = snap.Busy || (live.Operation != nil && live.Operation.Running)
	live.Games = snap.Games
	if active, ok := snap.Active(); ok {
		live.Active = active.Name
		// The active game comes first.
		live.Games = slices.Clone(snap.Games)
		slices.SortStableFunc(live.Games, func(x, y nserv.Game) int {
			switch active.Name {
			case x.Name:
				return -1
			case y.Name:
				return 1
			}
			return 0
		})
	}
	if found, ok := snap.Find(game); ok {
		live.Game = &found
	}
	return live
}

func (a *App) home(w http.ResponseWriter, r *http.Request) {
	a.render(w, http.StatusOK, "home", Page{Live: a.liveData(r, "", nil)})
}

// live answers the polling. The end of an operation also refreshes the saves, see templates/game.html.
func (a *App) live(w http.ResponseWriter, r *http.Request) {
	live := a.liveData(r, r.URL.Query().Get("game"), nil)
	if r.URL.Query().Get("running") == "true" && (live.Operation == nil || !live.Operation.Running) {
		w.Header().Set("HX-Trigger", "operation-done")
	}
	a.render(w, http.StatusOK, "live", live)
}

// launch starts a long operation and answers with the live part of the page.
func (a *App) launch(w http.ResponseWriter, r *http.Request, label string, args ...string) {
	var notice *Notice
	if err := a.start(label, args...); err != nil {
		notice = failed(err)
	}
	a.render(w, http.StatusOK, "live", a.liveData(r, r.URL.Query().Get("page"), notice))
}

func (a *App) stop(w http.ResponseWriter, r *http.Request) { a.launch(w, r, "Stopping", "stop") }

func (a *App) update(w http.ResponseWriter, r *http.Request) {
	a.launch(w, r, "Updating and restarting", "update")
}

// dismiss hides the last failure.
func (a *App) dismiss(w http.ResponseWriter, r *http.Request) {
	a.operationMu.Lock()
	if !a.operation.Running {
		a.operation = Operation{}
	}
	a.operationMu.Unlock()
	a.render(w, http.StatusOK, "live", a.liveData(r, r.URL.Query().Get("page"), nil))
}

// knownGame returns the game of the URL, or answers with an error. Everything below relies on it:
// an unchecked name could be taken for an option of nserv.
func (a *App) knownGame(w http.ResponseWriter, r *http.Request) (string, bool) {
	snap, err := a.snapshot(r.Context())
	if err != nil {
		a.render(w, http.StatusServiceUnavailable, "error", "The state of the games is unavailable.")
		return "", false
	}
	game, ok := snap.Find(r.PathValue("game"))
	if !ok {
		a.render(w, http.StatusNotFound, "error", "This game does not exist.")
		return "", false
	}
	return game.Name, true
}

func (a *App) switchGame(w http.ResponseWriter, r *http.Request) {
	if game, ok := a.knownGame(w, r); ok {
		a.launch(w, r, "Starting "+title(game), "switch", game)
	}
}

func (a *App) game(w http.ResponseWriter, r *http.Request) {
	game, ok := a.knownGame(w, r)
	if !ok {
		return
	}
	tab := r.PathValue("tab")
	if tab == "" {
		http.Redirect(w, r, "/games/"+game+"/saves", http.StatusSeeOther)
		return
	}
	a.renderTab(w, r, game, tab, nil)
}

// renderTab answers with the whole page, or only with the tab if htmx asks for it.
func (a *App) renderTab(w http.ResponseWriter, r *http.Request, game, tab string, notice *Notice) {
	page := Page{Game: game, Tab: tab, Tabs: []string{"saves", "logs"}, Notice: notice}
	if !slices.Contains(page.Tabs, tab) {
		a.render(w, http.StatusNotFound, "error", "This page does not exist.")
		return
	}

	var err error
	switch tab {
	case "saves":
		var saves struct{ Games []struct{ Saves []Save } }
		if err = a.read(r.Context(), &saves, "save", "list", game, "--json"); err == nil && len(saves.Games) > 0 {
			page.Saves = saves.Games[0].Saves
			for _, save := range page.Saves {
				slices.SortFunc(save.Backups, func(x, y Backup) int { return int(y.Time - x.Time) })
			}
		}
	case "logs":
		var out bytes.Buffer
		if err = a.nserv.Run(r.Context(), nil, &out, "logs", game, "--no-follow"); err == nil {
			page.Logs = strings.TrimSpace(cleanOutput(out.String()))
		}
	}
	if err != nil {
		page.Error = message(err)
	}
	if isHTMX(r) {
		a.render(w, http.StatusOK, "tab", page)
		return
	}
	page.Live = a.liveData(r, game, nil)
	a.render(w, http.StatusOK, "game", page)
}

var errUpload = errors.New("The file could not be received entirely. Nothing was changed.")

// receive waits for the whole file before nserv sees any of it, without holding it in memory. The
// "name" field, if any, must come before the file in the form.
func (a *App) receive(r *http.Request) (file *os.File, filename, name string, err error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, "", "", errUpload
	}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return nil, "", "", errors.New("Choose a file first.")
		} else if err != nil {
			return nil, "", "", errUpload
		}
		switch part.FormName() {
		case "name":
			value, err := io.ReadAll(io.LimitReader(part, 256))
			if err != nil {
				return nil, "", "", errUpload
			}
			name = string(value)
		case "file":
			if part.FileName() == "" {
				return nil, "", "", errors.New("Choose a file first.")
			}
			file, err := os.CreateTemp(a.uploadDir, ".upload-*")
			if err != nil {
				slog.Error("cannot store the upload", "error", err)
				return nil, "", "", errUpload
			}
			// Only the open file is needed.
			os.Remove(file.Name())
			if _, err = io.Copy(file, part); err == nil {
				_, err = file.Seek(0, io.SeekStart)
			}
			if err != nil {
				file.Close()
				return nil, "", "", errUpload
			}
			return file, filepath.Base(part.FileName()), name, nil
		}
	}
}

func (a *App) backup(w http.ResponseWriter, r *http.Request) {
	if game, ok := a.knownGame(w, r); ok {
		a.launch(w, r, "Backing up "+title(game), "backup", game)
	}
}

// saveName refuses what nserv could take for an option. nserv checks the rest.
func saveName(name string) bool { return name != "" && name[0] != '-' }

func (a *App) launchSave(w http.ResponseWriter, r *http.Request, name, label string, args func(game string) []string) {
	game, ok := a.knownGame(w, r)
	if !ok {
		return
	}
	if !saveName(name) {
		notice := &Notice{Text: "Invalid save name. Use letters, digits, - and _.", Error: true}
		a.render(w, http.StatusOK, "live", a.liveData(r, game, notice))
		return
	}
	a.launch(w, r, label, args(game)...)
}

func (a *App) newSave(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("name"))
	a.launchSave(w, r, name, "Creating the save "+name, func(game string) []string {
		return []string{"save", "new", game, name}
	})
}

func (a *App) useSave(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("save")
	a.launchSave(w, r, name, "Loading the save "+name, func(game string) []string {
		return []string{"save", "use", game, name}
	})
}

func (a *App) deleteSave(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("save")
	a.launchSave(w, r, name, "Deleting the save "+name, func(game string) []string {
		return []string{"save", "delete", game, name, "--yes"}
	})
}

// restoreSave only works on the active save, like nserv. The page names the save so that a backup
// never lands in another one, if it was changed in the meantime.
func (a *App) restoreSave(w http.ResponseWriter, r *http.Request) {
	game, ok := a.knownGame(w, r)
	if !ok {
		return
	}
	save, file := r.PathValue("save"), r.FormValue("backup")
	var saves struct{ Games []struct{ Saves []Save } }
	err := a.read(r.Context(), &saves, "save", "list", game, "--json")
	known := err == nil && len(saves.Games) > 0 && slices.ContainsFunc(saves.Games[0].Saves, func(s Save) bool {
		return s.Name == save && s.Active &&
			slices.ContainsFunc(s.Backups, func(b Backup) bool { return b.File == file })
	})
	if !known {
		notice := &Notice{Text: "This backup is not in the active save any more. Reload the page.", Error: true}
		a.render(w, http.StatusOK, "live", a.liveData(r, game, notice))
		return
	}
	a.launch(w, r, "Restoring a backup", "restore", game, file, "--yes")
}

func (a *App) importSave(w http.ResponseWriter, r *http.Request) {
	game, ok := a.knownGame(w, r)
	if !ok {
		return
	}
	file, _, name, err := a.receive(r)
	if err != nil {
		a.renderTab(w, r, game, "saves", &Notice{Text: err.Error(), Error: true})
		return
	}
	defer file.Close()
	name = strings.TrimSpace(name)
	if !saveName(name) {
		a.renderTab(w, r, game, "saves", &Notice{Text: "Give a name to the save.", Error: true})
		return
	}
	if err := a.write(r.Context(), file, "save", "import", game, name); err != nil {
		a.renderTab(w, r, game, "saves", failed(err))
		return
	}
	a.renderTab(w, r, game, "saves", &Notice{Text: "The save " + name + " was added. Load it to play on it."})
}

// download sets the headers on the first byte, so that an error before it can still be a page.
type download struct {
	http.ResponseWriter
	filename string
	started  bool
}

func (d *download) Write(p []byte) (int, error) {
	if !d.started {
		d.started = true
		d.Header().Set("Content-Type", "application/gzip")
		d.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.filename}))
	}
	return d.ResponseWriter.Write(p)
}

func (a *App) exportSave(w http.ResponseWriter, r *http.Request) {
	game, ok := a.knownGame(w, r)
	if !ok {
		return
	}
	save, backup := r.PathValue("save"), r.URL.Query().Get("backup")
	if !saveName(save) || strings.HasPrefix(backup, "-") {
		a.render(w, http.StatusNotFound, "error", "This save does not exist.")
		return
	}
	args := []string{"save", "export", game, save}
	filename := game + "-" + save + "-" + time.Now().Format("20060102-1504") + ".tar.gz"
	if backup != "" {
		args = append(args, backup)
		filename = game + "-" + save + "-" + backup
	}
	out := &download{ResponseWriter: w, filename: filename}
	err := a.nserv.Run(r.Context(), nil, out, args...)
	switch {
	case err == nil:
	case out.started:
		slog.Error("export interrupted", "game", game, "error", err)
		// Breaks the connection: the browser must not keep a truncated archive.
		panic(http.ErrAbortHandler)
	default:
		a.render(w, http.StatusConflict, "error", message(err))
	}
}

type LoginPage struct{ Error string }

func (a *App) loginPage(w http.ResponseWriter, r *http.Request) {
	if a.auth.LoggedIn(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	a.render(w, http.StatusOK, "login", LoginPage{})
}

func (a *App) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	ok, blocked := a.auth.Login(w, r, r.FormValue("password"))
	switch {
	case ok:
		http.Redirect(w, r, "/", http.StatusSeeOther)
	case blocked:
		slog.Warn("too many failed logins", "address", clientAddress(r))
		a.render(w, http.StatusTooManyRequests, "login", LoginPage{"Too many attempts. Try again in 15 minutes."})
	default:
		a.render(w, http.StatusUnauthorized, "login", LoginPage{"Wrong password."})
	}
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	a.auth.Logout(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
