// nserv asks nservd to act on the games, and follows what it does. cli/nserv runs it for the commands that are
// not in Bash any more.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"nserv/internal/nserv"
)

// Exit codes, documented in docs/how-it-works.md.
const (
	exitDone      = 0
	exitFailed    = 1
	exitUsage     = 2
	exitBusy      = 3
	exitDown      = 4 // nservd does not answer
	exitCancelled = 5
	exitDetached  = 130 // Ctrl-C: the operation goes on
)

type cli struct {
	client         *nserv.Client
	stdout, stderr io.Writer
}

var usages = map[string]string{
	"start":   "start <game>",
	"stop":    "stop",
	"restart": "restart",
	"update":  "update [--if-empty]",
	"backup":  "backup create [game]",
	"cancel":  "cancel",
	"status":  "status [--json]",
	"history": "history [--json]",
}

func (c *cli) run(ctx context.Context, args []string) int {
	if len(args) == 0 || usages[args[0]] == "" {
		return c.usage("<command>")
	}
	command, args := args[0], args[1:]
	flag := func(name string) bool { return len(args) == 1 && args[0] == name }
	request := nserv.Request{Name: command, Author: "command line"}
	switch {
	case command == "start" && len(args) == 1 && !strings.HasPrefix(args[0], "-"):
		request.Game = args[0]
	case command == "backup" && len(args) >= 1 && len(args) <= 2 && args[0] == "create":
		if len(args) == 2 {
			request.Game = args[1]
		}
	case command == "update" && flag("--if-empty"):
		request.IfEmpty, request.Author = true, "nightly update"
	case command == "status" && (len(args) == 0 || flag("--json")):
		return c.status(ctx, len(args) == 1)
	case command == "history" && (len(args) == 0 || flag("--json")):
		return c.history(ctx, len(args) == 1)
	case command == "cancel" && len(args) == 0:
		return c.cancel(ctx)
	case len(args) == 0 && (command == "stop" || command == "restart" || command == "update"):
	default:
		return c.usage(usages[command])
	}
	record, err := c.client.Launch(ctx, request)
	if err != nil {
		return c.fail(err)
	}
	return c.follow(ctx, record.ID)
}

func (c *cli) usage(text string) int {
	fmt.Fprintf(c.stderr, "Usage: nserv %s\n", text)
	return exitUsage
}

// The same look as cli/lib/log.sh.

func (c *cli) info(text string) { fmt.Fprintf(c.stderr, "\x1b[1;34m»\x1b[0m %s\n", text) }

func (c *cli) fail(err error) int {
	messages, code := []string{err.Error()}, exitFailed
	var failure *nserv.OperationError
	switch {
	case errors.Is(err, nserv.ErrBusy):
		messages, code = []string{"Another operation is already running. Look at it with: nserv status"}, exitBusy
	case errors.As(err, &failure):
		if len(failure.Messages) > 0 {
			messages = failure.Messages
		}
		if errors.Is(err, nserv.ErrDown) {
			code = exitDown
		}
	}
	for _, message := range messages {
		fmt.Fprintf(c.stderr, "\x1b[1;31m✗\x1b[0m %s\n", message)
	}
	if failure != nil {
		for _, hint := range failure.Hints {
			fmt.Fprintf(c.stderr, "\x1b[1;33m→\x1b[0m %s\n  $ %s\n", hint.Text, hint.Command)
		}
	}
	return code
}

// follow shows an operation until its end. Its errors are already in its output.
func (c *cli) follow(ctx context.Context, id string) int {
	record, err := c.client.Follow(ctx, id, c.stderr)
	if ctx.Err() != nil {
		c.info("The operation goes on without this command. Look at it with: nserv status")
		c.info("To stop it: nserv cancel")
		return exitDetached
	}
	if err != nil {
		return c.fail(err)
	}
	switch record.Result {
	case nserv.ResultDone, nserv.ResultSkipped:
		return exitDone
	case nserv.ResultCancelled:
		return exitCancelled
	case nserv.ResultInterrupted:
		c.info("The operation was interrupted. nservd repairs it as soon as it can, see: nserv status")
	}
	return exitFailed
}

