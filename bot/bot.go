package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

const (
	pollInterval     = 30 * time.Second
	maxChoices       = 25   // Discord limit
	maxDetailsLength = 1500 // Discord messages stop at 2000 characters
)

type Bot struct {
	cfg     Config
	nserv   *Nserv
	session *discordgo.Session
	monitor Monitor
	kick    chan struct{}

	mu   sync.Mutex
	last Snapshot
}

func NewBot(cfg Config, nserv *Nserv, session *discordgo.Session) *Bot {
	return &Bot{cfg: cfg, nserv: nserv, session: session, kick: make(chan struct{}, 1)}
}

var commands = []*discordgo.ApplicationCommand{
	{Name: "status", Description: "Show the state of the game servers"},
	{
		Name:        "switch",
		Description: "Stop the active game and start another one",
		Options: []*discordgo.ApplicationCommandOption{{
			Type:         discordgo.ApplicationCommandOptionString,
			Name:         "game",
			Description:  "Game to start",
			Required:     true,
			Autocomplete: true,
		}},
	},
	{Name: "stop", Description: "Stop and back up the active game"},
	{Name: "update", Description: "Back up, update and restart the active game"},
}

// Watch polls nserv until ctx is done, so actions made over SSH are announced too.
func (b *Bot) Watch(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		if snap, err := b.status(ctx); err != nil {
			slog.Error("cannot read the state", "error", err)
		} else {
			for _, event := range b.monitor.Observe(snap) {
				b.announce(eventLine(event))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-b.kick:
		}
	}
}

func (b *Bot) status(ctx context.Context) (Snapshot, error) {
	snap, err := b.nserv.Status(ctx)
	if err == nil {
		b.mu.Lock()
		b.last = snap
		b.mu.Unlock()
	}
	return snap, err
}

func (b *Bot) announce(content string) {
	_, err := b.session.ChannelMessageSendComplex(b.cfg.ChannelID, &discordgo.MessageSend{
		Content:         content,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	})
	if err != nil {
		slog.Error("cannot send the message", "content", content, "error", err)
	}
}

func (b *Bot) HandleInteraction(_ *discordgo.Session, i *discordgo.InteractionCreate) {
	if i.GuildID != b.cfg.GuildID || i.Member == nil {
		return
	}
	switch i.Type {
	case discordgo.InteractionApplicationCommandAutocomplete:
		b.autocomplete(i)
	case discordgo.InteractionApplicationCommand:
		b.command(i)
	case discordgo.InteractionMessageComponent:
		b.button(i)
	}
}

func (b *Bot) autocomplete(i *discordgo.InteractionCreate) {
	typed := strings.ToLower(gameOption(i))
	b.mu.Lock()
	games := b.last.Games
	b.mu.Unlock()
	choices := []*discordgo.ApplicationCommandOptionChoice{}
	for _, g := range games {
		if strings.Contains(g.Name, typed) && len(choices) < maxChoices {
			choices = append(choices, &discordgo.ApplicationCommandOptionChoice{Name: g.Name, Value: g.Name})
		}
	}
	b.respond(i, discordgo.InteractionApplicationCommandAutocompleteResult,
		&discordgo.InteractionResponseData{Choices: choices})
}

func gameOption(i *discordgo.InteractionCreate) string {
	for _, option := range i.ApplicationCommandData().Options {
		if option.Name == "game" {
			return option.StringValue()
		}
	}
	return ""
}

func (b *Bot) command(i *discordgo.InteractionCreate) {
	action := i.ApplicationCommandData().Name
	data := &discordgo.InteractionResponseData{}
	// Confirmations are ephemeral: only the person who ran the command sees the buttons.
	if action != "status" {
		data.Flags = discordgo.MessageFlagsEphemeral
	}
	// Reading the state can exceed the 3 seconds Discord allows for a direct answer.
	if !b.respond(i, discordgo.InteractionResponseDeferredChannelMessageWithSource, data) {
		return
	}
	snap, err := b.status(context.Background())
	switch {
	case err != nil:
		slog.Error("cannot read the state", "error", err)
		b.edit(i, lineStatusFailed, nil)
	case action == "status":
		b.edit(i, statusText(snap), nil)
	case !b.allowed(i.Member):
		b.edit(i, lineNotAllowed, nil)
	default:
		game, question, refusal := plan(snap, action, gameOption(i))
		if refusal != "" {
			b.edit(i, refusal, nil)
			return
		}
		b.edit(i, question, confirmButtons(action, game))
	}
}

