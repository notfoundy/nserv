package nserv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// The operations of nservd. The save and restore commands, still in Bash, also appear in Snapshot.Operation.
const (
	Start   = "start"
	Stop    = "stop"
	Restart = "restart"
	Update  = "update"
	Backup  = "backup"
)

// Step is what an operation is doing. It is on the disk before the step begins.
type Step string

const (
	StepCheck    Step = "check"
	StepPlayers  Step = "players"
	StepDownload Step = "download"
	StepStop     Step = "stop"
	StepBackup   Step = "backup"
	StepStart    Step = "start"
	StepRollback Step = "rollback" // going back to the previous game
)

// Text is for people.
func (s Step) Text() string {
	switch s {
	case StepCheck:
		return "checking the settings"
	case StepPlayers:
		return "looking for players"
	case StepDownload:
		return "downloading the image"
	case StepStop:
		return "stopping the game"
	case StepBackup:
		return "backing up"
	case StepStart:
		return "starting the game"
	case StepRollback:
		return "going back"
	}
	return string(s)
}

// Operation is a command that changes something. Without Snapshot.Busy, it was interrupted.
type Operation struct {
	ID     string `json:"id,omitempty"` // empty for the commands still in Bash
	Name   string `json:"name"`
	Game   string `json:"game"`
	Step   Step   `json:"step,omitempty"`
	Author string `json:"author,omitempty"`
}

type Result string

const (
	ResultRunning     Result = ""
	ResultDone        Result = "done"
	ResultFailed      Result = "failed"
	ResultCancelled   Result = "cancelled"
	ResultInterrupted Result = "interrupted" // by a reboot, for example
	ResultSkipped     Result = "skipped"     // someone was playing
)

// Record is an operation of nservd in the history.
type Record struct {
	Operation
	Started  time.Time `json:"started"`
	Ended    time.Time `json:"ended,omitzero"`
	Result   Result    `json:"result"`
	Messages []string  `json:"messages,omitempty"` // errors
	Hints    []Hint    `json:"hints,omitempty"`
}

// Err is an OperationError if the operation did not reach its goal by itself. A cancelled one has no error.
func (r Record) Err() error {
	if r.Result == ResultFailed || r.Result == ResultInterrupted {
		return &OperationError{r.Messages, r.Hints, fmt.Errorf("operation %s", r.Result)}
	}
	return nil
}

// Request asks for an operation.
type Request struct {
	Name string `json:"name"`
	// Game is needed by start. The others act on the active game, and fail if this is another one.
	// A backup can be of any game.
	Game   string `json:"game,omitempty"`
	Author string `json:"author"`
	// IfEmpty skips the operation if someone is playing.
	IfEmpty bool `json:"if_empty,omitempty"`
}

// Launch starts an operation, which goes on without the caller. It returns ErrBusy if one is running.
func (n *Client) Launch(ctx context.Context, request Request) (Record, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return Record{}, err
	}
	var record Record
	err = n.decode(ctx, http.MethodPost, "/v1/operations", bytes.NewReader(body), &record)
	return record, err
}

// History returns the last operations, the newest first.
func (n *Client) History(ctx context.Context) ([]Record, error) {
	var records []Record
	err := n.decode(ctx, http.MethodGet, "/v1/operations", nil, &records)
	return records, err
}

func (n *Client) Operation(ctx context.Context, id string) (Record, error) {
	var record Record
	err := n.decode(ctx, http.MethodGet, "/v1/operations/"+id, nil, &record)
	return record, err
}

// Cancel asks an operation to go back. Its result tells if it could.
func (n *Client) Cancel(ctx context.Context, id string) error {
	return n.decode(ctx, http.MethodPost, "/v1/operations/"+id+"/cancel", nil, nil)
}

// OperationsDir is in the state folder.
const OperationsDir = "operations"

// OutputPath is where a person finds the output of an operation on the server.
func (n *Client) OutputPath(id string) string {
	return filepath.Join(filepath.Dir(n.Socket), OperationsDir, id+".log")
}

// Output returns what an operation printed so far.
func (n *Client) Output(ctx context.Context, id string) (string, error) {
	response, err := n.do(ctx, http.MethodGet, "/v1/operations/"+id+"/output", nil)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	var out strings.Builder
	_, err = io.Copy(&out, response.Body)
	return out.String(), err
}

// reconnectTimeout covers a restart of nservd.
const reconnectTimeout = 20 * time.Second

// Follow writes the output of an operation until it ends, and returns its result. An operation cut by a
// restart of nservd ends as interrupted.
func (n *Client) Follow(ctx context.Context, id string, out io.Writer) (Record, error) {
	if response, err := n.do(ctx, http.MethodGet, "/v1/operations/"+id+"/output?follow=true", nil); err == nil {
		io.Copy(out, response.Body)
		response.Body.Close()
	}
	for deadline := time.Now().Add(reconnectTimeout); ; {
		record, err := n.Operation(ctx, id)
		if err == nil && record.Result != ResultRunning {
			return record, nil
		}
		if err == nil {
			deadline = time.Now().Add(reconnectTimeout)
		} else if ctx.Err() != nil || !errors.Is(err, ErrDown) || time.Now().After(deadline) {
			return record, err
		}
		select {
		case <-ctx.Done():
			return record, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
