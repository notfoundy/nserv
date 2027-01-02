package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"nserv/internal/nserv"
)

const (
	pollInterval     = 30 * time.Second
	maxChoices       = 25   // Discord limit
	maxDetailsLength = 1500 // Discord messages stop at 2000 characters
)

type Bot struct {
	cfg     Config
	nserv   *nserv.Client
	session *discordgo.Session
	monitor Monitor
	speaker *Speaker
	chatter *Chatter
	icons   map[string]string // emoji by game name
	now     func() time.Time
	kick    chan struct{}

	// Only used by Watch.
	crashes    map[string][]time.Time
	lastActive time.Time

	mu           sync.Mutex
	last         nserv.Snapshot
	lastUse      time.Time
	lastUseGuild string
	uses         map[string][]time.Time // by user ID
}

func NewBot(cfg Config, client *nserv.Client, session *discordgo.Session, speaker *Speaker, icons map[string]string) *Bot {
	return &Bot{
		cfg:     cfg,
		nserv:   client,
		session: session,
		speaker: speaker,
		chatter: NewChatter(speaker),
		icons:   icons,
		now:     func() time.Time { return time.Now().In(cfg.Location) },
		kick:    make(chan struct{}, 1),
		crashes: make(map[string][]time.Time),
		uses:    make(map[string][]time.Time),
	}
}

var eventKeys = map[EventKind]string{
	EventStarting:     "event.starting",
	EventReady:        "event.ready",
	EventStopped:      "event.stopped",
	EventCrashed:      "event.crashed",
	EventUnresponsive: "event.unresponsive",
	EventRecovered:    "event.recovered",
}

var phaseKeys = map[nserv.Phase]string{
	nserv.PhaseStopped:      "phase.stopped",
	nserv.PhaseStarting:     "phase.starting",
	nserv.PhaseReady:        "phase.ready",
	nserv.PhaseUnresponsive: "phase.unresponsive",
	nserv.PhaseCrashed:      "phase.crashed",
}

// phaseDots carry the color, same meaning as in the web interface. Discord can only color text in
// ansi code blocks, where its red, green and yellow are below the 4.5:1 contrast of WCAG AA.
var phaseDots = map[nserv.Phase]string{
	nserv.PhaseStopped:      "⚪",
	nserv.PhaseStarting:     "🟠",
	nserv.PhaseReady:        "🟢",
	nserv.PhaseUnresponsive: "🔴",
	nserv.PhaseCrashed:      "🔴",
}

// commands returns the slash commands. Discord shows each person the descriptions in their own
// language, whatever the language of the bot.
func commands() ([]*discordgo.ApplicationCommand, error) {
	speakers := make(map[string]*Speaker)
	for _, lang := range languages() {
		speaker, err := NewSpeaker(lang)
		if err != nil {
			return nil, err
		}
		speakers[lang] = speaker
	}
	describe := func(key string) (string, map[discordgo.Locale]string) {
		localized := make(map[discordgo.Locale]string)
		for locale := range discordgo.Locales {
			// "es" also serves es-ES and es-419, unless they have their own file.
			base, _, _ := strings.Cut(string(locale), "-")
			if speaker := cmp.Or(speakers[string(locale)], speakers[base]); speaker != nil {
				localized[locale] = speaker.Say(key, nil)
			}
		}
		return speakers[defaultLanguage].Say(key, nil), localized
	}
	command := func(name string, options ...*discordgo.ApplicationCommandOption) *discordgo.ApplicationCommand {
		description, localized := describe("command." + name)
		return &discordgo.ApplicationCommand{
			Name:                     name,
			Description:              description,
			DescriptionLocalizations: &localized,
			Options:                  options,
		}
	}
	description, localized := describe("command.start.game")
	game := &discordgo.ApplicationCommandOption{
		Type:                     discordgo.ApplicationCommandOptionString,
		Name:                     "game",
		Description:              description,
		DescriptionLocalizations: localized,
		Required:                 true,
		Autocomplete:             true,
	}
	return []*discordgo.ApplicationCommand{
		command("status"), command("start", game), command("stop"), command("restart"), command("update"),
	}, nil
}

// Watch polls nserv until ctx is done, so actions made over SSH are announced too.
func (b *Bot) Watch(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		if snap, err := b.status(ctx); err != nil {
			slog.Error("cannot read the state", "error", err)
		} else {
			b.observe(snap)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-b.kick:
		}
	}
}

