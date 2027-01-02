package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"nserv/internal/nserv"
	"nserv/internal/nserv/nservtest"
)

// fakeNservd answers to the operations, and to the state with this JSON.
func fakeNservd(t *testing.T, status string) (*nserv.Client, *nservtest.Operations) {
	t.Helper()
	operations := &nservtest.Operations{Next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, status) })}
	return &nserv.Client{Socket: nservtest.Serve(t, operations)}, operations
}

type transport chan string

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func (c transport) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	c <- string(body)
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
}

const home = "10" // server ID

// testBot returns a bot whose messages go to the channel instead of Discord.
func testBot(t *testing.T, cfg Config, client *nserv.Client) (*Bot, transport) {
	t.Helper()
	session, err := discordgo.New("Bot test")
	if err != nil {
		t.Fatal(err)
	}
	sent := make(transport, 10)
	session.Client = &http.Client{Transport: sent}
	cfg.Location = time.UTC
	if cfg.Channels == nil {
		cfg.Channels = map[string]string{home: "1"}
	}
	bot := NewBot(cfg, client, session, speaker(t, "en"), map[string]string{"a": "<:game_a:1>", "b": "<:game_b:2>"})
	bot.chatter.intn = func(int) int { return 1 } // no remarks
	bot.last = snap(game("a", "running", "healthy", 0), game("b", "absent", "none", 0))
	return bot, sent
}

func receive(t *testing.T, sent transport) string {
	t.Helper()
	select {
	case message := <-sent:
		return message
	case <-time.After(5 * time.Second):
		t.Fatal("no message sent")
		return ""
	}
}

func member(roles ...string) *discordgo.Member {
	return &discordgo.Member{User: &discordgo.User{ID: "42", Username: "Alice"}, Roles: roles}
}

