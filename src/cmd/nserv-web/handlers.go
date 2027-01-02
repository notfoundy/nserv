package main

import (
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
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

// Live is the part of every page that refreshes itself.
type Live struct {
	Page      string      // name of the game shown, empty on the home page
	Game      *nserv.Game // its state, nil if it is unavailable
	Games     []nserv.Game
	Active    string
	Busy      bool
	Operation *Operation
	Elsewhere string // command in progress on the saves that was not started from here
	// Interrupted is nil while something else is running.
	Interrupted *Interruption
	Notice      *Notice
	Error       string
	Gauges      []Gauge // not on the page of a game that is not active
	KPIs        []KPI   // only on the page of a game
}

// Interruption is an operation that was cut, with the buttons that repair it.
type Interruption struct {
	Text   string
	Advice string
	Start  []nserv.Game
	Backup string // name of a game
}

// ID changes with the content: the page keeps the one it already shows.
func (i Interruption) ID() string {
	id := "interrupted"
	for _, game := range i.Start {
		id += "-" + game.Name + "-" + game.State
	}
	return id + "-" + i.Backup
}

// Gauge is a current measure of the VPS.
type Gauge struct {
	Title   string
	Percent float64
	Text    string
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
	Nav    Nav
	Game   string
	Tab    string
	Tabs   []string
	Live   Live
	Notice *Notice
	Error  string

	Saves []Save
	Logs  *Logs
}

func (a *App) liveData(r *http.Request, game string, notice *Notice) Live {
	live := Live{Notice: notice}
	snap, err := a.snapshot(r.Context())
	if err != nil {
		if operation, ok := a.lastSaveCommand(); ok {
			live.Operation = &operation
		}
		live.Error = unavailable(err)
		// The next refresh must still be about this game.
		if last := a.lastKnown.Load(); last != nil {
			if found, ok := last.Find(game); ok {
				live.Page = found.Name
			}
		}
		return live
	}
	live.Operation = a.currentOperation(r.Context(), snap)
	live.Busy = snap.Busy || (live.Operation != nil && live.Operation.Running)
	if snap.Busy && live.Operation == nil {
		live.Elsewhere = a.inProgress(snap.Operation)
	}
	if !live.Busy {
		live.Interrupted = a.interruption(snap)
	}
	live.Games = snap.Games
	if active, ok := snap.Active(); ok {
		live.Active = active.Name
	}
	if found, ok := snap.Find(game); ok {
		live.Page, live.Game = found.Name, &found
		live.KPIs = a.kpis(r.Context(), found)
	}
	if live.Page == "" || live.Page == live.Active {
		live.Gauges = a.gauges()
	}
	return live
}

// operationTexts are what is said of an operation while it runs, and once it was cut, before the name of a game.
var operationTexts = map[string]struct{ running, cut string }{
	nserv.Start:   {"Starting", "The start of"},
	nserv.Stop:    {"Stopping", "The stop of"},
	nserv.Restart: {"Restarting", "The restart of"},
	nserv.Update:  {"Updating and restarting", "The update of"},
	nserv.Backup:  {"Backing up", "The backup of"},
	"save":        {"Changing the save of", "The change of save of"},
	"restore":     {"Restoring a backup of", "The restore of a backup of"},
}

func (a *App) inProgress(operation *nserv.Operation) string {
	what := "Another operation is running"
	if operation != nil && operation.Game != "" {
		if text, ok := operationTexts[operation.Name]; ok {
			what = text.running + " " + a.label(operation.Game)
		}
	}
	return what + ", started from the server."
}

func (a *App) interruption(snap nserv.Snapshot) *Interruption {
	operation, repair, ok := snap.Interrupted()
	if !ok {
		return nil
	}
	what := "The last operation"
	if text, ok := operationTexts[operation.Name]; ok && operation.Game != "" {
		what = text.cut + " " + a.label(operation.Game)
	}
	cut := &Interruption{Text: what + " was interrupted"}
	switch repair {
	case nserv.RepairBackup:
		cut.Advice = "Back up the game to finish properly."
		cut.Backup = operation.Game
		return cut
	case nserv.RepairStart:
		cut.Advice = "Start the game again to finish properly."
	case nserv.RepairPick:
		cut.Advice = "Choose the game to run."
		if game, ok := snap.Find(operation.Game); ok {
			cut.Start = append(cut.Start, game)
		}
	}
	if active, ok := snap.Active(); ok {
		cut.Start = append(cut.Start, active)
	}
	return cut
}

func (a *App) home(w http.ResponseWriter, r *http.Request) {
	live := a.liveData(r, "", nil)
	a.render(w, http.StatusOK, "home", Page{Nav: a.nav("games"), Live: live})
}

// live answers the polling. The end of an operation also refreshes the saves, see templates/game.html.
func (a *App) live(w http.ResponseWriter, r *http.Request) {
	live := a.liveData(r, r.URL.Query().Get("game"), nil)
	if r.URL.Query().Get("running") == "true" && (live.Operation == nil || !live.Operation.Running) {
		w.Header().Set("HX-Trigger", "operation-done")
	}
	a.render(w, http.StatusOK, "live-update", live)
}

// launch starts a long command on the saves and answers with the live part of the page.
func (a *App) launch(w http.ResponseWriter, r *http.Request, label string, args ...string) {
	a.answerLive(w, r, a.start(label, args...))
}

func (a *App) answerLive(w http.ResponseWriter, r *http.Request, err error) {
	var notice *Notice
	if err != nil {
		notice = &Notice{Text: message(err), Error: true}
	}
	a.render(w, http.StatusOK, "live-update", a.liveData(r, r.URL.Query().Get("page"), notice))
}

const webAuthor = "web interface"

// operate asks nservd for an operation.
func (a *App) operate(w http.ResponseWriter, r *http.Request, name, game string) {
	_, err := a.nserv.Launch(r.Context(), nserv.Request{Name: name, Game: game, Author: webAuthor})
	a.answerLive(w, r, err)
}

func (a *App) stop(w http.ResponseWriter, r *http.Request)    { a.operate(w, r, nserv.Stop, "") }
func (a *App) restart(w http.ResponseWriter, r *http.Request) { a.operate(w, r, nserv.Restart, "") }
func (a *App) update(w http.ResponseWriter, r *http.Request)  { a.operate(w, r, nserv.Update, "") }

// cancel names the operation: the one of the page may be over, and another one running.
func (a *App) cancel(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("operation")
	if !operationID.MatchString(id) {
		a.renderError(w, http.StatusBadRequest, "This operation does not exist.")
		return
	}
	a.answerLive(w, r, a.nserv.Cancel(r.Context(), id))
}

var operationID = regexp.MustCompile(`^[0-9a-f.-]+$`)

// dismiss hides the last failure.
func (a *App) dismiss(w http.ResponseWriter, r *http.Request) {
	a.operationMu.Lock()
	if !a.operation.Running {
		a.operation = Operation{}
	}
	if snap := a.lastKnown.Load(); snap != nil && snap.Last != nil {
		a.dismissed = snap.Last.ID
	}
	a.operationMu.Unlock()
	a.render(w, http.StatusOK, "live-update", a.liveData(r, r.URL.Query().Get("page"), nil))
}

// knownGame returns the game of the URL, or answers with an error. Everything below relies on it:
// an unchecked name could be taken for an option of nserv.
func (a *App) knownGame(w http.ResponseWriter, r *http.Request) (string, bool) {
	snap, err := a.snapshot(r.Context())
	if err != nil {
		a.renderError(w, http.StatusServiceUnavailable, unavailable(err))
		return "", false
	}
	game, ok := snap.Find(r.PathValue("game"))
	if !ok {
		a.renderError(w, http.StatusNotFound, "This game does not exist.")
		return "", false
	}
	return game.Name, true
}

func (a *App) startGame(w http.ResponseWriter, r *http.Request) {
	if game, ok := a.knownGame(w, r); ok {
		a.operate(w, r, nserv.Start, game)
	}
}

func (a *App) game(w http.ResponseWriter, r *http.Request) {
	game, ok := a.knownGame(w, r)
	if !ok {
		return
	}
	tab := r.PathValue("tab")
	if tab == "" {
		http.Redirect(w, r, "/games/"+game+"/logs", http.StatusSeeOther)
		return
	}
	a.renderTab(w, r, game, tab, nil)
}

// image serves one of the images of a game.
func (a *App) image(path func(nserv.Game) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name, ok := a.knownGame(w, r)
		if !ok {
			return
		}
		game, _ := a.lastKnown.Load().Find(name)
		w.Header().Set("Cache-Control", "private, max-age=86400")
		http.ServeFile(w, r, path(game))
	}
}

