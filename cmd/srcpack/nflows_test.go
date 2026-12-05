package main

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nexssp/flow/compiler"
	"github.com/nexssp/flow/extensions/schema"
	"github.com/nexssp/flow/native"
	"github.com/nexssp/flow/runner"
	"github.com/nexssp/kernel/xtest/ktest"

	"github.com/nexssp/srcpack/nexssflow"
	"github.com/nexssp/srcpack/nflows"
)

func TestSrcpackNflowDeclaresIncludedCommandSchemas(t *testing.T) {
	t.Parallel()

	source, err := nflows.FS.ReadFile("srcpack.nflow")
	ktest.RequireNoError(t, err)

	bundles := native.Bundles()
	//nolint:staticcheck // This test preserves compatibility for existing aggregate-bundle hosts.
	bundles = append(bundles, nexssflow.FullBundle(nil))
	cfg, err := runner.BuildConfig(bundles)
	ktest.RequireNoError(t, err)

	ctx := compiler.WithSourceLoader(context.Background(), nflows.Loader())
	prepared, err := compiler.PrepareSource(
		ctx,
		cfg.Directives,
		string(source),
		"srcpack.nflow",
		cfg.CompileOpts...,
	)
	ktest.RequireNoError(t, err)

	meta := prepared.Metadata()
	ktest.RequireEqual(t, len(schema.SchemasFromMap(meta)), 0)
	imports := make(map[string]compiler.SourceImport)
	for _, imported := range compiler.SourceImports(meta) {
		imports[imported.Namespace] = imported
	}

	commands := []struct {
		namespace string
		pipeline  string
		route     string
		schema    string
	}{
		{"init", "init", "init:", "InitInput"},
		{"pack", "pack", "pack|p:", "PackInput"},
		{"tree", "tree", "tree:", "TreeInput"},
		{"update", "update", "update|up|run-all:", "UpdateInput"},
		{"config", "config", "config:", "ConfigInput"},
		{"manage", "target", "target:", "ManageInput"},
		{"manage", "prompt", "prompt:", "ManageInput"},
		{"manage", "profile", "profile:", "ManageInput"},
		{"manage", "editor", "editor:", "ManageInput"},
		{"manage", "view", "view:", "ManageInput"},
		{"system", "dashboard", "dashboard:", "EmptyInput"},
		{"system", "usage", "usage|help:", "EmptyInput"},
		{"system", "version", "version|--version:", "EmptyInput"},
		{"system", "list", "list|profiles:", "EmptyInput"},
		{"system", "info", "info:", "InfoInput"},
		{"system", "clean", "clean:", "CleanInput"},
		{"system", "doctor", "doctor|validate:", "EmptyInput"},
		{"system", "types", "types|type-list:", "EmptyInput"},
		{"system", "health", "health:", "EmptyInput"},
		{"system", "demo", "demo:", "EmptyInput"},
		{"system", "cookbook", "cookbook:", "CookbookInput"},
		{"system", "skill", "skill:", "EmptyInput"},
		{"system", "find", "find:", "FindInput"},
	}
	for _, command := range commands {
		imported, ok := imports[command.namespace]
		ktest.RequireCondition(t, ok, "command module %q is not imported", command.namespace)
		moduleMeta := imported.Source.Metadata()
		pipelines, ok := moduleMeta["pipelines"].(map[string]string)
		ktest.RequireCondition(t, ok, "module %q pipelines is %T", command.namespace, moduleMeta["pipelines"])
		ktest.RequireCondition(t, pipelines[command.pipeline] != "", "module %q lacks pipeline %q", command.namespace, command.pipeline)
		modifiers, _ := moduleMeta["pipeline_modifiers"].(map[string][]string)
		pipelineModifiers := modifiers[command.pipeline]
		ktest.RequireCondition(t, hasModifierPrefix(pipelineModifiers, "cli="+command.route),
			"%s.%s lacks its CLI route; got %v", command.namespace, command.pipeline, pipelineModifiers)
		ktest.RequireCondition(t, hasModifierPrefix(pipelineModifiers, "request-schema="+command.schema),
			"%s.%s lacks its local request schema; got %v", command.namespace, command.pipeline, pipelineModifiers)
		findSchema(t, schema.SchemasFromMap(moduleMeta), command.schema)
	}
	packImported, ok := imports["pack"]
	ktest.RequireCondition(t, ok, "pack command module is not imported")
	if !ok {
		return
	}
	packMetadata := packImported.Source.Metadata()
	packModifiers, ok := packMetadata["pipeline_modifiers"].(map[string][]string)
	ktest.RequireCondition(t, ok, "pack pipeline modifiers are %T", packMetadata["pipeline_modifiers"])
	if !ok {
		return
	}
	packRoute := packModifiers["pack"]
	ktest.RequireCondition(t, hasModifierPrefix(packRoute, "cli-root="), "pack.pack must own the selector-first default route; got %v", packRoute)

	packMeta := imports["pack"].Source.Metadata()
	packSchemas := schema.SchemasFromMap(packMeta)
	commonSchema := findSchema(t, packSchemas, "CommonFlags")
	ktest.RequireEqual(t, len(commonSchema.Fields), 3)
	packSchema := findSchema(t, packSchemas, "PackInput")
	names := make([]string, len(packSchema.Fields))
	for i, field := range packSchema.Fields {
		names[i] = field.JSONName
	}
	for _, want := range []string{
		"json", "quiet", "verbose",
		"targets", "source_mode", "files", "ext", "only_sig", "include_config", "output", "plan", "max_tokens", "max_files",
	} {
		ktest.RequireCondition(t, slices.Contains(names, want), "PackInput lacks %q; got %v", want, names)
	}
	ktest.RequireEqual(t, names[:3], []string{"json", "quiet", "verbose"})

	treeSchema := findSchema(t, schema.SchemasFromMap(imports["tree"].Source.Metadata()), "TreeInput")
	packFields := schemaFieldsWithoutPositions(packSchema.Fields)
	treeFields := schemaFieldsWithoutPositions(treeSchema.Fields)
	if len(packFields) != len(treeFields) {
		t.Fatalf("TreeInput field count differs from PackInput: pack=%d tree=%d", len(packFields), len(treeFields))
	}
	for i := range packFields {
		if packFields[i].JSONName != treeFields[i].JSONName {
			t.Fatalf("TreeInput field %d differs from PackInput: pack=%q tree=%q", i, packFields[i].JSONName, treeFields[i].JSONName)
		}
		if packFields[i].JSONName != "output" {
			continue
		}
		ktest.RequireEqual(t, treeFields[i].Tags["usage"], "tree report path (default: _srcpack/tree.md; - for stdout)")
		tags := maps.Clone(treeFields[i].Tags)
		tags["usage"] = packFields[i].Tags["usage"]
		treeFields[i].Tags = tags
	}
	ktest.RequireCondition(t, reflect.DeepEqual(packFields, treeFields),
		"TreeInput must preserve the PackInput CLI contract through schema embedding: pack=%#v tree=%#v", packSchema.Fields, treeSchema.Fields)
}