// observe announces what changed since the last snapshot.
func (b *Bot) observe(snap nserv.Snapshot) {
	now := b.now()
	active, hasActive := snap.Active()
	var away time.Duration
	if hasActive && !b.lastActive.IsZero() {
		away = now.Sub(b.lastActive)
	}
	if hasActive {
		b.lastActive = now
	}

	for _, event := range b.monitor.Observe(snap) {
		if event.Kind == EventInterrupted {
			b.announce(b.interruptedText(snap))
			continue
		}
		text := b.speaker.Say(eventKeys[event.Kind], Params{"Game": b.display(event.Game)})
		moment := Moment{Now: now, Away: away}
		switch event.Kind {
		case EventCrashed:
			b.crashes[event.Game] = append(since(b.crashes[event.Game], now.Add(-crashWindow)), now)
			moment.Crashes = len(b.crashes[event.Game])
		case EventUnresponsive:
			b.announce(text)
			continue
		}
		b.announce(b.chatter.With(text, moment))
	}

	if hasActive && active.State == "running" && !snap.Busy {
		b.mu.Lock()
		lastUse, guildID := b.lastUse, b.lastUseGuild
		b.mu.Unlock()
		if nudge := b.chatter.Nudge(now, lastUse, b.display(active.Name)); nudge != "" {
			b.send(guildID, nudge)
		}
	}
}

// since keeps the times after start.
func since(times []time.Time, start time.Time) []time.Time {
	return slices.DeleteFunc(times, func(t time.Time) bool { return t.Before(start) })
}

// used records a command and returns how many this person sent recently.
func (b *Bot) used(guildID, userID string) int {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lastUse, b.lastUseGuild = now, guildID
	b.uses[userID] = append(since(b.uses[userID], now.Add(-spamWindow)), now)
	return len(b.uses[userID])
}

func (b *Bot) status(ctx context.Context) (nserv.Snapshot, error) {
	snap, err := b.nserv.Status(ctx)
	if err == nil {
		b.mu.Lock()
		b.last = snap
		b.mu.Unlock()
	}
	return snap, err
}

// display returns what people see of a game: its icon and its label.
func (b *Bot) display(name string) string {
	b.mu.Lock()
	game, _ := b.last.Find(name)
	b.mu.Unlock()
	// The name is for a game removed from nserv since the question.
	text := "**" + cmp.Or(game.Label, name) + "**"
	if icon := b.icons[name]; icon != "" {
		text = icon + " " + text
	}
	return text
}

// announce sends the message to every server.
func (b *Bot) announce(content string) {
	for guildID := range b.cfg.Channels {
		b.send(guildID, content)
	}
}

func (b *Bot) send(guildID, content string) {
	channelID := b.cfg.Channels[guildID]
	_, err := b.session.ChannelMessageSendComplex(channelID, &discordgo.MessageSend{
		Content:         content,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	})
	if err != nil {
		slog.Error("cannot send the message", "channel", channelID, "content", content, "error", err)
	}
}

