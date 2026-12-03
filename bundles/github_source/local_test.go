package remote

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindLocalUsesMatchingOriginAndReportsDirtyWorktree(t *testing.T) {
	workspace := t.TempDir()
	configRoot := filepath.Join(workspace, "ecosystem-config")
	must(t, os.Mkdir(configRoot, 0o755))
	must(t, os.WriteFile(filepath.Join(configRoot, "nexss.srcpack.yml"), []byte("source_mode: auto\n"), 0o600))

	repo := filepath.Join(workspace, "flow-checkout")
	must(t, os.Mkdir(repo, 0o755))
	git(t, repo, "init", "--quiet", "-b", "main")
	git(t, repo, "config", "user.name", "Test")
	git(t, repo, "config", "user.email", "test@example.invalid")
	selected := filepath.Join(repo, "pkg", "source.go")
	must(t, os.MkdirAll(filepath.Dir(selected), 0o755))
	must(t, os.WriteFile(selected, []byte("package source\n"), 0o600))
	git(t, repo, "add", ".")
	git(t, repo, "commit", "--quiet", "-m", "fixture")
	git(t, repo, "remote", "add", "origin", "git@github.com:nexssp/flow.git")
	commit := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))
	must(t, os.WriteFile(selected, []byte("package source\n// dirty\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(repo, "pkg", "new.go"), []byte("package source\n"), 0o600))

	result, found, err := FindLocal(t.Context(), "github:nexssp/flow//pkg", configRoot)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("matching local checkout was not found")
	}
	if result.SourceMode != SourceModeLocal || result.Commit != commit || result.Branch != "main" {
		t.Fatalf("local result provenance = %#v", result)
	}
	if result.LocalPath != repo || result.Root != repo || result.Path != filepath.Join(repo, "pkg") {
		t.Fatalf("local result paths = %#v", result)
	}
	if result.Repository != "https://github.com/nexssp/flow.git" {
		t.Fatalf("canonical repository = %q", result.Repository)
	}
	if !result.Dirty || result.DirtyPaths != 2 {
		t.Fatalf("dirty state = %t with %d paths, want true with 2", result.Dirty, result.DirtyPaths)
	}
	data, err := os.ReadFile(filepath.Join(result.Path, "source.go"))
	if err != nil || !strings.Contains(string(data), "// dirty") {
		t.Fatalf("local worktree content = %q, error = %v", data, err)
	}
	if err := result.Close(); err != nil {
		t.Fatalf("closing local result changed or failed: %v", err)
	}
}

func TestFindLocalDiscoversCheckoutFromIndividualRepoRoot(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "flow-checkout")
	createLocalTestCheckout(t, repo)

	result, found, err := FindLocal(t.Context(), "github:nexssp/flow//pkg", repo)
	if err != nil {
		t.Fatal(err)
	}
	if !found || result.Root != repo || result.Path != filepath.Join(repo, "pkg") {
		t.Fatalf("discovery from repo root: found=%t result=%#v", found, result)
	}
}

func TestFindLocalDiscoversChildCheckoutFromEcosystemRoot(t *testing.T) {
	workspace := t.TempDir()
	must(t, os.WriteFile(filepath.Join(workspace, "nexss.srcpack.yml"), []byte("source_mode: auto\n"), 0o600))
	repo := filepath.Join(workspace, "flow-checkout")
	createLocalTestCheckout(t, repo)

	result, found, err := FindLocal(t.Context(), "github:nexssp/flow//pkg", workspace)
	if err != nil {
		t.Fatal(err)
	}
	if !found || result.Root != repo || result.Path != filepath.Join(repo, "pkg") {
		t.Fatalf("discovery from ecosystem root: found=%t result=%#v", found, result)
	}
}

func TestFindLocalRequiresExactGitHubOriginAndHandlesRefs(t *testing.T) {
	workspace := t.TempDir()
	configRoot := filepath.Join(workspace, "context")
	must(t, os.Mkdir(configRoot, 0o755))
	must(t, os.WriteFile(filepath.Join(configRoot, "nexss.srcpack.yml"), nil, 0o600))
	repo := filepath.Join(workspace, "other")
	must(t, os.Mkdir(repo, 0o755))
	git(t, repo, "init", "--quiet")
	git(t, repo, "config", "user.name", "Test")
	git(t, repo, "config", "user.email", "test@example.invalid")
	must(t, os.WriteFile(filepath.Join(repo, "file.txt"), []byte("ok\n"), 0o600))
	git(t, repo, "add", ".")
	git(t, repo, "commit", "--quiet", "-m", "fixture")
	git(t, repo, "remote", "add", "origin", "https://github.com/acme/other.git")

	if _, found, err := FindLocal(t.Context(), "github:nexssp/flow", configRoot); err != nil || found {
		t.Fatalf("mismatched origin result: found=%t, error=%v", found, err)
	}
	if _, found, err := FindLocal(t.Context(), "github:nexssp/flow?ref=v1.2.3", configRoot); err == nil || found || !strings.Contains(err.Error(), "explicit ?ref") {
		t.Fatalf("explicit ref result: found=%t, error=%v", found, err)
	}
}

