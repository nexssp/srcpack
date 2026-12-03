package operators

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestWorkspaceStatePathIsolatedPerWorktree(t *testing.T) {
	setUserCacheDirForTest(t)
	parent := t.TempDir()
	worktreeA := filepath.Join(parent, "worktree-a")
	worktreeB := filepath.Join(parent, "worktree-b")
	for _, root := range []string{worktreeA, worktreeB} {
		if err := os.MkdirAll(filepath.Join(root, ".git"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	nested := filepath.Join(worktreeA, "nested")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}

	pathA, err := WorkspaceStatePath(worktreeA)
	if err != nil {
		t.Fatal(err)
	}
	pathNested, err := WorkspaceStatePath(nested)
	if err != nil {
		t.Fatal(err)
	}
	pathB, err := WorkspaceStatePath(worktreeB)
	if err != nil {
		t.Fatal(err)
	}
	if pathA != pathNested {
		t.Fatalf("nested directory path = %q, want worktree path %q", pathNested, pathA)
	}
	if pathA == pathB {
		t.Fatalf("distinct worktrees share state path %q", pathA)
	}

	fileA := stateTestFile("main.go", "hash-a")
	fileB := stateTestFile("main.go", "hash-b")
	if err := saveWorkspaceState(worktreeA, []ParsedFile{fileA}); err != nil {
		t.Fatal(err)
	}
	if err := saveWorkspaceState(worktreeB, []ParsedFile{fileB}); err != nil {
		t.Fatal(err)
	}
	cacheA := loadWorkspaceState(worktreeA)
	cacheB := loadWorkspaceState(worktreeB)
	if cacheA == nil || cacheA.Files["main.go"].Hash != "hash-a" {
		t.Fatalf("worktree A cache = %#v, want hash-a", cacheA)
	}
	if cacheB == nil || cacheB.Files["main.go"].Hash != "hash-b" {
		t.Fatalf("worktree B cache = %#v, want hash-b", cacheB)
	}
}

func TestWorkspaceStateLoadsLegacyReadOnlyThenMigratesAfterSave(t *testing.T) {
	setUserCacheDirForTest(t)
	worktree := t.TempDir()
	if err := os.Mkdir(filepath.Join(worktree, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(worktree, "nested")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}

	file := stateTestFile("nested/main.go", "legacy-hash")
	legacyPath := filepath.Join(worktree, StateFileName)
	if err := SaveState(legacyPath, []ParsedFile{file}); err != nil {
		t.Fatal(err)
	}
	cachePath, err := WorkspaceStatePath(nested)
	if err != nil {
		t.Fatal(err)
	}

	legacy := loadWorkspaceState(nested)
	if legacy == nil || legacy.Files[file.RelPath].Hash != "legacy-hash" {
		t.Fatalf("legacy cache = %#v, want legacy-hash", legacy)
	}
	if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
		t.Fatalf("read-only legacy load created cache %q: %v", cachePath, err)
	}
	if err := saveWorkspaceState(nested, []ParsedFile{file}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy state remains after successful migration: %v", err)
	}
	migrated := loadWorkspaceState(nested)
	if migrated == nil || migrated.Files[file.RelPath].Hash != "legacy-hash" {
		t.Fatalf("migrated cache = %#v, want legacy-hash", migrated)
	}
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("new cache not created at %q: %v", cachePath, err)
	}
}

func stateTestFile(relPath, hash string) ParsedFile {
	return ParsedFile{
		RelPath: relPath,
		Size:    int64(len(hash)),
		ModTime: time.Now().UTC(),
		Hash:    hash,
	}
}

func setUserCacheDirForTest(t *testing.T) string {
	t.Helper()
	cacheRoot := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("LOCALAPPDATA", cacheRoot)
	case "darwin":
		t.Setenv("HOME", cacheRoot)
	default:
		t.Setenv("XDG_CACHE_HOME", cacheRoot)
	}
	return cacheRoot
}
