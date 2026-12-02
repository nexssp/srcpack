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

func TestDocumentRenderAtDefaultSelectionScaleWithMixedContentAndSnippets(t *testing.T) {
	const (
		fileCount      = 512
		totalBodyBytes = 4_194_304 // 4 MiB, about 1.05M estimated tokens at four bytes per token.
		snippetStep    = 8
		source         = `@include "document.nflow" AS document
	document.pipeline.document_render`
	)

	cfg, err := runner.BuildConfig(append(native.Bundles(), flowtemplate.Bundle(nil)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := compiler.WithSourceLoader(t.Context(), Loader())

	files := make([]any, 0, fileCount)
	paths := make([]string, 0, fileCount)
	bodies := make([]string, 0, fileCount)
	for i := range fileCount {
		bodyBytes := totalBodyBytes / fileCount
		if i < totalBodyBytes%fileCount {
			bodyBytes++
		}
		path := fmt.Sprintf("pkg/file%03d.go", i)
		var body string
		var content string
		var snippets []any
		if i%snippetStep == 0 {
			firstLength := (bodyBytes - 2) / 2
			firstSnippet := strings.Repeat("a", firstLength)
			secondSnippet := strings.Repeat("b", bodyBytes-2-firstLength)
			snippets = []any{firstSnippet, secondSnippet}
			body = firstSnippet + "\n" + secondSnippet + "\n"
		} else {
			content = strings.Repeat("x", bodyBytes-1) + "\n"
			body = content
		}

		paths = append(paths, path)
		bodies = append(bodies, body)
		files = append(files, map[string]any{
			"prefix": "",
			"values": map[string]any{
				"REL_PATH":     path,
				"SOURCE_RANGE": ":1-3",
				"LANG":         "go",
			},
			"content":  content,
			"snippets": snippets,
			"omitted":  false,
		})
	}

	execution, err := runner.Execute(ctx, cfg, source, "document-large-selection-test.nflow", map[string]any{
		"config": map[string]any{"editor": "claude"},
		"values": map[string]any{},
		"tree":   "",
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
	want.Grow(totalBodyBytes + fileCount*96)
	for i, body := range bodies {
		fmt.Fprintf(&want, "<file path=\"%s:1-3\" language=\"go\">\n```go\n", paths[i])
		want.WriteString(body)
		want.WriteString("```\n</file>\n\n")
	}
	expected := want.String()
	if content != expected {
		mismatch := firstDifferentByte(content, expected)
		t.Fatalf("rendered content differs at byte %d (got %d bytes, want %d)", mismatch, len(content), len(expected))
	}
	if items, ok := output["items"].(int); !ok || items != fileCount {
		t.Fatalf("rendered items = %T (%v), want %d", output["items"], output["items"], fileCount)
	}
}
