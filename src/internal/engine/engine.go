// Package engine drives the containers with the command of Docker or Podman.
package engine

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

const projectLabel = "com.docker.compose.project"

// Engine finds the command by itself. It tries again later if none works, for example during a boot.
type Engine struct {
	// Candidates are the commands to try, $GAME_ENGINE or the usual ones if it is empty.
	Candidates []string

	mu      sync.Mutex
	command string
}

type Container struct {
	ID       string
	Project  string // of Compose
	Status   string
	Health   string // empty without a health check
	Restarts int
	PID      int
	Started  time.Time // zero if it never ran
	Env      map[string]string
}

func (e *Engine) find(ctx context.Context) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.command != "" {
		return e.command, nil
	}
	candidates := e.Candidates
	if len(candidates) == 0 {
		candidates = strings.Fields(cmp.Or(os.Getenv("GAME_ENGINE"), "docker podman"))
	}
	for _, candidate := range candidates {
		if exec.CommandContext(ctx, candidate, "compose", "version").Run() == nil {
			e.command = candidate
			return candidate, nil
		}
	}
	return "", errors.New("neither 'docker compose' nor 'podman compose' is usable")
}

func (e *Engine) prepare(ctx context.Context, stdin string, args ...string) (*exec.Cmd, error) {
	command, err := e.find(ctx)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.WaitDelay = time.Second
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	return cmd, nil
}

// output never puts the arguments in its errors, only what the engine says.
func (e *Engine) output(ctx context.Context, stdin string, args ...string) ([]byte, error) {
	cmd, err := e.prepare(ctx, stdin, args...)
	if err != nil {
		return nil, err
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, fmt.Errorf("%s: %w: %s", cmd.Args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// The fields are named one by one, as the JSON of Docker and Podman differ.
const format = `{"project":{{json (index .Config.Labels "` + projectLabel + `")}},"env":{{json .Config.Env}},` +
	`"status":{{json .State.Status}},"restarts":{{.RestartCount}},"pid":{{.State.Pid}},"started":{{json .State.StartedAt}},` +
	`"health":"{{if .State.Health}}{{.State.Health.Status}}{{end}}"}`

// Containers returns the ones made by Compose, stopped ones included.
func (e *Engine) Containers(ctx context.Context) ([]Container, error) {
	containers, err := e.containers(ctx)
	if err != nil && ctx.Err() == nil {
		// One of them may have been removed between the two commands.
		containers, err = e.containers(ctx)
	}
	return containers, err
}

func (e *Engine) containers(ctx context.Context) ([]Container, error) {
	out, err := e.output(ctx, "", "ps", "--all", "--quiet", "--filter", "label="+projectLabel)
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return nil, nil
	}
	out, err = e.output(ctx, "", append([]string{"inspect", "--format", format}, ids...)...)
	if err != nil {
		return nil, err
	}
	var containers []Container
	for decoder := json.NewDecoder(bytes.NewReader(out)); ; {
		var found struct {
			Project, Status, Health string
			Restarts, PID           int
			Started                 time.Time
			Env                     []string
		}
		if err := decoder.Decode(&found); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("unexpected answer of the container engine: %w", err)
		}
		if len(containers) == len(ids) {
			return nil, errors.New("unexpected answer of the container engine: too many containers")
		}
		env := make(map[string]string, len(found.Env))
		for _, variable := range found.Env {
			name, value, _ := strings.Cut(variable, "=")
			env[name] = value
		}
		containers = append(containers, Container{
			ID: ids[len(containers)], Project: found.Project, Status: found.Status, Health: found.Health,
			Restarts: found.Restarts, PID: found.PID, Started: found.Started, Env: env,
		})
	}
	if len(containers) != len(ids) {
		return nil, errors.New("unexpected answer of the container engine: some containers are missing")
	}
	return containers, nil
}

// Exec runs a command in a container. Passwords belong in stdin: the arguments are in the process list.
func (e *Engine) Exec(ctx context.Context, id, stdin string, args ...string) ([]byte, error) {
	return e.output(ctx, stdin, append([]string{"exec", "--interactive", id}, args...)...)
}

// Logs writes the lines of a container with their time, all of them if since is empty.
func (e *Engine) Logs(ctx context.Context, id, since string, w io.Writer) error {
	args := []string{"logs", "--timestamps"}
	if since != "" {
		args = append(args, "--since", since)
	}
	cmd, err := e.prepare(ctx, "", append(args, id)...)
	if err != nil {
		return err
	}
	// The same writer, to keep the order of the lines.
	cmd.Stdout, cmd.Stderr = w, w
	return cmd.Run()
}

// Command is a command of the engine, such as "compose".
type Command struct {
	Args   []string
	Env    []string // added to the one of this program
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// stopDelay lets the engine clean up after itself when a command is cancelled.
const stopDelay = 5 * time.Second

// Run runs a command that may be long. The error is an exec.ExitError if the engine reports a failure.
func (e *Engine) Run(ctx context.Context, c Command) error {
	cmd, err := e.prepare(ctx, "", c.Args...)
	if err != nil {
		return err
	}
	cmd.Env = append(os.Environ(), c.Env...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = stopDelay
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	return nil
}
