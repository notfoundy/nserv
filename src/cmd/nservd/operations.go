package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"nserv/internal/nserv"
)

const (
	historySize = 50
	// followInterval is how often the output of an operation is sent to those who follow it.
	followInterval = 100 * time.Millisecond
	// resumeTimeout covers the start of the container engine, during a boot.
	resumeTimeout  = 5 * time.Minute
	resumeInterval = 3 * time.Second
)

// What an action returns, apart from nil. The reason of a failure is already in the record.
var (
	errFailed    = errors.New("the operation failed")
	errCancelled = errors.New("the operation was cancelled")
	errSkipped   = errors.New("someone is playing")
)

// journal keeps the last operations, each in <id>.json with its output in <id>.log.
type journal struct {
	dir string

	mu       sync.Mutex
	records  []nserv.Record // the oldest first
	current  *run
	resuming bool
}

// open reads the operations of the previous nservd. The ones that were running are now interrupted.
func (j *journal) open() error {
	if err := os.MkdirAll(j.dir, 0o700); err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(j.dir, "*.json"))
	if err != nil {
		return err
	}
	slices.Sort(files)
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var record nserv.Record
		if err := json.Unmarshal(content, &record); err != nil || record.ID+".json" != filepath.Base(file) {
			slog.Error("unreadable operation", "file", file, "error", err)
			continue
		}
		if record.Result == nserv.ResultRunning {
			interrupt(&record)
			if err := j.write(record); err != nil {
				return err
			}
		}
		j.records = append(j.records, record)
	}
	return nil
}

func interrupt(record *nserv.Record) {
	record.Result, record.Ended = nserv.ResultInterrupted, time.Now()
	record.Messages = append(record.Messages, "The operation was interrupted.")
}

func (j *journal) path(id, extension string) string { return filepath.Join(j.dir, id+extension) }

func (j *journal) write(record nserv.Record) error {
	content, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return replaceFile(j.path(record.ID, ".json"), content)
}

// put adds or replaces a record. Needs the mutex.
func (j *journal) put(record nserv.Record) error {
	if i := j.index(record.ID); i >= 0 {
		j.records[i] = record
	} else {
		j.records = append(j.records, record)
	}
	for len(j.records) > historySize {
		for _, extension := range []string{".json", ".log"} {
			os.Remove(j.path(j.records[0].ID, extension))
		}
		j.records = j.records[1:]
	}
	return j.write(record)
}

func (j *journal) index(id string) int {
	return slices.IndexFunc(j.records, func(r nserv.Record) bool { return r.ID == id })
}

func (j *journal) find(id string) (nserv.Record, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if i := j.index(id); i >= 0 {
		return j.records[i], true
	}
	return nserv.Record{}, false
}

// cutStep is where the operation left in the state file was cut, empty if it is unknown.
func (j *journal) cutStep(operation nserv.Operation) nserv.Step {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, r := range slices.Backward(j.records) {
		if r.Result == nserv.ResultInterrupted {
			if r.Name == operation.Name && r.Game == operation.Game {
				return r.Step
			}
			return ""
		}
	}
	return ""
}

// describe adds the operations of nservd to what the state file tells.
func (j *journal) describe(snap *nserv.Snapshot) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.current != nil {
		operation := j.current.record.Operation
		snap.Busy, snap.Operation = true, &operation
	}
	// What nservd is about to repair is not for people.
	if j.resuming && snap.Operation != nil {
		snap.Busy = true
	}
	for _, r := range slices.Backward(j.records) {
		if r.Result != nserv.ResultRunning {
			snap.Last = &r
			break
		}
	}
}

