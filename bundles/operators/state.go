package operators

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/nexssp/kernel/xerr"
	"github.com/nexssp/kernel/xfs"
)

// StateFileName is the legacy workspace-local name for the incremental cache.
// It is read as a fallback and removed after the cache is successfully saved
// under the user's OS cache directory.
const StateFileName = ".nexss.srcpack.state"

// WorkspaceStatePath returns srcpack's per-worktree state-cache path beneath
// the OS user-cache directory. Non-Git workspaces are keyed by their directory.
func WorkspaceStatePath(workspaceRoot string) (string, error) {
	root, err := canonicalWorktreeRoot(workspaceRoot)
	if err != nil {
		return "", err
	}
	cacheRoot, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("determine srcpack state cache directory: %w", err)
	}
	key := root
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(cacheRoot, "srcpack", "state", hex.EncodeToString(sum[:])+".json"), nil
}

// canonicalWorktreeRoot resolves the worktree root when workspaceRoot is in a
// Git worktree. Outside Git, the canonical workspace directory is the identity.
func canonicalWorktreeRoot(workspaceRoot string) (string, error) {
	root, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return "", fmt.Errorf("resolve srcpack workspace root: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	root = filepath.Clean(root)
	for dir := root; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			root = dir
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
	}
	if runtime.GOOS == "windows" {
		root = strings.ToLower(root)
	}
	return root, nil
}

// legacyStatePaths lists old state locations from the current directory up to
// the worktree root. Older releases wrote the file relative to the process cwd.
func legacyStatePaths(workspaceRoot string) []string {
	root, err := filepath.Abs(workspaceRoot)
	if err != nil {
		root = workspaceRoot
	}
	root = filepath.Clean(root)
	worktreeRoot := root
	for dir := root; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			worktreeRoot = dir
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
	}
	var paths []string
	for dir := root; ; dir = filepath.Dir(dir) {
		paths = append(paths, filepath.Join(dir, StateFileName))
		if dir == worktreeRoot {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
	}
	return paths
}

// loadWorkspaceState reads the new per-worktree cache first, then checks legacy
// workspace-local files without writing. Keeping reads side-effect free preserves
// check/preview behavior; the next successful normal save completes migration.
func loadWorkspaceState(workspaceRoot string) *StateCache {
	if path, err := WorkspaceStatePath(workspaceRoot); err == nil {
		if cache := LoadState(path); cache != nil {
			return cache
		}
	}
	for _, path := range legacyStatePaths(workspaceRoot) {
		if cache := LoadState(path); cache != nil {
			return cache
		}
	}
	return nil
}

// saveWorkspaceState writes the cache under the OS user-cache directory. Legacy
// files are removed only after the new cache has been written successfully.
func saveWorkspaceState(workspaceRoot string, files []ParsedFile) error {
	path, err := WorkspaceStatePath(workspaceRoot)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create srcpack state cache directory: %w", err)
	}
	if err := SaveState(path, files); err != nil {
		return err
	}
	for _, legacyPath := range legacyStatePaths(workspaceRoot) {
		if err := os.Remove(legacyPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove migrated srcpack state %q: %w", legacyPath, err)
		}
	}
	return nil
}

// FileState is one file's last-seen hash and metadata. Keyed by
// RelPath in StateCache so the cache is portable across machines.
type FileState struct {
	Hash    string    `json:"hash"`
	ModTime time.Time `json:"mod_time"`
	Size    int64     `json:"size"`
}

// StateCache is the on-disk form of the incremental cache.
type StateCache struct {
	LastRun time.Time            `json:"last_run"`
	Files   map[string]FileState `json:"files"`
}

// LoadState reads the cache from path. A missing or unreadable file
// returns (nil, nil) — the cache is best-effort, never authoritative.
// A corrupt file is also treated as absent.
func LoadState(path string) *StateCache {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var cache StateCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil
	}
	if cache.Files == nil {
		cache.Files = map[string]FileState{}
	}
	return &cache
}

// SaveState writes the current set of files as the new state cache.
// Omitted files are skipped; a nil cache target path is a no-op.
func SaveState(path string, files []ParsedFile) error {
	cache := StateCache{
		LastRun: time.Now().UTC(),
		Files:   make(map[string]FileState, len(files)),
	}
	for i := range files {
		file := &files[i]
		if file.Omitted {
			continue
		}
		cache.Files[file.RelPath] = FileState{
			Hash:    file.Hash,
			ModTime: file.ModTime,
			Size:    file.Size,
		}
	}
	data, err := json.MarshalIndent(&cache, "", "  ")
	if err != nil {
		return xerr.Internal("marshal state cache", err)
	}
	if err := xfs.WriteFileAtomic(path, data, 0o600); err != nil {
		return xerr.Internal("write state cache "+path, err)
	}
	return nil
}

// IsChanged reports whether relPath needs reprocessing. A file not
// present in the cache is always considered changed. An unchanged
// ModTime short-circuits the hash comparison.
func (s *StateCache) IsChanged(relPath, absPath string, modTime time.Time) (bool, error) {
	if s == nil {
		return true, nil
	}
	recorded, ok := s.Files[relPath]
	if !ok {
		return true, nil
	}
	if !modTime.IsZero() && !recorded.ModTime.IsZero() && modTime.Equal(recorded.ModTime) {
		return false, nil
	}
	hash, err := hashFile(absPath)
	if err != nil {
		return false, err
	}
	return hash != recorded.Hash, nil
}

func hashFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
