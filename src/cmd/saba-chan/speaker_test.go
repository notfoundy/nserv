package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/bwmarrin/discordgo"

	"nserv/internal/nserv"
)

func speaker(t *testing.T, lang string) *Speaker {
	t.Helper()
	s, err := NewSpeaker(lang)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func messages(t *testing.T, lang string) map[string]string {
	t.Helper()
	got := make(map[string]string)
	if _, err := toml.DecodeFS(locales, "locales/active."+lang+".toml", &got); err != nil {
		t.Fatal(err)
	}
	return got
}

var param = regexp.MustCompile(`{{\.(\w+)}}`)

func paramsOf(text string) []string {
	found := param.FindAllString(text, -1)
	slices.Sort(found)
	return slices.Compact(found)
}

func TestTranslationsMatch(t *testing.T) {
	english := messages(t, "en")
	for _, lang := range languages() {
		translated := messages(t, lang)
		for id, text := range english {
			if translated[id] == "" {
				t.Errorf("%s: %s is missing", lang, id)
			} else if !slices.Equal(paramsOf(text), paramsOf(translated[id])) {
				t.Errorf("%s: %s does not have the same parameters", lang, id)
			}
		}
		for id := range translated {
			if english[id] == "" {
				t.Errorf("%s: %s does not exist in English", lang, id)
			}
		}
	}
}

func TestEveryUsedKeyExists(t *testing.T) {
	var keys []string
	for kind := EventStarting; kind <= EventRecovered; kind++ {
		keys = append(keys, eventKeys[kind])
	}
	for phase := nserv.PhaseStopped; phase <= nserv.PhaseCrashed; phase++ {
		keys = append(keys, phaseKeys[phase])
	}
	for _, key := range interruptedKeys {
		keys = append(keys, key)
	}
	for _, key := range repairKeys {
		keys = append(keys, key)
	}
	for name := range contexts {
		keys = append(keys, "chatter."+name)
	}
	for _, action := range []string{"start", "stop", "restart", "update"} {
		keys = append(keys, "command."+action, "confirm."+action, "launch."+action, "failed."+action)
	}
	// Keys written in full in the code.
	files, _ := filepath.Glob("*.go")
	literal := regexp.MustCompile(`"((?:button|command|confirm|done|failed|interrupted|nudge|players|refuse|status)\.[a-z_.]*[a-z])"`)
	for _, file := range files {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range literal.FindAllStringSubmatch(string(source), -1) {
			keys = append(keys, match[1])
		}
	}
	if len(keys) < 40 {
		t.Fatalf("only %d keys found", len(keys))
	}
	for _, lang := range languages() {
		s := speaker(t, lang)
		for _, key := range keys {
			if len(s.variants[key]) == 0 {
				t.Errorf("%s: no message for %q", lang, key)
			}
		}
	}
}

func TestSay(t *testing.T) {
	s := speaker(t, "fr")
	s.intn = func(n int) int { return n - 1 }
	if got := s.Say("event.ready", Params{"Game": "**A**"}); got != "**A** est prêt. Allez, ne le fais pas attendre." {
		t.Errorf("got %q", got)
	}
	if got := s.Say("confirm.accepted", Params{"Channel": "12"}); !strings.Contains(got, "<#12>") {
		t.Errorf("got %q", got)
	}
	if _, err := NewSpeaker("de"); err == nil {
		t.Error("German should be refused")
	}
}

func TestCommands(t *testing.T) {
	list, err := commands()
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range list {
		localized := *command.DescriptionLocalizations
		for _, locale := range []discordgo.Locale{discordgo.EnglishUS, discordgo.EnglishGB, discordgo.French} {
			if localized[locale] == "" {
				t.Errorf("%s: no description in %s", command.Name, locale)
			}
		}
		if localized[discordgo.French] == command.Description {
			t.Errorf("%s: French is not translated", command.Name)
		}
		for locale, description := range localized {
			if length := len([]rune(description)); length == 0 || length > 100 {
				t.Errorf("%s: %s description of %d characters", command.Name, locale, length)
			}
		}
	}
}
