// Package nserv talks to nserv: nservd for the state of the games, the nserv command for the operations.
package nserv

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Every answer of nservd comes from the container engine, which has its own limit.
const statusTimeout = 25 * time.Second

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
	// Started is the last start of the container, zero if unknown.
	Started time.Time `json:"started"`
	// QueryPort answers the Steam server browser, 0 if the game has none.
	QueryPort int `json:"query_port,omitempty"`
	// Stats is nil if the game does not run.
	Stats *Stats `json:"stats,omitempty"`
}

// Stats is what a game tells about itself. A nil number is unknown.
type Stats struct {
	Players *int     `json:"players"`
	Max     *int     `json:"max"`
	Extra   []Figure `json:"extra,omitempty"`
}

// Figure is a figure of one game only, such as the day of its world.
type Figure struct {
	Title string `json:"title"`
	Value string `json:"value"`
}

// Operation is a command that changes something. Without Snapshot.Busy, it was interrupted.
type Operation struct {
	Name string `json:"name"`
	Game string `json:"game"`
}

// Snapshot is the state of all the games, as given by nservd.
type Snapshot struct {
	Busy       bool       `json:"busy"`
	ActiveName string     `json:"active"`
	Operation  *Operation `json:"operation"`
	Games      []Game     `json:"games"`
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

// Repair is what ends an interrupted operation.
type Repair int

const (
	RepairPick   Repair = iota // start any game
	RepairStart                // start the game of the operation again, which is still the active one
	RepairBackup               // back up the game of the operation, which is not active any more
)

// Interrupted returns the operation that was cut, by a reboot for example, and how to repair it. Its game is
// empty if it is not installed any more. Same rules as in cmd_status of cli/lib/commands.sh.
func (s Snapshot) Interrupted() (operation Operation, repair Repair, ok bool) {
	if s.Busy || s.Operation == nil {
		return Operation{}, RepairPick, false
	}
	operation = *s.Operation
	switch {
	case operation.Game == "":
		return operation, RepairPick, true
	case operation.Game == s.ActiveName:
		return operation, RepairStart, true
	case operation.Name == "switch":
		return operation, RepairPick, true
	}
	return operation, RepairBackup, true
}

// Client reads the state from nservd, and runs the nserv command for the operations, one at a time.
type Client struct {
	Path    string
	LogPath string
	Socket  string
	running sync.Mutex
}

// SocketName is in the state folder, which only the user of nserv can open.
const SocketName = "nservd.sock"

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
	return &Client{
		Path:    path,
		LogPath: filepath.Join(stateDir, program+".log"),
		Socket:  filepath.Join(stateDir, SocketName),
	}, stateDir, nil
}

// CheckDaemon fails if nservd does not listen.
func (n *Client) CheckDaemon() error {
	conn, err := net.Dial("unix", n.Socket)
	if err != nil {
		return daemonDown(err)
	}
	return conn.Close()
}

func daemonDown(err error) error {
	return &OperationError{
		Messages: []string{"nservd, the service that follows the games, does not answer."},
		Hints:    []Hint{{"Restart it on the server:", "systemctl --user restart nservd"}},
		Err:      err,
	}
}

// get asks nservd. Its errors are OperationErrors.
func (n *Client) get(ctx context.Context, path string) (*http.Response, error) {
	client := http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", n.Socket)
		},
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://nservd"+path, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, daemonDown(err)
	}
	if response.StatusCode != http.StatusOK {
		defer response.Body.Close()
		var failure struct{ Error string }
		err := fmt.Errorf("nservd answers %s", response.Status)
		if json.NewDecoder(response.Body).Decode(&failure) != nil || failure.Error == "" {
			failure.Error = err.Error()
		}
		return nil, &OperationError{Messages: []string{failure.Error}, Err: err}
	}
	return response, nil
}

func (n *Client) Status(ctx context.Context) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	var snap Snapshot
	response, err := n.get(ctx, "/v1/status")
	if err != nil {
		return snap, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(response.Body).Decode(&snap); err != nil {
		return snap, fmt.Errorf("unexpected answer of nservd: %w", err)
	}
	return snap, nil
}

// Logs returns the lines of a game with their time, all of them if since is zero.
func (n *Client) Logs(ctx context.Context, game string, since time.Time) (string, error) {
	path := "/v1/games/" + url.PathEscape(game) + "/logs"
	if !since.IsZero() {
		path += "?since=" + url.QueryEscape(since.Format(time.RFC3339Nano))
	}
	response, err := n.get(ctx, path)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	var logs strings.Builder
	if _, err := io.Copy(&logs, response.Body); err != nil {
		return "", &OperationError{Messages: []string{"The logs could not be read entirely."}, Err: err}
	}
	return logs.String(), nil
}

// Hint is a command that helps to fix an error. It holds paths of the server, not meant for a public channel.
type Hint struct {
	Text    string
	Command string
}

// OperationError carries the error messages and the hints printed by nserv.
type OperationError struct {
	Messages []string
	Hints    []Hint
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
			// Without the log, the error is still reported, only without messages.
			output, _ := os.ReadFile(n.LogPath)
			err = newOperationError(string(output), err)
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
		return newOperationError(stderr.String(), err)
	}
	return nil
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

// StripANSI removes the colors.
func StripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

// newOperationError keeps only nserv's own error lines, see cli/lib/log.sh: the rest may contain game logs,
// not meant for a public channel.
func newOperationError(output string, err error) *OperationError {
	failure := &OperationError{Err: err}
	previous := ""
	for line := range strings.Lines(StripANSI(output)) {
		line = strings.TrimSpace(line)
		if message, ok := strings.CutPrefix(line, "✗ "); ok {
			failure.Messages = append(failure.Messages, strings.TrimSuffix(message, " Last logs:"))
		} else if command, ok := strings.CutPrefix(line, "$ "); ok {
			if text, ok := strings.CutPrefix(previous, "→ "); ok {
				failure.Hints = append(failure.Hints, Hint{text, command})
			}
		}
		previous = line
	}
	return failure
}
