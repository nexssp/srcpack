package document

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nexssp/flow/compiler"
	flowtemplate "github.com/nexssp/flow/extensions/template"
	"github.com/nexssp/flow/native"
	"github.com/nexssp/flow/runner"
)

func TestDocumentRenderLargeFilesWithMixedBlocks(t *testing.T) {
	const (
		fileCount      = 893
		totalBodyBytes = 3_200_000 // ~914k estimated tokens, below the 1.1M default selection guard.
		source         = `@include "document.nflow" AS document
	document.pipeline.document_render`
	)

	cfg, err := runner.BuildConfig(append(native.Bundles(), flowtemplate.Bundle(nil)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := compiler.WithSourceLoader(t.Context(), Loader())

	const projectName = "large-render-regression"
	const prompt = "Review these files:\nKeep all source intact."
	const tree = "pkg/\n  file000.go\n  file001.go\n"
	const diffContent = "diff --git a/version.txt b/version.txt\nindex 1111111..2222222 100644\n--- a/version.txt\n+++ b/version.txt\n@@\n-old\n+new"
	const start = "## ${PROJECT_NAME}\n"
	const end = "--- ${PROJECT_NAME} ---\n"

	files := make([]any, 0, fileCount)
	paths := make([]string, 0, fileCount)
	bodies := make([]string, 0, fileCount)
	for i := range fileCount {
		bodyBytes := totalBodyBytes / fileCount
		if i < totalBodyBytes%fileCount {
			bodyBytes++
		}
		path := fmt.Sprintf("pkg/file%03d.go", i)
		body := strings.Repeat("x", bodyBytes-1) + "\n"
		paths = append(paths, path)
		bodies = append(bodies, body)
		files = append(files, map[string]any{
			"prefix": "",
			"values": map[string]any{
				"REL_PATH":     path,
				"SOURCE_RANGE": ":1-3",
				"LANG":         "go",
			},
			"content":  body,
			"snippets": []any{},
			"omitted":  false,
		})
	}

	execution, err := runner.Execute(ctx, cfg, source, "document-large-mixed-blocks-test.nflow", map[string]any{
		"config": map[string]any{
			"editor":       "claude",
			"prompt":       prompt,
			"start":        start,
			"end":          end,
			"diff_content": diffContent,
		},
		"values": map[string]any{"PROJECT_NAME": projectName},
		"tree":   tree,
		"files":  files,
	})
	if err != nil {
		t.Fatal(err)
	}

	output, ok := execution.Output.(map[string]any)
	if !ok {
		t.Fatalf("render output has type %T, want map[string]any", execution.Output)
	}
	content, ok := output["content"].(string)
	if !ok {
		t.Fatalf("rendered content has type %T, want string", output["content"])
	}

	var want strings.Builder
	want.Grow(totalBodyBytes + fileCount*64 + len(tree) + len(diffContent) + 512)
	want.WriteString("## Git Unified Diff\n```diff\n")
	want.WriteString(diffContent)
	want.WriteString("\n```\n\n")
	want.WriteString("> Review these files:\n> Keep all source intact.\n\n")
	want.WriteString(tree)
	want.WriteString("## ")
	want.WriteString(projectName)
	want.WriteByte('\n')
	for i, body := range bodies {
		fmt.Fprintf(&want, "<file path=\"%s:1-3\" language=\"go\">\n```go\n", paths[i])
		want.WriteString(body)
		want.WriteString("```\n</file>\n\n")
	}
	want.WriteString("--- ")
	want.WriteString(projectName)
	want.WriteString(" ---\n")

	expected := want.String()
	if content != expected {
		mismatch := firstDifferentByte(content, expected)
		t.Fatalf("rendered content differs at byte %d (got %d bytes, want %d)", mismatch, len(content), len(expected))
	}

	const wantItems = fileCount + 5 // diff, prompt, tree, start, files, and end
	if items, ok := output["items"].(int); !ok || items != wantItems {
		t.Fatalf("rendered items = %T (%v), want %d", output["items"], output["items"], wantItems)
	}
}
