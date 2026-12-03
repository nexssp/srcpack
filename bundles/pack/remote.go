package packcmd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"

	remote "github.com/nexssp/srcpack/bundles/github_source"
	"github.com/nexssp/srcpack/bundles/operators"
)

type remoteSessionKey struct{}

type remoteSession struct {
	mu             sync.Mutex
	results        map[string]remote.Result
	resolutions    map[string]remoteResolution
	modules        []goModule
	modulesDir     string
	modulesLoaded  bool
	modulesErr     error
	moduleLister   func(context.Context, string) ([]goModule, error)
	versionSources map[string]*projectVersionSources
	materialize    func(context.Context, string) (remote.Result, error)
	closed         bool
}

type remoteResolution struct {
	Strategy       string
	Ref            string
	ModulePath     string
	Version        string
	Ecosystem      string
	Package        string
	PackageVersion string
}

// WithRemoteSession scopes downloaded source trees to one runner invocation.
// The host must defer the returned cleanup on both success and failure.
// Keeping this in the host also covers errors in downstream parsing/rendering.
func WithRemoteSession(ctx context.Context) (context.Context, func() error) {
	s := &remoteSession{
		results: make(map[string]remote.Result), resolutions: make(map[string]remoteResolution),
		versionSources: make(map[string]*projectVersionSources),
	}
	return context.WithValue(ctx, remoteSessionKey{}, s), s.close
}

func (s *remoteSession) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	var first error
	for key, result := range s.results {
		if err := result.Close(); err != nil && first == nil {
			first = err
		}
		delete(s.results, key)
	}
	return first
}

func (s *remoteSession) get(ctx context.Context, raw, projectDir string) (remote.Result, remoteResolution, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return remote.Result{}, remoteResolution{}, errors.New("remote source session is closed")
	}
	if result, ok := s.results[raw]; ok {
		resolution, hasResolution := s.resolutions[raw]
		if !hasResolution {
			resolution = remoteResolution{Strategy: "default-branch", Ref: "HEAD"}
			if spec, err := remote.Parse(raw); err == nil && spec.Ref != "" {
				resolution = remoteResolution{Strategy: "explicit-ref", Ref: spec.Ref}
			}
		}
		return result, resolution, nil
	}
	spec, err := remote.Parse(raw)
	if err != nil {
		return remote.Result{}, remoteResolution{}, err
	}
	resolution := remoteResolution{Strategy: "default-branch", Ref: "HEAD"}
	materializedSelector := raw
	if spec.Ref != "" {
		resolution = remoteResolution{Strategy: "explicit-ref", Ref: spec.Ref}
	} else {
		selection, ok := s.selectVersion(ctx, projectDir, spec)
		if ok {
			resolution = selection
			materializedSelector += "?ref=" + url.QueryEscape(selection.Ref)
		} else if selection.ModulePath != "" {
			resolution = selection
		}
	}
	materialize := s.materialize
	if materialize == nil {
		materialize = remote.Materialize
	}
	result, err := materialize(ctx, materializedSelector)
	if err != nil {
		return remote.Result{}, remoteResolution{}, err
	}
	s.results[raw] = result
	s.resolutions[raw] = resolution
	return result, resolution, nil
}

func (s *remoteSession) loadGoModules(ctx context.Context, projectDir string) ([]goModule, bool) {
	if !s.modulesLoaded || s.modulesDir != projectDir {
		s.modulesLoaded = true
		s.modulesDir = projectDir
		moduleLister := s.moduleLister
		if moduleLister == nil {
			moduleLister = listGoModules
		}
		s.modules, s.modulesErr = moduleLister(ctx, projectDir)
	}
	if s.modulesErr != nil {
		return nil, false
	}
	return s.modules, true
}

