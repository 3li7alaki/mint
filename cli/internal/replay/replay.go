// Package replay prepares disposable worktrees for gate execution.
package replay

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"mint/internal/proc"
	"mint/internal/scopematch"
	"mint/internal/snapshot"
)

type Worktree struct {
	Dir           string
	Reverted      []string
	CandidateTree string
	GradedTree    string
	root          string
}

func Prepare(root, baseline string, protected []string) (Worktree, error) {
	sweep(root)
	if _, err := git(root, "", "rev-parse", "--verify", "HEAD^{commit}"); err != nil {
		return Worktree{}, fmt.Errorf("replay needs a commit: %w", err)
	}
	files, _, current, err := snapshot.ChangedSince(root, baseline)
	if err != nil {
		return Worktree{}, err
	}
	indexDir, err := os.MkdirTemp("", "mint-replay-index-*")
	if err != nil {
		return Worktree{}, err
	}
	defer os.RemoveAll(indexDir)
	index := filepath.Join(indexDir, "index")
	if _, err := git(root, index, "read-tree", current); err != nil {
		return Worktree{}, err
	}
	var reverted []string
	for _, path := range files {
		for _, pattern := range protected {
			if !scopematch.MatchesAllowed(path, pattern) {
				continue
			}
			entry, err := git(root, index, "--literal-pathspecs", "ls-tree", "-z", baseline, "--", path)
			if err != nil {
				return Worktree{}, err
			}
			if entry == "" {
				_, err = git(root, index, "update-index", "--force-remove", "--", path)
			} else {
				metadata, _, _ := strings.Cut(entry, "\t")
				fields := strings.Fields(metadata)
				_, err = git(root, index, "update-index", "--add", "--cacheinfo", fields[0]+","+fields[2]+","+path)
			}
			if err != nil {
				return Worktree{}, err
			}
			reverted = append(reverted, path)
			break
		}
	}
	graded, err := git(root, index, "write-tree")
	if err != nil {
		return Worktree{}, err
	}
	dir, err := os.MkdirTemp("", "mint-replay-*")
	if err != nil {
		return Worktree{}, err
	}
	worktree := Worktree{Dir: dir, Reverted: reverted, CandidateTree: current, GradedTree: strings.TrimSpace(graded), root: root}
	if _, err := git(root, "", "worktree", "add", "--lock", "--reason", fmt.Sprintf("mint pid %d", os.Getpid()), "--detach", "--no-checkout", dir, "HEAD"); err != nil {
		return Worktree{}, errors.Join(err, os.RemoveAll(dir))
	}
	if _, err := git(dir, "", "read-tree", "-u", "--reset", strings.TrimSpace(graded)); err != nil {
		return Worktree{}, errors.Join(err, worktree.Close())
	}
	entries, err := git(dir, "", "ls-tree", "-rz", "--full-tree", worktree.GradedTree)
	if err != nil {
		return Worktree{}, errors.Join(err, worktree.Close())
	}
	for _, entry := range strings.Split(entries, "\x00") {
		metadata, path, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}
		fields := strings.Fields(metadata)
		// Symlinks store link targets and submodules store commits, not regular file bytes.
		if fields[0] != "100644" && fields[0] != "100755" {
			continue
		}
		for _, pattern := range protected {
			if !scopematch.MatchesAllowed(path, pattern) {
				continue
			}
			// ponytail: protected files requiring smudge or line-ending conversion fail replay; byte identity is required.
			hash, err := git(dir, "", "hash-object", "--no-filters", "--", path)
			if err != nil {
				return Worktree{}, errors.Join(err, worktree.Close())
			}
			if strings.TrimSpace(hash) != fields[2] {
				return Worktree{}, errors.Join(fmt.Errorf("replay %q: replayed bytes do not match the graded tree", path), worktree.Close())
			}
			break
		}
	}
	return worktree, nil
}

func (w Worktree) Close() error {
	_, err := git(w.root, "", "worktree", "remove", "--force", "--force", w.Dir)
	return errors.Join(err, os.RemoveAll(w.Dir))
}

func sweep(root string) {
	out, err := git(root, "", "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return
	}
	for _, entry := range strings.Split(out, "\x00\x00") {
		var path, reason string
		for _, field := range strings.Split(entry, "\x00") {
			if value, ok := strings.CutPrefix(field, "worktree "); ok {
				path = value
			}
			if value, ok := strings.CutPrefix(field, "locked "); ok {
				reason = value
			}
		}
		owner, ok := strings.CutPrefix(reason, "mint pid ")
		if !ok || owner == "" || strings.Trim(owner, "0123456789") != "" || path == "" {
			continue
		}
		pid, err := strconv.Atoi(owner)
		if err != nil || pid <= 0 || proc.Alive(pid) {
			continue
		}
		_ = (Worktree{Dir: path, root: root}).Close()
	}
	_, _ = git(root, "", "worktree", "prune")
}

func git(root, index string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	cmd.Env = snapshot.GitEnv()
	if index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
	}
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return "", err
	}
	return string(out), nil
}
