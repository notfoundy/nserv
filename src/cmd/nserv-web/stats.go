package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"nserv/internal/nserv"
)

const backupCache = time.Minute

// KPI is a figure at the top of the page of a game.
type KPI struct {
	Title  string
	Value  string
	Detail string
}

// kpis only has the last backup if the game is stopped.
func (a *App) kpis(ctx context.Context, game nserv.Game) []KPI {
	var kpis []KPI
	if game.State == "running" {
		var stats nserv.Stats
		if game.Stats != nil {
			stats = *game.Stats
		}
		players := KPI{Title: "Players", Value: count(stats.Players)}
		if stats.Max != nil {
			players.Value += " / " + count(stats.Max)
		}
		kpis = append(kpis, players)
		if !game.Started.IsZero() {
			kpis = append(kpis, KPI{Title: "Uptime", Value: span(time.Since(game.Started))})
		}
		for _, figure := range stats.Extra {
			kpis = append(kpis, KPI{Title: figure.Title, Value: figure.Value})
		}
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
