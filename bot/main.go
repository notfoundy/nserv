// Saba-chan is a Discord bot that drives nserv. See README.md.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata" // the VPS may not have the time zones

	"github.com/bwmarrin/discordgo"
)

// Set at build time by the release workflow.
var version = "dev"

type Config struct {
	Token         string
	ChannelID     string
	GuildID       string // the one of the channel
	AllowedRoleID string
	Language      string
	Location      *time.Location
}

func loadConfig() (Config, error) {
	cfg := Config{
		Token:         os.Getenv("DISCORD_TOKEN"),
		ChannelID:     os.Getenv("CHANNEL_ID"),
		AllowedRoleID: os.Getenv("ALLOWED_ROLE_ID"),
		Language:      cmp.Or(os.Getenv("BOT_LANG"), "fr"),
	}
	if cfg.Token == "" || cfg.ChannelID == "" {
		return cfg, errors.New("DISCORD_TOKEN and CHANNEL_ID must be set in bot/.env")
	}
	var err error
	cfg.Location, err = time.LoadLocation(cmp.Or(os.Getenv("TZ"), "Europe/Paris"))
	return cfg, err
}

// notifyReady tells systemd that the bot works, so that "systemctl restart" fails if it doesn't.
func notifyReady() error {
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" {
		return nil
	}
	// Podman, started by nserv, would otherwise use it too.
	os.Unsetenv("NOTIFY_SOCKET")
	conn, err := net.Dial("unixgram", socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write([]byte("READY=1"))
	return err
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	speaker, err := NewSpeaker(cfg.Language)
	if err != nil {
		return err
	}
	// The binary lives in bot/, next to nserv's own files.
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(executable)
	nserv := &Nserv{
		Path:    filepath.Join(dir, "..", "nserv"),
		LogPath: filepath.Join(dir, "last-run.log"),
	}
	if _, err := os.Stat(nserv.Path); err != nil {
		return fmt.Errorf("the bot must stay in the bot/ folder of nserv: %w", err)
	}

	session, err := discordgo.New("Bot " + cfg.Token)
	if err != nil {
		return err
	}
	channel, err := session.Channel(cfg.ChannelID)
	if err != nil {
		return fmt.Errorf("cannot read the channel; check the token, the channel ID and the bot's access to it: %w", err)
	}
	cfg.GuildID = channel.GuildID
	slashCommands, err := commands()
	if err != nil {
		return err
	}

	session.Identify.Intents = discordgo.IntentsGuilds
	bot := NewBot(cfg, nserv, session, speaker)
	session.AddHandler(bot.HandleInteraction)
	if err := session.Open(); err != nil {
		return fmt.Errorf("cannot connect to Discord: %w", err)
	}
	defer session.Close()
	if _, err := session.ApplicationCommandBulkOverwrite(session.State.User.ID, cfg.GuildID, slashCommands); err != nil {
		return fmt.Errorf("cannot register the commands: %w", err)
	}
	slog.Info("connected", "user", session.State.User.Username, "version", version)
	if err := notifyReady(); err != nil {
		slog.Error("cannot notify systemd", "error", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	bot.Watch(ctx)
	return nil
}

func main() {
	if err := run(); err != nil {
		slog.Error("stopping", "error", err)
		os.Exit(1)
	}
}
