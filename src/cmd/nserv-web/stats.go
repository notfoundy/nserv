package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"nserv/internal/metrics"
	"nserv/internal/nserv"
)

const (
	statsInterval = 15 * time.Second
	statsTimeout  = 10 * time.Second
	// Older numbers are unknown rather than wrong.
	statsKeep   = time.Minute
	backupCache = time.Minute
)

// Stats is what a game tells about itself. A nil number is unknown.
type Stats struct {
	Players *int  `json:"players"`
	Max     *int  `json:"max"`
	Extra   []KPI `json:"extra"`
}

// KPI is a figure at the top of the page of a game.
type KPI struct {
	Title  string `json:"title"`
	Value  string `json:"value"`
	Detail string `json:"-"`
}

type statsSource interface {
	Read(ctx context.Context) (Stats, error)
}

// steamQuery asks the Steam query port of the game.
type steamQuery struct{ port int }

func (s steamQuery) Read(ctx context.Context) (Stats, error) {
	players, limit, err := metrics.SteamPlayers(ctx, s.port)
	if err != nil {
		return Stats{}, err
	}
	return Stats{Players: &players, Max: &limit}, nil
}

// nservStats runs games/<game>/stats.sh through nserv.
type nservStats struct {
	app  *App
	game string
}

func (s nservStats) Read(ctx context.Context) (stats Stats, err error) {
	err = s.app.read(ctx, &stats, "stats", s.game, "--json")
	return stats, err
}

func (a *App) statsSource(game string) statsSource {
	if port, ok := queryPorts[game]; ok {
		return steamQuery{port}
	}
	return nservStats{a, game}
}

// gameStats is the last answer of a game.
type gameStats struct {
	game  string
	at    time.Time
	stats Stats
}

// followStats is apart from the pages, which never wait for the game.
func (a *App) followStats(ctx context.Context) {
	ticker := time.NewTicker(statsInterval)
	defer ticker.Stop()
	failing := false
	for {
		err := a.readStats(ctx)
		if err != nil && !failing && ctx.Err() == nil {
			slog.Warn("cannot read the stats of the game", "error", err)
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *App) readStats(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, statsTimeout)
	defer cancel()
	snap, err := a.snapshot(ctx)
	if err != nil {
		return err
	}
	active, ok := snap.Active()
	if !ok || active.Phase() != nserv.PhaseReady {
		return nil
	}
	at := time.Now()
	stats, err := a.statsSource(active.Name).Read(ctx)
	if err != nil {
		return err
	}
	a.stats.Store(&gameStats{active.Name, at, stats})
	return nil
}

// recentStats is empty if the game did not answer lately, or not since it started.
func (a *App) recentStats(game nserv.Game) Stats {
	last := a.stats.Load()
	if last == nil || last.game != game.Name || time.Since(last.at) > statsKeep || last.at.Before(game.Started) {
		return Stats{}
	}
	return last.stats
}

// kpis only has the last backup if the game is stopped.
func (a *App) kpis(ctx context.Context, game nserv.Game) []KPI {
	var kpis []KPI
	if game.State == "running" {
		stats := a.recentStats(game)
		players := KPI{Title: "Players", Value: count(stats.Players)}
		if stats.Max != nil {
			players.Value += " / " + count(stats.Max)
		}
		kpis = append(kpis, players)
		if !game.Started.IsZero() {
			kpis = append(kpis, KPI{Title: "Uptime", Value: span(time.Since(game.Started))})
		}
		kpis = append(kpis, stats.Extra...)
	}
	if backup, ok := a.lastBackup(ctx, game.Name); ok {
		kpis = append(kpis, backup)
	}
	return kpis
}

func count(n *int) string {
	if n == nil {
		return "–"
	}
	return fmt.Sprint(*n)
}

// span keeps the two largest units.
func span(d time.Duration) string {
	minutes := max(0, int(d.Minutes()))
	days, hours := minutes/(24*60), minutes/60%24
	switch {
	case days > 0:
		return fmt.Sprintf("%d d %d h", days, hours)
	case hours > 0:
		return fmt.Sprintf("%d h %d min", hours, minutes%60)
	case minutes > 0:
		return fmt.Sprintf("%d min", minutes)
	}
	return "< 1 min"
}

// cachedSave is the save in use of a game, which the pages would otherwise read every few seconds.
type cachedSave struct {
	save  Save
	found bool
	at    time.Time
}

func (a *App) lastBackup(ctx context.Context, game string) (KPI, bool) {
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	cached, ok := a.activeSaves[game]
	if !ok || time.Since(cached.at) > backupCache {
		// The result is shared, so one visitor leaving must not cancel it.
		saves, err := a.saves(context.WithoutCancel(ctx), game)
		if err != nil {
			slog.Error("cannot read the saves", "game", game, "error", err)
		}
		cached = cachedSave{at: time.Now()}
		for _, save := range saves {
			if save.Active {
				cached.save, cached.found = save, true
			}
		}
		a.activeSaves[game] = cached
	}
	if !cached.found {
		return KPI{}, false
	}
	kpi := KPI{Title: "Last backup", Value: "None", Detail: cached.save.Label}
	var last int64
	for _, backup := range cached.save.Backups {
		last = max(last, backup.Time)
	}
	if last > 0 {
		kpi.Value = span(time.Since(time.Unix(last, 0))) + " ago"
	}
	return kpi, true
}

func (a *App) forgetSaves() {
	a.saveMu.Lock()
	clear(a.activeSaves)
	a.saveMu.Unlock()
}
