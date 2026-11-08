package snapshot

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// BaselineRefPrefix restricts baseline pins and fetches to mint-owned refs.
const BaselineRefPrefix = "refs/mint/baselines/"

// CaptureTree records tracked and non-ignored untracked files without changing
// the worktree or its index.
func CaptureTree(root string) (string, error) {
	worktreeRoot, err := git(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("Resolve worktree root: %w", err)
	}
	indexDir, err := os.MkdirTemp("", "mint-index-*")
	if err != nil {
		return "", fmt.Errorf("Create temporary Git index: %w", err)
	}
	defer os.RemoveAll(indexDir)
	run := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = strings.TrimSpace(worktreeRoot)
		cmd.Env = append(GitEnv(), "GIT_INDEX_FILE="+filepath.Join(indexDir, "index"))
		out, err := cmd.Output()
		return string(out), err
	}
	readTree := "HEAD"
	if _, err := run("rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
			return "", fmt.Errorf("Resolve HEAD: %w", err)
		}
		readTree = "--empty"
	}
	if _, err := run("read-tree", readTree); err != nil {
		return "", fmt.Errorf("Read Git tree: %w", err)
	}
	if _, err := run("add", "-A"); err != nil {
		return "", fmt.Errorf("Add worktree files: %w", err)
	}
	tree, err := run("write-tree")
	if err != nil {
		return "", fmt.Errorf("Write Git tree: %w", err)
	}
	return strings.TrimSpace(tree), nil
}

// DefaultTarget records the branch with the closest shared fork point.
func DefaultTarget(root string) string {
	branches := []string{"main", "master"}
	if ref, err := git(root, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
		ref = strings.TrimPrefix(strings.TrimSpace(ref), "refs/remotes/")
		branches = append([]string{ref}, branches...)
	}
	type candidate struct{ branch, base string }
	var candidates []candidate
	head, headErr := git(root, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	for _, branch := range branches {
		tip, err := resolveTarget(root, branch)
		if err != nil {
			continue
		}
		if headErr != nil {
			return branch
		}
		base, _ := git(root, "merge-base", strings.TrimSpace(head), strings.TrimSpace(tip))
		candidates = append(candidates, candidate{branch, strings.TrimSpace(base)})
	}
	// Ancestry, not commit dates, determines whether one fork point contains all others.
	for _, choice := range candidates {
		dominates := true
		for _, other := range candidates {
			if _, err := git(root, "merge-base", "--is-ancestor", other.base, choice.base); err != nil {
				dominates = false
				break
			}
		}
		if dominates {
			return choice.branch
		}
	}
	if len(candidates) > 0 {
		return candidates[0].branch
	}
	return ""
}

// resolveTarget avoids Git's tag-first short-name resolution.
func resolveTarget(root, target string) (string, error) {
	refs := []string{target}
	if !strings.HasPrefix(target, "refs/") {
		refs = []string{"refs/heads/" + target, "refs/remotes/" + target}
	}
	var commit string
	var err error
	for _, ref := range refs {
		commit, err = git(root, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
		if err == nil {
			break
		}
	}
	return commit, err
}

// ResolveBaseline uses Git's root-commit convention when HEAD is unborn.
func ResolveBaseline(root, target string) (tree, baseCommit, resolvedTarget string, err error) {
	head, err := git(root, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
			return "", "", "", fmt.Errorf("Resolve HEAD: %w", err)
		}
		// mktree uses the repository's object format rather than a hardcoded hash.
		tree, err = git(root, "mktree")
		return strings.TrimSpace(tree), "", target, err
	}
	if target == "" {
		target = DefaultTarget(root)
	}
	if target == "" {
		return "", "", "", fmt.Errorf("no default target branch; add <target>branch</target> to the spec")
	}
	tip, err := resolveTarget(root, target)
	if err != nil {
		return "", "", "", fmt.Errorf("Resolve target %q: %w", target, err)
	}
	baseCommit, err = git(root, "merge-base", strings.TrimSpace(head), strings.TrimSpace(tip))
	if err != nil {
		return "", "", "", fmt.Errorf("No merge-base between HEAD and target %q: %w", target, err)
	}
	baseCommit = strings.TrimSpace(baseCommit)
	tree, err = git(root, "rev-parse", "--verify", baseCommit+"^{tree}")
	return strings.TrimSpace(tree), baseCommit, target, err
}

// PinBaseline makes a tree reachable through a deterministic commit and a new ref.
func PinBaseline(root, ref, tree string) (string, error) {
	if !strings.HasPrefix(ref, BaselineRefPrefix) {
		return "", fmt.Errorf("Invalid baseline ref %q: must start with %q", ref, BaselineRefPrefix)
	}
	if _, err := git(root, "check-ref-format", ref); err != nil {
		return "", fmt.Errorf("Invalid baseline ref %q: %w", ref, err)
	}
	cmd := exec.Command("git", "-c", "commit.gpgSign=false", "-c", "i18n.commitEncoding=UTF-8", "commit-tree", tree, "-m", "mint baseline")
	cmd.Dir = root
	cmd.Env = append(GitEnv(),
		"GIT_AUTHOR_NAME=mint", "GIT_AUTHOR_EMAIL=mint@invalid",
		"GIT_COMMITTER_NAME=mint", "GIT_COMMITTER_EMAIL=mint@invalid",
		"GIT_AUTHOR_DATE=1970-01-01T00:00:00Z", "GIT_COMMITTER_DATE=1970-01-01T00:00:00Z")
	out, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("Create baseline commit: %w: %s", err, exitErr.Stderr)
		}
		return "", fmt.Errorf("Create baseline commit: %w", err)
	}
	commit := strings.TrimSpace(string(out))
	// The commit's object ID supplies the hash width for SHA-1 and SHA-256 repos.
	if _, err := git(root, "update-ref", ref, commit, strings.Repeat("0", len(commit))); err != nil {
		return "", fmt.Errorf("Create baseline ref %q (must not already exist): %w", ref, err)
	}
	return commit, nil
}

