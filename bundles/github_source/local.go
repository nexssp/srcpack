package remote

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	SourceModeAuto   = "auto"
	SourceModeLocal  = "local"
	SourceModeRemote = "remote"
)

var localSymlinkSkipDirs = []string{
	".git", "node_modules", ".pnpm", "vendor", ".venv", "venv", "dist", "build", "target",
}

// ErrAmbiguousLocalCheckouts indicates that multiple nearby checkouts have a matching GitHub origin.
var ErrAmbiguousLocalCheckouts = errors.New("multiple local checkouts match")

// ValidateSourceMode reports whether mode is one of srcpack's source modes.
func ValidateSourceMode(mode string) error {
	switch mode {
	case SourceModeAuto, SourceModeLocal, SourceModeRemote:
		return nil
	default:
		return fmt.Errorf("source_mode must be auto, local, or remote (got %q)", mode)
	}
}

// FindLocal resolves a GitHub selector to a nearby checkout whose origin points
// to the same GitHub repository. It reads the checkout's current worktree,
// including dirty changes, and never changes or cleans it.
func FindLocal(ctx context.Context, raw, searchRoot string) (Result, bool, error) {
	spec, err := Parse(raw)
	if err != nil {
		return Result{}, false, err
	}
	if spec.Ref != "" {
		return Result{}, false, errors.New("local source mode cannot use an explicit ?ref; choose auto or remote")
	}
	if ctx == nil {
		return Result{}, false, errors.New("find local GitHub checkout: context is nil")
	}
	if _, lookupErr := exec.LookPath("git"); lookupErr != nil {
		return Result{}, false, fmt.Errorf("find local GitHub checkout: git is not installed: %w", lookupErr)
	}

	candidates, err := localCandidates(searchRoot)
	if err != nil {
		return Result{}, false, err
	}
	root, err := findMatchingLocalRoot(ctx, candidates, spec.Repo)
	if err != nil {
		return Result{}, false, err
	}
	if root == "" {
		return Result{}, false, nil
	}
	result, err := localResult(ctx, root, spec)
	if err != nil {
		return Result{}, false, err
	}
	return result, true, nil
}

func findMatchingLocalRoot(ctx context.Context, candidates []string, repository string) (string, error) {
	matches := make(map[string]struct{})
	for _, candidate := range candidates {
		root, err := localGit(ctx, candidate, "rev-parse", "--show-toplevel")
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			continue
		}
		root = strings.TrimSpace(root)
		root, err = filepath.Abs(root)
		if err != nil {
			continue
		}
		if resolved, resolveErr := filepath.EvalSymlinks(root); resolveErr == nil {
			root = resolved
		}
		origins, err := localGit(ctx, root, "config", "--local", "--get-all", "remote.origin.url")
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			continue
		}
		for origin := range strings.SplitSeq(origins, "\n") {
			if repo, ok := githubRepository(origin); ok && strings.EqualFold(repo, repository) {
				matches[root] = struct{}{}
				break
			}
		}
	}

	if len(matches) == 0 {
		return "", nil
	}
	if len(matches) > 1 {
		paths := make([]string, 0, len(matches))
		for path := range matches {
			paths = append(paths, path)
		}
		slices.Sort(paths)
		return "", fmt.Errorf("%w github:%s origin: %s", ErrAmbiguousLocalCheckouts, repository, strings.Join(paths, ", "))
	}
	for path := range matches {
		return path, nil
	}
	return "", nil
}

func localResult(ctx context.Context, root string, spec Spec) (Result, error) {
	target := root
	if spec.Path != "" {
		target = filepath.Join(root, filepath.FromSlash(spec.Path))
	}
	if err := checkSymlinks(root, target, localSymlinkSkipDirs...); err != nil {
		return Result{}, fmt.Errorf("local source github:%s: %w", spec.Repo, err)
	}
	if _, err := os.Lstat(target); err != nil {
		return Result{}, fmt.Errorf("local source path %q is unavailable: %w", spec.Path, err)
	}

	commit, err := localGit(ctx, root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Result{}, fmt.Errorf("resolve local checkout commit: %w", err)
	}
	branch, err := localGit(ctx, root, "branch", "--show-current")
	if err != nil {
		return Result{}, fmt.Errorf("resolve local checkout branch: %w", err)
	}
	statusArgs := []string{"status", "--porcelain=v1", "--untracked-files=all", "--ignore-submodules=all"}
	if spec.Path != "" {
		statusArgs = append(statusArgs, "--", filepath.FromSlash(spec.Path))
	}
	status, err := localGit(ctx, root, statusArgs...)
	if err != nil {
		return Result{}, fmt.Errorf("inspect local checkout changes: %w", err)
	}
	dirtyPaths := 0
	for line := range strings.SplitSeq(status, "\n") {
		if line != "" {
			dirtyPaths++
		}
	}

	absoluteTarget, err := filepath.Abs(target)
	if err != nil {
		return Result{}, fmt.Errorf("resolve local source path: %w", err)
	}
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return Result{}, fmt.Errorf("resolve local checkout root: %w", err)
	}
	return Result{
		Path: absoluteTarget, Root: absoluteRoot, Commit: strings.TrimSpace(commit),
		Repository: "https://github.com/" + spec.Repo + ".git", SourceMode: SourceModeLocal,
		LocalPath: absoluteRoot, Branch: strings.TrimSpace(branch), Dirty: dirtyPaths > 0, DirtyPaths: dirtyPaths,
	}, nil
}

