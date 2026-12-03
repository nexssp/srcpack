package packcmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nexssp/flow/extensions/require"

	remote "github.com/nexssp/srcpack/bundles/github_source"
)

const cargoMetadataTimeout = 15 * time.Second

// sourceVersionEntry is evidence for a GitHub repository found in local project
// metadata. Unreliable matches are retained so they can block a conflicting pin.
type sourceVersionEntry struct {
	Repo           string
	Ref            string
	Strategy       string
	Ecosystem      string
	Package        string
	PackageVersion string
	ModulePath     string
	Version        string
	Reliable       bool
}

type projectVersionSources struct {
	npm      []sourceVersionEntry
	cargo    []sourceVersionEntry
	composer []sourceVersionEntry
	nflow    []nflowRequirement
}

type nflowRequirement struct {
	Import  string
	Version string
}

type versionLookup struct {
	Entry     sourceVersionEntry
	Found     bool
	Ambiguous bool
}

func loadProjectVersionSources(ctx context.Context, projectDir string) *projectVersionSources {
	root, err := filepath.Abs(projectDir)
	if err != nil || projectDir == "" {
		return &projectVersionSources{}
	}
	return &projectVersionSources{
		npm:      loadNPMVersionSources(root),
		cargo:    loadCargoVersionSources(ctx, root),
		composer: loadComposerVersionSources(root),
		nflow:    loadNFlowRequirements(root),
	}
}

func lookupVersionEntries(entries []sourceVersionEntry, repo string) versionLookup {
	var found []sourceVersionEntry
	for i := range entries {
		entry := entries[i]
		if strings.EqualFold(entry.Repo, repo) {
			found = append(found, entry)
		}
	}
	if len(found) == 0 {
		return versionLookup{}
	}
	lookup := versionLookup{Found: true}
	for i := range found {
		entry := found[i]
		if !entry.Reliable {
			lookup.Ambiguous = true
			continue
		}
		if lookup.Entry.Ref == "" {
			lookup.Entry = entry
			continue
		}
		if lookup.Entry.Ref != entry.Ref {
			lookup.Ambiguous = true
		}
	}
	return lookup
}

func (s *remoteSession) selectVersion(ctx context.Context, projectDir string, spec remote.Spec) (remoteResolution, bool) {
	modules, moduleGraphOK := s.loadGoModules(ctx, projectDir)
	var candidates []sourceVersionEntry
	goFallback := remoteResolution{Strategy: "default-branch", Ref: "HEAD"}
	if moduleGraphOK {
		if selection, ok := resolveGoModule(spec, modules); ok {
			if selection.Ref != "" {
				candidates = append(candidates, sourceVersionEntry{
					Repo: spec.Repo, Ref: selection.Ref, Strategy: "go-module", Ecosystem: "go",
					Package: selection.ModulePath, ModulePath: selection.ModulePath, Version: selection.Version,
					Reliable: true,
				})
			} else {
				goFallback.ModulePath = selection.ModulePath
				goFallback.Version = selection.Version
				goFallback.Ecosystem = "go"
			}
		}
	}

	sources := s.versionSourcesFor(ctx, projectDir)
	ambiguous := false
	for _, entries := range [][]sourceVersionEntry{sources.npm, sources.cargo, sources.composer} {
		lookup := lookupVersionEntries(entries, spec.Repo)
		ambiguous = ambiguous || lookup.Ambiguous
		if lookup.Entry.Reliable {
			candidates = append(candidates, lookup.Entry)
		}
	}
	nflow := resolveNFlowRequirements(spec, sources.nflow, modules, moduleGraphOK)
	ambiguous = ambiguous || nflow.Ambiguous
	if nflow.Entry.Reliable {
		candidates = append(candidates, nflow.Entry)
	}
	if ambiguous {
		return goFallback, false
	}

	byRef := make(map[string]sourceVersionEntry, len(candidates))
	for i := range candidates {
		candidate := candidates[i]
		byRef[candidate.Ref] = candidate
	}
	if len(byRef) != 1 {
		return goFallback, false
	}
	for ref := range byRef {
		candidate := byRef[ref]
		return remoteResolution{
			Strategy: candidate.Strategy, Ref: candidate.Ref, ModulePath: candidate.ModulePath,
			Version: candidate.Version, Ecosystem: candidate.Ecosystem, Package: candidate.Package,
			PackageVersion: candidate.PackageVersion,
		}, true
	}
	return goFallback, false
}

