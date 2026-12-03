package packcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	remote "github.com/nexssp/srcpack/bundles/github_source"
	"github.com/nexssp/srcpack/bundles/operators"
)

func TestParseGitHubSource(t *testing.T) {
	commit := strings.Repeat("a", 40)
	tests := []struct {
		name       string
		raw        string
		wantRepo   string
		wantRef    string
		wantMatch  bool
		wantStable bool
	}{
		{"git HTTPS lock entry", "git+https://github.com/Acme/widget.git#" + commit, "acme/widget", commit, true, true},
		{"cargo SSH lock entry", "git+ssh://git@github.com/acme/widget?branch=main#" + commit, "acme/widget", commit, true, true},
		{"composer HTTPS source", "https://github.com/acme/widget", "acme/widget", "", true, false},
		{"npm shorthand", "github:acme/widget#" + commit, "acme/widget", commit, true, true},
		{"registry tarball", "https://registry.npmjs.org/widget/-/widget-1.2.3.tgz", "", "", false, false},
		{"GitHub subpath is not a repository identity", "https://github.com/acme/widget/tree/main/pkg", "", "", false, false},
		{"version-looking branch is not a stable pin", "github:acme/widget#v1.2.3", "acme/widget", "v1.2.3", true, false},
		{"explicit tag ref", "github:acme/widget#refs/tags/v1.2.3", "acme/widget", "refs/tags/v1.2.3", true, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repo, ref, matched := parseGitHubSource(test.raw)
			if repo != test.wantRepo || ref != test.wantRef || matched != test.wantMatch {
				t.Fatalf("parseGitHubSource(%q) = (%q, %q, %t)", test.raw, repo, ref, matched)
			}
			_, stable := stableManifestRef(ref)
			if matched && stable != test.wantStable {
				t.Fatalf("stableManifestRef(%q) reliable=%t, want %t", ref, stable, test.wantStable)
			}
		})
	}
}

func TestLoadNPMVersionSources(t *testing.T) {
	root := t.TempDir()
	commit := strings.Repeat("b", 40)
	lock := fmt.Sprintf(`{"lockfileVersion":3,"packages":{"":{"name":"app","version":"9.9.9"},"node_modules/widget":{"version":"1.2.3","resolved":"git+https://github.com/acme/widget.git#%s"},"node_modules/registry":{"version":"4.5.6","resolved":"https://registry.npmjs.org/registry/-/registry-4.5.6.tgz"}}}`, commit)
	if err := os.WriteFile(filepath.Join(root, "package-lock.json"), []byte(lock), 0o600); err != nil {
		t.Fatal(err)
	}
	entries := loadNPMVersionSources(root)
	lookup := lookupVersionEntries(entries, "acme/widget")
	if lookup.Ambiguous || !lookup.Entry.Reliable || lookup.Entry.Ref != commit || lookup.Entry.Strategy != "npm-lock" || lookup.Entry.PackageVersion != "1.2.3" {
		t.Fatalf("locked Git dependency: %#v entries=%#v", lookup, entries)
	}
	if got := lookupVersionEntries(entries, "acme/registry"); got.Found {
		t.Fatalf("registry tarball was treated as a GitHub repository: %#v", got)
	}
}

func TestNPMManifestOnlyAcceptsExplicitImmutableRefs(t *testing.T) {
	root := t.TempDir()
	commit := strings.Repeat("c", 40)
	manifest := fmt.Sprintf(`{"version":"99.0.0","repository":"https://github.com/acme/root","dependencies":{"pinned":"github:acme/widget#%s","tagged":"github:acme/tag#refs/tags/v1.2.3","branch":"github:acme/branch#main","registry":"^1.2.0"}}`, commit)
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	entries := loadNPMVersionSources(root)
	pinned := lookupVersionEntries(entries, "acme/widget")
	if pinned.Ambiguous || pinned.Entry.Ref != commit || !pinned.Entry.Reliable {
		t.Fatalf("explicit commit dependency: %#v", pinned)
	}
	tagged := lookupVersionEntries(entries, "acme/tag")
	if tagged.Ambiguous || tagged.Entry.Ref != "refs/tags/v1.2.3" || !tagged.Entry.Reliable {
		t.Fatalf("explicit tag dependency: %#v", tagged)
	}
	branch := lookupVersionEntries(entries, "acme/branch")
	if !branch.Found || !branch.Ambiguous {
		t.Fatalf("moving branch should block inference: %#v", branch)
	}
	if got := lookupVersionEntries(entries, "acme/root"); got.Found {
		t.Fatalf("root package version/repository must not be mapped to a Git tag: %#v", got)
	}
}

