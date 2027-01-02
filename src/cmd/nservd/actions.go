package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"nserv/internal/engine"
	"nserv/internal/nserv"
)

// load reads the state file and the containers.
func (r *run) load() error {
	current, err := readState(r.d.config.StateDir)
	if err != nil {
		return r.fail("Cannot read the state: %v", err)
	}
	containers, err := r.containers()
	if err != nil {
		return r.fail("Cannot list the containers: %v", err)
	}
	r.up = nil
	for _, game := range r.d.games {
		if slices.ContainsFunc(containersOf(game.Name, containers), isUp) {
			r.up = append(r.up, game.Name)
		}
	}
	r.wanted, r.pending = current.wanted, nserv.Operation{}
	if !current.written && len(r.up) > 0 {
		// Before the first command that writes the state, the active game is the one that runs.
		r.wanted = r.up[0]
	}
	if _, ok := r.d.find(r.wanted); !ok {
		r.wanted = ""
	}
	if current.operation != nil {
		r.pending = *current.operation
		if _, ok := r.d.find(r.pending.Game); !ok {
			r.pending.Game = ""
		}
	}
	return nil
}

func (r *run) containers() ([]engine.Container, error) {
	ctx, cancel := context.WithTimeout(r.base, engineTimeout)
	defer cancel()
	return r.d.engine.Containers(ctx)
}

func (r *run) engineAnswers() bool {
	_, err := r.containers()
	return err == nil
}

func isUp(c engine.Container) bool {
	return c.Status == "running" || c.Status == "restarting" || c.Status == "paused"
}

func (r *run) isUp(game string) bool { return slices.Contains(r.up, game) }

// others returns every game to stop before running only this one, or none. The wanted one comes last.
func (r *run) others(game string) []string {
	var others []string
	for _, name := range r.up {
		if name != game && name != r.wanted {
			others = append(others, name)
		}
	}
	if r.wanted != "" && r.wanted != game {
		others = append(others, r.wanted)
	}
	return others
}

// begin comes before the first change: from there, a cut is repaired by the next nservd.
func (r *run) begin(game string) error {
	err := writeState(r.d.config.StateDir, r.wanted, nserv.Operation{Name: r.record.Name, Game: game})
	if err != nil {
		return r.fail("Cannot write in %s: %v", r.d.config.StateDir, err)
	}
	r.began = true
	r.setGame(game)
	return nil
}

func (r *run) end() error {
	if err := writeState(r.d.config.StateDir, r.wanted, nserv.Operation{}); err != nil {
		return err
	}
	r.began, r.pending = false, nserv.Operation{}
	return nil
}

func (r *run) setGame(game string) { r.update(func(record *nserv.Record) { record.Game = game }) }

// expected refuses to act on another game than the one the person saw.
func (r *run) expected() error {
	if r.request.Game != "" && r.request.Game != r.wanted {
		return r.fail("%s is not the active game any more.", r.request.Game)
	}
	return nil
}

func (r *run) start() error {
	target := r.request.Game
	if err := r.load(); err != nil {
		return err
	}
	others := r.others(target)
	if r.isUp(target) && len(others) == 0 {
		// It may have been started without nserv.
		r.wanted = target
		r.info("%s is already active.", target)
		return r.end()
	}
	// A game that cannot be backed up must not be stopped.
	for _, game := range others {
		if _, err := r.backupPaths(game); err != nil {
			return err
		}
	}
	oldImages, err := r.prepare(target, true)
	if err != nil {
		return err
	}
	if target != r.pending.Game {
		if err := r.removeUnfinished(); err != nil {
			return err
		}
	}
	previous := ""
	if len(others) > 0 {
		previous = others[len(others)-1]
	}
	if err := r.begin(target); err != nil {
		return err
	}
	// The container of a crashed game is replaced: its restarts would count as a failed start.
	if target == r.wanted && !r.isUp(target) {
		if err := r.stopGame(target); err != nil {
			return err
		}
	}
	for _, game := range others {
		if err := r.stopGame(game); err != nil {
			return r.rollback(game)
		}
		if r.cancelled() {
			return r.rollback(previous)
		}
		if err := r.backupGame(r.ctx, game); err != nil {
			if r.cancelled() {
				return r.rollback(previous)
			}
			return r.rollback(game)
		}
		r.prune(game)
	}
	if err := r.startGame(r.ctx, target); err != nil {
		return r.rollback(previous)
	}
	r.wanted = target
	if err := r.end(); err != nil {
		return err
	}
	r.removeImages(target, oldImages)
	r.info("%s is running. Follow the startup with: nserv logs", target)
	return nil
}

