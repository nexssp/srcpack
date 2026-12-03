package packcmd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	remote "github.com/nexssp/srcpack/bundles/github_source"
)

func TestRemoteSessionAutoPrefersMatchingLocalCheckout(t *testing.T) {
	projectDir, checkout := sourceModeFixture(t, "git@github.com:nexssp/flow.git")
	ctx, cleanup := WithRemoteSession(t.Context())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	session.moduleLister = func(context.Context, string) ([]goModule, error) {
		t.Fatal("auto local resolution should not inspect project version metadata")
		return nil, nil
	}
	session.materialize = func(context.Context, string) (remote.Result, error) {
		t.Fatal("auto local resolution should not fetch GitHub")
		return remote.Result{}, nil
	}

	result, resolution, err := session.get(ctx, "github:nexssp/flow//pkg", projectDir, remote.SourceModeAuto)
	if err != nil {
		t.Fatal(err)
	}
	if result.Path != filepath.Join(checkout, "pkg") || resolution.SourceMode != remote.SourceModeLocal || resolution.Strategy != "local-worktree" {
		t.Fatalf("auto local resolution: result=%#v resolution=%#v", result, resolution)
	}
	if result.SourceMode != remote.SourceModeLocal || result.LocalPath != checkout {
		t.Fatalf("local result provenance: %#v", result)
	}
	if _, _, err := session.get(ctx, "github:nexssp/flow//pkg", projectDir, "invalid"); err == nil || !strings.Contains(err.Error(), "source_mode") {
		t.Fatalf("invalid mode returned cached data instead of an error: %v", err)
	}
}

func TestRemoteSessionCacheSeparatesSourceModes(t *testing.T) {
	projectDir, checkout := sourceModeFixture(t, "https://github.com/nexssp/flow.git")
	ctx, cleanup := WithRemoteSession(t.Context())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	session.moduleLister = func(context.Context, string) ([]goModule, error) {
		return nil, os.ErrNotExist
	}
	remoteCalls := 0
	session.materialize = func(_ context.Context, selector string) (remote.Result, error) {
		remoteCalls++
		if selector != "github:nexssp/flow//pkg" {
			t.Fatalf("remote selector = %q", selector)
		}
		return remote.Result{Path: filepath.Join(projectDir, "remote"), Root: filepath.Join(projectDir, "remote"), Commit: strings.Repeat("c", 40), SourceMode: remote.SourceModeRemote}, nil
	}

	local, _, err := session.get(ctx, "github:nexssp/flow//pkg", projectDir, remote.SourceModeAuto)
	if err != nil {
		t.Fatal(err)
	}
	if local.Path != filepath.Join(checkout, "pkg") {
		t.Fatalf("auto result path = %q, want local checkout %q", local.Path, filepath.Join(checkout, "pkg"))
	}
	remoteResult, resolution, err := session.get(ctx, "github:nexssp/flow//pkg", projectDir, remote.SourceModeRemote)
	if err != nil {
		t.Fatal(err)
	}
	if remoteCalls != 1 || remoteResult.SourceMode != remote.SourceModeRemote || resolution.SourceMode != remote.SourceModeRemote {
		t.Fatalf("remote mode reused a local cache entry: calls=%d result=%#v resolution=%#v", remoteCalls, remoteResult, resolution)
	}
}