func (b *Bot) HandleInteraction(_ *discordgo.Session, i *discordgo.InteractionCreate) {
	if b.cfg.Channels[i.GuildID] == "" || i.Member == nil {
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
		matches := strings.Contains(g.Name, typed) || strings.Contains(strings.ToLower(g.Label), typed)
		if matches && len(choices) < maxChoices {
			choices = append(choices, &discordgo.ApplicationCommandOptionChoice{Name: g.Label, Value: g.Name})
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
	uses := b.used(i.GuildID, i.Member.User.ID)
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
		b.edit(i, b.speaker.Say("status.failed", nil), nil)
	case action == "status":
		b.edit(i, b.chatter.With(b.statusText(snap), Moment{Now: b.now(), Commands: uses}), nil)
	case !b.allowed(i.Member):
		b.edit(i, b.speaker.Say("refuse.role", nil), nil)
	default:
		game, refusal := plan(snap, action, gameOption(i))
		if refusal != "" {
			b.edit(i, b.speaker.Say(refusal, Params{"Game": b.display(game)}), nil)
			return
		}
		b.edit(i, b.confirmText(snap, action, game), b.confirmButtons(action, game))
	}
}

// confirmText also tells how many people would be disconnected, if it is known.
func (b *Bot) confirmText(snap nserv.Snapshot, action, game string) string {
	active, _ := snap.Active()
	if action == nserv.Start && game == active.Name {
		return b.speaker.Say("confirm.start_again", Params{"Game": b.display(game)})
	}
	text := b.speaker.Say("confirm."+action, Params{"Game": b.display(game)})
	if active.Stats == nil || active.Stats.Players == nil {
		return text
	}
	key := "players.many"
	switch *active.Stats.Players {
	case 0:
		key = "players.none"
	case 1:
		key = "players.one"
	}
	return text + " " + b.speaker.Say(key, Params{"Count": *active.Stats.Players})
}

// plan checks an action against the current state: it returns the game concerned and, if the action
// makes no sense, the key of the refusal.
func plan(snap nserv.Snapshot, action, game string) (target, refusal string) {
	if snap.Busy {
		return game, "refuse.busy"
	}
	active, hasActive := snap.Active()
	if action == nserv.Start {
		g, ok := snap.Find(game)
		if !ok {
			return game, "refuse.unknown_game"
		}
		// Starting the active game again helps if it crashed, and repairs an interrupted operation.
		_, _, interrupted := snap.Interrupted()
		if g.Name == active.Name && g.State == "running" && !interrupted {
			return game, "refuse.already_active"
		}
		return game, ""
	}
	if !hasActive {
		return "", "refuse.no_active"
	}
	return active.Name, ""
}

func (b *Bot) statusText(snap nserv.Snapshot) string {
	if len(snap.Games) == 0 {
		return b.speaker.Say("status.empty", nil)
	}
	lines := []string{b.speaker.Say("status.intro", nil)}
	for _, g := range snap.Games {
		lines = append(lines, fmt.Sprintf("- %s: %s", b.display(g.Name), b.phaseText(g)))
	}
	if snap.Busy {
		lines = append(lines, b.speaker.Say("status.busy", nil))
	}
	if text := b.interruptedText(snap); text != "" {
		lines = append(lines, text)
	}
	return strings.Join(lines, "\n")
}

var interruptedKeys = map[string]string{
	"start":   "interrupted.start",
	"stop":    "interrupted.stop",
	"restart": "interrupted.restart",
	"update":  "interrupted.update",
	"save":    "interrupted.save",
	"restore": "interrupted.restore",
}

var repairKeys = map[nserv.Repair]string{
	nserv.RepairPick:   "repair.pick",
	nserv.RepairStart:  "repair.start",
	nserv.RepairBackup: "repair.backup",
}

// interruptedText is empty if no operation was interrupted.
func (b *Bot) interruptedText(snap nserv.Snapshot) string {
	operation, repair, ok := snap.Interrupted()
	if !ok {
		return ""
	}
	key := interruptedKeys[operation.Name]
	if key == "" || operation.Game == "" {
		key = "interrupted.unknown"
	}
	params := Params{"Game": b.display(operation.Game)}
	return b.speaker.Say(key, params) + " " + b.speaker.Say(repairKeys[repair], params)
}

func (b *Bot) phaseText(game nserv.Game) string {
	phase := game.Phase()
	text := phaseDots[phase] + " " + b.speaker.Say(phaseKeys[phase], nil)
	if phase != nserv.PhaseReady || game.Stats == nil || game.Stats.Players == nil {
		return text
	}
	players := fmt.Sprint(*game.Stats.Players)
	if game.Stats.Max != nil {
		players += fmt.Sprintf("/%d", *game.Stats.Max)
	}
	return text + ", " + b.speaker.Say("players.count", Params{"Players": players})
}

// nowText tells which game people can play on.
func (b *Bot) nowText() string {
	snap, err := b.status(context.Background())
	if err != nil {
		slog.Error("cannot read the state", "error", err)
		return b.speaker.Say("status.failed", nil)
	}
	active, ok := snap.Active()
	if !ok {
		return b.speaker.Say("status.none", nil)
	}
	return b.speaker.Say("status.now", Params{"Game": b.display(active.Name), "Phase": b.phaseText(active)})
}

func (b *Bot) confirmButtons(action, game string) []discordgo.MessageComponent {
	return []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{
		discordgo.Button{
			Label:    b.speaker.Say("button.confirm", nil),
			Style:    discordgo.DangerButton,
			CustomID: action + ":" + game,
		},
		discordgo.Button{
			Label:    b.speaker.Say("button.cancel", nil),
			Style:    discordgo.SecondaryButton,
			CustomID: "cancel",
		},
	}}}
}

