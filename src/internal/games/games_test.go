package games

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInstalledGames(t *testing.T) {
	list, err := Load("../../../games")
	if err != nil {
		t.Fatal(err)
	}
	found := make(map[string]bool)
	for _, game := range list {
		found[game.Name] = true
		if !game.HasStats() && game.LimitSetting == "" {
			t.Errorf("%s: no source for the players", game.Name)
		}
	}
	for name := range sources {
		if !found[name] {
			t.Errorf("%s has code, but no folder", name)
		}
	}
}

func TestInvalidGames(t *testing.T) {
	for content, want := range map[string]string{
		"":                                "label",
		"label = \"A\"\nlabl = \"B\"":     "labl",
		"label = \"A\"\n[players]\nx = 1": "players.x",
		"label = ":                        "game.toml",
	} {
		dir := t.TempDir()
		for name, text := range map[string]string{"compose.yml": "", "icon.jpg": "", "cover.jpg": "", "game.toml": content} {
			path := filepath.Join(dir, "demo", name)
			os.MkdirAll(filepath.Dir(path), 0o755)
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v", content, err)
		}
	}
}

func TestLimit(t *testing.T) {
	game := Game{LimitSetting: "MAX"}
	if got := game.Limit(map[string]string{"MAX": "6"}); got == nil || *got != 6 {
		t.Errorf("got %v", got)
	}
	for _, env := range []map[string]string{nil, {"MAX": "many"}, {"MAX": "0"}} {
		if got := game.Limit(env); got != nil {
			t.Errorf("%v: got %v", env, *got)
		}
	}
}

func TestPalworldWithoutNumbers(t *testing.T) {
	c := Container{Exec: func(context.Context, string, ...string) ([]byte, error) { return []byte("{}"), nil }}
	if stats, err := (palworld{}).Stats(t.Context(), c); err != nil || stats.Players != nil || stats.Extra != nil {
		t.Errorf("got %+v, %v", stats, err)
	}
}

func TestSatisfactory(t *testing.T) {
	password, token, logins := `se"cr\et`, "good", 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Function string
			Data     struct{ Password string }
		}
		json.NewDecoder(r.Body).Decode(&request)
		switch {
		case request.Function == "PasswordLogin":
			logins++
			if request.Data.Password != password {
				w.Write([]byte(`{"errorCode":"wrong_password"}`))
				return
			}
			w.Write([]byte(`{"data":{"authenticationToken":"` + token + `"}}`))
		case r.Header.Get("Authorization") == "Bearer "+token:
			w.Write([]byte(`{"data":{"serverGameState":{"numConnectedPlayers":1,"playerLimit":4,"techTier":5,"averageTickRate":29.7}}}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"errorCode":"invalid_token"}`))
		}
	}))
	defer server.Close()
	s := newSatisfactory()
	s.url = server.URL
	now := time.Now()
	s.now = func() time.Time { return now }
	c := Container{Env: map[string]string{"SERVERADMINPASSWORD": password}}
	works := func(wantLogins int) {
		t.Helper()
		stats, err := s.Stats(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		if *stats.Players != 1 || *stats.Max != 4 || stats.Extra[0].Value != "Tier 5 · 30 ticks/s" || logins != wantLogins {
			t.Errorf("got %+v after %d logins", stats, logins)
		}
	}
	works(1)
	works(1)
	token = "new"
	works(2)

	password, token = "changed in-game", "newer"
	for range 2 {
		if _, err := s.Stats(t.Context(), c); !errors.Is(err, errRefused) {
			t.Errorf("got %v", err)
		}
	}
	if logins != 3 {
		t.Errorf("a refused password was sent again: %d logins", logins)
	}
	// The settings were fixed.
	c.Env["SERVERADMINPASSWORD"] = password
	works(4)
	c.Env["SERVERADMINPASSWORD"], token = "wrong", "newest"
	s.Stats(t.Context(), c)
	now = now.Add(refusedFor)
	password = "wrong"
	works(6)
}