func TestRemoteSessionAutoFallsBackWhenLocalMatchesAreAmbiguous(t *testing.T) {
	projectDir, checkout := sourceModeFixture(t, "https://github.com/nexssp/flow.git")
	second := filepath.Join(filepath.Dir(checkout), "flow-checkout-copy")
	if err := os.Mkdir(second, 0o755); err != nil {
		t.Fatal(err)
	}
	sourceModeGit(t, second, "init", "--quiet", "-b", "main")
	sourceModeGit(t, second, "config", "user.name", "Test")
	sourceModeGit(t, second, "config", "user.email", "test@example.invalid")
	if err := os.WriteFile(filepath.Join(second, "source.go"), []byte("package source\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sourceModeGit(t, second, "add", ".")
	sourceModeGit(t, second, "commit", "--quiet", "-m", "fixture")
	sourceModeGit(t, second, "remote", "add", "origin", "https://github.com/nexssp/flow.git")

	ctx, cleanup := WithRemoteSession(t.Context())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	session.moduleLister = func(context.Context, string) ([]goModule, error) {
		return nil, os.ErrNotExist
	}
	fetches := 0
	session.materialize = func(_ context.Context, selector string) (remote.Result, error) {
		fetches++
		return remote.Result{Path: filepath.Join(projectDir, "remote"), Root: filepath.Join(projectDir, "remote"), Commit: strings.Repeat("e", 40), SourceMode: remote.SourceModeRemote}, nil
	}
	result, resolution, err := session.get(ctx, "github:nexssp/flow//pkg", projectDir, remote.SourceModeAuto)
	if err != nil {
		t.Fatal(err)
	}
	if fetches != 1 || result.SourceMode != remote.SourceModeRemote || resolution.SourceMode != remote.SourceModeRemote {
		t.Fatalf("auto did not fall back for ambiguous local checkouts: fetches=%d result=%#v resolution=%#v", fetches, result, resolution)
	}
	if _, _, err := session.get(ctx, "github:nexssp/flow//pkg", projectDir, remote.SourceModeLocal); err == nil || !strings.Contains(err.Error(), "multiple local checkouts match") {
		t.Fatalf("local mode did not report the ambiguity: %v", err)
	}
	if fetches != 1 {
		t.Fatalf("local mode fetched after reporting ambiguity: fetches=%d", fetches)
	}
}

func TestRemoteSessionAutoFallsBackAndRemoteOverridesLocal(t *testing.T) {
	projectDir, _ := sourceModeFixture(t, "https://github.com/someone/else.git")
	for _, mode := range []string{remote.SourceModeAuto, remote.SourceModeRemote} {
		t.Run(mode, func(t *testing.T) {
			ctx, cleanup := WithRemoteSession(t.Context())
			defer cleanup()
			session := remoteSessionForTest(t, ctx)
			session.moduleLister = func(context.Context, string) ([]goModule, error) {
				return nil, os.ErrNotExist
			}
			var selected string
			session.materialize = func(_ context.Context, selector string) (remote.Result, error) {
				selected = selector
				return remote.Result{Path: filepath.Join(projectDir, "remote"), Root: filepath.Join(projectDir, "remote"), Repository: "https://github.com/nexssp/flow.git", Commit: strings.Repeat("a", 40), SourceMode: remote.SourceModeRemote}, nil
			}
			result, resolution, err := session.get(ctx, "github:nexssp/flow//pkg", projectDir, mode)
			if err != nil {
				t.Fatal(err)
			}
			if selected != "github:nexssp/flow//pkg" || result.SourceMode != remote.SourceModeRemote || resolution.SourceMode != remote.SourceModeRemote {
				t.Fatalf("mode %s did not fetch remote source: selector=%q result=%#v resolution=%#v", mode, selected, result, resolution)
			}
		})
	}
}

func TestRemoteSessionAutoKeepsExplicitRefRemoteAndLocalRejectsIt(t *testing.T) {
	projectDir, _ := sourceModeFixture(t, "https://github.com/nexssp/flow.git")
	ctx, cleanup := WithRemoteSession(t.Context())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	session.moduleLister = func(context.Context, string) ([]goModule, error) {
		t.Fatal("explicit ref must skip version inference")
		return nil, nil
	}
	var selected string
	session.materialize = func(_ context.Context, selector string) (remote.Result, error) {
		selected = selector
		return remote.Result{Commit: strings.Repeat("b", 40), SourceMode: remote.SourceModeRemote}, nil
	}
	raw := "github:nexssp/flow?ref=refs%2Fheads%2Fstable"
	_, resolution, err := session.get(ctx, raw, projectDir, remote.SourceModeAuto)
	if err != nil {
		t.Fatal(err)
	}
	if selected != raw || resolution.SourceMode != remote.SourceModeRemote || resolution.Strategy != "explicit-ref" || resolution.Ref != "refs/heads/stable" {
		t.Fatalf("explicit ref was not preserved as remote: selector=%q resolution=%#v", selected, resolution)
	}
	if _, _, err := session.get(ctx, "github:nexssp/flow?ref=v1.2.3", projectDir, remote.SourceModeLocal); err == nil || !strings.Contains(err.Error(), "explicit ?ref") {
		t.Fatalf("local mode accepted explicit ref: %v", err)
	}
}

func TestRemoteSessionLocalRequiresMatchingCheckout(t *testing.T) {
	projectDir, _ := sourceModeFixture(t, "https://github.com/someone/else.git")
	ctx, cleanup := WithRemoteSession(t.Context())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	session.materialize = func(context.Context, string) (remote.Result, error) {
		t.Fatal("local mode must not fall back to GitHub")
		return remote.Result{}, nil
	}
	if _, _, err := session.get(ctx, "github:nexssp/flow", projectDir, remote.SourceModeLocal); err == nil || !strings.Contains(err.Error(), "requires a nearby checkout") {
		t.Fatalf("local mode without matching checkout: %v", err)
	}
}

func sourceModeFixture(t *testing.T, origin string) (projectDir, checkout string) {
	t.Helper()
	workspace := t.TempDir()
	projectDir = filepath.Join(workspace, "project")
	checkout = filepath.Join(workspace, "flow-checkout")
	if err := os.Mkdir(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "nexss.srcpack.yml"), []byte("source_mode: auto\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(checkout, 0o755); err != nil {
		t.Fatal(err)
	}
	sourceModeGit(t, checkout, "init", "--quiet", "-b", "main")
	sourceModeGit(t, checkout, "config", "user.name", "Test")
	sourceModeGit(t, checkout, "config", "user.email", "test@example.invalid")
	if err := os.Mkdir(filepath.Join(checkout, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, "pkg", "source.go"), []byte("package source\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sourceModeGit(t, checkout, "add", ".")
	sourceModeGit(t, checkout, "commit", "--quiet", "-m", "fixture")
	sourceModeGit(t, checkout, "remote", "add", "origin", origin)
	return projectDir, checkout
}

func sourceModeGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	//nolint:gosec // Git arguments are static fixture setup values in these tests.
	command := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	command.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
	return string(output)
}
