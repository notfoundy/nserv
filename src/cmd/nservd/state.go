package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"nserv/internal/nserv"
)

// state is shared with the commands still in Bash, see cli/lib/state.sh.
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
			// Left by an older version.
			if value == "switch" {
				operation.Name = nserv.Start
			}
		case "target":
			operation.Game = value
		}
	}
	if operation.Name != "" {
		s.operation = &operation
	}
	return s, nil
}

// writeState needs the lock.
func writeState(dir, wanted string, operation nserv.Operation) error {
	content := fmt.Sprintf("wanted=%s\noperation=%s\ntarget=%s\n", wanted, operation.Name, operation.Game)
	return replaceFile(filepath.Join(dir, "state"), []byte(content))
}

// replaceFile never leaves a half-written file, even after a power cut.
func replaceFile(path string, content []byte) error {
	file, err := os.OpenFile(path+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// takeLock returns ErrBusy if a command is changing something. Closing the file releases the lock.
func takeLock(dir string) (*os.File, error) {
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	// readState holds the lock for an instant.
	for range 4 {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = nserv.ErrBusy
		}
		return nil, err
	}
	return lock, nil
}