func (c *cli) cancel(ctx context.Context) int {
	snap, err := c.client.Status(ctx)
	if err != nil {
		return c.fail(err)
	}
	if !snap.Busy {
		c.info("Nothing is in progress.")
		return exitDone
	}
	if snap.Operation == nil || snap.Operation.ID == "" {
		return c.fail(errors.New("A change of save cannot be cancelled."))
	}
	if err := c.client.Cancel(ctx, snap.Operation.ID); err != nil {
		return c.fail(err)
	}
	c.info("Cancelling. A game that was stopped starts again, this can take a few minutes.")
	record, err := c.client.Follow(ctx, snap.Operation.ID, io.Discard)
	switch {
	case ctx.Err() != nil:
		return exitDetached
	case err != nil:
		return c.fail(err)
	case record.Err() != nil:
		return c.fail(record.Err())
	case record.Result == nserv.ResultDone:
		c.info("Too late, the operation is done.")
		return exitFailed
	}
	c.info("Cancelled.")
	return exitDone
}

func (c *cli) json(content any) int {
	encoder := json.NewEncoder(c.stdout)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(content); err != nil {
		return c.fail(err)
	}
	return exitDone
}

func (c *cli) status(ctx context.Context, asJSON bool) int {
	snap, err := c.client.Status(ctx)
	if err != nil {
		return c.fail(err)
	}
	if asJSON {
		return c.json(snap)
	}
	if active, ok := snap.Active(); ok {
		fmt.Fprintf(c.stdout, "Active game: %s, %s\n", active.Name, active.Phase())
		if stats := active.Stats; stats != nil && stats.Players != nil {
			players := fmt.Sprint(*stats.Players)
			if stats.Max != nil {
				players += fmt.Sprintf(" / %d", *stats.Max)
			}
			fmt.Fprintf(c.stdout, "Players: %s\n", players)
		}
		if active.State != "running" && !snap.Busy {
			fmt.Fprintf(c.stdout, "Start it again with: nserv start %s\n", active.Name)
		}
	} else {
		fmt.Fprintln(c.stdout, "No active game.")
	}
	for _, game := range snap.Games {
		if game.State == "running" && game.Name != snap.ActiveName && !snap.Busy {
			fmt.Fprintf(c.stdout, "Started without nserv: %s\n", game.Name)
		}
	}
	if snap.Busy {
		fmt.Fprintf(c.stdout, "In progress: %s\n", describe(snap.Operation))
	}
	if operation, repair, ok := snap.Interrupted(); ok {
		fmt.Fprintf(c.stdout, "Interrupted: %s %s\n", operation.Name, operation.Game)
		switch repair {
		case nserv.RepairStart:
			fmt.Fprintf(c.stdout, "Repair it with: nserv start %s\n", operation.Game)
		case nserv.RepairBackup:
			fmt.Fprintf(c.stdout, "Repair it with: nserv backup create %s\n", operation.Game)
		case nserv.RepairPick:
			fmt.Fprintln(c.stdout, "Choose the game to run with: nserv start <game>")
		}
	}
	return exitDone
}

func describe(operation *nserv.Operation) string {
	if operation == nil {
		return "a change of save"
	}
	text := strings.TrimSpace(operation.Name + " " + operation.Game)
	if operation.Step != "" {
		text += ", " + operation.Step.Text()
	}
	if operation.Author != "" {
		text += " (" + operation.Author + ")"
	}
	return text
}

func (c *cli) history(ctx context.Context, asJSON bool) int {
	records, err := c.client.History(ctx)
	if err != nil {
		return c.fail(err)
	}
	if asJSON {
		return c.json(records)
	}
	table := tabwriter.NewWriter(c.stdout, 0, 0, 2, ' ', 0)
	for _, r := range records {
		result := cmp.Or(string(r.Result), "running")
		if r.Err() != nil && len(r.Messages) > 0 {
			result += ": " + r.Messages[len(r.Messages)-1]
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", r.Started.Local().Format(time.DateTime), r.Name, cmp.Or(r.Game, "-"),
			cmp.Or(r.Author, "-"), result)
	}
	table.Flush()
	return exitDone
}

func main() {
	stateDir := cmp.Or(os.Getenv("NSERV_STATE_DIR"), "/var/lib/nserv")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	c := cli{&nserv.Client{Socket: filepath.Join(stateDir, nserv.SocketName)}, os.Stdout, os.Stderr}
	code := c.run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}
