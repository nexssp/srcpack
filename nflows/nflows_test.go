package nflows_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexssp/flow/compiler"
	"github.com/nexssp/flow/native"
	"github.com/nexssp/flow/runner"
	"github.com/nexssp/kernel/xtest/ktest"

	_ "github.com/nexssp/srcpack/bundles/config_cli"
	"github.com/nexssp/srcpack/bundles/document"
	_ "github.com/nexssp/srcpack/bundles/init"
	_ "github.com/nexssp/srcpack/bundles/manage"
	_ "github.com/nexssp/srcpack/bundles/pack"
	_ "github.com/nexssp/srcpack/bundles/system"
	_ "github.com/nexssp/srcpack/bundles/update"
	_ "github.com/nexssp/srcpack/nexssflow"
	nflows "github.com/nexssp/srcpack/nflows"
)

func TestFilesystemIncludesMatchCopyableRepositoryLayout(t *testing.T) {
	cwd, err := os.Getwd()
	ktest.RequireNoError(t, err)
	source, err := nflows.FS.ReadFile("srcpack.nflow")
	ktest.RequireNoError(t, err)
	cfg, err := runner.BuildConfig(native.Bundles())
	ktest.RequireNoError(t, err)
	// Checked-in source is trusted and intentionally includes sibling modules.
	ctx := compiler.WithTrustedFilesystemIncludes(context.Background())
	prepared, err := compiler.PrepareSource(ctx, cfg.Directives, string(source), filepath.Join(cwd, "srcpack.nflow"), cfg.CompileOpts...)
	ktest.RequireNoError(t, err)
	ktest.RequireCondition(t, prepared.Metadata()["pipelines"] != nil, "filesystem source did not expose declared pipelines")
}

func TestEmbeddedLoaderNamespaces(t *testing.T) {
	root := t.TempDir()
	loader := nflows.Loader()
	from := filepath.Join(root, "srcpack.nflow")
	data, identity, err := loader.Load(from, filepath.Join(root, "bundles", "document", "document.nflow"))
	ktest.RequireNoError(t, err)
	want, err := document.FS.ReadFile("document.nflow")
	ktest.RequireNoError(t, err)
	ktest.RequireEqual(t, string(data), string(want))
	ktest.RequireEqual(t, identity, "bundles/document/document.nflow")
	data, identity, err = loader.Load("bundles/init/init.nflow", "schema.nflow")
	ktest.RequireNoError(t, err)
	ktest.RequireEqual(t, identity, "bundles/init/schema.nflow")
	ktest.RequireCondition(t, strings.Contains(string(data), "InitInput"), "command sibling schema was not loaded")
	data, identity, err = loader.Load("bundles/config_views/config_views.nflow", "../crud/crud.nflow")
	ktest.RequireNoError(t, err)
	ktest.RequireEqual(t, identity, "bundles/crud/crud.nflow")
	ktest.RequireCondition(t, len(data) > 0, "bundle-relative CRUD module was empty")
	_, _, err = loader.Load("bundles/init/init.nflow", "models.nflow")
	ktest.RequireCondition(t, err != nil, "command include must not alias a flat NFlow basename")
	_, _, err = loader.Load(from, filepath.Join(root, "pack.nflow"))
	ktest.RequireCondition(t, err != nil, "obsolete flat pack source must not be embedded")
	data, identity, err = loader.Load(from, "bundles/pack/pack.nflow")
	ktest.RequireNoError(t, err)
	ktest.RequireEqual(t, identity, "bundles/pack/pack.nflow")
	ktest.RequireCondition(t, strings.Contains(string(data), "pack_workflow.pipeline.pack_execute"), "production pack must use the shared workflow")
	for _, target := range []string{filepath.Join(root, "nested", "pack.nflow"), filepath.Join(root, "bundles", "other", "document.nflow")} {
		_, _, err := loader.Load(from, target)
		ktest.RequireCondition(t, err != nil, "unknown namespace must not alias an embedded basename")
	}
	_, _, err = loader.Load(from, filepath.Join(root, "missing.nflow"))
	ktest.RequireCondition(t, err != nil, "missing source must fail")
}