func TestStatus(t *testing.T) {
	n := &nserv.Client{Socket: nservtest.Status(t, `{"busy":true,"active":"a","operation":null,"games":[{"name":"a","label":"Game A","state":"running","health":"healthy","restarts":2}]}`)}
	got, err := n.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Busy || len(got.Games) != 1 || got.Games[0] != game("a", "running", "healthy", 2) {
		t.Errorf("unexpected snapshot: %+v", got)
	}
	if active, ok := got.Active(); !ok || active.Name != "a" {
		t.Errorf("unexpected active game: %+v", active)
	}

	n = &nserv.Client{Socket: nservtest.Status(t, "")}
	if _, err := n.Status(context.Background()); err == nil || !strings.Contains(err.Error(), "oops") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestStatusText(t *testing.T) {
	bot, _ := testBot(t, Config{}, nil)
	tests := []struct{ state, health, want string }{
		{"absent", "none", "⚪ stopped"},
		{"running", "starting", "🟠 starting"},
		{"running", "healthy", "🟢 ready"},
		{"running", "unhealthy", "🔴 running, but not responding"},
		{"exited", "none", "🔴 crashed"},
	}
	for _, tt := range tests {
		got := bot.statusText(snap(game("a", tt.state, tt.health, 0)))
		if want := "- <:game_a:1> **Game A**: " + tt.want; !strings.HasSuffix(got, want) {
			t.Errorf("%s/%s: got %q, want suffix %q", tt.state, tt.health, got, want)
		}
	}
}

func number(n int) *int { return &n }

func TestPlayers(t *testing.T) {
	bot, _ := testBot(t, Config{}, nil)
	for _, tt := range []struct {
		health           string
		stats            *nserv.Stats
		status, question string
	}{
		{"healthy", &nserv.Stats{Players: number(3), Max: number(8)}, "ready, 3/8 playing", "disconnected. 3 people are playing right now."},
		{"healthy", &nserv.Stats{Players: number(1)}, "ready, 1 playing", "disconnected. 1 person is playing right now."},
		{"healthy", &nserv.Stats{Players: number(0), Max: number(8)}, "ready, 0/8 playing", "disconnected. Nobody is playing right now."},
		{"healthy", &nserv.Stats{Max: number(8)}, "ready", "disconnected."},
		{"healthy", nil, "ready", "disconnected."},
		{"starting", &nserv.Stats{Max: number(8)}, "starting", "disconnected."},
	} {
		active := game("a", "running", tt.health, 0)
		active.Stats = tt.stats
		s := snap(active, game("b", "absent", "none", 0))
		if got := bot.phaseText(active); !strings.HasSuffix(got, " "+tt.status) {
			t.Errorf("got %q, want %q", got, tt.status)
		}
		for action, target := range map[string]string{"start": "b", "stop": "a", "restart": "a", "update": "a"} {
			if got := bot.confirmText(s, action, target); !strings.HasSuffix(got, tt.question) {
				t.Errorf("%s: got %q, want %q", action, got, tt.question)
			}
		}
		if got := bot.confirmText(s, "start", "a"); !strings.Contains(got, "it stays as it is") || strings.Contains(got, "playing") {
			t.Errorf("got %q", got)
		}
	}
}

func TestInterruptedText(t *testing.T) {
	bot, sent := testBot(t, Config{}, nil)
	s := snap(game("a", "running", "healthy", 0), game("b", "absent", "none", 0))
	if got := bot.interruptedText(s); got != "" {
		t.Errorf("got %q", got)
	}
	for _, tt := range []struct {
		operation nserv.Operation
		want      []string
	}{
		{nserv.Operation{Name: "start", Game: "b"}, []string{"start of <:game_b:2> **Game B** was interrupted", "Pick the game"}},
		{nserv.Operation{Name: "update", Game: "a"}, []string{"update of <:game_a:1>", "`/start` with <:game_a:1>"}},
		{nserv.Operation{Name: "stop", Game: "b"}, []string{"stop of <:game_b:2>", "back up <:game_b:2>"}},
		{nserv.Operation{Name: "stop"}, []string{"The last operation was interrupted", "Pick the game"}},
	} {
		s.Operation = &tt.operation
		got := bot.statusText(s)
		for _, want := range tt.want {
			if !strings.Contains(got, want) {
				t.Errorf("%+v: %q is missing from %q", tt.operation, want, got)
			}
		}
	}

	s.Operation = nil
	bot.observe(s)
	s.Operation = &nserv.Operation{Name: "update", Game: "a"}
	bot.observe(s)
	if got := receive(t, sent); !strings.Contains(got, "was interrupted") {
		t.Errorf("got %s", got)
	}
}

func TestLaunchPermissions(t *testing.T) {
	tests := []struct {
		name    string
		roles   []string
		member  *discordgo.Member
		allowed bool
	}{
		{"open to all", nil, member(), true},
		{"role missing", []string{"7", "9"}, member("8"), false},
		{"role present", []string{"7"}, member("8", "7"), true},
		{"one of the roles", []string{"7", "8"}, member("8"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, operations := fakeNservd(t, "{}")
			bot, sent := testBot(t, Config{AllowedRoleIDs: tt.roles}, n)
			reply := bot.launch(home, tt.member, "start", "b")
			if !tt.allowed {
				if reply != "refuse.role" || len(operations.Requests()) > 0 {
					t.Errorf("should be refused, got %q", reply)
				}
				return
			}
			if message := receive(t, sent); !strings.Contains(message, "asked me to start \\u003c:game_b:2\\u003e **Game B**") {
				t.Errorf("unexpected message: %s", message)
			}
			<-bot.kick
			if got := operations.Requests(); len(got) != 1 || got[0] != (nserv.Request{Name: "start", Game: "b", Author: "Discord, Alice"}) {
				t.Errorf("unexpected request: %+v", got)
			}
		})
	}
}

func TestLaunchRefusals(t *testing.T) {
	n, operations := fakeNservd(t, "{}")
	bot, _ := testBot(t, Config{}, n)
	for _, tt := range []struct{ action, game, want string }{
		{"start", "../x", "refuse.unknown_game"},
		{"stop", "b", "refuse.no_active"},
		{"restore", "a", "confirm.cancelled"},
	} {
		if got := bot.launch(home, member(), tt.action, tt.game); got != tt.want {
			t.Errorf("%s %s: got %q", tt.action, tt.game, got)
		}
	}
	if len(operations.Requests()) > 0 {
		t.Error("nservd should not have been asked")
	}
}

func TestLaunchFailureAndBusy(t *testing.T) {
	n, operations := fakeNservd(t, `{"active":"a","games":[{"name":"a","state":"running"},{"name":"b"}]}`)
	operations.Hold, operations.Output = make(chan struct{}), "password=hunter2"
	operations.Result = func(record *nserv.Record) {
		record.Result, record.Messages = nserv.ResultFailed, []string{"Start cancelled, a is active again."}
	}
	bot, sent := testBot(t, Config{}, n)
	bot.launch(home, member(), "start", "b")
	if got := bot.launch(home, member(), "stop", "a"); got != "refuse.busy" {
		t.Errorf("expected busy, got %q", got)
	}
	receive(t, sent) // launch message
	close(operations.Hold)
	failure := receive(t, sent)
	if !strings.Contains(failure, "Start cancelled, a is active again.") || strings.Contains(failure, "hunter2") {
		t.Errorf("unexpected message: %s", failure)
	}
	<-bot.kick

	operations.Result = func(record *nserv.Record) { record.Result = nserv.ResultCancelled }
	bot.launch(home, member(), "restart", "a")
	receive(t, sent)
	if got := receive(t, sent); !strings.Contains(got, "was cancelled") {
		t.Errorf("got %s", got)
	}
}

func TestPlan(t *testing.T) {
	running := snap(game("a", "running", "healthy", 0), game("b", "absent", "none", 0))
	crashed := snap(game("a", "exited", "none", 0), game("b", "absent", "none", 0))
	interrupted := running
	interrupted.Operation = &nserv.Operation{Name: "update", Game: "a"}
	tests := []struct {
		name, action, game string
		snap               nserv.Snapshot
		target, refusal    string
	}{
		{"start", "start", "b", running, "b", ""},
		{"already active", "start", "a", running, "a", "refuse.already_active"},
		{"unknown", "start", "zzz", running, "zzz", "refuse.unknown_game"},
		{"stop", "stop", "", running, "a", ""},
		{"stop a crashed game", "stop", "", crashed, "a", ""},
		{"start a crashed game", "start", "a", crashed, "a", ""},
		{"repair the active game", "start", "a", interrupted, "a", ""},
		{"nothing to update", "update", "", snap(game("a", "absent", "none", 0)), "", "refuse.no_active"},
		{"busy", "stop", "", nserv.Snapshot{Busy: true, Games: running.Games}, "", "refuse.busy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if target, refusal := plan(tt.snap, tt.action, tt.game); target != tt.target || refusal != tt.refusal {
				t.Errorf("got %q, %q", target, refusal)
			}
		})
	}
}