func TestNPMConflictingLockedCommitsAreAmbiguous(t *testing.T) {
	first, second := strings.Repeat("d", 40), strings.Repeat("e", 40)
	entries := []sourceVersionEntry{
		{Repo: "acme/widget", Ref: first, Reliable: true},
		{Repo: "acme/widget", Ref: second, Reliable: true},
	}
	if got := lookupVersionEntries(entries, "acme/widget"); !got.Ambiguous {
		t.Fatalf("conflicting refs were not rejected: %#v", got)
	}
}

func TestCargoMetadataEntriesRequireGitHubCommit(t *testing.T) {
	commit := strings.Repeat("f", 40)
	metadata := cargoMetadata{Packages: []struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Source  string `json:"source"`
	}{
		{Name: "widget", Version: "1.2.3", Source: "git+https://github.com/acme/widget?branch=main#" + commit},
		{Name: "moving", Version: "2.0.0", Source: "git+https://github.com/acme/moving?branch=main#refs/heads/main"},
		{Name: "registry", Version: "3.0.0", Source: "registry+https://github.com/rust-lang/crates.io-index"},
	}}
	entries := cargoMetadataEntries(metadata)
	locked := lookupVersionEntries(entries, "acme/widget")
	if locked.Ambiguous || !locked.Entry.Reliable || locked.Entry.Ref != commit || locked.Entry.PackageVersion != "1.2.3" {
		t.Fatalf("Cargo Git lock entry: %#v entries=%#v", locked, entries)
	}
	moving := lookupVersionEntries(entries, "acme/moving")
	if !moving.Found || !moving.Ambiguous {
		t.Fatalf("moving Cargo branch should not infer a ref: %#v", moving)
	}
	if got := lookupVersionEntries(entries, "acme/registry"); got.Found {
		t.Fatalf("registry package was treated as GitHub source: %#v", got)
	}
}