func TestProductionUsesNFlowFormattingAndSingleRoot(t *testing.T) {
	for _, name := range []string{"bundles/pack/pack.nflow", "bundles/tree/tree.nflow"} {
		data, identity, err := nflows.Loader().Load("srcpack.nflow", name)
		ktest.RequireNoError(t, err)
		ktest.RequireEqual(t, identity, name)
		ktest.RequireCondition(t, !strings.Contains(string(data), "srcpack.render"), "production %s must not invoke the legacy renderer", name)
		ktest.RequireCondition(t, strings.Contains(string(data), "pack_workflow.pipeline.pack_execute"), "production %s must use the shared pack workflow", name)
	}
	workflow, _, err := nflows.Loader().Load("bundles/pack/pack.nflow", "pack_workflow.nflow")
	ktest.RequireNoError(t, err)
	ktest.RequireCondition(t, strings.Contains(string(workflow), "render.pipeline.render_document_input_pipeline"), "production pack workflow must use the shared NFlow input-and-render pipeline")
	data, err := nflows.FS.ReadFile("srcpack.nflow")
	ktest.RequireNoError(t, err)
	ktest.RequireCondition(t, strings.Contains(string(data), "tcli.listen"), "tcli must own CLI routing")
	ktest.RequireCondition(t, !strings.Contains(string(data), "match(.command)"), "root must not retain the old command switch")
	for _, command := range []string{"init", "pack", "tree", "update", "config", "manage", "system"} {
		folder := command
		if command == "config" {
			folder = "config_cli"
		}
		include := "../bundles/" + folder + "/" + command + ".nflow"
		ktest.RequireCondition(t, strings.Contains(string(data), include), "root lacks command module %s", command)
		for _, file := range []string{command + ".nflow", "schema.nflow"} {
			target := filepath.Join("bundles", folder, file)
			body, identity, err := nflows.Loader().Load("srcpack.nflow", target)
			ktest.RequireNoError(t, err)
			ktest.RequireEqual(t, identity, filepath.ToSlash(target))
			ktest.RequireCondition(t, len(body) > 0, "empty embedded command file %s", target)
		}
	}
	for _, route := range []struct{ file, contract string }{
		{"bundles/pack/pack.nflow", `:cli="pack|p:`},
		{"bundles/pack/pack.nflow", `:cli-root="`},
		{"bundles/update/update.nflow", `:cli="update|up|run-all:`},
		{"bundles/system/system.nflow", `:cli="list|profiles:`},
		{"bundles/system/system.nflow", `:cli="doctor|validate:`},
		{"bundles/system/system.nflow", `:cli="types|type-list:`},
		{"bundles/system/system.nflow", `:cli="version|--version:`},
	} {
		body, _, err := nflows.Loader().Load("srcpack.nflow", route.file)
		ktest.RequireNoError(t, err)
		ktest.RequireCondition(t, strings.Contains(string(body), route.contract), "%s does not declare %s", route.file, route.contract)
	}
}

func TestProductionRootEmbedContainsOnlyNamedSources(t *testing.T) {
	files, err := fs.Glob(nflows.FS, "*.nflow")
	ktest.RequireNoError(t, err)
	ktest.RequireEqual(t, strings.Join(files, ","), "common.nflow,output.nflow,pack_fold.nflow,render.nflow,srcpack.nflow")
}

func TestRenderConfigArgumentMacroCoversAllFields(t *testing.T) {
	source, err := nflows.FS.ReadFile("render.nflow")
	ktest.RequireNoError(t, err)
	body := string(source)
	ktest.RequireCondition(t, strings.Contains(body, "$field: @config.render_$field"), "render config macro must map each field to its same-suffix config reference")
	for _, field := range []string{
		"editor", "prompt", "start", "end", "file_start", "file_end",
		"profile_name", "targets", "dirs", "output_file", "prompt_name",
		"git_commit", "git_tag", "git_branch", "current_date", "directory",
		"diff_content", "no_header", "no_prompt", "no_start", "no_end", "tree",
		"full_tree", "tree_files", "tree_depth",
	} {
		call := "@render_config_field(" + field + ")"
		ktest.RequireCondition(t, strings.Contains(body, call), "render config mapping lacks %s", field)
	}
}
