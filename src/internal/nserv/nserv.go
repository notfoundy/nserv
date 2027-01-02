// Package nserv drives the nserv command.
package nserv

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const statusTimeout = 20 * time.Second

var ErrBusy = errors.New("another operation is already running")

type Game struct {
	Name     string `json:"name"`  // its folder, which nserv expects in the commands
	Label    string `json:"label"` // the name shown to people
	Icon     string `json:"icon"`  // path of an image
	Cover    string `json:"cover"` // path of a wide image
	State    string `json:"state"`
	Health   string `json:"health"`
	Restarts int    `json:"restarts"`
	PID      int    `json:"pid"` // main process of the container, 0 if it does not run
}

// Snapshot is the output of "nserv status --json".
type Snapshot struct {
	Busy       bool   `json:"busy"`
	ActiveName string `json:"active"`
	Games      []Game `json:"games"`
}

func (s Snapshot) Find(name string) (Game, bool) {
	for _, g := range s.Games {
		if g.Name == name {
			return g, true
		}
	}
	return Game{}, false
}

// Active returns the game nserv acts on, which may have crashed.
func (s Snapshot) Active() (Game, bool) { return s.Find(s.ActiveName) }

// Client runs the nserv command, one operation at a time.
type Client struct {
	Path    string
	LogPath string
	running sync.Mutex
}

// NewClient uses the paths given by the systemd unit, or the ones of ./install.sh. It returns the folder where
// the program can write.
func NewClient(program string) (client *Client, stateDir string, err error) {
	path := cmp.Or(os.Getenv("NSERV_COMMAND"), "/usr/local/lib/nserv/nserv")
	stateDir = cmp.Or(os.Getenv("NSERV_STATE_DIR"), "/var/lib/nserv")
	for _, required := range []string{path, stateDir} {
		if _, err := os.Stat(required); err != nil {
			return nil, "", fmt.Errorf("nserv is not installed, run ./install.sh: %w", err)
		}
	}
	return &Client{Path: path, LogPath: filepath.Join(stateDir, program+".log")}, stateDir, nil
}

func (n *Client) Status(ctx context.Context) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	var snap Snapshot
	var stderr strings.Builder
	cmd := exec.CommandContext(ctx, n.Path, "status", "--json")
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return snap, fmt.Errorf("nserv status: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if err := json.Unmarshal(out, &snap); err != nil {
		return snap, fmt.Errorf("nserv status: %w", err)
	}
	return snap, nil
}

// OperationError carries the error messages printed by nserv.
type OperationError struct {
	Messages []string
	Err      error
}

func (e *OperationError) Error() string {
	return fmt.Sprintf("%v: %s", e.Err, strings.Join(e.Messages, " / "))
}

// Start launches an operation and calls done with its result. It returns ErrBusy if one is running.
func (n *Client) Start(done func(error), args ...string) error {
	if !n.running.TryLock() {
		return ErrBusy
	}
	// A file rather than a pipe, and its own session: nserv must survive a restart of the caller.
	log, err := os.OpenFile(n.LogPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		n.running.Unlock()
		return err
	}
	cmd := exec.Command(n.Path, args...)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	log.Close()
	if err != nil {
		n.running.Unlock()
		return err
	}
	go func() {
		err := cmd.Wait()
		if err != nil {
			err = &OperationError{Messages: errorMessages(n.LogPath), Err: err}
		}
		n.running.Unlock()
		done(err)
	}()
	return nil
}

// Run waits for a short command, and sends its output to stdout. Its errors are OperationErrors.
func (n *Client) Run(ctx context.Context, stdin io.Reader, stdout io.Writer, args ...string) error {
	var stderr strings.Builder
	cmd := exec.CommandContext(ctx, n.Path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, &stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return &OperationError{Messages: parseErrors(stderr.String()), Err: err}
	}
	return nil
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

// StripANSI removes the colors.
func StripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

// errorMessages keeps only nserv's own error lines: the rest may contain game logs, not meant for
// a public channel.
func errorMessages(path string) []string {
	out, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return parseErrors(string(out))
}

func parseErrors(output string) []string {
	var messages []string
	for line := range strings.Lines(StripANSI(output)) {
		if message, ok := strings.CutPrefix(strings.TrimSpace(line), "✗ "); ok {
			messages = append(messages, strings.TrimSuffix(message, " Last logs:"))
		}
	}
	return messages
}