func (s *remoteSession) versionSourcesFor(ctx context.Context, projectDir string) *projectVersionSources {
	if s.versionSources == nil {
		s.versionSources = make(map[string]*projectVersionSources)
	}
	if projectDir == "" {
		return &projectVersionSources{}
	}
	root, err := filepath.Abs(projectDir)
	if err != nil {
		return &projectVersionSources{}
	}
	key := filepath.Clean(root)
	if sources, ok := s.versionSources[key]; ok {
		return sources
	}
	sources := loadProjectVersionSources(ctx, key)
	s.versionSources[key] = sources
	return sources
}

func loadNPMVersionSources(root string) []sourceVersionEntry {
	lockPath := filepath.Join(root, "package-lock.json")
	if _, err := os.Stat(lockPath); err == nil {
		data, err := os.ReadFile(lockPath)
		if err != nil {
			return nil
		}
		var lock npmLockFile
		if json.Unmarshal(data, &lock) != nil {
			return nil
		}
		entries := make([]sourceVersionEntry, 0)
		for key, pkg := range lock.Packages {
			if entry, ok := npmResolvedEntry(pkg.Resolved, key, pkg.Version); ok {
				entries = append(entries, entry)
			}
		}
		collectNPMLockDependencies(lock.Dependencies, "", &entries)
		return entries
	}

	data, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return nil
	}
	var manifest npmManifest
	if json.Unmarshal(data, &manifest) != nil {
		return nil
	}
	entries := make([]sourceVersionEntry, 0)
	for _, section := range []map[string]string{manifest.Dependencies, manifest.DevDependencies, manifest.OptionalDependencies, manifest.PeerDependencies} {
		for name, raw := range section {
			repo, ref, matched := parseGitHubSource(raw)
			if !matched {
				continue
			}
			entry := sourceVersionEntry{Repo: repo, Strategy: "npm-manifest", Ecosystem: "npm", Package: name}
			entry.Ref, entry.Reliable = stableManifestRef(ref)
			entries = append(entries, entry)
		}
	}
	return entries
}

type npmLockFile struct {
	Packages     map[string]npmLockPackage    `json:"packages"`
	Dependencies map[string]npmLockDependency `json:"dependencies"`
}

type npmLockPackage struct {
	Version  string `json:"version"`
	Resolved string `json:"resolved"`
}

type npmLockDependency struct {
	Version      string                       `json:"version"`
	Resolved     string                       `json:"resolved"`
	Dependencies map[string]npmLockDependency `json:"dependencies"`
}