func (b *Bot) button(i *discordgo.InteractionCreate) {
	action, game, _ := strings.Cut(i.MessageComponentData().CustomID, ":")
	reply := "confirm.cancelled"
	if action != "cancel" {
		reply = b.launch(i.GuildID, i.Member, action, game)
	}
	b.respond(i, discordgo.InteractionResponseUpdateMessage, &discordgo.InteractionResponseData{
		Content:    b.speaker.Say(reply, Params{"Game": b.display(game), "Channel": b.cfg.Channels[i.GuildID]}),
		Components: []discordgo.MessageComponent{},
	})
}

// launch starts a confirmed action and returns the key of the answer for the person who confirmed it.
func (b *Bot) launch(guildID string, member *discordgo.Member, action, game string) string {
	if !b.allowed(member) {
		return "refuse.role"
	}
	b.mu.Lock()
	_, known := b.last.Find(game)
	active, _ := b.last.Active()
	b.mu.Unlock()
	if !known {
		return "refuse.unknown_game"
	}

	switch action {
	case nserv.Start, nserv.Stop, nserv.Restart, nserv.Update:
	default:
		return "confirm.cancelled"
	}
	// The others act on the active game, which may have changed since the question.
	if action != nserv.Start && active.Name != game {
		return "refuse.no_active"
	}

	record, err := b.nserv.Launch(context.Background(), nserv.Request{
		Name: action, Game: game, Author: "Discord, " + member.DisplayName(),
	})
	if errors.Is(err, nserv.ErrBusy) {
		return "refuse.busy"
	}
	if err != nil {
		slog.Error("cannot ask nservd", "error", err)
		return "failed." + action
	}
	slog.Info("operation started", "action", action, "game", game, "user", member.User.ID, "server", guildID)
	go func() {
		for id := range b.cfg.Channels {
			// Discord can't show a mention where the person is not a member.
			user := member.DisplayName()
			if id == guildID {
				user = member.User.Mention()
			}
			b.send(id, b.speaker.Say("launch."+action, Params{"User": user, "Game": b.display(game)}))
		}
		result, err := b.nserv.Follow(context.Background(), record.ID, io.Discard)
		if err == nil {
			err = result.Err()
		}
		b.finished(action, game, record.ID, result.Result, err)
	}()
	return "confirm.accepted"
}

func (b *Bot) finished(action, game, id string, result nserv.Result, err error) {
	switch {
	case result == nserv.ResultInterrupted:
		// nservd repairs it, or the next observation tells what to do.
		slog.Warn("operation interrupted", "action", action, "game", game)
	case err != nil:
		slog.Error("operation failed", "action", action, "game", game, "error", err)
		b.announce(b.failureText(action, game, b.nowText(), b.nserv.OutputPath(id), err))
	case result == nserv.ResultCancelled:
		b.announce(b.speaker.Say("done.cancelled", nil) + "\n" + b.nowText())
	case action == nserv.Update:
		b.announce(b.speaker.Say("done.update", Params{"Game": b.display(game)}))
	}
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

// These characters would end the code block or the spoiler that hides the details.
var detailsEscaper = strings.NewReplacer("`", "'", "|", "¦")

func (b *Bot) failureText(action, game, now, log string, err error) string {
	text := b.speaker.Say("failed."+action, Params{"Game": b.display(game)}) + "\n" + now
	var failure *nserv.OperationError
	if !errors.As(err, &failure) {
		return text
	}
	// The commands themselves are not for a public channel.
	if len(failure.Hints) > 0 {
		text += "\n" + b.speaker.Say("failed.fix", Params{"Log": log})
	}
	if len(failure.Messages) == 0 {
		return text
	}
	details := []rune(detailsEscaper.Replace(strings.Join(failure.Messages, "\n")))
	if len(details) > maxDetailsLength {
		details = details[len(details)-maxDetailsLength:]
	}
	return text + "\n||```\n" + string(details) + "\n```||"
}

func (b *Bot) allowed(member *discordgo.Member) bool {
	return len(b.cfg.AllowedRoleIDs) == 0 || slices.ContainsFunc(member.Roles, func(role string) bool {
		return slices.Contains(b.cfg.AllowedRoleIDs, role)
	})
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