func findSchema(tb testing.TB, schemas []schema.Schema, name string) schema.Schema {
	tb.Helper()
	for _, s := range schemas {
		if s.Name == name {
			return s
		}
	}
	tb.Fatalf("schema %q not declared", name)
	return schema.Schema{}
}

func schemaFieldsWithoutPositions(fields []schema.Field) []schema.Field {
	cloned := slices.Clone(fields)
	for i := range cloned {
		cloned[i].Position = compiler.Position{}
	}
	return cloned
}

func hasModifierPrefix(modifiers []string, prefix string) bool {
	for _, m := range modifiers {
		if strings.HasPrefix(m, prefix) {
			return true
		}
	}
	return false
}

func TestRunEntrypoint_AdministrativeCommandHandledByNFlow(t *testing.T) {
	t.Parallel()
	handled, err := runEntrypoint(context.Background(), []string{"help"})
	ktest.RequireNoError(t, err)
	ktest.RequireCondition(t, handled, "administrative commands must execute through NFlow")
}

func TestRunEntrypoint_FlagFirstHandled(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{"main.go": "package main\n"})
	t.Chdir(root)
	handled, err := runEntrypoint(context.Background(), []string{"--target", ".", "--output", "out.md", "--quiet"})
	ktest.RequireNoError(t, err)
	ktest.RequireCondition(t, handled, "flag-first argv must execute the root pipeline")
	_, err = os.Stat("out.md")
	ktest.RequireNoError(t, err)
}