type npmManifest struct {
	Dependencies         map[string]string `json:"dependencies"`
	DevDependencies      map[string]string `json:"devDependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
	PeerDependencies     map[string]string `json:"peerDependencies"`
}

func npmResolvedEntry(raw, packageName, version string) (sourceVersionEntry, bool) {
	repo, ref, matched := parseGitHubSource(raw)
	if !matched {
		return sourceVersionEntry{}, false
	}
	entry := sourceVersionEntry{Repo: repo, Strategy: "npm-lock", Ecosystem: "npm", Package: packageName, PackageVersion: version}
	entry.Ref, entry.Reliable = commitRef(ref)
	return entry, true
}

func collectNPMLockDependencies(dependencies map[string]npmLockDependency, parent string, entries *[]sourceVersionEntry) {
	for name, dep := range dependencies {
		packageName := name
		if parent != "" {
			packageName = parent + "/" + name
		}
		if entry, ok := npmResolvedEntry(dep.Resolved, packageName, dep.Version); ok {
			*entries = append(*entries, entry)
		}
		collectNPMLockDependencies(dep.Dependencies, packageName, entries)
	}
}

func loadCargoVersionSources(ctx context.Context, root string) []sourceVersionEntry {
	manifestPath := filepath.Join(root, "Cargo.toml")
	lockPath := filepath.Join(root, "Cargo.lock")
	if !isFile(manifestPath) || !isFile(lockPath) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, cargoMetadataTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cargo", "metadata", "--locked", "--offline", "--format-version", "1", "--manifest-path", manifestPath)
	cmd.Dir = root
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil
	}
	var stderr limitedBuffer
	stderr.limit = 8 << 10
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil
	}
	var metadata cargoMetadata
	decodeErr := json.NewDecoder(stdout).Decode(&metadata)
	waitErr := cmd.Wait()
	if decodeErr != nil || waitErr != nil || ctx.Err() != nil {
		return nil
	}
	return cargoMetadataEntries(metadata)
}

func cargoMetadataEntries(metadata cargoMetadata) []sourceVersionEntry {
	entries := make([]sourceVersionEntry, 0)
	for _, pkg := range metadata.Packages {
		if pkg.Source == "" {
			continue
		}
		repo, ref, matched := parseGitHubSource(pkg.Source)
		if !matched {
			continue
		}
		entry := sourceVersionEntry{Repo: repo, Strategy: "cargo-lock", Ecosystem: "rust", Package: pkg.Name, PackageVersion: pkg.Version}
		entry.Ref, entry.Reliable = commitRef(ref)
		entries = append(entries, entry)
	}
	return entries
}

type cargoMetadata struct {
	Packages []struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Source  string `json:"source"`
	} `json:"packages"`
}

func loadComposerVersionSources(root string) []sourceVersionEntry {
	data, err := os.ReadFile(filepath.Join(root, "composer.lock"))
	if err != nil {
		return nil
	}
	var lock composerLockFile
	if json.Unmarshal(data, &lock) != nil {
		return nil
	}
	entries := make([]sourceVersionEntry, 0)
	for _, packages := range [][]composerLockPackage{lock.Packages, lock.PackagesDev} {
		for _, pkg := range packages {
			if pkg.Source.Type != "git" {
				continue
			}
			repo, _, matched := parseGitHubSource(pkg.Source.URL)
			if !matched {
				continue
			}
			entry := sourceVersionEntry{Repo: repo, Strategy: "composer-lock", Ecosystem: "php", Package: pkg.Name, PackageVersion: pkg.Version}
			entry.Ref, entry.Reliable = commitRef(pkg.Source.Reference)
			entries = append(entries, entry)
		}
	}
	return entries
}

type composerLockFile struct {
	Packages    []composerLockPackage `json:"packages"`
	PackagesDev []composerLockPackage `json:"packages-dev"`
}

type composerLockPackage struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Source  struct {
		Type      string `json:"type"`
		URL       string `json:"url"`
		Reference string `json:"reference"`
	} `json:"source"`
}

func parseGitHubSource(raw string) (repo, ref string, matched bool) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "git+")
	if value, hasScheme := strings.CutPrefix(raw, "github:"); hasScheme {
		base, fragment, _ := strings.Cut(value, "#")
		return normalizedGitHubRepo(base), fragment, normalizedGitHubRepo(base) != ""
	}
	if strings.HasPrefix(raw, "git@github.com:") {
		base, fragment, _ := strings.Cut(raw, "#")
		return normalizedGitHubRepo(strings.TrimPrefix(base, "git@github.com:")), fragment, normalizedGitHubRepo(strings.TrimPrefix(base, "git@github.com:")) != ""
	}
	parsed, err := url.Parse(raw)
	if err == nil && parsed.Scheme != "" && strings.EqualFold(parsed.Hostname(), "github.com") {
		repo = normalizedGitHubRepo(parsed.Path)
		return repo, parsed.Fragment, repo != ""
	}
	if parsed == nil || parsed.Scheme == "" {
		base, fragment, hasFragment := strings.Cut(raw, "#")
		if strings.HasPrefix(base, "@") || (!hasFragment && !strings.HasPrefix(raw, "github:")) {
			return "", "", false
		}
		repo = normalizedGitHubRepo(base)
		return repo, fragment, repo != ""
	}
	return "", "", false
}

func normalizedGitHubRepo(path string) string {
	path = strings.TrimPrefix(path, "/")
	path = strings.TrimSuffix(path, ".git")
	parts := strings.Split(path, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	repo := strings.ToLower(parts[0] + "/" + parts[1])
	if _, err := remote.Parse("github:" + repo); err != nil {
		return ""
	}
	return repo
}

func commitRef(ref string) (string, bool) {
	if len(ref) != 40 && len(ref) != 64 {
		return "", false
	}
	if _, err := hex.DecodeString(ref); err != nil {
		return "", false
	}
	return strings.ToLower(ref), true
}

func stableManifestRef(ref string) (string, bool) {
	if commit, ok := commitRef(ref); ok {
		return commit, true
	}
	if strings.HasPrefix(ref, "refs/tags/") {
		raw := "github:owner/repo?ref=" + url.QueryEscape(ref)
		if _, err := remote.Parse(raw); err == nil {
			return ref, true
		}
	}
	return "", false
}

func loadNFlowRequirements(root string) (requirements []nflowRequirement) {
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		return []nflowRequirement{}
	}
	defer func() {
		if closeErr := rootFS.Close(); closeErr != nil {
			requirements = []nflowRequirement{}
		}
	}()
	walkErr := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		return collectNFlowFile(rootFS, root, path, entry, walkErr, &requirements)
	})
	if walkErr != nil {
		return []nflowRequirement{}
	}
	return requirements
}

func collectNFlowFile(rootFS *os.Root, root, path string, entry os.DirEntry, walkErr error, requirements *[]nflowRequirement) error {
	if walkErr != nil {
		return walkErr
	}
	if entry.IsDir() {
		if path != root && skipVersionSourceDirectory(entry.Name()) {
			return filepath.SkipDir
		}
		return nil
	}
	if !strings.EqualFold(filepath.Ext(entry.Name()), ".nflow") {
		return nil
	}
	info, err := entry.Info()
	if err != nil {
		return err
	}
	if info.Size() > 1<<20 {
		return nil
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	file, err := rootFS.Open(relative)
	if err != nil {
		return err
	}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		if req, ok := parseNFlowRequirementLine(scanner.Text(), path, lineNumber); ok {
			*requirements = append(*requirements, req)
		}
	}
	scanErr := scanner.Err()
	closeErr := file.Close()
	if scanErr != nil {
		return scanErr
	}
	if closeErr != nil {
		return closeErr
	}
	return nil
}

func parseNFlowRequirementLine(raw, path string, lineNumber int) (nflowRequirement, bool) {
	line := strings.TrimSpace(raw)
	if !strings.HasPrefix(line, "@require") || len(line) == len("@require") || !isSpace(line[len("@require")]) {
		return nflowRequirement{}, false
	}
	spec := requirementSpecFromLine(line)
	if spec == "" {
		return nflowRequirement{}, false
	}
	req, err := require.Parse(spec, filepath.Dir(path), nil, path, lineNumber)
	if err != nil || !strings.HasPrefix(strings.ToLower(req.Import), "github.com/") {
		return nflowRequirement{}, false
	}
	return nflowRequirement{Import: req.Import, Version: req.Version}, true
}

func requirementSpecFromLine(line string) string {
	spec := strings.TrimSpace(strings.TrimPrefix(line, "@require"))
	var quote rune
	for i, r := range spec {
		if quote != 0 {
			if r == quote {
				quote = 0
			}
			continue
		}
		if r == '\'' || r == '"' {
			quote = r
			continue
		}
		if r == '{' {
			return strings.TrimSpace(spec[:i])
		}
	}
	return spec
}

func skipVersionSourceDirectory(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch strings.ToLower(name) {
	case "node_modules", "vendor", "target", "dist", "build", "coverage", ".cache":
		return true
	default:
		return false
	}
}

func isSpace(r byte) bool { return r == ' ' || r == '\t' || r == '\r' || r == '\n' }

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// limitedBuffer bounds captured Cargo diagnostics; metadata itself is decoded
// from a pipe so a large dependency graph is not duplicated in memory.
type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	n := len(data)
	if b.limit <= 0 {
		return n, nil
	}
	if b.Len() < b.limit {
		remaining := b.limit - b.Len()
		if len(data) > remaining {
			data = data[:remaining]
		}
		_, _ = b.Buffer.Write(data)
	}
	return n, nil
}

func resolveNFlowRequirements(spec remote.Spec, requirements []nflowRequirement, modules []goModule, moduleGraphOK bool) versionLookup {
	lookup := versionLookup{}
	for i := range requirements {
		req := requirements[i]
		if !nflowImportMatchesRepository(req.Import, spec.Repo) {
			continue
		}
		lookup.Found = true
		entry, ok := nflowRequirementEntry(spec, req, modules, moduleGraphOK)
		if !ok {
			lookup.Ambiguous = true
			continue
		}
		if lookup.Entry.Ref == "" {
			lookup.Entry = entry
		} else if lookup.Entry.Ref != entry.Ref {
			lookup.Ambiguous = true
		}
	}
	return lookup
}

func nflowImportMatchesRepository(importPath, repo string) bool {
	base := "github.com/" + strings.ToLower(repo)
	importPath = strings.ToLower(importPath)
	return importPath == base || strings.HasPrefix(importPath, base+"/")
}

func nflowRequirementEntry(spec remote.Spec, req nflowRequirement, modules []goModule, moduleGraphOK bool) (sourceVersionEntry, bool) {
	ref := nflowRequirementRef(spec, req, modules, moduleGraphOK)
	if ref == "" {
		return sourceVersionEntry{}, false
	}
	return sourceVersionEntry{
		Repo: spec.Repo, Ref: ref, Strategy: "nflow-require", Ecosystem: "nflow",
		Package: req.Import, ModulePath: req.Import, Version: req.Version, Reliable: true,
	}, true
}

func nflowRequirementRef(spec remote.Spec, req nflowRequirement, modules []goModule, moduleGraphOK bool) string {
	base := "github.com/" + strings.ToLower(spec.Repo)
	if strings.EqualFold(req.Import, base) {
		if !moduleGraphOK {
			ref, _ := moduleGitRef(req.Version, "", "")
			return ref
		}
		for i := range modules {
			item := modules[i]
			if !strings.EqualFold(item.Path, req.Import) {
				continue
			}
			if item.Main || item.Replace != nil || item.Version != req.Version {
				return ""
			}
			ref, _ := moduleGitRef(req.Version, "", "")
			return ref
		}
		return ""
	}
	if !moduleGraphOK {
		return ""
	}
	selected, ok := resolveGoModule(spec, modules)
	if !ok || selected.Version != req.Version || !goModuleContainsImport(selected.ModulePath, req.Import) {
		return ""
	}
	for i := range modules {
		item := modules[i]
		if item.Path != selected.ModulePath || item.Main || item.Replace != nil {
			continue
		}
		candidate, valid := moduleCandidate(item, spec.Repo)
		if !valid || !goModuleContainsImport(item.Path, req.Import) {
			return ""
		}
		ref, _ := moduleGitRef(req.Version, candidate.pathMajor, candidate.dir)
		return ref
	}
	return ""
}

func goModuleContainsImport(modulePath, importPath string) bool {
	return strings.EqualFold(modulePath, importPath) || strings.HasPrefix(strings.ToLower(importPath), strings.ToLower(modulePath)+"/")
}
