// Saba-chan is a Discord bot that drives nserv. See README.md.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/bwmarrin/discordgo"
)

type Config struct {
	Token         string
	GuildID       string
	ChannelID     string
	AllowedRoleID string
}

func loadConfig() (Config, error) {
	cfg := Config{
		Token:         os.Getenv("DISCORD_TOKEN"),
		GuildID:       os.Getenv("GUILD_ID"),
		ChannelID:     os.Getenv("CHANNEL_ID"),
		AllowedRoleID: os.Getenv("ALLOWED_ROLE_ID"),
	}
	if cfg.Token == "" || cfg.GuildID == "" || cfg.ChannelID == "" {
		return cfg, fmt.Errorf("DISCORD_TOKEN, GUILD_ID and CHANNEL_ID must be set in bot/.env")
	}
	return cfg, nil
}

func run() error {
	cfg, err := loadConfig()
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
	session.Identify.Intents = discordgo.IntentsGuilds
	bot := NewBot(cfg, nserv, session)
	session.AddHandler(bot.HandleInteraction)
	if err := session.Open(); err != nil {
		return fmt.Errorf("cannot connect to Discord: %w", err)
	}
	defer session.Close()
	if _, err := session.ApplicationCommandBulkOverwrite(session.State.User.ID, cfg.GuildID, commands); err != nil {
		return fmt.Errorf("cannot register the commands: %w", err)
	}
	slog.Info("connected", "user", session.State.User.Username)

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
