package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"nserv/internal/nserv"
)

// state is what the nserv command writes, see cli/lib/state.sh.
type state struct {
	busy     bool // a command is changing something
	written  bool // false before the first command
	modified time.Time
	wanted   string
	// operation is still there when nothing is busy if it was interrupted.
	operation *nserv.Operation
}

// readState holds the lock meanwhile if it is free, so that an operation that ends is not taken for an
// interrupted one. The nserv command tries again for a moment when it finds the lock taken.
func readState(dir string) (state, error) {
	var s state
	lock, err := os.Open(filepath.Join(dir, "lock"))
	if err == nil {
		defer lock.Close()
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			s.busy, err = true, nil
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return s, err
	}

	file, err := os.Open(filepath.Join(dir, "state"))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	} else if err != nil {
		return s, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return s, err
	}
	content, err := io.ReadAll(file)
	if err != nil {
		return s, err
	}
	s.written, s.modified = true, info.ModTime()
	var operation nserv.Operation
	for line := range strings.Lines(string(content)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "wanted":
			s.wanted = value
		case "operation":
			operation.Name = value
		case "target":
			operation.Game = value
		}
	}
	if operation.Name != "" {
		s.operation = &operation
	}
	return s, nil
}