func localCandidates(start string) ([]string, error) {
	if start == "" {
		var err error
		start, err = os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("find local GitHub checkout: get working directory: %w", err)
		}
	}
	boundary, err := filepath.Abs(start)
	if err != nil {
		return nil, fmt.Errorf("find local GitHub checkout: resolve search root: %w", err)
	}
	if info, statErr := os.Stat(boundary); statErr == nil && !info.IsDir() {
		boundary = filepath.Dir(boundary)
	}
	for dir := boundary; ; dir = filepath.Dir(dir) {
		if hasProjectMarker(dir) {
			boundary = dir
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
	}

	candidates := []string{boundary}
	if hasConfigMarker(boundary) && !hasGitMarker(boundary) {
		var err error
		candidates, err = appendDirectoryCandidates(boundary, candidates)
		if err != nil {
			return nil, err
		}
	}
	parent := filepath.Dir(boundary)
	if parent == boundary || filepath.Dir(parent) == parent {
		return candidates, nil
	}
	return appendDirectoryCandidates(parent, candidates)
}

func appendDirectoryCandidates(parent string, candidates []string) ([]string, error) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil, fmt.Errorf("find local GitHub checkout: list workspace %q: %w", parent, err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			candidates = append(candidates, filepath.Join(parent, entry.Name()))
		}
	}
	return candidates, nil
}

func hasProjectMarker(dir string) bool {
	return hasGitMarker(dir) || hasConfigMarker(dir)
}

func hasGitMarker(dir string) bool {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		return true
	}
	return false
}

func hasConfigMarker(dir string) bool {
	for _, name := range []string{"nexss.srcpack.yml", "nexss.srcpack.yaml", "_nexss.yml", "_nexss.yaml"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

func githubRepository(raw string) (string, bool) {
	path, ok := githubOriginPath(strings.TrimSpace(raw))
	if !ok {
		return "", false
	}
	path = strings.Trim(path, "/")
	if strings.HasSuffix(strings.ToLower(path), ".git") {
		path = path[:len(path)-4]
	}
	parts := strings.Split(path, "/")
	if len(parts) != 2 || !validRepoPart(parts[0]) || !validRepoPart(parts[1]) || parts[0] == "." || parts[1] == "." || parts[0] == ".." || parts[1] == ".." {
		return "", false
	}
	return parts[0] + "/" + parts[1], true
}

func githubOriginPath(value string) (string, bool) {
	const scpPrefix = "git@github.com:"
	if strings.HasPrefix(strings.ToLower(value), scpPrefix) {
		return value[len(scpPrefix):], true
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.Opaque != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false
	}
	if !strings.EqualFold(parsed.Hostname(), "github.com") {
		return "", false
	}
	defaultPorts := map[string]string{"https": "443", "http": "80", "ssh": "22"}
	defaultPort, ok := defaultPorts[strings.ToLower(parsed.Scheme)]
	if !ok || (parsed.Port() != "" && parsed.Port() != defaultPort) {
		return "", false
	}
	return parsed.Path, true
}

func localGit(ctx context.Context, dir string, args ...string) (string, error) {
	commandCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	gitArgs := make([]string, 0, 6+len(args))
	gitArgs = append(gitArgs, "-c", "core.fsmonitor=false", "-c", "credential.helper=", "-C", dir)
	gitArgs = append(gitArgs, args...)
	cmd := exec.CommandContext(commandCtx, "git", gitArgs...)
	cmd.Env = localGitEnvironment()
	var stdout, stderr cappedBuffer
	stdout.max = 1 << 20
	stderr.max = 8 << 10
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(commandCtx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("git %s timed out", strings.Join(args, " "))
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		message := strings.TrimSpace(stderr.buf.String())
		if message == "" {
			message = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), message)
	}
	if stdout.truncated || stderr.truncated {
		return "", fmt.Errorf("git %s output exceeded the capture limit", strings.Join(args, " "))
	}
	return stdout.buf.String(), nil
}

func localGitEnvironment() []string {
	env := make([]string, 0, len(os.Environ())+6)
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		upper := strings.ToUpper(key)
		if strings.HasPrefix(upper, "GIT_") || strings.HasPrefix(upper, "SSH_") {
			continue
		}
		env = append(env, item)
	}
	return append(env,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_LFS_SKIP_SMUDGE=1",
	)
}
