package main

import (
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bwmarrin/discordgo"
)

func TestNotifyReady(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notify")
	conn, err := net.ListenPacket("unixgram", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	t.Setenv("NOTIFY_SOCKET", path)
	if err := notifyReady(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	n, _, err := conn.ReadFrom(buf)
	if err != nil || string(buf[:n]) != "READY=1" {
		t.Errorf("got %q, %v", buf[:n], err)
	}
	if _, set := os.LookupEnv("NOTIFY_SOCKET"); set {
		t.Error("nserv would inherit the socket")
	}
}

func TestLoadConfigLists(t *testing.T) {
	t.Setenv("DISCORD_TOKEN", "token")
	t.Setenv("CHANNEL_ID", "1, 2,,1")
	t.Setenv("ALLOWED_ROLE_ID", "")
	cfg, err := loadConfig()
	if err != nil || !slices.Equal(cfg.ChannelIDs, []string{"1", "2"}) || len(cfg.AllowedRoleIDs) != 0 {
		t.Errorf("got %+v, %v", cfg, err)
	}
	t.Setenv("CHANNEL_ID", " , ")
	if _, err := loadConfig(); err == nil {
		t.Error("a list without any channel should be refused")
	}
}

func TestFindChannels(t *testing.T) {
	servers := map[string]string{"1": "10", "2": "20", "3": "10", "4": ""}
	got := findChannels([]string{"0", "1", "2", "3", "4"}, func(id string) (*discordgo.Channel, error) {
		server, ok := servers[id]
		if !ok {
			return nil, errors.New("unknown channel")
		}
		return &discordgo.Channel{ID: id, GuildID: server}, nil
	})
	if want := map[string]string{"10": "1", "20": "2"}; !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestRegisterCommands(t *testing.T) {
	refuse := func(refused ...string) func(string) error {
		return func(id string) error {
			if slices.Contains(refused, id) {
				return errors.New("refused")
			}
			return nil
		}
	}
	channels := map[string]string{"10": "1", "20": "2"}
	if err := registerCommands(channels, refuse("10")); err != nil {
		t.Errorf("one server is enough, got %v", err)
	}
	if err := registerCommands(channels, refuse("10", "20")); err == nil {
		t.Error("should fail when every server refuses")
	}
}