func TestLoadCargoVersionSourcesUsesLockedOfflineMetadata(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test helper uses a POSIX executable")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Cargo.toml"), []byte("[package]\nname = \"fixture\"\nversion = \"0.1.0\"\nedition = \"2024\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Cargo.lock"), []byte("version = 4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(root, "bin")
	if err := os.Mkdir(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	commit := strings.Repeat("1", 40)
	script := fmt.Sprintf("#!/bin/sh\n[ \"$1\" = metadata ] && [ \"$2\" = --locked ] && [ \"$3\" = --offline ] || exit 9\nprintf '%%s' '{\"packages\":[{\"name\":\"widget\",\"version\":\"1.2.3\",\"source\":\"git+https://github.com/acme/widget?rev=%s#%s\"}]}'\n", commit, commit)
	cargo := filepath.Join(binDir, "cargo")
	if err := os.WriteFile(cargo, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cargo, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	entries := loadCargoVersionSources(context.Background(), root)
	lookup := lookupVersionEntries(entries, "acme/widget")
	if lookup.Ambiguous || !lookup.Entry.Reliable || lookup.Entry.Ref != commit || lookup.Entry.Strategy != "cargo-lock" {
		t.Fatalf("Cargo metadata selection: %#v entries=%#v", lookup, entries)
	}
	ctx, cleanup := WithRemoteSession(context.Background())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	session.moduleLister = func(context.Context, string) ([]goModule, error) {
		return nil, errors.New("no Go module graph")
	}
	selection, ok := session.selectVersion(ctx, root, remote.Spec{Repo: "acme/widget"})
	if !ok || selection.Strategy != "cargo-lock" || selection.Ecosystem != "rust" || selection.Ref != commit {
		t.Fatalf("Cargo selectVersion: %#v, selected=%t", selection, ok)
	}
	if _, err := os.Stat(filepath.Join(root, "Cargo.lock")); err != nil {
		t.Fatalf("locked Cargo lookup removed or changed lockfile: %v", err)
	}
}

func TestLoadComposerVersionSourcesUsesVCSReference(t *testing.T) {
	root := t.TempDir()
	commit := strings.Repeat("2", 40)
	lock := fmt.Sprintf(`{"packages":[{"name":"acme/widget","version":"1.2.3","source":{"type":"git","url":"https://github.com/acme/widget.git","reference":"%s"},"dist":{"type":"zip","url":"https://api.github.com/repos/acme/widget/zipball/%s"}}],"packages-dev":[{"name":"acme/moving","version":"dev-main","source":{"type":"git","url":"https://github.com/acme/moving","reference":"main"}}]}`, commit, commit)
	if err := os.WriteFile(filepath.Join(root, "composer.lock"), []byte(lock), 0o600); err != nil {
		t.Fatal(err)
	}
	entries := loadComposerVersionSources(root)
	locked := lookupVersionEntries(entries, "acme/widget")
	if locked.Ambiguous || !locked.Entry.Reliable || locked.Entry.Ref != commit || locked.Entry.Strategy != "composer-lock" {
		t.Fatalf("Composer source reference: %#v", locked)
	}
	moving := lookupVersionEntries(entries, "acme/moving")
	if !moving.Found || !moving.Ambiguous {
		t.Fatalf("Composer branch reference should not be trusted as immutable: %#v", moving)
	}
	ctx, cleanup := WithRemoteSession(context.Background())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	session.moduleLister = func(context.Context, string) ([]goModule, error) {
		return nil, errors.New("no Go module graph")
	}
	selection, ok := session.selectVersion(ctx, root, remote.Spec{Repo: "acme/widget"})
	if !ok || selection.Strategy != "composer-lock" || selection.Ecosystem != "php" || selection.Ref != commit {
		t.Fatalf("Composer selectVersion: %#v, selected=%t", selection, ok)
	}
}

func TestLoadNFlowRequirementsAndResolveExactModuleVersion(t *testing.T) {
	root := t.TempDir()
	source := "@nflow_version \">=1.0.0\"\n@require github.com/acme/widget@v1.2.3 as widget\n"
	if err := os.WriteFile(filepath.Join(root, "main.nflow"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	requirements := loadNFlowRequirements(root)
	if len(requirements) != 1 || requirements[0].Import != "github.com/acme/widget" || requirements[0].Version != "v1.2.3" {
		t.Fatalf("NFlow requirements: %#v", requirements)
	}
	lookup := resolveNFlowRequirements(remote.Spec{Repo: "acme/widget"}, requirements, nil, false)
	if lookup.Ambiguous || !lookup.Entry.Reliable || lookup.Entry.Ref != "refs/tags/v1.2.3" || lookup.Entry.Strategy != "nflow-require" {
		t.Fatalf("exact NFlow module requirement: %#v", lookup)
	}
	ctx, cleanup := WithRemoteSession(context.Background())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	session.moduleLister = func(context.Context, string) ([]goModule, error) {
		return nil, errors.New("no Go module graph")
	}
	selection, ok := session.selectVersion(ctx, root, remote.Spec{Repo: "acme/widget"})
	if !ok || selection.Strategy != "nflow-require" || selection.Ecosystem != "nflow" || selection.Ref != "refs/tags/v1.2.3" {
		t.Fatalf("NFlow selectVersion: %#v, selected=%t", selection, ok)
	}
}

func TestNFlowNestedRequirementNeedsMatchingGoModuleEvidence(t *testing.T) {
	requirements := []nflowRequirement{{Import: "github.com/acme/widget/pkg", Version: "v1.2.3"}}
	spec := remote.Spec{Repo: "acme/widget", Path: "pkg"}
	modules := []goModule{{Path: "github.com/acme/widget", Version: "v1.2.3"}}
	lookup := resolveNFlowRequirements(spec, requirements, modules, true)
	if lookup.Ambiguous || !lookup.Entry.Reliable || lookup.Entry.Ref != "refs/tags/v1.2.3" {
		t.Fatalf("nested package with known root module: %#v", lookup)
	}
	fallback := resolveNFlowRequirements(spec, requirements, nil, false)
	if !fallback.Found || !fallback.Ambiguous {
		t.Fatalf("nested package without provider evidence should fall back: %#v", fallback)
	}
}

func TestSelectVersionUsesNPMCommitAndFallsBackWhenAmbiguous(t *testing.T) {
	root := t.TempDir()
	commit := strings.Repeat("3", 40)
	lock := fmt.Sprintf(`{"lockfileVersion":3,"packages":{"node_modules/widget":{"version":"1.2.3","resolved":"git+https://github.com/acme/widget.git#%s"}}}`, commit)
	if err := os.WriteFile(filepath.Join(root, "package-lock.json"), []byte(lock), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cleanup := WithRemoteSession(context.Background())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	session.moduleLister = func(context.Context, string) ([]goModule, error) { return nil, errors.New("no Go module graph") }
	selection, ok := session.selectVersion(ctx, root, remote.Spec{Repo: "acme/widget"})
	if !ok || selection.Strategy != "npm-lock" || selection.Ref != commit || selection.Ecosystem != "npm" || selection.PackageVersion != "1.2.3" {
		t.Fatalf("npm selection: %#v, selected=%t", selection, ok)
	}

	conflictRoot := t.TempDir()
	conflict := fmt.Sprintf(`{"lockfileVersion":3,"packages":{"node_modules/one":{"resolved":"git+https://github.com/acme/widget.git#%s"},"node_modules/two":{"resolved":"git+https://github.com/acme/widget.git#%s"}}}`, strings.Repeat("4", 40), strings.Repeat("5", 40))
	if err := os.WriteFile(filepath.Join(conflictRoot, "package-lock.json"), []byte(conflict), 0o600); err != nil {
		t.Fatal(err)
	}
	fallback, ok := session.selectVersion(ctx, conflictRoot, remote.Spec{Repo: "acme/widget"})
	if ok || fallback.Ref != "HEAD" || fallback.Strategy != "default-branch" {
		t.Fatalf("ambiguous npm lock selected a ref: %#v selected=%t", fallback, ok)
	}
}

func TestNPMResolutionProvenanceSurvivesMaterialization(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	commit := strings.Repeat("7", 40)
	lock := fmt.Sprintf(`{"lockfileVersion":3,"packages":{"node_modules/widget":{"version":"1.2.3","resolved":"git+https://github.com/acme/widget.git#%s"}}}`, commit)
	if err := os.WriteFile(filepath.Join(root, "package-lock.json"), []byte(lock), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cleanup := WithRemoteSession(context.Background())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	session.moduleLister = func(context.Context, string) ([]goModule, error) {
		return nil, errors.New("no Go module graph")
	}
	var materialized string
	session.materialize = func(_ context.Context, selector string) (remote.Result, error) {
		materialized = selector
		path := filepath.Join(root, "remote")
		return remote.Result{Path: path, Root: path, Repository: "https://github.com/acme/widget.git", Commit: commit}, nil
	}
	got, err := materializeInput(ctx, map[string]any{
		"pack": operators.PackConfig{Targets: []string{"github:acme/widget"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if materialized != "github:acme/widget?ref="+commit {
		t.Fatalf("materialized selector = %q", materialized)
	}
	sources, ok := got["remote_sources"].([]any)
	if !ok || len(sources) != 1 {
		t.Fatalf("remote provenance: %#v", got["remote_sources"])
	}
	provenance, ok := sources[0].(map[string]any)
	if !ok || provenance["resolution"] != "npm-lock" || provenance["ecosystem"] != "npm" || provenance["package"] != "node_modules/widget" || provenance["package_version"] != "1.2.3" || provenance["resolved_ref"] != commit || provenance["commit"] != commit {
		t.Fatalf("generic provenance fields missing: %#v", sources[0])
	}
}

func TestExplicitRefStillWinsBeforeEcosystemResolution(t *testing.T) {
	root := t.TempDir()
	commit := strings.Repeat("6", 40)
	if err := os.WriteFile(filepath.Join(root, "package-lock.json"), []byte(fmt.Sprintf(`{"lockfileVersion":3,"packages":{"node_modules/widget":{"resolved":"git+https://github.com/acme/widget.git#%s"}}}`, commit)), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cleanup := WithRemoteSession(context.Background())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	moduleCalls := 0
	session.moduleLister = func(context.Context, string) ([]goModule, error) {
		moduleCalls++
		return nil, errors.New("must not run for explicit ref")
	}
	var selected string
	session.materialize = func(_ context.Context, selector string) (remote.Result, error) {
		selected = selector
		return remote.Result{Commit: commit}, nil
	}
	raw := "github:acme/widget?ref=refs%2Fheads%2Fstable"
	_, resolution, err := session.get(ctx, raw, root)
	if err != nil {
		t.Fatal(err)
	}
	if selected != raw || moduleCalls != 0 || resolution.Strategy != "explicit-ref" || resolution.Ref != "refs/heads/stable" {
		t.Fatalf("explicit ref precedence: selector=%q moduleCalls=%d resolution=%#v", selected, moduleCalls, resolution)
	}
}