func TestRunEntrypoint_PackCommandRoutesToPipeline(t *testing.T) {
	root := t.TempDir()
	ktest.RequireNoError(t, os.WriteFile(
		filepath.Join(root, "main.go"),
		[]byte("package main\n\nfunc Hello() string { return \"hi\" }\n"),
		0o600,
	))

	t.Chdir(root)

	handled, err := runEntrypoint(context.Background(), []string{
		"pack", "--target", ".", "--only-sig", "--output", "out.md",
	})
	ktest.RequireNoError(t, err)
	ktest.RequireCondition(t, handled, "pack must be routed by the entrypoint host")

	content, err := os.ReadFile(filepath.Join(root, "out.md"))
	ktest.RequireNoError(t, err)
	ktest.RequireStringContains(t, string(content), "func Hello() string")
	ktest.RequireStringNotContains(t, string(content), `return "hi"`)
}

func TestRunEntrypointValidatesSourceModeCLIFlag(t *testing.T) {
	root := t.TempDir()
	ktest.RequireNoError(t, os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o600))
	t.Chdir(root)

	handled, err := runEntrypoint(context.Background(), []string{
		"pack", "--target", ".", "--source-mode", "nearby", "--no-copy", "--quiet",
	})
	ktest.RequireCondition(t, handled, "source-mode validation must run through the NFlow CLI")
	ktest.RequireErrorContains(t, err, "source_mode must be auto, local, or remote")
}

func TestRunEntrypointPackMaxTokensStopsBeforeWritingOutput(t *testing.T) {
	root := t.TempDir()
	const totalSelectionBytes = 20_000_000
	const firstAcceptedFileBytes = 3_500_000
	fileNames := []string{"00-first.txt", "01-over-limit.txt", "02-later.txt", "03-later.txt", "04-later.txt"}
	remainingFileBytes := (totalSelectionBytes - firstAcceptedFileBytes) / (len(fileNames) - 1)
	for i, name := range fileNames {
		size := remainingFileBytes
		if i == 0 {
			size = firstAcceptedFileBytes
		}
		content := strings.Repeat("x", size)
		ktest.RequireNoError(t, os.WriteFile(filepath.Join(root, name), []byte(content), 0o600))
	}
	t.Chdir(root)

	handled, runErr := runEntrypoint(context.Background(), []string{
		"pack", "--target", ".", "--output", "out.md", "--no-copy", "--quiet",
	})
	ktest.RequireCondition(t, handled, "pack with the default token limit must execute through the entrypoint host")
	ktest.RequireCondition(t, runErr != nil, "pack unexpectedly accepted a 20,000,000-byte selection")
	ktest.RequireErrorContains(t, runErr, "selection is estimated at ~")
	ktest.RequireErrorContains(t, runErr, "--max-tokens=1100000")
	ktest.RequireErrorContains(t, runErr, "narrow the selector or raise --max-tokens")
	var stderr bytes.Buffer
	writeCLIError(&stderr, runErr, false)
	if got := stderr.String(); !strings.HasPrefix(got, "srcpack: selection is estimated at ~") || strings.Count(got, "\n") != 1 || strings.Contains(got, "execution failed") {
		t.Fatalf("20 MB token-limit diagnostic is not a single actionable line: %s", got)
	}
	if _, statErr := os.Stat(filepath.Join(root, "out.md")); !os.IsNotExist(statErr) {
		t.Fatalf("output file stat error = %v, want no output file", statErr)
	}
}

func TestRunEntrypointPackEnforcesDefaultFileLimit(t *testing.T) {
	const fileLimit = 4096
	const bytesPerFile = 8 // Keep the selection below the separate default token ceiling.
	for _, test := range []struct {
		name      string
		fileCount int
		wantError bool
	}{
		{name: "at limit", fileCount: fileLimit},
		{name: "over limit", fileCount: fileLimit + 1, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			content := strings.Repeat("x", bytesPerFile)
			for i := range test.fileCount {
				path := filepath.Join(root, fmt.Sprintf("file-%04d.txt", i))
				ktest.RequireNoError(t, os.WriteFile(path, []byte(content), 0o600))
			}
			t.Chdir(root)

			handled, runErr := runEntrypoint(context.Background(), []string{
				"pack", "--target", ".", "--output", "out.md", "--no-copy", "--quiet",
			})
			ktest.RequireCondition(t, handled, "pack with the default file limit must execute through the entrypoint host")
			if !test.wantError {
				ktest.RequireNoError(t, runErr)
				if _, statErr := os.Stat(filepath.Join(root, "out.md")); statErr != nil {
					t.Fatalf("output file stat error = %v, want an output file", statErr)
				}
				return
			}

			limitMessage := fmt.Sprintf("selection exceeds --max-files=%d; narrow the selector or raise --max-files", fileLimit)
			ktest.RequireCondition(t, runErr != nil, "pack unexpectedly accepted %d small source files", test.fileCount)
			ktest.RequireErrorContains(t, runErr, limitMessage)
			var stderr bytes.Buffer
			writeCLIError(&stderr, runErr, false)
			if got := stderr.String(); !strings.HasPrefix(got, "srcpack: "+limitMessage) || strings.Count(got, "\n") != 1 {
				t.Fatalf("file-limit diagnostic is not a single actionable line: %s", got)
			}
			if _, statErr := os.Stat(filepath.Join(root, "out.md")); !os.IsNotExist(statErr) {
				t.Fatalf("output file stat error = %v, want no output file", statErr)
			}
		})
	}
}