// launch starts an operation in the background.
func (d *Daemon) launch(request nserv.Request, action func(*run) error, cancellable bool) (nserv.Record, error) {
	if d.base.Err() != nil {
		return nserv.Record{}, errors.New("nservd is stopping")
	}
	// takeLock would wait for a moment.
	d.journal.mu.Lock()
	busy := d.journal.current != nil
	d.journal.mu.Unlock()
	if busy {
		return nserv.Record{}, nserv.ErrBusy
	}
	lock, err := takeLock(d.config.StateDir)
	if err != nil {
		return nserv.Record{}, err
	}
	suffix := make([]byte, 2)
	rand.Read(suffix)
	now := time.Now()
	record := nserv.Record{
		Operation: nserv.Operation{
			ID: now.UTC().Format("20060102-150405.000") + "-" + hex.EncodeToString(suffix), Name: request.Name,
			Game: request.Game, Step: nserv.StepCheck, Author: request.Author,
		},
		Started: now,
	}
	out, err := os.OpenFile(d.journal.path(record.ID, ".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		lock.Close()
		return record, err
	}
	r := &run{d: d, request: request, record: record, out: out, base: d.base, ctx: d.base}
	if cancellable {
		r.ctx, r.cancel = context.WithCancel(d.base)
	}
	d.journal.mu.Lock()
	defer d.journal.mu.Unlock()
	if err := d.journal.put(record); err != nil {
		lock.Close()
		out.Close()
		return record, err
	}
	d.journal.current = r
	d.running.Add(1)
	slog.Info("operation started", "id", record.ID, "name", record.Name, "game", record.Game, "author", record.Author)
	go func() {
		defer d.running.Done()
		r.finish(action(r), lock)
	}()
	return record, nil
}

// finish records the result. An operation cut by a stop of nservd, or of the container engine during a
// shutdown, stays in the state file: the next nservd takes care of it.
func (r *run) finish(err error, lock *os.File) {
	result := nserv.ResultDone
	switch {
	case err == nil:
	case errors.Is(err, errSkipped):
		result = nserv.ResultSkipped
	case r.base.Err() != nil, r.began && !r.engineAnswers():
		result = nserv.ResultInterrupted
	case errors.Is(err, errCancelled):
		result = nserv.ResultCancelled
		r.info("Cancelled.")
	default:
		result = nserv.ResultFailed
		if !errors.Is(err, errFailed) {
			r.err("%v", err)
		}
	}
	if r.began && !r.resumed && result != nserv.ResultInterrupted {
		if err := r.end(); err != nil {
			r.err("Cannot write in %s: %v", r.d.config.StateDir, err)
		}
	}

	j := &r.d.journal
	j.mu.Lock()
	defer j.mu.Unlock()
	if result == nserv.ResultInterrupted {
		interrupt(&r.record)
	} else {
		r.record.Result, r.record.Ended = result, time.Now()
	}
	if err := j.put(r.record); err != nil {
		slog.Error("cannot write the history", "error", err)
	}
	slog.Info("operation ended", "id", r.record.ID, "result", result, "errors", r.record.Messages)
	if r.cancel != nil {
		r.cancel()
	}
	j.current = nil
	r.out.Close()
	// Last: once the lock is free, the next operation can begin.
	lock.Close()
}

// resume ends what a reboot or a kill cut, without waiting for the next command.
func (d *Daemon) resume() {
	defer func() {
		d.journal.mu.Lock()
		d.journal.resuming = false
		d.journal.mu.Unlock()
	}()
	for deadline := time.Now().Add(resumeTimeout); ; {
		current, err := readState(d.config.StateDir)
		if err != nil {
			slog.Error("cannot read the state", "error", err)
			return
		}
		// Busy: a command in Bash survived nservd, or someone already repairs it.
		if current.busy {
			return
		}
		d.removePartialBackups()
		if current.operation == nil {
			return
		}
		if target, ok := d.find(current.operation.Game); !ok {
			return // Only a person can choose the game to run.
		} else if _, err := d.engine.Containers(d.base); err == nil {
			slog.Info("repairing an interrupted operation", "name", current.operation.Name, "game", target.Name)
			request := nserv.Request{Name: current.operation.Name, Game: target.Name, Author: "nservd"}
			if _, err := d.launch(request, (*run).resume, false); err != nil {
				slog.Error("cannot repair the interrupted operation", "error", err)
			}
			return
		} else if time.Now().After(deadline) {
			slog.Error("cannot repair the interrupted operation", "error", err)
			return
		}
		select {
		case <-d.base.Done():
			return
		case <-time.After(resumeInterval):
		}
	}
}

// removePartialBackups needs that nothing else runs: it gives up if it cannot have the lock.
func (d *Daemon) removePartialBackups() {
	lock, err := takeLock(d.config.StateDir)
	if err != nil {
		return
	}
	defer lock.Close()
	files, _ := filepath.Glob(filepath.Join(d.config.BackupDir, "*", "*", "*.tar.gz.part"))
	for _, file := range files {
		os.Remove(file)
	}
}

var actions = map[string]func(*run) error{
	nserv.Start:   (*run).start,
	nserv.Stop:    (*run).stop,
	nserv.Restart: func(r *run) error { return r.restart(false) },
	nserv.Update:  func(r *run) error { return r.restart(true) },
	nserv.Backup:  (*run).backup,
}

func (d *Daemon) postOperation(w http.ResponseWriter, r *http.Request) {
	var request nserv.Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&request); err != nil {
		answerError(w, http.StatusBadRequest, err)
		return
	}
	action, ok := actions[request.Name]
	if !ok {
		answerError(w, http.StatusBadRequest, errors.New("unknown operation"))
		return
	}
	if _, ok := d.find(request.Game); !ok && (request.Game != "" || request.Name == nserv.Start) {
		answerError(w, http.StatusNotFound, fmt.Errorf("Unknown game: '%s'. See nserv list.", request.Game))
		return
	}
	request.Author = cleanAuthor(request.Author)
	record, err := d.launch(request, action, true)
	switch {
	case errors.Is(err, nserv.ErrBusy):
		answerError(w, http.StatusConflict, err)
	case err != nil:
		slog.Error("cannot start the operation", "error", err)
		answerError(w, http.StatusInternalServerError, err)
	default:
		answer(w, http.StatusCreated, record)
	}
}