// materializeInput runs only in pack_execute, never while saving a view.
// It accepts/reserializes the typed pack configuration rather than re-parsing
// command-line flags. Source selectors remain application-level data.
func materializeInput(ctx context.Context, in map[string]any) (map[string]any, error) {
	var cfg operators.PackConfig
	if err := decode(in["pack"], &cfg); err != nil {
		return nil, fmt.Errorf("materialize pack config: %w", err)
	}
	flowTransport := cfg.TargetMetadataJSON != ""
	if flowTransport {
		if err := cfg.DecodeFlowTargetMetadata(); err != nil {
			return nil, fmt.Errorf("materialize pack config: %w", err)
		}
	}
	if !hasRemoteTargets(cfg.Targets, cfg.Files) {
		return in, nil
	}
	if err := validateRemoteOptions(cfg); err != nil {
		return nil, err
	}
	if stats, ok := in["stats"].(map[string]any); ok && boolField(stats, "full_tree") {
		return nil, errors.New("remote sources do not support --full-tree; use --tree to show the selected source tree")
	}
	session, ok := ctx.Value(remoteSessionKey{}).(*remoteSession)
	if !ok {
		return nil, errors.New("remote sources require a scoped session: wrap the runner context with packcmd.WithRemoteSession and defer its cleanup")
	}
	if cfg.TargetRoots == nil {
		cfg.TargetRoots = make(map[string]string)
	}
	if cfg.TargetLabels == nil {
		cfg.TargetLabels = make(map[string]string)
	}
	var provenance []any
	projectDir, cwdErr := os.Getwd()
	if cwdErr != nil {
		// Without a working directory, module inference safely falls back to HEAD.
		projectDir = ""
	}
	if err := materializeRemoteGroup(ctx, session, cfg.Targets, &cfg, &provenance, projectDir); err != nil {
		return nil, err
	}
	if err := materializeRemoteGroup(ctx, session, cfg.Files, &cfg, &provenance, projectDir); err != nil {
		return nil, err
	}
	if flowTransport {
		if err := cfg.EncodeFlowTargetMetadata(); err != nil {
			return nil, fmt.Errorf("materialize pack config: %w", err)
		}
	}
	pack, err := jsonObject(cfg)
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(in)+1)
	maps.Copy(out, in)
	out["pack"] = pack
	out["remote_sources"] = provenance
	return out, nil
}

func materializeRemoteGroup(ctx context.Context, session *remoteSession, items []string, cfg *operators.PackConfig, provenance *[]any, projectDir string) error {
	for i, raw := range items {
		if !remote.IsRemote(raw) {
			continue
		}
		result, resolution, err := session.get(ctx, raw, projectDir)
		if err != nil {
			return fmt.Errorf("source %q: %w", raw, err)
		}
		spec, err := remote.Parse(raw)
		if err != nil {
			return err
		}
		items[i] = result.Path
		cfg.TargetRoots[result.Path] = result.Root
		cfg.TargetLabels[result.Path] = "github/" + spec.Repo + "@" + result.Commit
		for _, values := range []map[string]string{cfg.TargetProfiles, cfg.TargetExcludes, cfg.TargetPrompts} {
			if value, ok := values[raw]; ok {
				values[result.Path] = value
				delete(values, raw)
			}
		}
		source := map[string]any{
			"source": raw, "repository": result.Repository, "commit": result.Commit,
			"resolution": resolution.Strategy, "resolved_ref": resolution.Ref,
		}
		if resolution.Ecosystem != "" {
			source["ecosystem"] = resolution.Ecosystem
		}
		if resolution.Package != "" {
			source["package"] = resolution.Package
		}
		if resolution.PackageVersion != "" {
			source["package_version"] = resolution.PackageVersion
		}
		if resolution.ModulePath != "" {
			source["module_path"] = resolution.ModulePath
		}
		if resolution.Version != "" {
			source["module_version"] = resolution.Version
		}
		*provenance = append(*provenance, source)
	}
	return nil
}

func hasRemoteTargets(groups ...[]string) bool {
	for _, group := range groups {
		if slices.ContainsFunc(group, remote.IsRemote) {
			return true
		}
	}
	return false
}

func validateRemoteOptions(cfg operators.PackConfig) error {
	if cfg.Changed || cfg.Modified || cfg.Staged || cfg.Since != "" || cfg.DiffOnly {
		return errors.New("remote sources cannot be combined with --changed, --modified, --staged, --since or --diff-only; these flags describe the local workspace")
	}
	return validateRemoteSpecs(cfg.Targets, cfg.Files)
}

// validateRemoteSpecs checks locator grammar only. The NFlow resolver chooses
// valid flag combinations; the materialization adapter repeats its invariants
// before performing any network I/O, including for direct Go callers.
func validateRemoteSpecs(groups ...[]string) error {
	// Selectors reserve #, ~ and @ for app-level syntax. Ref/path values
	// containing those characters must use percent escapes in the remote spec.
	for _, group := range groups {
		for _, raw := range group {
			if remote.IsRemote(raw) {
				if strings.ContainsAny(raw, "#~@") {
					return fmt.Errorf("remote source %q contains an unescaped selector delimiter", raw)
				}
				if _, err := remote.Parse(raw); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