// plan checks an action against the current state: it returns the game concerned and the question
// to ask, or a refusal.
func plan(snap Snapshot, action, game string) (target, question, refusal string) {
	if snap.Busy {
		return "", "", lineBusy
	}
	active, hasActive := snap.Active()
	if action == "switch" {
		g, ok := snap.Find(game)
		if !ok {
			return "", "", lineUnknownGame
		}
		if g.State == "running" {
			return "", "", fmt.Sprintf(lineActive, game)
		}
		return game, fmt.Sprintf(lineConfirmSwitch, game), ""
	}
	// nserv only sees running games as active.
	if !hasActive || active.State != "running" {
		return "", "", lineNoActive
	}
	if action == "update" {
		return active.Name, fmt.Sprintf(lineConfirmUpdate, active.Name), ""
	}
	return active.Name, fmt.Sprintf(lineConfirmStop, active.Name), ""
}

func statusText(snap Snapshot) string {
	if len(snap.Games) == 0 {
		return lineNoGames
	}
	var text strings.Builder
	text.WriteString(lineStatusIntro + "\n")
	for _, g := range snap.Games {
		fmt.Fprintf(&text, "- **%s**: %s\n", g.Name, phaseLabels[phaseOf(g)])
	}
	if snap.Busy {
		text.WriteString("An operation is in progress.\n")
	}
	return text.String()
}

func confirmButtons(action, game string) []discordgo.MessageComponent {
	return []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{
		discordgo.Button{Label: "Confirm", Style: discordgo.DangerButton, CustomID: action + ":" + game},
		discordgo.Button{Label: "Cancel", Style: discordgo.SecondaryButton, CustomID: "cancel"},
	}}}
}

func (b *Bot) button(i *discordgo.InteractionCreate) {
	action, game, _ := strings.Cut(i.MessageComponentData().CustomID, ":")
	reply := lineCancelled
	if action != "cancel" {
		reply = b.launch(i.Member, action, game)
	}
	b.respond(i, discordgo.InteractionResponseUpdateMessage, &discordgo.InteractionResponseData{
		Content:    reply,
		Components: []discordgo.MessageComponent{},
	})
}

// launch starts a confirmed action and returns the answer for the person who confirmed it.
func (b *Bot) launch(member *discordgo.Member, action, game string) string {
	if !b.allowed(member) {
		return lineNotAllowed
	}
	b.mu.Lock()
	_, known := b.last.Find(game)
	active, _ := b.last.Active()
	b.mu.Unlock()
	if !known {
		return lineUnknownGame
	}

	var args []string
	var launched string
	switch action {
	case "switch":
		args, launched = []string{"switch", game}, lineLaunchSwitch
	case "stop":
		args, launched = []string{"stop"}, lineLaunchStop
	case "update":
		args, launched = []string{"update"}, lineLaunchUpdate
	default:
		return lineCancelled
	}
	// stop and update act on the active game, which may have changed since the question.
	if action != "switch" && active.Name != game {
		return lineNoActive
	}

	announced := make(chan struct{})
	err := b.nserv.Start(func(err error) {
		<-announced
		b.finished(action, game, err)
	}, args...)
	if errors.Is(err, ErrBusy) {
		return lineBusy
	}
	if err != nil {
		slog.Error("cannot run nserv", "error", err)
		return fmt.Sprintf(lineFailed, action, game)
	}
	slog.Info("operation started", "action", action, "game", game, "user", member.User.ID)
	go func() {
		defer close(announced)
		b.announce(fmt.Sprintf(launched, member.User.Mention(), game))
	}()
	return fmt.Sprintf(lineAccepted, b.cfg.ChannelID)
}

func (b *Bot) finished(action, game string, err error) {
	if err != nil {
		slog.Error("operation failed", "action", action, "game", game, "error", err)
		b.announce(failureText(action, game, err))
	} else if action == "update" {
		b.announce(fmt.Sprintf(lineUpdated, game))
	}
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

func failureText(action, game string, err error) string {
	text := fmt.Sprintf(lineFailed, action, game)
	var failure *OperationError
	if !errors.As(err, &failure) || len(failure.Messages) == 0 {
		return text
	}
	details := []rune(strings.ReplaceAll(strings.Join(failure.Messages, "\n"), "`", "'"))
	if len(details) > maxDetailsLength {
		details = details[len(details)-maxDetailsLength:]
	}
	return text + "\n```\n" + string(details) + "\n```"
}

func (b *Bot) allowed(member *discordgo.Member) bool {
	return b.cfg.AllowedRoleID == "" || slices.Contains(member.Roles, b.cfg.AllowedRoleID)
}

func (b *Bot) respond(i *discordgo.InteractionCreate, kind discordgo.InteractionResponseType, data *discordgo.InteractionResponseData) bool {
	err := b.session.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{Type: kind, Data: data})
	if err != nil {
		slog.Error("cannot answer the interaction", "error", err)
	}
	return err == nil
}

func (b *Bot) edit(i *discordgo.InteractionCreate, content string, components []discordgo.MessageComponent) {
	edit := &discordgo.WebhookEdit{Content: &content}
	if components != nil {
		edit.Components = &components
	}
	if _, err := b.session.InteractionResponseEdit(i.Interaction, edit); err != nil {
		slog.Error("cannot edit the answer", "error", err)
	}
}
