// Package games knows the games: their definition in games/<game>/game.toml, and how to ask them for their stats.
//
// Most games need no code. One with its own API has a file here, and a line in sources.
package games

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/BurntSushi/toml"

	"nserv/internal/metrics"
	"nserv/internal/nserv"
)

// Source asks a running game for its stats. It is used by one goroutine at a time.
type Source interface {
	Stats(ctx context.Context, c Container) (nserv.Stats, error)
}

// Container is the one that runs the game.
type Container struct {
	Env map[string]string
	// Exec runs a command inside. Passwords belong in stdin: the arguments are in the process list.
	Exec func(ctx context.Context, stdin string, args ...string) ([]byte, error)
}

// sources are the games with their own API, by folder.
var sources = map[string]func() Source{
	"palworld":     func() Source { return palworld{} },
	"satisfactory": func() Source { return newSatisfactory() },
}

// Game is one of the folders of games/.
type Game struct {
	Name      string
	Label     string
	Icon      string
	Cover     string
	SteamPort int
	// LimitSetting is the environment variable of the container with the maximum number of players.
	LimitSetting string
	source       Source
}

type definition struct {
	Label   string `toml:"label"`
	Players struct {
		SteamPort    int    `toml:"steam_port"`
		LimitSetting string `toml:"limit_setting"`
	} `toml:"players"`
}

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Load reads all the games of a folder, sorted by name.
func Load(dir string) ([]Game, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*", "compose.yml"))
	if err != nil {
		return nil, err
	}
	var games []Game
	for _, file := range files {
		game, err := load(filepath.Dir(file))
		if err != nil {
			return nil, err
		}
		games = append(games, game)
	}
	return games, nil
}

func load(dir string) (Game, error) {
	name, path := filepath.Base(dir), filepath.Join(dir, "game.toml")
	if !validName.MatchString(name) {
		return Game{}, fmt.Errorf("invalid name for a game: %s", dir)
	}
	var def definition
	meta, err := toml.DecodeFile(path, &def)
	if err != nil {
		return Game{}, fmt.Errorf("%s: %w", path, err)
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		return Game{}, fmt.Errorf("%s: unknown setting: %s", path, unknown[0])
	}
	if def.Label == "" {
		return Game{}, fmt.Errorf("%s: label is missing", path)
	}
	game := Game{
		Name:         name,
		Label:        def.Label,
		Icon:         filepath.Join(dir, "icon.jpg"),
		Cover:        filepath.Join(dir, "cover.jpg"),
		SteamPort:    def.Players.SteamPort,
		LimitSetting: def.Players.LimitSetting,
	}
	for _, image := range []string{game.Icon, game.Cover} {
		if _, err := os.Stat(image); err != nil {
			return Game{}, err
		}
	}
	if source, ok := sources[name]; ok {
		game.source = source()
	}
	return game, nil
}

// HasStats tells if the game can be asked for its stats.
func (g Game) HasStats() bool { return g.source != nil || g.SteamPort != 0 }

// Stats asks the running game.
func (g Game) Stats(ctx context.Context, c Container) (nserv.Stats, error) {
	if g.source != nil {
		return g.source.Stats(ctx, c)
	}
	players, limit, err := metrics.SteamPlayers(ctx, g.SteamPort)
	if err != nil {
		return nserv.Stats{}, err
	}
	return nserv.Stats{Players: &players, Max: &limit}, nil
}

// Limit is the maximum number of players in the settings, nil if it is unknown.
func (g Game) Limit(env map[string]string) *int {
	if limit, err := strconv.Atoi(env[g.LimitSetting]); err == nil && limit > 0 {
		return &limit
	}
	return nil
}
