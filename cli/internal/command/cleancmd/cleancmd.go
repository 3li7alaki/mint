package cleancmd

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"mint/internal/execstate"
	"mint/internal/receipt"
	"mint/internal/snapshot"
	"mint/internal/statehome"
)

type Flags struct{ Yes bool }

func Run(root string, flags Flags, stdout io.Writer) (int, error) {
	dir := statehome.Resolve(root).Dir
	var locks []string
	_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && strings.HasSuffix(entry.Name(), ".lock") {
			locks = append(locks, path)
		}
		return nil
	})
	claims := receipt.OrphanClaims(root)
	stale, unparseable, err := staleBaselineRefs(root)
	if err != nil {
		return 1, err
	}
	if len(stale) > 0 {
		fmt.Fprintf(stdout, "%d stale baseline ref(s)\n", len(stale))
	}
	if unparseable > 0 {
		fmt.Fprintf(stdout, "%d unparseable baseline ref(s) (left untouched)\n", unparseable)
	}
	if len(locks) == 0 && len(claims) == 0 && len(stale) == 0 {
		if unparseable == 0 {
			fmt.Fprintln(stdout, "nothing to clean")
		}
		return 0, nil
	}
	if len(locks)+len(claims) > 0 {
		fmt.Fprintf(stdout, "%d orphanable lock file(s) and %d incomplete completion claim(s) in this worktree state\n", len(locks), len(claims))
	}
	if !flags.Yes {
		fmt.Fprintln(stdout, "re-run with --yes after confirming no mint process is writing this worktree")
		return 0, nil
	}
	for _, path := range append(locks, claims...) {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return 1, err
		}
	}
	if len(locks)+len(claims) > 0 {
		fmt.Fprintf(stdout, "removed %d orphanable state file(s)\n", len(locks)+len(claims))
	}
	for _, ref := range stale {
		if err := snapshot.DeleteBaselineRef(root, ref.name, ref.commit); err != nil {
			return 1, err
		}
	}
	if len(stale) > 0 {
		fmt.Fprintf(stdout, "removed %d stale baseline ref(s)\n", len(stale))
	}
	return 0, nil
}

type baselineRef struct{ name, commit string }

func staleBaselineRefs(root string) ([]baselineRef, int, error) {
	cmd := exec.Command("git", "for-each-ref", "--format=%(refname) %(objectname)", snapshot.BaselineRefPrefix)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "LC_ALL=C", "GIT_NO_REPLACE_OBJECTS=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	refs, err := cmd.Output()
	if err != nil {
		if strings.Contains(stderr.String(), "not a git repository (or any of the parent directories)") {
			// A broken .git also produces this message; preserve that failure.
			for dir := filepath.Clean(root); ; dir = filepath.Dir(dir) {
				if _, statErr := os.Lstat(filepath.Join(dir, ".git")); !os.IsNotExist(statErr) {
					break
				}
				if dir == filepath.Dir(dir) {
					return nil, 0, nil
				}
			}
		}
		return nil, 0, fmt.Errorf("List baseline refs: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if len(refs) == 0 {
		return nil, 0, nil
	}
	// NUL-delimited porcelain preserves paths containing newlines or quotes.
	cmd = exec.Command("git", "worktree", "list", "--porcelain", "-z")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_NO_REPLACE_OBJECTS=1")
	stderr.Reset()
	cmd.Stderr = &stderr
	listed, err := cmd.Output()
	if err != nil {
		return nil, 0, fmt.Errorf("List worktrees: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	worktrees := map[string]string{}
	for _, field := range strings.Split(string(listed), "\x00") {
		if path, ok := strings.CutPrefix(field, "worktree "); ok {
			id := strings.TrimPrefix(statehome.Resolve(path).WorktreeID, "sha256:")
			worktrees[id[:16]] = path
		}
	}
	var stale []baselineRef
	unparseable := 0
	for _, line := range strings.Split(strings.TrimSpace(string(refs)), "\n") {
		name, commit, _ := strings.Cut(line, " ")
		parts := strings.Split(strings.TrimPrefix(name, snapshot.BaselineRefPrefix), "/")
		if len(parts) < 5 {
			unparseable++
			continue
		}
		if path, live := worktrees[parts[0]]; live {
			unlock, err := execstate.TryLockAttempt(path, parts[1], parts[2], parts[3])
			if err != nil {
				return nil, 0, err
			}
			if unlock == nil {
				continue
			}
			state, ok := execstate.Read(path, parts[1], parts[2], parts[3])
			unlock()
			if ok && state.Status == "running" && state.BaselineRef != nil && *state.BaselineRef == name {
				continue
			}
		}
		stale = append(stale, baselineRef{name, commit})
	}
	return stale, unparseable, nil
}
