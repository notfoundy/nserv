// Package nservtest replaces nservd in the tests.
package nservtest

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"nserv/internal/nserv"
)

// Serve returns the socket of a fake nservd.
func Serve(t *testing.T, handler http.Handler) (socket string) {
	t.Helper()
	// Not t.TempDir: the path of a socket is limited to 108 characters.
	dir, err := os.MkdirTemp("", "nserv")
	if err != nil {
		t.Fatal(err)
	}
	socket = filepath.Join(dir, "socket")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go server.Serve(listener)
	t.Cleanup(func() {
		server.Close()
		os.RemoveAll(dir)
	})
	return socket
}

// Status returns the socket of a nservd with this state, in JSON, or an error if it is empty.
func Status(t *testing.T, status string) (socket string) {
	t.Helper()
	return Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"error":"oops"}`))
			return
		}
		w.Write([]byte(status))
	}))
}

// Operations adds the operations to a fake nservd: each one ends at once, or once Hold is closed.
type Operations struct {
	// Result completes the record of an operation. Without it, all of them work.
	Result func(record *nserv.Record)
	Output string
	Hold   chan struct{}
	// Next answers to everything else.
	Next http.Handler

	mu       sync.Mutex
	requests []nserv.Request
	cancels  int
}

// Requests returns the operations that were asked.
func (o *Operations) Requests() []nserv.Request {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.requests)
}

func (o *Operations) Cancels() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.cancels
}

func (o *Operations) running() bool {
	select {
	case <-o.Hold:
		return false
	default:
		return o.Hold != nil
	}
}

func (o *Operations) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path, ok := strings.CutPrefix(r.URL.Path, "/v1/operations")
	if !ok {
		o.Next.ServeHTTP(w, r)
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	switch {
	case path == "" && o.running() && len(o.requests) > 0:
		w.WriteHeader(http.StatusConflict)
	case path == "":
		var request nserv.Request
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		o.requests = append(o.requests, request)
		json.NewEncoder(w).Encode(o.record())
	case strings.HasSuffix(path, "/output"):
		io.WriteString(w, o.Output)
	case strings.HasSuffix(path, "/cancel"):
		o.cancels++
	default:
		json.NewEncoder(w).Encode(o.record())
	}
}

// Last is the last operation, nil before the first one.
func (o *Operations) Last() *nserv.Record {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.requests) == 0 {
		return nil
	}
	record := o.record()
	return &record
}

func (o *Operations) record() nserv.Record {
	request := o.requests[len(o.requests)-1]
	record := nserv.Record{Operation: nserv.Operation{
		ID: fmt.Sprint(len(o.requests)), Name: request.Name, Game: request.Game, Author: request.Author, Step: nserv.StepStop,
	}}
	if o.running() {
		return record
	}
	record.Result, record.Ended = nserv.ResultDone, time.Now()
	if o.Result != nil {
		o.Result(&record)
	}
	return record
}
