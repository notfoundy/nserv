package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"nserv/internal/engine"
	"nserv/internal/games"
	"nserv/internal/nserv"
)

// For a game that does not tell its players. Each one sends dozens of packets per second, and an empty server
// only receives a few.
const playingPacketsPerSecond = 10

// checkEmpty returns errSkipped if someone is playing. It fails if that is unknown.
func (r *run) checkEmpty(name string) error {
	r.step(nserv.StepPlayers)
	game, _ := r.d.find(name)
	all, err := r.containers()
	if err != nil {
		return r.fail("Cannot list the containers: %v", err)
	}
	own := containersOf(name, all)
	if len(own) == 0 {
		return nil
	}
	if game.HasStats() {
		stats, err := r.d.ask(r.ctx, game, own[0])
		if err == nil && stats.Players != nil {
			if *stats.Players > 0 {
				r.info("Players: %d. No update now.", *stats.Players)
				return errSkipped
			}
			r.info("Nobody is playing.")
			return nil
		}
	}

	r.info("The number of players is unknown, measuring the network traffic")
	before, err := r.receivedPackets(own)
	if err == nil {
		select {
		case <-r.ctx.Done():
			return errCancelled
		case <-time.After(r.d.config.TrafficCheck):
		}
		var after int
		if after, err = r.receivedPackets(own); err == nil {
			rate := float64(after-before) / r.d.config.TrafficCheck.Seconds()
			if rate >= playingPacketsPerSecond {
				r.info("Someone is playing (%.0f packets/s). No update now.", rate)
				return errSkipped
			}
			r.info("Nobody is playing (%.0f packets/s).", rate)
			return nil
		}
	}
	return r.fail("Cannot tell if someone is playing: %v", err)
}

// ask asks a running game for its stats.
func (d *Daemon) ask(ctx context.Context, game games.Game, c engine.Container) (nserv.Stats, error) {
	ctx, cancel := context.WithTimeout(ctx, statsTimeout)
	defer cancel()
	return game.Stats(ctx, games.Container{
		Env: c.Env,
		Exec: func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
			return d.engine.Exec(ctx, c.ID, stdin, args...)
		},
	})
}

// receivedPackets leaves out the local traffic.
func (r *run) receivedPackets(containers []engine.Container) (int, error) {
	ctx, cancel := context.WithTimeout(r.base, engineTimeout)
	defer cancel()
	total := 0
	for _, c := range containers {
		out, err := r.d.engine.Exec(ctx, c.ID, "", "cat", "/proc/net/dev")
		if err != nil {
			return 0, err
		}
		packets, err := countPackets(string(out))
		if err != nil {
			return 0, err
		}
		total += packets
	}
	return total, nil
}

func countPackets(table string) (int, error) {
	total, found := 0, false
	for line := range strings.Lines(table) {
		name, numbers, ok := strings.Cut(line, ":")
		fields := strings.Fields(numbers)
		if !ok || len(fields) < 2 {
			continue // the titles
		}
		packets, err := strconv.Atoi(fields[1])
		if err != nil {
			return 0, fmt.Errorf("unexpected network figures: %w", err)
		}
		found = true
		if strings.TrimSpace(name) != "lo" {
			total += packets
		}
	}
	if !found {
		return 0, fmt.Errorf("no network figures")
	}
	return total, nil
}
