package main

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/bwmarrin/discordgo"

	"nserv/internal/nserv"
)

// loadIcons returns the emoji of each game, by game name, ready to be put in a message. They belong to
// the application, so they work in every server. Icons that Discord does not have yet are sent.
func loadIcons(session *discordgo.Session, appID string, games []nserv.Game) (map[string]string, error) {
	existing, err := session.ApplicationEmojis(appID)
	if err != nil {
		return nil, fmt.Errorf("cannot list the emojis: %w", err)
	}
	emojis := make(map[string]string)
	for _, emoji := range existing {
		emojis[emoji.Name] = emoji.MessageFormat()
	}

	icons := make(map[string]string)
	for _, game := range games {
		image, err := os.ReadFile(game.Icon)
		if err != nil {
			return nil, fmt.Errorf("cannot read the icon of %s: %w", game.Name, err)
		}
		kind := http.DetectContentType(image)
		if !strings.HasPrefix(kind, "image/") {
			return nil, fmt.Errorf("the icon of %s is not an image: %s", game.Name, game.Icon)
		}
		// Discord can't replace the image of an emoji: a new image needs a new name.
		name := fmt.Sprintf("game_%.8x", sha256.Sum256(image))
		if emojis[name] == "" {
			emoji, err := session.ApplicationEmojiCreate(appID, &discordgo.EmojiParams{
				Name:  name,
				Image: "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(image),
			})
			if err != nil {
				return nil, fmt.Errorf("cannot send the icon of %s: %w", game.Name, err)
			}
			emojis[name] = emoji.MessageFormat()
		}
		icons[game.Name] = emojis[name]
	}
	return icons, nil
}
