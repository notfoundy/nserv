package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"nserv/internal/nserv"
	"nserv/internal/nserv/nservtest"
)

// call runs a command, and returns its exit code and everything it printed.
func call(t *testing.T, socket string, args ...string) (int, string) {
	t.Helper()
	var out strings.Builder
	c := cli{&nserv.Client{Socket: socket}, &out, &out}
	return c.run(t.Context(), args), out.String()
}

func TestUsage(t *testing.T) {
	for _, command := range []string{"", "switch a", "start", "start a b", "start --help", "stop a", "restart a", "update --now",
		"backup", "backup a", "backup create a b", "status --all", "history 3", "cancel now"} {
		if code, out := call(t, "/nothing", strings.Fields(command)...); code != exitUsage || !strings.Contains(out, "Usage: nserv") {
			t.Errorf("%q: got %d, %s", command, code, out)
		}
	}
}

func TestOperations(t *testing.T) {
	for _, tt := range []struct {
		command, result string
		request         nserv.Request
		code            int
	}{
		{"start a", "done", nserv.Request{Name: "start", Game: "a", Author: "command line"}, exitDone},
		{"stop", "failed", nserv.Request{Name: "stop", Author: "command line"}, exitFailed},
		{"restart", "cancelled", nserv.Request{Name: "restart", Author: "command line"}, exitCancelled},
		{"backup create", "interrupted", nserv.Request{Name: "backup", Author: "command line"}, exitFailed},
		{"backup create b", "done", nserv.Request{Name: "backup", Game: "b", Author: "command line"}, exitDone},
		{"update --if-empty", "skipped", nserv.Request{Name: "update", Author: "nightly update", IfEmpty: true}, exitDone},
	} {
		var got nserv.Request
		mux := http.NewServeMux()
		mux.HandleFunc("POST /v1/operations", func(w http.ResponseWriter, r *http.Request) {
			json.NewDecoder(r.Body).Decode(&got)
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"id":"1"}`)
		})
		mux.HandleFunc("GET /v1/operations/1/output", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "the output\n") })
		mux.HandleFunc("GET /v1/operations/1", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"id":"1","result":%q}`, tt.result)
		})
		code, out := call(t, nservtest.Serve(t, mux), strings.Fields(tt.command)...)
		if code != tt.code || got != tt.request || !strings.Contains(out, "the output") {
			t.Errorf("%s: got %d, %+v, %s", tt.command, code, got, out)
		}
	}
}

func TestRefusals(t *testing.T) {
	busy := nservtest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusConflict) }))
	if code, _ := call(t, busy, "stop"); code != exitBusy {
		t.Errorf("busy: got %d", code)
	}
	if code, out := call(t, filepath.Join(t.TempDir(), "nothing"), "stop"); code != exitDown || !strings.Contains(out, "$ systemctl --user restart nservd") {
		t.Errorf("down: got %d, %s", code, out)
	}
}

// Ctrl-C only leaves the operation.
func TestDetach(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/operations", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"id":"1"}`) })
	mux.HandleFunc("GET /v1/operations/1/output", func(w http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	})
	var out strings.Builder
	c := cli{&nserv.Client{Socket: nservtest.Serve(t, mux)}, &out, &out}
	if code := c.run(ctx, []string{"stop"}); code != exitDetached || !strings.Contains(out.String(), "nserv cancel") {
		t.Errorf("got %d, %s", code, out.String())
	}
}

func TestStatus(t *testing.T) {
	const games = `,"games":[{"name":"a","state":"running","health":"healthy","stats":{"players":2,"max":8}},{"name":"b","state":"running"}]}`
	for _, tt := range []struct {
		status string
		want   []string
	}{
		{`{"active":"a"` + games, []string{"Active game: a, running", "Players: 2 / 8", "Started without nserv: b"}},
		{`{"active":"a","games":[{"name":"a","state":"exited"}]}`, []string{"a, crashed", "nserv start a"}},
		{`{"active":""` + games, []string{"No active game."}},
		{`{"active":"a","busy":true,"operation":{"id":"1","name":"update","game":"a","step":"backup","author":"web"}` + games,
			[]string{"In progress: update a, backing up (web)"}},
		{`{"active":"a","busy":true` + games, []string{"In progress: a change of save"}},
		{`{"active":"a","operation":{"name":"update","game":"a"}` + games, []string{"Interrupted: update a", "Repair it with: nserv start a"}},
		{`{"active":"a","operation":{"name":"stop","game":"b"}` + games, []string{"Repair it with: nserv backup create b"}},
		{`{"active":"a","operation":{"name":"start","game":"b"}` + games, []string{"Choose the game"}},
	} {
		code, out := call(t, nservtest.Status(t, tt.status), "status")
		for _, want := range tt.want {
			if code != exitDone || !strings.Contains(out, want) {
				t.Errorf("%s: got %d, %q is missing from %s", tt.status, code, want, out)
			}
		}
	}
	if _, out := call(t, nservtest.Status(t, `{"active":"a"`+games), "status", "--json"); !json.Valid([]byte(out)) {
		t.Errorf("got %s", out)
	}
}

func TestCancel(t *testing.T) {
	for _, tt := range []struct {
		status, result string
		code           int
		want           string
	}{
		{`{"busy":false}`, "", exitDone, "Nothing is in progress"},
		{`{"busy":true,"operation":{"name":"save","game":"a"}}`, "", exitFailed, "cannot be cancelled"},
		{`{"busy":true,"operation":{"id":"1","name":"update","game":"a"}}`, "cancelled", exitDone, "Cancelled."},
		{`{"busy":true,"operation":{"id":"1","name":"update","game":"a"}}`, "done", exitFailed, "Too late"},
	} {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, tt.status) })
		mux.HandleFunc("POST /v1/operations/1/cancel", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusAccepted) })
		mux.HandleFunc("GET /v1/operations/1/output", func(w http.ResponseWriter, r *http.Request) {})
		mux.HandleFunc("GET /v1/operations/1", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, `{"id":"1","result":%q}`, tt.result) })
		if code, out := call(t, nservtest.Serve(t, mux), "cancel"); code != tt.code || !strings.Contains(out, tt.want) {
			t.Errorf("%s: got %d, %s", tt.status, code, out)
		}
	}
}

func TestHistory(t *testing.T) {
	socket := nservtest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[{"id":"2","name":"stop","game":"a","author":"web","started":"2027-01-02T10:00:00Z","result":"failed","messages":["Oops."]},
			{"id":"1","name":"start","game":"a","started":"2027-01-02T09:00:00Z","result":"done"}]`)
	}))
	if code, out := call(t, socket, "history"); code != exitDone || !strings.Contains(out, "failed: Oops.") || strings.Count(out, "\n") != 2 {
		t.Errorf("got %d, %s", code, out)
	}
}