// renderTab answers with the whole page, or only with the tab if htmx asks for it.
func (a *App) renderTab(w http.ResponseWriter, r *http.Request, game, tab string, notice *Notice) {
	page := Page{Game: game, Tab: tab, Tabs: []string{"logs", "saves", "backups"}, Notice: notice}
	if !slices.Contains(page.Tabs, tab) {
		a.renderError(w, http.StatusNotFound, "This page does not exist.")
		return
	}

	var err error
	switch tab {
	case "saves", "backups":
		page.Saves, err = a.saves(r.Context(), game)
		// The save in use comes first.
		slices.SortStableFunc(page.Saves, func(x, y Save) int {
			switch {
			case x.Active == y.Active:
				return 0
			case x.Active:
				return -1
			}
			return 1
		})
		for _, save := range page.Saves {
			slices.SortFunc(save.Backups, func(x, y Backup) int { return int(y.Time - x.Time) })
		}
	case "logs":
		var from *LogPosition
		if isHTMX(r) {
			from = logPosition(r.URL.Query())
		}
		var since time.Time
		if from != nil {
			// A bit earlier, because Podman leaves out the lines of that exact time.
			since = from.Since.Add(-time.Millisecond)
		}
		var out string
		if out, err = a.nserv.Logs(r.Context(), game, since); err == nil {
			page.Logs = parseLogs(out, from)
		}
	}
	if err != nil {
		page.Error = message(err)
	}
	if tab == "logs" {
		var done func()
		w, done = compress(w, r)
		defer done()
	}
	if isHTMX(r) {
		part := "tab"
		if tab == "logs" {
			part = "log-update"
			if page.Logs == nil {
				w.Header().Set("HX-Reswap", "none")
			} else if page.Logs.Restarted {
				w.Header().Set("Logs-Restarted", "true")
			}
		}
		a.render(w, http.StatusOK, part, page)
		return
	}
	page.Live = a.liveData(r, game, nil)
	page.Nav = a.nav("game:" + game)
	a.render(w, http.StatusOK, "game", page)
}