// rollback goes back to the previous game after a failure or a cancellation.
func (r *run) rollback(previous string) error {
	// The next nservd takes care of it.
	if r.base.Err() != nil {
		return r.base.Err()
	}
	cancelled := r.cancelled()
	r.step(nserv.StepRollback)
	r.stopGameAt(nserv.StepRollback, r.request.Game)
	if previous == "" {
		r.wanted = ""
		if cancelled {
			r.info("No game is active.")
			return errCancelled
		}
		return r.fail("Startup failed, no game is active.")
	}
	if cancelled {
		r.info("Going back to %s", previous)
	} else {
		r.err("Startup failed, going back to %s", previous)
	}
	if r.wanted == "" || r.wanted == r.request.Game {
		r.wanted = previous
	}
	if err := r.startGameAt(r.base, nserv.StepRollback, previous); err != nil {
		return r.fail("%s could not be restarted either. No game is running.", previous)
	}
	if cancelled {
		r.info("%s is active again.", previous)
		return errCancelled
	}
	return r.fail("Start cancelled, %s is active again.", previous)
}

// repairStart ends a start that was cut, before an action on the active game. "start" and "stop" do not need
// it: they stop and back up both games.
func (r *run) repairStart() error {
	if r.pending.Name != nserv.Start {
		return nil
	}
	target, step := r.pending.Game, r.d.journal.cutStep(r.pending)
	// The new game only starts once the previous one is stopped and backed up. If it runs, people may already
	// be playing on it. But not if it was being stopped itself.
	finished := target != "" && r.isUp(target) && (target == r.wanted || !r.isUp(r.wanted)) &&
		step != nserv.StepRollback && step != nserv.StepStop
	if finished && r.stillRuns(target) {
		r.info("The interrupted start of %s is now complete.", target)
		r.wanted = target
	} else {
		back := "no active game"
		if r.wanted != "" {
			back = r.wanted
		}
		r.info("The last start was interrupted, going back to %s", back)
		if target != "" && target != r.wanted {
			if err := r.stopGame(target); err != nil {
				return err
			}
		}
		if err := r.startWanted(step); err != nil {
			return err
		}
	}
	if err := r.end(); err != nil {
		return err
	}
	return r.load()
}

// stillRuns tells that a game does not crash in a loop.
func (r *run) stillRuns(game string) bool {
	containers, err := r.containers()
	return err == nil && r.watch(r.base, game, containersOf(game, containers)) == nil
}

// startWanted starts the active game again after a cut. One that runs is left alone, unless it was being
// stopped: the engine may still be at it.
func (r *run) startWanted(cut nserv.Step) error {
	if r.wanted == "" || r.isUp(r.wanted) && cut != nserv.StepStop {
		return nil
	}
	if err := r.stopGame(r.wanted); err != nil {
		return err
	}
	if err := r.startGame(r.base, r.wanted); err != nil {
		return r.fail("%s could not be restarted.", r.wanted)
	}
	return nil
}

// removeUnfinished removes the container of an interrupted start. It can exist without running: others does
// not see it.
func (r *run) removeUnfinished() error {
	target := r.pending.Game
	if r.pending.Name != nserv.Start || target == "" || target == r.wanted || r.isUp(target) {
		return nil
	}
	return r.stopGame(target)
}

func (r *run) stop() error {
	if err := r.load(); err != nil {
		return err
	}
	if err := r.expected(); err != nil {
		return err
	}
	others := r.others("")
	for _, game := range others {
		if _, err := r.backupPaths(game); err != nil {
			return err
		}
	}
	if err := r.removeUnfinished(); err != nil {
		return err
	}
	if len(others) == 0 {
		r.info("No active game.")
		if r.pending.Name == nserv.Start {
			return r.end()
		}
		return nil
	}
	if err := r.ensureHelper(); err != nil {
		return err
	}
	if r.cancelled() {
		return errCancelled
	}
	for _, game := range others {
		if err := r.stopAndBackup(game); err != nil {
			return err
		}
	}
	return r.end()
}

func (r *run) stopAndBackup(game string) error {
	wasWanted := game == r.wanted
	if err := r.begin(game); err != nil {
		return err
	}
	if err := r.stopGame(game); err != nil {
		return err
	}
	if wasWanted {
		r.wanted = ""
	}
	// Written again: this game is not the active one any more.
	if err := r.begin(game); err != nil {
		return err
	}
	var err error
	if !r.cancelled() {
		err = r.backupGame(r.ctx, game)
	}
	if r.base.Err() != nil {
		return r.base.Err()
	}
	if r.cancelled() {
		if err := r.startGame(r.base, game); err != nil {
			return r.fail("%s could not be restarted.", game)
		}
		if wasWanted {
			r.wanted = game
		}
		return errCancelled
	}
	if err != nil {
		return r.fail("%s is stopped, but was not backed up.", game)
	}
	r.prune(game)
	return nil
}