// cleanAuthor keeps a name that fits in a line: it may come from Discord.
func cleanAuthor(author string) string {
	letters := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, author))
	return string(letters[:min(len(letters), 60)])
}

func (d *Daemon) history(w http.ResponseWriter, r *http.Request) {
	d.journal.mu.Lock()
	records := append([]nserv.Record{}, d.journal.records...)
	d.journal.mu.Unlock()
	slices.Reverse(records)
	answer(w, http.StatusOK, records)
}

// record answers with an error if the operation of the URL does not exist.
func (d *Daemon) record(w http.ResponseWriter, r *http.Request) (nserv.Record, bool) {
	record, ok := d.journal.find(r.PathValue("id"))
	if !ok {
		answerError(w, http.StatusNotFound, errors.New("unknown operation"))
	}
	return record, ok
}

func (d *Daemon) getOperation(w http.ResponseWriter, r *http.Request) {
	if record, ok := d.record(w, r); ok {
		answer(w, http.StatusOK, record)
	}
}

func (d *Daemon) cancelOperation(w http.ResponseWriter, r *http.Request) {
	record, ok := d.record(w, r)
	if !ok {
		return
	}
	d.journal.mu.Lock()
	defer d.journal.mu.Unlock()
	current := d.journal.current
	switch {
	case current == nil || current.record.ID != record.ID:
		answerError(w, http.StatusGone, errors.New("This operation is already over."))
	case current.cancel == nil:
		answerError(w, http.StatusForbidden, errors.New("nservd is repairing an interrupted operation, which cannot be cancelled."))
	default:
		slog.Info("operation cancelled", "id", record.ID)
		current.cancel()
		w.WriteHeader(http.StatusAccepted)
	}
}

func (d *Daemon) output(w http.ResponseWriter, r *http.Request) {
	record, ok := d.record(w, r)
	if !ok {
		return
	}
	file, err := os.Open(d.journal.path(record.ID, ".log"))
	if err != nil {
		answerError(w, http.StatusNotFound, errors.New("the output is lost"))
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	follow := r.URL.Query().Get("follow") == "true"
	for {
		// Read before the output, to not miss its end.
		record, _ := d.journal.find(record.ID)
		if _, err := io.Copy(w, file); err != nil || !follow || record.Result != nserv.ResultRunning {
			return
		}
		http.NewResponseController(w).Flush()
		select {
		case <-r.Context().Done():
			return
		case <-d.base.Done():
			return
		case <-time.After(followInterval):
		}
	}
}

// run is an operation in progress. Only its goroutine uses it, except for the record, protected by the
// mutex of the journal when it changes, and cancel.
type run struct {
	d       *Daemon
	request nserv.Request
	record  nserv.Record
	out     io.WriteCloser

	// ctx ends with a cancellation: only what can be undone uses it. base only ends with nservd.
	ctx, base context.Context
	cancel    context.CancelFunc

	// From the state file.
	wanted  string
	pending nserv.Operation // left by an interrupted operation, until this one begins

	up      []string // games that run, "wanted" included
	began   bool     // something may have changed
	resumed bool     // a failure leaves the interrupted operation as it is
}

func (r *run) cancelled() bool { return r.ctx.Err() != nil }

func (r *run) update(change func(*nserv.Record)) {
	r.d.journal.mu.Lock()
	defer r.d.journal.mu.Unlock()
	change(&r.record)
	if err := r.d.journal.put(r.record); err != nil {
		slog.Error("cannot write the history", "error", err)
	}
}

func (r *run) step(step nserv.Step) {
	// Once nservd stops, nothing works any more: the next one must know which step was cut.
	if r.base.Err() == nil {
		r.update(func(record *nserv.Record) { record.Step = step })
	}
}

// The same look as cli/lib/log.sh.

func (r *run) info(format string, args ...any) {
	fmt.Fprintf(r.out, "\x1b[1;34m»\x1b[0m "+format+"\n", args...)
}

func (r *run) err(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	fmt.Fprintf(r.out, "\x1b[1;31m✗\x1b[0m %s\n", message)
	r.update(func(record *nserv.Record) {
		record.Messages = append(record.Messages, strings.TrimSuffix(message, " Last logs:"))
	})
}

// hint tells how to fix the error above.
func (r *run) hint(text, command string) {
	fmt.Fprintf(r.out, "\x1b[1;33m→\x1b[0m %s\n  $ %s\n", text, command)
	r.update(func(record *nserv.Record) {
		record.Hints = append(record.Hints, nserv.Hint{Text: text, Command: command})
	})
}

func (r *run) fail(format string, args ...any) error {
	r.err(format, args...)
	return errFailed
}
