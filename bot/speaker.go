package main

import (
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

//go:embed locales/active.*.toml
var locales embed.FS

// defaultLanguage describes the commands to people whose language has no file.
const defaultLanguage = "en"

// languages lists the files of locales/: adding one is enough to add a language.
func languages() []string {
	files, _ := fs.Glob(locales, "locales/active.*.toml") // only fails on a bad pattern
	var langs []string
	for _, file := range files {
		lang := strings.TrimPrefix(file, "locales/active.")
		langs = append(langs, strings.TrimSuffix(lang, ".toml"))
	}
	return langs
}

var variantSuffix = regexp.MustCompile(`\.\d+$`)

// Params fills the {{.Name}} placeholders of a message.
type Params map[string]any

// Speaker says the messages of locales/ in one language.
type Speaker struct {
	localizer *i18n.Localizer
	variants  map[string][]string // key without its number -> message IDs
	intn      func(int) int
}

func NewSpeaker(lang string) (*Speaker, error) {
	tag, err := language.Parse(lang)
	if err != nil {
		return nil, fmt.Errorf("invalid language %q: %w", lang, err)
	}
	bundle := i18n.NewBundle(tag)
	bundle.RegisterUnmarshalFunc("toml", toml.Unmarshal)
	file, err := bundle.LoadMessageFileFS(locales, "locales/active."+lang+".toml")
	if err != nil {
		return nil, fmt.Errorf("language %q is not available (%s): %w", lang, strings.Join(languages(), ", "), err)
	}
	s := &Speaker{
		localizer: i18n.NewLocalizer(bundle, lang),
		variants:  make(map[string][]string),
		intn:      rand.IntN,
	}
	// go-i18n has no notion of variants.
	for _, message := range file.Messages {
		key := variantSuffix.ReplaceAllString(message.ID, "")
		s.variants[key] = append(s.variants[key], message.ID)
	}
	// They come in random order.
	for _, ids := range s.variants {
		slices.Sort(ids)
	}
	return s, nil
}

// Say returns one of the variants of key.
func (s *Speaker) Say(key string, params Params) string {
	ids := s.variants[key]
	if len(ids) == 0 {
		slog.Error("unknown message", "key", key)
		return key
	}
	return s.render(ids[s.intn(len(ids))], params)
}

func (s *Speaker) render(id string, params Params) string {
	text, err := s.localizer.Localize(&i18n.LocalizeConfig{MessageID: id, TemplateData: params})
	if err != nil {
		slog.Error("cannot render the message", "id", id, "error", err)
		return id
	}
	return text
}
