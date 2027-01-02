package main

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"

	"nserv/internal/nserv"
)

func TestLoadIcons(t *testing.T) {
	path := filepath.Join(t.TempDir(), "icon.jpg")
	write := func(content string) {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	games := []nserv.Game{{Name: "a", Icon: path}}

	// A Discord that remembers the emojis it receives.
	var stored []string
	refuse := false
	session, err := discordgo.New("Bot test")
	if err != nil {
		t.Fatal(err)
	}
	session.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/applications/6/emojis") {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		answer := `{"items":[` + strings.Join(stored, ",") + `]}`
		if r.Method == http.MethodPost {
			if refuse {
				return nil, errors.New("refused")
			}
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"image":"data:image/jpeg;base64,`) {
				t.Errorf("unexpected emoji: %s", body)
			}
			_, name, _ := strings.Cut(string(body), `"name":"`)
			name, _, _ = strings.Cut(name, `"`)
			if len(name) > 32 {
				t.Errorf("name too long for Discord: %s", name)
			}
			answer = `{"id":"9","name":"` + name + `"}`
			stored = append(stored, answer)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(answer)), Request: r}, nil
	})}
	load := func(wantStored int) string {
		t.Helper()
		icons, err := loadIcons(session, "6", games)
		if err != nil {
			t.Fatal(err)
		}
		if len(stored) != wantStored {
			t.Errorf("%d emojis stored, want %d", len(stored), wantStored)
		}
		return icons["a"]
	}

	write("\xff\xd8\xff first")
	first := load(1)
	if !strings.HasPrefix(first, "<:game_") || !strings.HasSuffix(first, ":9>") {
		t.Errorf("unexpected emoji: %s", first)
	}
	if again := load(1); again != first {
		t.Errorf("got %s, want %s", again, first)
	}
	write("\xff\xd8\xff second")
	if changed := load(2); changed == first {
		t.Error("the new icon is not used")
	}

	refuse = true
	write("\xff\xd8\xff third")
	if _, err := loadIcons(session, "6", games); err == nil {
		t.Error("a refused icon should be an error")
	}
	write("<html>")
	if _, err := loadIcons(session, "6", games); err == nil {
		t.Error("a file that is not an image should be an error")
	}
	os.Remove(path)
	if _, err := loadIcons(session, "6", games); err == nil {
		t.Error("a missing icon should be an error")
	}
}