func TestFindLocalRejectsAmbiguousCheckouts(t *testing.T) {
	workspace := t.TempDir()
	configRoot := filepath.Join(workspace, "context")
	must(t, os.Mkdir(configRoot, 0o755))
	must(t, os.WriteFile(filepath.Join(configRoot, "nexss.srcpack.yml"), nil, 0o600))
	for _, name := range []string{"one", "two"} {
		repo := filepath.Join(workspace, name)
		must(t, os.Mkdir(repo, 0o755))
		git(t, repo, "init", "--quiet")
		git(t, repo, "config", "user.name", "Test")
		git(t, repo, "config", "user.email", "test@example.invalid")
		must(t, os.WriteFile(filepath.Join(repo, "file.txt"), []byte(name), 0o600))
		git(t, repo, "add", ".")
		git(t, repo, "commit", "--quiet", "-m", "fixture")
		git(t, repo, "remote", "add", "origin", "https://github.com/nexssp/flow.git")
	}

	_, found, err := FindLocal(t.Context(), "github:nexssp/flow", configRoot)
	if err == nil || found || !strings.Contains(err.Error(), "multiple local checkouts") {
		t.Fatalf("ambiguous result: found=%t, error=%v", found, err)
	}
	one := strings.Index(err.Error(), filepath.Join(workspace, "one"))
	two := strings.Index(err.Error(), filepath.Join(workspace, "two"))
	if one < 0 || two < 0 || one > two {
		t.Fatalf("ambiguous checkout paths are not sorted: %v", err)
	}
}

func TestFindLocalSkipsIgnoredDependencySymlinksAndRejectsSourceSymlinks(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "flow-checkout")
	createLocalTestCheckout(t, repo)
	outside := filepath.Join(t.TempDir(), "outside.go")
	must(t, os.WriteFile(outside, []byte("package outside\n"), 0o600))
	dependencyBin := filepath.Join(repo, "node_modules", ".bin")
	must(t, os.MkdirAll(dependencyBin, 0o755))
	if err := os.Symlink(outside, filepath.Join(dependencyBin, "tool")); err != nil {
		t.Skipf("symlink creation is unavailable: %v", err)
	}

	result, found, err := FindLocal(t.Context(), "github:nexssp/flow", repo)
	if err != nil || !found {
		t.Fatalf("ignored dependency symlink blocked local source: found=%t, error=%v", found, err)
	}
	if err := result.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, filepath.Join(repo, "pkg", "outside.go")); err != nil {
		t.Fatalf("create selected-source symlink: %v", err)
	}
	if _, found, err := FindLocal(t.Context(), "github:nexssp/flow//pkg", repo); err == nil || found || !strings.Contains(err.Error(), "unsupported symlink") {
		t.Fatalf("selected-source symlink was not rejected: found=%t, error=%v", found, err)
	}
}

func TestGitHubRepositoryCanonicalization(t *testing.T) {
	tests := []struct {
		input string
		want  string
		ok    bool
	}{
		{"https://github.com/nexssp/flow.git", "nexssp/flow", true},
		{"https://github.com/Nexss/Flow/", "Nexss/Flow", true},
		{"ssh://git@github.com/nexssp/flow.git", "nexssp/flow", true},
		{"git@github.com:nexssp/flow.git", "nexssp/flow", true},
		{"https://github.com.evil/nexssp/flow.git", "", false},
		{"https://github.com/nexssp/flow/tree/main", "", false},
		{"https://github.com/nexssp/flow?token=secret", "", false},
		{"git@gitlab.com:nexssp/flow.git", "", false},
	}
	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			got, ok := githubRepository(test.input)
			if ok != test.ok || got != test.want {
				t.Fatalf("githubRepository(%q) = %q, %t; want %q, %t", test.input, got, ok, test.want, test.ok)
			}
		})
	}
}

func createLocalTestCheckout(t *testing.T, repo string) {
	t.Helper()
	must(t, os.Mkdir(repo, 0o755))
	git(t, repo, "init", "--quiet", "-b", "main")
	git(t, repo, "config", "user.name", "Test")
	git(t, repo, "config", "user.email", "test@example.invalid")
	pkg := filepath.Join(repo, "pkg")
	must(t, os.Mkdir(pkg, 0o755))
	must(t, os.WriteFile(filepath.Join(pkg, "source.go"), []byte("package source\n"), 0o600))
	git(t, repo, "add", ".")
	git(t, repo, "commit", "--quiet", "-m", "fixture")
	git(t, repo, "remote", "add", "origin", "git@github.com:nexssp/flow.git")
}
