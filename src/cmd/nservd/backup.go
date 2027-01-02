package main

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"nserv/internal/engine"
	"nserv/internal/nserv"
)

const (
	helperImage = "docker.io/library/alpine:3"
	defaultSave = "default"
	// nothingToArchive is the exit code of archiveScript for a game that never started.
	nothingToArchive = 3
)

var validSave = regexp.MustCompile(`^(default|[0-9a-f]{8})$`)

func (r *run) dataDir(game string) string { return filepath.Join(r.d.config.DataDir, game) }

func (r *run) ensureHelper() error {
	if r.d.engine.Run(r.base, engine.Command{Args: []string{"image", "inspect", helperImage}}) == nil {
		return nil
	}
	if err := r.d.engine.Run(r.base, engine.Command{Args: []string{"pull", "--quiet", helperImage}, Stderr: r.out}); err != nil {
		return r.fail("Image %s is unavailable.", helperImage)
	}
	return nil
}

// helper runs a script in the data folder of a game. Its files belong to the user of the container, so they are
// accessed from within one. label=disable avoids relabelling every game file under SELinux.
func (r *run) helper(ctx context.Context, game, mode, script string, out io.Writer, args ...string) error {
	return r.d.engine.Run(ctx, engine.Command{
		Args: append([]string{
			"run", "--rm", "--interactive", "--network", "none", "--security-opt", "label=disable",
			"--volume", r.dataDir(game) + ":/data:" + mode, "--workdir", "/data",
			helperImage, "sh", "-euc", script, "sh",
		}, args...),
		Stdout: out, Stderr: r.out,
	})
}

// backupPaths are the files of the save, relative to the data folder.
func (r *run) backupPaths(game string) ([]string, error) {
	content, err := os.ReadFile(filepath.Join(r.gameDir(game), "backup-paths"))
	if err != nil {
		return nil, r.fail("Missing file: games/%s/backup-paths", game)
	}
	var paths []string
	for line := range strings.Lines(string(content)) {
		line = strings.TrimRight(line, "\r\n")
		if trimmed := strings.TrimSpace(line); trimmed == "" || trimmed[0] == '#' {
			continue
		}
		parts := strings.Split(line, "/")
		if line[0] == '/' || line[0] == '-' || slices.Contains(parts, "..") || slices.Contains(parts, ".") {
			return nil, r.fail("Forbidden path in games/%s/backup-paths: %s", game, line)
		}
		paths = append(paths, line)
	}
	if len(paths) == 0 {
		return nil, r.fail("games/%s/backup-paths is empty.", game)
	}
	return paths, nil
}

// finishLoading ends the loading of a save that was interrupted. Until then, the game must neither start nor be
// backed up.
func (r *run) finishLoading(game string) error {
	data := r.dataDir(game)
	if _, err := os.Lstat(data); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	// The folder may only be readable from a container, which then looks by itself.
	if entries, err := os.ReadDir(data); err == nil {
		loading, left := false, false
		for _, entry := range entries {
			loading = loading || entry.Name() == ".nserv-loading"
			left = left || entry.Name() == ".restore"
		}
		if !loading && !left {
			return nil
		}
		if loading {
			r.info("Finishing the interrupted loading of a save of %s", game)
		}
	}
	paths, err := r.backupPaths(game)
	if err != nil {
		return err
	}
	// Shared with the commands still in Bash.
	script, err := os.ReadFile(filepath.Join(r.d.config.InstallDir, "lib", "loading.sh"))
	if err == nil {
		err = r.helper(r.base, game, "rw", string(script)+"\nfinish \"$@\"", r.out, paths...)
	}
	if err != nil {
		return r.fail("The loading of a save of %s was interrupted and cannot be finished.", game)
	}
	return nil
}

// activeSave returns the ID of the active save.
func (r *run) activeSave(game string) (string, error) {
	data, save := r.dataDir(game), ""
	if _, err := os.ReadDir(data); err == nil {
		content, err := os.ReadFile(filepath.Join(data, ".nserv-save"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", r.fail("Cannot read the active save of %s: %v", game, err)
		}
		save = string(content)
	} else if !errors.Is(err, os.ErrNotExist) {
		var out strings.Builder
		if err := r.helper(r.base, game, "ro", "[ ! -e .nserv-save ] || cat .nserv-save", &out); err != nil {
			return "", r.fail("Cannot read the active save of %s.", game)
		}
		save = out.String()
	}
	save = strings.TrimSpace(save)
	if save == "" {
		save = defaultSave
	}
	if !validSave.MatchString(save) {
		return "", r.fail("Invalid save ID in %s", filepath.Join(data, ".nserv-save"))
	}
	return save, nil
}

// archiveScript writes an archive of the paths that exist.
const archiveScript = `
for path; do shift; [ ! -e "$path" ] || set -- "$@" "$path"; done
[ $# -gt 0 ] || exit 3
tar -czf - "$@"
`

// backupGame archives the active save. Only a complete archive gets its final name.
func (r *run) backupGame(ctx context.Context, game string) error {
	r.step(nserv.StepBackup)
	paths, err := r.backupPaths(game)
	if err != nil {
		return err
	}
	if err := r.finishLoading(game); err != nil {
		return err
	}
	save, err := r.activeSave(game)
	if err != nil {
		return err
	}
	dir := filepath.Join(r.d.config.BackupDir, game, save)
	err = errors.Join(os.MkdirAll(dir, 0o700), os.MkdirAll(r.dataDir(game), 0o755),
		os.Chmod(filepath.Dir(dir), 0o700), os.Chmod(dir, 0o700))
	if err != nil {
		return r.fail("Backup of %s failed: %v", game, err)
	}
	archive := filepath.Join(dir, time.Now().Format("20060102-150405")+".tar.gz")
	err = r.archive(ctx, game, archive+".part", paths)
	if err != nil {
		os.Remove(archive + ".part")
	}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == nothingToArchive:
		r.info("Nothing to back up for %s", game)
		return nil
	case err != nil && ctx.Err() != nil:
		return errCancelled
	case err != nil:
		return r.fail("Backup of %s failed: %v", game, err)
	}
	if err := os.Rename(archive+".part", archive); err != nil {
		return r.fail("Backup of %s failed: %v", game, err)
	}
	r.info("Backup: %s", archive)
	return nil
}

func (r *run) archive(ctx context.Context, game, path string, paths []string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := r.helper(ctx, game, "ro", archiveScript, file, paths...); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	// The same check as "gzip -t".
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	content, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, content)
	return err
}

// prune removes the old backups of the active save, and never the last one: an inactive save only exists there.
// pre-restore-* archives, left by an interrupted restore, are never deleted.
func (r *run) prune(game string) {
	save, err := r.activeSave(game)
	if err != nil {
		return
	}
	archives, _ := filepath.Glob(filepath.Join(r.d.config.BackupDir, game, save, "[0-9]*.tar.gz"))
	slices.Sort(archives)
	for len(archives) > max(1, r.d.config.BackupKeep) {
		if err := os.Remove(archives[0]); err != nil {
			r.info("Cannot delete an old backup: %v", err)
		}
		archives = archives[1:]
	}
}