func TestFailureTextFitsInAMessage(t *testing.T) {
	bot, _ := testBot(t, Config{}, nil)
	text := bot.failureText("start", "a", "Right now: a.", "/var/log", &nserv.OperationError{
		Messages: []string{strings.Repeat("é`||", 3000)},
		Hints:    []nserv.Hint{{Text: "Create it:", Command: "install secret"}},
		Err:      errors.New("x"),
	})
	if len([]rune(text)) > 2000 || strings.Count(text, "```") != 2 || strings.Count(text, "||") != 2 {
		t.Errorf("bad message of %d characters", len([]rune(text)))
	}
	if !strings.Contains(text, "Right now: a.") || !strings.Contains(text, "`/var/log`") || strings.Contains(text, "install secret") {
		t.Errorf("unexpected message: %s", text)
	}
}

func TestNowText(t *testing.T) {
	for _, tt := range []struct{ status, want string }{
		{`{"active":"a","games":[{"name":"a","label":"Game A","state":"running","health":"healthy"}]}`,
			"Right now: <:game_a:1> **Game A**, 🟢 ready."},
		{`{"active":"","games":[{"name":"a","label":"Game A","state":"absent"}]}`, "Right now: no game is active."},
		{"", "I couldn't read the state of the servers. Details are in my logs."},
	} {
		n := &nserv.Client{Socket: nservtest.Status(t, tt.status)}
		bot, _ := testBot(t, Config{}, n)
		if got := bot.nowText(); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}

func TestObserveRemarks(t *testing.T) {
	bot, sent := testBot(t, Config{}, nil)
	first := func(int) int { return 0 } // always a remark, always the first one
	bot.chatter.intn, bot.speaker.intn = first, first
	now := time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC)
	bot.now = func() time.Time { return now }
	running, absent := snap(game("a", "running", "healthy", 0)), snap(game("a", "absent", "none", 0))
	crashed := snap(game("a", "exited", "none", 0))
	step := func(s nserv.Snapshot, wait time.Duration, want ...string) {
		t.Helper()
		now = now.Add(wait)
		bot.observe(s)
		for _, text := range want {
			if message := receive(t, sent); !strings.Contains(message, text) {
				t.Errorf("got %s, want %q", message, text)
			}
		}
		if len(sent) > 0 {
			t.Errorf("unexpected message: %s", <-sent)
		}
	}
	step(running, 0)
	step(absent, time.Minute, "is stopped")
	step(running, 5*24*time.Hour, "It's been a while")
	step(crashed, time.Minute, "crashed")
	step(absent, time.Minute, "is stopped")
	step(running, time.Minute, "is ready")
	step(crashed, time.Minute, "Again.")
	step(absent, time.Minute, "is stopped")
	step(running, time.Minute, "is ready")

	// 2 a.m., with someone around: one nudge, not two.
	now = time.Date(2027, 1, 6, 1, 59, 0, 0, time.UTC)
	bot.used(home, "42")
	step(running, time.Minute, "It's 02:00 and \\u003c:game_a:1\\u003e **Game A** is still running")
	step(running, time.Minute)
}