func TestRunEntrypointPackAndTreeHonorMaxFilesOverride(t *testing.T) {
	for _, command := range []string{"pack", "tree"} {
		t.Run(command, func(t *testing.T) {
			root := t.TempDir()
			for i := range 4 {
				path := filepath.Join(root, fmt.Sprintf("file-%02d.go", i))
				ktest.RequireNoError(t, os.WriteFile(path, []byte("package p\n"), 0o600))
			}
			t.Chdir(root)

			handled, runErr := runEntrypoint(context.Background(), []string{
				command, "--target", ".", "--max-files", "3", "--output", "out.md", "--no-copy", "--quiet",
			})
			ktest.RequireCondition(t, handled, "%s with --max-files must execute through the entrypoint host", command)
			limitMessage := "selection exceeds --max-files=3; narrow the selector or raise --max-files"
			ktest.RequireErrorContains(t, runErr, limitMessage)
			var stderr bytes.Buffer
			writeCLIError(&stderr, runErr, false)
			if got := stderr.String(); !strings.HasPrefix(got, "srcpack: "+limitMessage) || strings.Count(got, "\n") != 1 {
				t.Fatalf("%s max-files diagnostic is not a single actionable line: %s", command, got)
			}
			if _, statErr := os.Stat(filepath.Join(root, "out.md")); !os.IsNotExist(statErr) {
				t.Fatalf("output file stat error = %v, want no output file", statErr)
			}
		})
	}
}

func TestRunEntrypointPackUsesRepoChangedPaths(t *testing.T) {
	root := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
		}
	}
	ktest.RequireNoError(t, os.WriteFile(filepath.Join(root, "changed.go"), []byte("package changed\nfunc Changed() { println(\"changed-marker\") }\n"), 0o600))
	ktest.RequireNoError(t, os.WriteFile(filepath.Join(root, "untouched.go"), []byte("package changed\nfunc Untouched() { println(\"untouched-marker\") }\n"), 0o600))
	runGit("init", "-q")
	runGit("config", "user.email", "srcpack-test@example.invalid")
	runGit("config", "user.name", "Srcpack Test")
	runGit("add", "-A")
	runGit("commit", "-qm", "base")
	ktest.RequireNoError(t, os.WriteFile(filepath.Join(root, "changed.go"), []byte("package changed\nfunc Changed() { println(\"changed-marker\") }\n// modified\n"), 0o600))
	t.Chdir(root)

	handled, err := runEntrypoint(context.Background(), []string{
		"pack", "--target", ".", "--modified", "--output", "out.md", "--no-copy", "--quiet",
	})
	ktest.RequireNoError(t, err)
	ktest.RequireCondition(t, handled, "pack with --modified must execute through the NFlow Repo capability")
	content, err := os.ReadFile(filepath.Join(root, "out.md"))
	ktest.RequireNoError(t, err)
	ktest.RequireStringContains(t, string(content), "## changed.go")
	ktest.RequireStringNotContains(t, string(content), "## untouched.go")
}

func TestRunEntrypointStateOnlyChangedDoesNotRequireGitRepo(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{"main.go": "package main\nfunc Main() {}\n"})
	t.Chdir(root)

	handled, err := runEntrypoint(context.Background(), []string{
		"pack", "--target", ".", "--changed", "--output", "out.md", "--no-copy", "--quiet",
	})
	ktest.RequireNoError(t, err)
	ktest.RequireCondition(t, handled, "state-only --changed must execute without Repo Git filtering")
	_, err = os.Stat(filepath.Join(root, "out.md"))
	ktest.RequireNoError(t, err)
}
