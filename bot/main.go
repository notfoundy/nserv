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
	"slices"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // the VPS may not have the time zones

	"github.com/bwmarrin/discordgo"
)

// Set at build time by the release workflow.
var version = "dev"

type Config struct {
	Token          string
	ChannelIDs     []string
	Channels       map[string]string // announcement channel by server ID
	AllowedRoleIDs []string
	Language       string
	Location       *time.Location
}

// idList reads IDs separated by commas.
func idList(value string) []string {
	var ids []string
	for id := range strings.SplitSeq(value, ",") {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func loadConfig() (Config, error) {
	cfg := Config{
		Token:          os.Getenv("DISCORD_TOKEN"),
		ChannelIDs:     idList(os.Getenv("CHANNEL_ID")),
		AllowedRoleIDs: idList(os.Getenv("ALLOWED_ROLE_ID")),
		Language:       cmp.Or(os.Getenv("BOT_LANG"), "fr"),
	}
	if cfg.Token == "" || len(cfg.ChannelIDs) == 0 {
		return cfg, errors.New("DISCORD_TOKEN and CHANNEL_ID must be set in bot/.env")
	}
	var err error
	cfg.Location, err = time.LoadLocation(cmp.Or(os.Getenv("TZ"), "Europe/Paris"))
	return cfg, err
}

// findChannels returns the channel of each server, by server ID. An unusable channel is only logged, so that one
// server can't take the bot down for the others.
func findChannels(channelIDs []string, lookup func(id string) (*discordgo.Channel, error)) map[string]string {
	channels := make(map[string]string)
	for _, id := range channelIDs {
		channel, err := lookup(id)
		switch {
		case err != nil:
			slog.Error("cannot read the channel, ignoring it", "channel", id, "error", err)
		case channel.GuildID == "":
			slog.Error("the channel is not in a server, ignoring it", "channel", id)
		case channels[channel.GuildID] != "":
			slog.Error("the server already has a channel, ignoring this one", "channel", id, "server", channel.GuildID)
		default:
			channels[channel.GuildID] = id
		}
	}
	return channels
}

// registerCommands only fails if no server accepts the commands.
func registerCommands(channels map[string]string, register func(guildID string) error) error {
	var errs []error
	for guildID := range channels {
		if err := register(guildID); err != nil {
			slog.Error("cannot register the commands", "server", guildID, "error", err)
			errs = append(errs, err)
		}
	}
	if len(errs) == len(channels) {
		return fmt.Errorf("cannot register the commands: %w", errors.Join(errs...))
	}
	return nil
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
	cfg.Channels = findChannels(cfg.ChannelIDs, func(id string) (*discordgo.Channel, error) {
		return session.Channel(id)
	})
	if len(cfg.Channels) == 0 {
		return errors.New("no usable channel; check the token, the channel IDs and the bot's access to them")
	}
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
	err = registerCommands(cfg.Channels, func(guildID string) error {
		_, err := session.ApplicationCommandBulkOverwrite(session.State.User.ID, guildID, slashCommands)
		return err
	})
	if err != nil {
		return err
	}
	slog.Info("connected", "servers", len(cfg.Channels), "user", session.State.User.Username, "version", version)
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