func TestSeveralServers(t *testing.T) {
	const away = "20"
	n, operations := fakeNservd(t, `{"active":"a","games":[{"name":"a","label":"Game A","state":"running","health":"healthy"},{"name":"b","label":"Game B","state":"absent"}]}`)
	operations.Result = func(record *nserv.Record) {
		if record.Name == nserv.Update {
			record.Result = nserv.ResultFailed
		}
	}
	bot, _ := testBot(t, Config{Channels: map[string]string{home: "1", away: "2"}}, n)
	bot.now = func() time.Time { return time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC) }
	requests := make(chan string, 20)
	bot.session.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		requests <- r.URL.Path + " " + string(body)
		// The first server refuses the announcements.
		if strings.HasSuffix(r.URL.Path, "/channels/1/messages") {
			return nil, errors.New("refused")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
	})}
	// expect checks everything sent so far, in any order: pairs of a path and a text.
	expect := func(step string, want ...[2]string) {
		t.Helper()
		var got []string
		for range want {
			select {
			case r := <-requests:
				got = append(got, r)
			case <-time.After(5 * time.Second):
				t.Fatalf("%s: missing message, got %q", step, got)
			}
		}
		for len(requests) > 0 {
			t.Errorf("%s: unexpected message: %s", step, <-requests)
		}
		for _, w := range want {
			if !slices.ContainsFunc(got, func(r string) bool {
				path, body, _ := strings.Cut(r, " ")
				return strings.HasSuffix(path, w[0]) && strings.Contains(body, w[1])
			}) {
				t.Errorf("%s: no %q in %s, got %q", step, w[1], w[0], got)
			}
		}
	}
	interact := func(guildID string, kind discordgo.InteractionType, data discordgo.InteractionData) {
		person := member()
		bot.HandleInteraction(nil, &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
			ID: "5", AppID: "6", Token: "token", GuildID: guildID, Member: person, Type: kind, Data: data,
		}})
	}
	click := func(guildID, customID string) {
		interact(guildID, discordgo.InteractionMessageComponent, discordgo.MessageComponentInteractionData{CustomID: customID})
	}
	const callback, homeChannel, awayChannel = "/callback", "/channels/1/messages", "/channels/2/messages"

	click("30", "start:b")
	if len(operations.Requests()) > 0 {
		t.Error("an unknown server should be ignored")
	}
	expect("unknown server")

	// Only answered where it was asked, not announced.
	interact(away, discordgo.InteractionApplicationCommand, discordgo.ApplicationCommandInteractionData{Name: "status"})
	expect("status", [2]string{callback, ""}, [2]string{"/webhooks/6/token/messages/@original", "**Game A**"})

	// Everyone is told about a start, even if one server refuses the message.
	click(away, "start:b")
	<-bot.kick
	expect("start", [2]string{callback, "#2"}, [2]string{homeChannel, "Alice asked"}, [2]string{awayChannel, "@42"})

	click(away, "update:a")
	<-bot.kick
	expect("failed update", [2]string{callback, "#2"},
		[2]string{homeChannel, "Alice asked"}, [2]string{awayChannel, "@42"},
		[2]string{homeChannel, "**Game A**"}, [2]string{awayChannel, "**Game A**"})

	// A nudge follows a recent command, possibly a status: it stays on the server of that command.
	bot.last = snap(game("a", "running", "healthy", 0))
	bot.observe(bot.last)
	bot.now = func() time.Time { return time.Date(2027, 1, 6, 2, 0, 0, 0, time.UTC) }
	bot.used(away, "42")
	bot.chatter.intn = func(int) int { return 0 }
	bot.observe(bot.last)
	expect("nudge", [2]string{awayChannel, "02:00"})
}

func TestAutocomplete(t *testing.T) {
	bot, sent := testBot(t, Config{}, nil)
	bot.last.Games = []nserv.Game{{Name: "vrising", Label: "V Rising"}, {Name: "palworld", Label: "Palworld"}}
	for _, typed := range []string{"v r", "V Rising", "vris"} {
		bot.HandleInteraction(nil, &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
			ID: "5", AppID: "6", Token: "token", GuildID: home, Member: member(),
			Type: discordgo.InteractionApplicationCommandAutocomplete,
			Data: discordgo.ApplicationCommandInteractionData{Name: "start", Options: []*discordgo.ApplicationCommandInteractionDataOption{
				{Name: "game", Type: discordgo.ApplicationCommandOptionString, Value: typed},
			}},
		}})
		got := receive(t, sent)
		if !strings.Contains(got, `"name":"V Rising"`) || !strings.Contains(got, `"value":"vrising"`) || strings.Contains(got, "Palworld") {
			t.Errorf("%q: unexpected choices: %s", typed, got)
		}
	}
}