// DeleteBaselineRef deletes only a local mint baseline with the expected value.
func DeleteBaselineRef(root, ref, commit string) error {
	if !strings.HasPrefix(ref, BaselineRefPrefix) {
		return fmt.Errorf("Invalid baseline ref %q: must start with %q", ref, BaselineRefPrefix)
	}
	if commit == "" {
		return fmt.Errorf("Baseline commit is required for guarded deletion")
	}
	// Never follow a symbolic baseline ref outside the mint namespace.
	if _, err := git(root, "update-ref", "--no-deref", "-d", "--", ref, commit); err != nil {
		return fmt.Errorf("Delete baseline ref %q: %w", ref, err)
	}
	return nil
}

// EnsureBaseline fetches a missing baseline from origin when its ref is known.
func EnsureBaseline(root, tree, ref string) error {
	// Empty refs support legacy attempts whose tree is already local.
	if ref != "" && !strings.HasPrefix(ref, BaselineRefPrefix) {
		return fmt.Errorf("Invalid baseline ref %q: must start with %q", ref, BaselineRefPrefix)
	}
	_, err := git(root, "cat-file", "-e", tree+"^{tree}")
	if err == nil {
		return nil
	}
	if ref != "" {
		if _, checkErr := git(root, "check-ref-format", ref); checkErr != nil {
			err = fmt.Errorf("Invalid baseline ref: %w", checkErr)
		} else if _, fetchErr := git(root, "fetch", "--no-tags", "origin", "+"+ref+":"+ref); fetchErr != nil {
			err = fmt.Errorf("Fetch baseline: %w", fetchErr)
		} else {
			_, err = git(root, "cat-file", "-e", tree+"^{tree}")
			if err == nil {
				return nil
			}
		}
	}
	return fmt.Errorf("Baseline tree %s unavailable (ref %q): %w; publish it with git push origin 'refs/mint/baselines/*:refs/mint/baselines/*'", tree, ref, err)
}

// ChangedSince compares the current worktree contents with a captured baseline.
func ChangedSince(root, baseline string) (files []string, patch string, current string, err error) {
	current, err = CaptureTree(root)
	if err != nil {
		return nil, "", "", fmt.Errorf("Capture current tree: %w", err)
	}
	paths, err := git(root, "diff-tree", "-r", "--name-only", "-z", baseline, current)
	if err != nil {
		return nil, "", current, fmt.Errorf("Baseline tree diff failed: %w", err)
	}
	for _, path := range strings.Split(paths, "\x00") {
		if path != "" {
			files = append(files, path)
		}
	}
	patch, err = git(root, "diff", baseline, current)
	if err != nil {
		return nil, "", current, fmt.Errorf("Baseline tree patch failed: %w", err)
	}
	return files, patch, current, nil
}

// PatchFor is the baseline-to-current patch of exactly files. It builds a tree that is the
// baseline with only those paths taken from current, then diffs the two with no pathspec.
// Both shortcuts leaked: cutting the full patch apart misreads a header once a path holds
// " b/", and a pathspec, even :(literal), also selects everything below a directory of the
// same name, so a kept deleted file foo.go dragged in a set-aside foo.go/child.txt (mint
// sibling-lanes checker, 2026-11-01). files must hold both sides of any file/directory swap
// (floor.SplitSiblingFiles keeps them together): staging a file over a baseline directory
// drops that directory's entries, which then show in the patch as deletions.
func PatchFor(root, baseline, current string, files []string) (string, error) {
	if len(files) == 0 {
		return "", nil
	}
	indexDir, err := os.MkdirTemp("", "mint-index-*")
	if err != nil {
		return "", fmt.Errorf("Create temporary Git index: %w", err)
	}
	defer os.RemoveAll(indexDir)
	run := func(stdin string, args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(GitEnv(), "GIT_INDEX_FILE="+filepath.Join(indexDir, "index"))
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.Output()
		return string(out), err
	}
	if _, err := run("", "read-tree", baseline); err != nil {
		return "", fmt.Errorf("Read baseline tree: %w", err)
	}
	// One --index-info line per path: its exact entry in current, or mode 0 to drop it when
	// current holds no file there (deleted, or a directory now).
	var info strings.Builder
	for _, file := range files {
		entry, err := run("", "ls-tree", "-z", "--full-tree", current, "--", ":(literal)"+file)
		if err != nil {
			return "", fmt.Errorf("Read current entry for %s: %w", file, err)
		}
		meta, name, _ := strings.Cut(strings.TrimSuffix(entry, "\x00"), "\t")
		fields := strings.Fields(meta)
		if name == file && len(fields) == 3 && fields[1] != "tree" {
			fmt.Fprintf(&info, "%s %s\t%s\x00", fields[0], fields[2], file)
		} else {
			fmt.Fprintf(&info, "0 %s\t%s\x00", strings.Repeat("0", len(baseline)), file)
		}
	}
	if _, err := run(info.String(), "update-index", "-z", "--replace", "--index-info"); err != nil {
		return "", fmt.Errorf("Stage kept files: %w", err)
	}
	kept, err := run("", "write-tree")
	if err != nil {
		return "", fmt.Errorf("Write kept tree: %w", err)
	}
	patch, err := git(root, "diff", baseline, strings.TrimSpace(kept))
	if err != nil {
		return "", fmt.Errorf("Baseline tree patch failed: %w", err)
	}
	return patch, nil
}