// restart also updates the game if asked.
func (r *run) restart(update bool) error {
	if err := r.load(); err != nil {
		return err
	}
	if err := r.repairStart(); err != nil {
		return err
	}
	if err := r.expected(); err != nil {
		return err
	}
	// Not an error: the nightly update also runs when no game is active.
	if r.wanted == "" {
		r.info("No active game.")
		return nil
	}
	game := r.wanted
	r.setGame(game)
	if r.request.IfEmpty && r.isUp(game) {
		if err := r.checkEmpty(game); err != nil {
			return err
		}
	}
	oldImages, err := r.prepare(game, update)
	if err != nil {
		return err
	}
	if r.cancelled() {
		return errCancelled
	}
	if err := r.begin(game); err != nil {
		return err
	}
	if err := r.stopGame(game); err != nil {
		return err
	}
	var backupErr error
	if !r.cancelled() {
		backupErr = r.backupGame(r.ctx, game)
	}
	// From there, a cancellation has nothing to undo: the game starts again in any case.
	cancelled := r.cancelled()
	if backupErr == nil && !cancelled {
		r.prune(game)
	}
	if err := r.startGame(r.base, game); err != nil {
		if backupErr != nil && !cancelled {
			return r.fail("Both the backup and the restart of %s failed.", game)
		}
		return r.fail("%s fails to restart. Its saves are in %s.", game, filepath.Join(r.d.config.BackupDir, game))
	}
	if cancelled {
		return errCancelled
	}
	if backupErr != nil {
		return r.fail("The backup failed, %s was restarted.", game)
	}
	if err := r.end(); err != nil {
		return err
	}
	r.removeImages(game, oldImages)
	r.info("%s was restarted.", game)
	return nil
}

// backup does not write in the state file: if it is cut, there is nothing to repair.
func (r *run) backup() error {
	if err := r.load(); err != nil {
		return err
	}
	if err := r.repairStart(); err != nil {
		return err
	}
	game := r.request.Game
	if game == "" {
		game = r.wanted
	}
	if game == "" {
		return r.fail("No active game: specify one.")
	}
	r.setGame(game)
	if err := r.ensureHelper(); err != nil {
		return err
	}
	if err := r.backupGame(r.ctx, game); err != nil {
		return err
	}
	r.prune(game)
	// An interrupted stop may have missed its backup. The active game must also be started again.
	if r.pending.Game == game && game != r.wanted {
		return r.end()
	}
	return nil
}

// resume ends the operation left in the state file. If it fails, the operation stays there.
func (r *run) resume() error {
	r.resumed = true
	if err := r.load(); err != nil {
		return err
	}
	name, game := r.pending.Name, r.pending.Game
	if name == "" || game == "" {
		return nil
	}
	step := r.d.journal.cutStep(r.pending)
	switch {
	case name == nserv.Start:
		return r.repairStart()
	case name == nserv.Stop:
		if err := r.ensureHelper(); err != nil {
			return err
		}
		if err := r.stopAndBackup(game); err != nil {
			return err
		}
		for _, other := range r.others("") {
			if other == game {
				continue
			}
			if err := r.stopAndBackup(other); err != nil {
				return err
			}
		}
		return r.end()
	case game != r.wanted:
		// The save of a game that was already stopped.
		if err := r.finishLoading(game); err != nil {
			return err
		}
		return r.end()
	}
	if (name == nserv.Restart || name == nserv.Update) && (step == nserv.StepStop || step == nserv.StepBackup) {
		if err := r.stopGame(game); err != nil {
			return err
		}
		r.up = slices.DeleteFunc(r.up, func(name string) bool { return name == game })
		// The world is still in place, so a failure is only reported.
		if r.ensureHelper() == nil && r.backupGame(r.base, game) == nil {
			r.prune(game)
		}
		step = nserv.StepBackup
	}
	if err := r.startWanted(step); err != nil {
		return err
	}
	r.info("%s is active again.", game)
	return r.end()
}

// prepare does everything that can fail before the running game has to be stopped. It returns the images that
// the download may replace.
func (r *run) prepare(game string, download bool) ([]string, error) {
	r.step(nserv.StepCheck)
	settings := r.settings(game)
	if _, err := os.Stat(settings); err != nil {
		r.err("The settings file of %s is missing.", game)
		r.hint("Create it on the server:", "install -m 600 "+filepath.Join(r.gameDir(game), ".env.example")+" "+settings)
		r.hint("Then fill in the passwords:", "vim "+settings)
		return nil, errFailed
	}
	if _, err := r.backupPaths(game); err != nil {
		return nil, err
	}
	if err := r.compose(r.base, game, "config", "--quiet"); err != nil {
		return nil, r.fail("Invalid config for %s.", game)
	}
	var oldImages []string
	if download {
		oldImages = r.imageIDs(game)
		r.step(nserv.StepDownload)
		r.info("Pulling the image for %s", game)
		if err := r.compose(r.ctx, game, "pull"); err != nil {
			if r.cancelled() {
				return nil, errCancelled
			}
			return nil, r.fail("Pull failed, nothing was stopped.")
		}
	}
	if err := r.ensureHelper(); err != nil {
		return nil, err
	}
	if r.cancelled() {
		return nil, errCancelled
	}
	return oldImages, nil
}

