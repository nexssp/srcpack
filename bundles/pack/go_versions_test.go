package packcmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	remote "github.com/nexssp/srcpack/bundles/github_source"
	"github.com/nexssp/srcpack/bundles/operators"
)

func TestParseGoModules(t *testing.T) {
	data := []byte(`{"Path":"github.com/acme/app","Main":true}
{"Path":"github.com/acme/widget","Version":"v1.2.3"}
{"Path":"github.com/acme/legacy","Version":"v1.0.0","Replace":{"Path":"../legacy"}}`)
	got, err := parseGoModules(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || !got[0].Main || got[1].Version != "v1.2.3" || got[2].Replace == nil {
		t.Fatalf("parsed modules: %#v", got)
	}
	if _, err := parseGoModules([]byte(`{"Path":`)); err == nil {
		t.Fatal("malformed module JSON was accepted")
	}
}

func TestListGoModulesUsesReadOnlyProjectGraph(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/app\n\ngo 1.27.4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	modules, err := listGoModules(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(modules) != 1 || modules[0].Path != "example.test/app" || !modules[0].Main {
		t.Fatalf("Go module graph: %#v", modules)
	}
	if _, err := os.Stat(filepath.Join(root, "go.sum")); !os.IsNotExist(err) {
		t.Fatalf("read-only graph lookup created go.sum: %v", err)
	}
}

func TestResolveGoModule(t *testing.T) {
	tests := []struct {
		name    string
		spec    remote.Spec
		modules []goModule
		want    goModuleSelection
		ok      bool
	}{
		{
			name:    "root release tag",
			spec:    remote.Spec{Repo: "acme/widget"},
			modules: []goModule{{Path: "github.com/acme/widget", Version: "v1.2.3"}},
			want:    goModuleSelection{ModulePath: "github.com/acme/widget", Version: "v1.2.3", Ref: "refs/tags/v1.2.3"},
			ok:      true,
		},
		{
			name:    "incompatible root tag omits module metadata suffix",
			spec:    remote.Spec{Repo: "acme/widget"},
			modules: []goModule{{Path: "github.com/acme/widget", Version: "v2.0.0+incompatible"}},
			want:    goModuleSelection{ModulePath: "github.com/acme/widget", Version: "v2.0.0+incompatible", Ref: "refs/tags/v2.0.0"},
			ok:      true,
		},
		{
			name:    "nested module tag prefix",
			spec:    remote.Spec{Repo: "acme/widget", Path: "sub/pkg"},
			modules: []goModule{{Path: "github.com/acme/widget/sub", Version: "v1.2.3"}},
			want:    goModuleSelection{ModulePath: "github.com/acme/widget/sub", Version: "v1.2.3", Ref: "refs/tags/sub/v1.2.3"},
			ok:      true,
		},
		{
			name: "nested /vN module at /sub falls back because layout is unknown",
			spec: remote.Spec{Repo: "acme/widget", Path: "sub/pkg"},
			modules: []goModule{
				{Path: "github.com/acme/widget", Version: "v1.9.0"},
				{Path: "github.com/acme/widget/sub/v2", Version: "v2.3.4"},
			},
		},
		{
			name: "nested /vN module at /sub/v2 also falls back",
			spec: remote.Spec{Repo: "acme/widget", Path: "sub/v2/pkg"},
			modules: []goModule{
				{Path: "github.com/acme/widget", Version: "v1.9.0"},
				{Path: "github.com/acme/widget/sub/v2", Version: "v2.3.4"},
			},
		},
		{
			name: "root major-version module wins for its versioned directory",
			spec: remote.Spec{Repo: "acme/widget", Path: "v2/pkg"},
			modules: []goModule{
				{Path: "github.com/acme/widget", Version: "v1.9.0"},
				{Path: "github.com/acme/widget/v2", Version: "v2.3.4"},
			},
			want: goModuleSelection{ModulePath: "github.com/acme/widget/v2", Version: "v2.3.4", Ref: "refs/tags/v2.3.4"},
			ok:   true,
		},
		{
			name: "more specific nested module wins for its source path",
			spec: remote.Spec{Repo: "acme/widget", Path: "sub/pkg"},
			modules: []goModule{
				{Path: "github.com/acme/widget", Version: "v1.9.0"},
				{Path: "github.com/acme/widget/sub", Version: "v1.2.3"},
			},
			want: goModuleSelection{ModulePath: "github.com/acme/widget/sub", Version: "v1.2.3", Ref: "refs/tags/sub/v1.2.3"},
			ok:   true,
		},
		{
			name:    "unrelated nested module path falls back",
			spec:    remote.Spec{Repo: "acme/widget", Path: "other/pkg"},
			modules: []goModule{{Path: "github.com/acme/widget/sub", Version: "v1.2.3"}},
		},
		{
			name:    "whole repo with only nested module falls back",
			spec:    remote.Spec{Repo: "acme/widget"},
			modules: []goModule{{Path: "github.com/acme/widget/sub", Version: "v1.2.3"}},
		},
		{
			name:    "whole repo with a major-version module path falls back",
			spec:    remote.Spec{Repo: "acme/widget"},
			modules: []goModule{{Path: "github.com/acme/widget/v2", Version: "v2.3.4"}},
		},
		{
			name:    "major-version nested module does not claim its parent directory",
			spec:    remote.Spec{Repo: "acme/widget", Path: "sub"},
			modules: []goModule{{Path: "github.com/acme/widget/sub/v2", Version: "v2.3.4"}},
		},
		{
			name:    "unrelated selector does not inherit a nested major version",
			spec:    remote.Spec{Repo: "acme/widget", Path: "other/pkg"},
			modules: []goModule{{Path: "github.com/acme/widget/sub/v2", Version: "v2.3.4"}},
		},
		{
			name: "selector containing another nested module is ambiguous",
			spec: remote.Spec{Repo: "acme/widget", Path: "sub"},
			modules: []goModule{
				{Path: "github.com/acme/widget", Version: "v1.9.0"},
				{Path: "github.com/acme/widget/sub/v2", Version: "v2.3.4"},
			},
		},
		{
			name: "whole repo with multiple module versions is ambiguous",
			spec: remote.Spec{Repo: "acme/widget"},
			modules: []goModule{
				{Path: "github.com/acme/widget", Version: "v1.9.0"},
				{Path: "github.com/acme/widget/sub", Version: "v1.2.3"},
			},
		},
		{
			name:    "pseudo version does not guess a fetchable ref",
			spec:    remote.Spec{Repo: "acme/widget"},
			modules: []goModule{{Path: "github.com/acme/widget", Version: "v0.0.0-20241203112233-0123456789ab"}},
			want:    goModuleSelection{ModulePath: "github.com/acme/widget", Version: "v0.0.0-20241203112233-0123456789ab"},
			ok:      true,
		},
		{
			name:    "replaced module is not pinned to its declared version",
			spec:    remote.Spec{Repo: "acme/widget"},
			modules: []goModule{{Path: "github.com/acme/widget", Version: "v1.2.3", Replace: &goModule{Path: "example.test/fork"}}},
			want:    goModuleSelection{ModulePath: "github.com/acme/widget", Version: "v1.2.3"},
			ok:      true,
		},
		{
			name:    "module major and selected version must match",
			spec:    remote.Spec{Repo: "acme/widget", Path: "v2/pkg"},
			modules: []goModule{{Path: "github.com/acme/widget/v2", Version: "v1.2.3"}},
			want:    goModuleSelection{ModulePath: "github.com/acme/widget/v2", Version: "v1.2.3"},
			ok:      true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := resolveGoModule(test.spec, test.modules)
			if ok != test.ok {
				t.Fatalf("resolveGoModule() found=%t, want %t; result=%#v", ok, test.ok, got)
			}
			if got != test.want {
				t.Fatalf("resolveGoModule() = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestNestedMajorVersionTagPrefixExcludesSuffix(t *testing.T) {
	got, ok := moduleGitRef("v2.3.4", "/v2", "sub")
	if !ok || got != "refs/tags/sub/v2.3.4" {
		t.Fatalf("nested /v2 tag = %q, valid=%t", got, ok)
	}
}

func remoteSessionForTest(t *testing.T, ctx context.Context) *remoteSession {
	t.Helper()
	session, ok := ctx.Value(remoteSessionKey{}).(*remoteSession)
	if !ok || session == nil {
		t.Fatal("remote session missing from context")
	}
	return session
}

func TestManualRemoteSelectorUsesGoModuleVersionWithoutConfig(t *testing.T) {
	projectDir := t.TempDir()
	t.Chdir(projectDir)
	ctx, cleanup := WithRemoteSession(context.Background())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	moduleLookups := 0
	var materializedSelector string
	commit := strings.Repeat("c", 40)
	session.moduleLister = func(_ context.Context, gotDir string) ([]goModule, error) {
		moduleLookups++
		if gotDir != projectDir {
			t.Fatalf("module context directory = %q, want %q", gotDir, projectDir)
		}
		return []goModule{{Path: "github.com/acme/widget", Version: "v1.2.3"}}, nil
	}
	session.materialize = func(_ context.Context, selector string) (remote.Result, error) {
		materializedSelector = selector
		return remote.Result{
			Path: filepath.Join(projectDir, "_remote"), Root: filepath.Join(projectDir, "_remote"),
			Repository: "https://github.com/acme/widget.git", Commit: commit,
		}, nil
	}

	got, err := materializeInput(ctx, map[string]any{
		"pack": operators.PackConfig{Targets: []string{"github:acme/widget//pkg"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(projectDir, "nexss.srcpack.yml")); !os.IsNotExist(err) {
		t.Fatalf("test unexpectedly has a srcpack config: %v", err)
	}
	if materializedSelector != "github:acme/widget//pkg?ref=refs%2Ftags%2Fv1.2.3" {
		t.Fatalf("materialized selector = %q", materializedSelector)
	}
	if moduleLookups != 1 {
		t.Fatalf("module graph lookups = %d, want 1", moduleLookups)
	}
	var cfg operators.PackConfig
	if err := decode(got["pack"], &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.TargetLabels[filepath.Join(projectDir, "_remote")] != "github/acme/widget@"+commit {
		t.Fatalf("resolved commit SHA is not visible in the source label: %#v", cfg.TargetLabels)
	}
	sources, ok := got["remote_sources"].([]any)
	if !ok || len(sources) != 1 {
		t.Fatalf("remote provenance: %#v", got["remote_sources"])
	}
	provenance, ok := sources[0].(map[string]any)
	if !ok {
		t.Fatalf("remote provenance entry has type %T", sources[0])
	}
	if provenance["module_version"] != "v1.2.3" || provenance["resolved_ref"] != "refs/tags/v1.2.3" || provenance["commit"] != commit {
		t.Fatalf("remote provenance does not report selected version/ref/SHA: %#v", provenance)
	}
}

func TestExplicitRemoteRefSkipsGoModuleResolution(t *testing.T) {
	ctx, cleanup := WithRemoteSession(context.Background())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	moduleLookups := 0
	var materializedSelector string
	session.moduleLister = func(context.Context, string) ([]goModule, error) {
		moduleLookups++
		return nil, errors.New("must not run for explicit ref")
	}
	commit := strings.Repeat("d", 40)
	session.materialize = func(_ context.Context, selector string) (remote.Result, error) {
		materializedSelector = selector
		return remote.Result{Commit: commit}, nil
	}

	raw := "github:acme/widget//pkg?ref=refs%2Fheads%2Fstable"
	result, resolution, err := session.get(ctx, raw, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if materializedSelector != raw || moduleLookups != 0 {
		t.Fatalf("explicit selector=%q module lookups=%d", materializedSelector, moduleLookups)
	}
	if resolution.Strategy != "explicit-ref" || resolution.Ref != "refs/heads/stable" || resolution.ModulePath != "" || resolution.Version != "" || result.Commit != commit {
		t.Fatalf("explicit resolution or commit: resolution=%#v result=%#v", resolution, result)
	}
}

func TestMissingGoModuleGraphUsesDefaultBranchAndReportsCommit(t *testing.T) {
	ctx, cleanup := WithRemoteSession(context.Background())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	var materializedSelector string
	commit := strings.Repeat("e", 40)
	session.moduleLister = func(context.Context, string) ([]goModule, error) {
		return nil, errors.New("no usable Go module graph")
	}
	session.materialize = func(_ context.Context, selector string) (remote.Result, error) {
		materializedSelector = selector
		return remote.Result{Commit: commit}, nil
	}

	result, resolution, err := session.get(ctx, "github:acme/widget", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if materializedSelector != "github:acme/widget" {
		t.Fatalf("default-branch selector = %q", materializedSelector)
	}
	if resolution.Strategy != "default-branch" || resolution.Ref != "HEAD" || result.Commit != commit {
		t.Fatalf("default resolution or commit missing: resolution=%#v result=%#v", resolution, result)
	}
}

func TestRemoteSessionReloadsModuleGraphForDifferentProjectDirectories(t *testing.T) {
	ctx, cleanup := WithRemoteSession(context.Background())
	defer cleanup()
	session := remoteSessionForTest(t, ctx)
	firstDir, secondDir := t.TempDir(), t.TempDir()
	moduleLookups := 0
	session.moduleLister = func(_ context.Context, projectDir string) ([]goModule, error) {
		moduleLookups++
		switch projectDir {
		case firstDir:
			return []goModule{{Path: "github.com/acme/first", Version: "v1.2.3"}}, nil
		case secondDir:
			return []goModule{{Path: "github.com/acme/second", Version: "v2.3.4"}}, nil
		default:
			t.Fatalf("unexpected project directory %q", projectDir)
			return nil, nil
		}
	}
	session.materialize = func(context.Context, string) (remote.Result, error) {
		return remote.Result{Commit: strings.Repeat("f", 40)}, nil
	}

	_, first, err := session.get(ctx, "github:acme/first", firstDir)
	if err != nil {
		t.Fatal(err)
	}
	_, second, err := session.get(ctx, "github:acme/second", secondDir)
	if err != nil {
		t.Fatal(err)
	}
	if moduleLookups != 2 || first.Version != "v1.2.3" || second.Version != "v2.3.4" {
		t.Fatalf("module graph cache: lookups=%d first=%#v second=%#v", moduleLookups, first, second)
	}
}