type gzipWriter struct {
	http.ResponseWriter
	gzip *gzip.Writer
}

func (w gzipWriter) Write(p []byte) (int, error) { return w.gzip.Write(p) }

// compress is for the logs: a day of them can take 10 MB. Call done after the last write.
func compress(w http.ResponseWriter, r *http.Request) (_ http.ResponseWriter, done func()) {
	if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		return w, func() {}
	}
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Add("Vary", "Accept-Encoding")
	writer := gzip.NewWriter(w)
	return gzipWriter{w, writer}, func() { writer.Close() }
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
		a.operate(w, r, nserv.Backup, game)
	}
}

func (a *App) saves(ctx context.Context, game string) ([]Save, error) {
	var list struct{ Games []struct{ Saves []Save } }
	if err := a.read(ctx, &list, "save", "list", game, "--json"); err != nil || len(list.Games) == 0 {
		return nil, err
	}
	return list.Games[0].Saves, nil
}

var errUnknownSave = errors.New("This save does not exist any more. Reload the page.")

// knownSave returns the save of the URL, which holds its ID.
func (a *App) knownSave(r *http.Request, game string) (Save, error) {
	saves, err := a.saves(r.Context(), game)
	if err != nil {
		return Save{}, errors.New(message(err))
	}
	i := slices.IndexFunc(saves, func(s Save) bool { return s.ID == r.PathValue("save") })
	if i < 0 {
		return Save{}, errUnknownSave
	}
	return saves[i], nil
}

var errLabel = errors.New("Invalid save name. Use 1 to 50 characters, and no - at the start.")

// checkLabel refuses what nserv could take for an option. nserv checks the rest.
func checkLabel(text string) (string, error) {
	label := strings.TrimSpace(text)
	if label == "" || label[0] == '-' {
		return "", errLabel
	}
	return label, nil
}

// refuse answers with an error in the live part of the page.
func (a *App) refuse(w http.ResponseWriter, r *http.Request, game string, err error) {
	a.render(w, http.StatusOK, "live-update", a.liveData(r, game, &Notice{Text: err.Error(), Error: true}))
}

// refuseForm shows the error inside the form that was sent, which keeps what was filled in.
func (a *App) refuseForm(w http.ResponseWriter, text string) {
	w.Header().Set("HX-Retarget", "find .form-error")
	w.Header().Set("HX-Reswap", "innerHTML")
	a.render(w, http.StatusOK, "form-error", text)
}

