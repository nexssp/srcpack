package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nexssp/kernel/xtest/ktest"

	"github.com/nexssp/srcpack/bundles/operators"
)

func TestChangedUsesLegacyStateAndMigratesAfterNormalRun(t *testing.T) {
	unchangedContents := []byte("package main\nfunc Unchanged() {}\n")
	changedContents := []byte("package main\nfunc Changed() {}\n")
	root := materializeWorkspace(t, map[string]string{
		"unchanged.go": string(unchangedContents),
		"changed.go":   string(changedContents),
	})
	t.Chdir(root)

	unchangedInfo, err := os.Stat(filepath.Join(root, "unchanged.go"))
	ktest.RequireNoError(t, err)
	changedInfo, err := os.Stat(filepath.Join(root, "changed.go"))
	ktest.RequireNoError(t, err)
	unchanged := operators.ParsedFile{
		RelPath: "unchanged.go",
		ModTime: unchangedInfo.ModTime(),
		Size:    unchangedInfo.Size(),
		Hash:    contentHash(unchangedContents),
	}
	changed := operators.ParsedFile{
		RelPath: "changed.go",
		ModTime: time.Time{},
		Size:    changedInfo.Size(),
		Hash:    "old-content-hash",
	}

	legacyPath := filepath.Join(root, operators.StateFileName)
	ktest.RequireNoError(t, operators.SaveState(legacyPath, []operators.ParsedFile{unchanged, changed}))
	legacyBefore, err := os.ReadFile(legacyPath)
	ktest.RequireNoError(t, err)
	cachePath, err := operators.WorkspaceStatePath(root)
	ktest.RequireNoError(t, err)

	args := []string{"pack", "--target", ".", "--changed", "--output", "out.md", "--no-copy", "--quiet"}
	checkArgs := append(append([]string(nil), args...), "--check")
	handled, err := runEntrypoint(context.Background(), checkArgs)
	ktest.RequireNoError(t, err)
	ktest.RequireCondition(t, handled, "--changed --check must execute through the NFlow entrypoint")
	legacyAfterCheck, err := os.ReadFile(legacyPath)
	ktest.RequireNoError(t, err)
	ktest.RequireEqual(t, string(legacyAfterCheck), string(legacyBefore))
	_, err = os.Stat(cachePath)
	ktest.RequireCondition(t, os.IsNotExist(err), "check mode created the new state cache: %v", err)

	handled, err = runEntrypoint(context.Background(), args)
	ktest.RequireNoError(t, err)
	ktest.RequireCondition(t, handled, "--changed must execute through the NFlow entrypoint")
	output, err := os.ReadFile(filepath.Join(root, "out.md"))
	ktest.RequireNoError(t, err)
	ktest.RequireStringContains(t, string(output), "## changed.go")
	ktest.RequireStringNotContains(t, string(output), "## unchanged.go")
	_, err = os.Stat(legacyPath)
	ktest.RequireCondition(t, os.IsNotExist(err), "legacy state remains after successful cache migration: %v", err)
	_, err = os.Stat(cachePath)
	ktest.RequireNoError(t, err)
}

func contentHash(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func TestMain(m *testing.M) {
	cacheRoot, err := os.MkdirTemp("", "srcpack-cli-test-cache-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create srcpack test cache: %v\n", err)
		os.Exit(1)
	}
	var cacheEnv string
	switch runtime.GOOS {
	case "windows":
		cacheEnv = "LOCALAPPDATA"
	case "darwin":
		cacheEnv = "HOME"
	default:
		cacheEnv = "XDG_CACHE_HOME"
	}
	if err := os.Setenv(cacheEnv, cacheRoot); err != nil {
		fmt.Fprintf(os.Stderr, "set %s for srcpack tests: %v\n", cacheEnv, err)
		_ = os.RemoveAll(cacheRoot)
		os.Exit(1)
	}
	code := m.Run()
	if err := os.RemoveAll(cacheRoot); err != nil {
		fmt.Fprintf(os.Stderr, "remove srcpack test cache: %v\n", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}