func (r *run) gameDir(game string) string { return filepath.Join(r.d.config.InstallDir, "games", game) }

func (r *run) settings(game string) string {
	return filepath.Join(r.d.config.ConfigDir, "games", game+".env")
}

// compose sends the output of the command to the one of the operation.
func (r *run) compose(ctx context.Context, game string, args ...string) error {
	return r.d.engine.Run(ctx, engine.Command{
		Args: append([]string{
			"compose", "--project-name", "game-" + game, "--env-file", r.settings(game),
			"--file", filepath.Join(r.gameDir(game), "compose.yml"),
		}, args...),
		Env:    []string{"GAME_DATA_DIR=" + r.dataDir(game), "GAME_ENV_FILE=" + r.settings(game)},
		Stdout: r.out, Stderr: r.out,
	})
}

func (r *run) stopGame(game string) error { return r.stopGameAt(nserv.StepStop, game) }

// stopGameAt is never cancelled halfway: the engine would go on stopping a game that must start again.
func (r *run) stopGameAt(step nserv.Step, game string) error {
	r.step(step)
	r.info("Stopping %s", game)
	if err := r.compose(r.base, game, "down"); err != nil {
		return r.fail("Cannot stop %s.", game)
	}
	return nil
}

func (r *run) startGame(ctx context.Context, game string) error {
	return r.startGameAt(ctx, nserv.StepStart, game)
}

func (r *run) startGameAt(ctx context.Context, step nserv.Step, game string) error {
	r.step(step)
	if err := r.finishLoading(game); err != nil {
		return err
	}
	r.info("Starting %s", game)
	if err := os.MkdirAll(r.dataDir(game), 0o755); err != nil {
		return r.fail("Cannot create the folder of %s: %v", game, err)
	}
	// The game may already be running, with restarts that are not a failure of this start.
	containers, err := r.containers()
	if err != nil {
		return r.fail("Cannot list the containers: %v", err)
	}
	if err := r.compose(r.base, game, "up", "--detach"); err != nil {
		return r.fail("%s does not start.", game)
	}
	return r.watch(ctx, game, containersOf(game, containers))
}

// watch fails if the game crashes soon after its start: its container is restarted in a loop, which "up" alone
// does not detect.
func (r *run) watch(ctx context.Context, game string, before []engine.Container) error {
	restarts := make(map[string]int)
	for _, c := range before {
		restarts[c.ID] = c.Restarts
	}
	for end := time.Now().Add(r.d.config.StartCheck); time.Now().Before(end); {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(time.Second, r.d.config.StartCheck)):
		}
		all, err := r.containers()
		if err != nil {
			return r.fail("Cannot list the containers: %v", err)
		}
		own := containersOf(game, all)
		if len(own) == 0 {
			return r.fail("The container of %s is gone.", game)
		}
		for _, c := range own {
			if c.Status != "running" || c.Restarts > restarts[c.ID] {
				r.err("%s fails to start (state: %s, %d restarts). Last logs:", game, c.Status, c.Restarts)
				r.compose(r.base, game, "logs", "--tail", "30")
				return errFailed
			}
		}
	}
	return nil
}

var imageLine = regexp.MustCompile(`(?m)^ *image: *(.+?) *$`)

// imageIDs returns the local images the game would start with.
func (r *run) imageIDs(game string) []string {
	content, err := os.ReadFile(filepath.Join(r.gameDir(game), "compose.yml"))
	if err != nil {
		return nil
	}
	var ids []string
	for _, match := range imageLine.FindAllStringSubmatch(string(content), -1) {
		var out strings.Builder
		err := r.d.engine.Run(r.base, engine.Command{
			Args: []string{"image", "inspect", "--format", "{{.Id}}", match[1]}, Stdout: &out,
		})
		if id := strings.TrimSpace(out.String()); err == nil && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// removeImages removes the images replaced by the download: some contain the whole game.
func (r *run) removeImages(game string, old []string) {
	if len(old) == 0 {
		return
	}
	current := r.imageIDs(game)
	for _, id := range old {
		if slices.Contains(current, id) {
			continue
		}
		r.info("Removing the previous image of %s", game)
		if err := r.d.engine.Run(r.base, engine.Command{Args: []string{"image", "rm", id}, Stderr: r.out}); err != nil {
			r.info("The previous image of %s could not be removed.", game)
		}
	}
}