func (a *App) newSave(w http.ResponseWriter, r *http.Request) {
	game, ok := a.knownGame(w, r)
	if !ok {
		return
	}
	label, err := checkLabel(r.FormValue("name"))
	if err != nil {
		a.refuseForm(w, err.Error())
		return
	}
	a.launch(w, r, "Creating the save "+label, "save", "new", game, label)
}

func (a *App) useSave(w http.ResponseWriter, r *http.Request) {
	game, ok := a.knownGame(w, r)
	if !ok {
		return
	}
	save, err := a.knownSave(r, game)
	if err != nil {
		a.refuse(w, r, game, err)
		return
	}
	a.launch(w, r, "Loading the save "+save.Label, "save", "use", game, save.ID)
}

func (a *App) deleteSave(w http.ResponseWriter, r *http.Request) {
	game, ok := a.knownGame(w, r)
	if !ok {
		return
	}
	save, err := a.knownSave(r, game)
	if err != nil {
		a.refuse(w, r, game, err)
		return
	}
	a.launch(w, r, "Deleting the save "+save.Label, "save", "delete", game, save.ID, "--yes")
}

// restoreSave only works on the active save, like nserv. The page tells the save so that a backup
// never lands in another one, if it was changed in the meantime.
func (a *App) restoreSave(w http.ResponseWriter, r *http.Request) {
	game, ok := a.knownGame(w, r)
	if !ok {
		return
	}
	file := r.FormValue("backup")
	save, err := a.knownSave(r, game)
	if err != nil || !save.Active || !slices.ContainsFunc(save.Backups, func(b Backup) bool { return b.File == file }) {
		a.refuse(w, r, game, errors.New("This backup is not in the active save any more. Reload the page."))
		return
	}
	a.launch(w, r, "Restoring a backup", "restore", game, file, "--yes")
}

func (a *App) renameSave(w http.ResponseWriter, r *http.Request) {
	game, ok := a.knownGame(w, r)
	if !ok {
		return
	}
	label, err := checkLabel(r.FormValue("name"))
	var save Save
	if err == nil {
		save, err = a.knownSave(r, game)
	}
	if err != nil {
		a.refuseForm(w, err.Error())
		return
	}
	if err := a.write(r.Context(), nil, "save", "rename", game, save.ID, label); err != nil {
		a.refuseForm(w, message(err))
		return
	}
	a.renderTab(w, r, game, "saves", &Notice{Text: "The save " + save.Label + " is now called " + label + "."})
}

func (a *App) importSave(w http.ResponseWriter, r *http.Request) {
	game, ok := a.knownGame(w, r)
	if !ok {
		return
	}
	file, _, name, err := a.receive(r)
	if err != nil {
		a.refuseForm(w, err.Error())
		return
	}
	defer file.Close()
	label, err := checkLabel(name)
	if err != nil {
		a.refuseForm(w, err.Error())
		return
	}
	if err := a.write(r.Context(), file, "save", "import", game, label); err != nil {
		a.refuseForm(w, message(err))
		return
	}
	a.renderTab(w, r, game, "saves", &Notice{Text: "The save " + label + " was added. Load it to play on it."})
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

var notInFilename = regexp.MustCompile(`[^\pL\pM\pN_-]+`)

func (a *App) exportSave(w http.ResponseWriter, r *http.Request) {
	game, ok := a.knownGame(w, r)
	if !ok {
		return
	}
	backup := r.URL.Query().Get("backup")
	save, err := a.knownSave(r, game)
	if errors.Is(err, errUnknownSave) || strings.HasPrefix(backup, "-") {
		a.renderError(w, http.StatusNotFound, "This save does not exist.")
		return
	} else if err != nil {
		a.renderError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	args := []string{"save", "export", game, save.ID}
	name := cmp.Or(strings.Trim(notInFilename.ReplaceAllString(save.Label, "-"), "-"), save.ID)
	filename := game + "-" + name + "-" + time.Now().Format("20060102-1504") + ".tar.gz"
	if backup != "" {
		args = append(args, backup)
		filename = game + "-" + name + "-" + backup
	}
	out := &download{ResponseWriter: w, filename: filename}
	err = a.nserv.Run(r.Context(), nil, out, args...)
	switch {
	case err == nil:
	case out.started:
		slog.Error("export interrupted", "game", game, "error", err)
		// Breaks the connection: the browser must not keep a truncated archive.
		panic(http.ErrAbortHandler)
	default:
		a.renderError(w, http.StatusConflict, message(err))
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
