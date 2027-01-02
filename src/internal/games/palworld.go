package games

import (
	"context"
	"encoding/json"
	"fmt"

	"nserv/internal/nserv"
)

// palworld reads the API that games/palworld/start.sh enables. It only listens inside the container.
type palworld struct{}

func (palworld) Stats(ctx context.Context, c Container) (nserv.Stats, error) {
	// start.sh refuses the passwords that would need an escape.
	login := fmt.Sprintf("user = \"admin:%s\"\n", c.Env["ADMIN_PASSWORD"])
	out, err := c.Exec(ctx, login, "curl", "--fail", "--silent", "--show-error", "--max-time", "5", "--config", "-",
		"http://127.0.0.1:8212/v1/api/metrics")
	if err != nil {
		return nserv.Stats{}, err
	}
	var answer struct {
		Players *int     `json:"currentplayernum"`
		Max     *int     `json:"maxplayernum"`
		Days    *int     `json:"days"`
		FPS     *float64 `json:"serverfps"`
	}
	if err := json.Unmarshal(out, &answer); err != nil {
		return nserv.Stats{}, fmt.Errorf("unexpected answer of the game: %w", err)
	}
	stats := nserv.Stats{Players: answer.Players, Max: answer.Max}
	if answer.Days != nil && answer.FPS != nil {
		stats.Extra = []nserv.Figure{{Title: "World", Value: fmt.Sprintf("Day %d · %.0f FPS", *answer.Days, *answer.FPS)}}
	}
	return stats, nil
}
