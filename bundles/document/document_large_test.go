package document

import (
	"strings"
	"testing"

	"github.com/nexssp/flow/compiler"
	flowtemplate "github.com/nexssp/flow/extensions/template"
	"github.com/nexssp/flow/native"
	"github.com/nexssp/flow/runner"
)

func TestDocumentRenderJoinsLargeBlockContentWithinProjectionBudget(t *testing.T) {
	const (
		fileCount  = 893
		totalBytes = 2_700_000
		source     = `@include "document.nflow" AS document
document.pipeline.document_render`
	)

	cfg, err := runner.BuildConfig(append(native.Bundles(), flowtemplate.Bundle(nil)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := compiler.WithSourceLoader(t.Context(), Loader())

	files := make([]any, 0, fileCount)
	var want strings.Builder
	want.Grow(totalBytes)
	for i := range fileCount {
		size := totalBytes / fileCount
		if i < totalBytes%fileCount {
			size++
		}
		content := strings.Repeat("x", size-1)
		if i == 0 {
			content = "\xff" + content[1:]
		}
		content += "\n"
		want.WriteString(content)
		files = append(files, map[string]any{
			"prefix":   "",
			"values":   map[string]any{},
			"content":  content,
			"snippets": []any{},
			"omitted":  false,
		})
	}

	execution, err := runner.Execute(ctx, cfg, source, "document-large-render-test.nflow", map[string]any{
		"config": map[string]any{"editor": "raw"},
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
	if content != want.String() {
		t.Fatalf("rendered content length = %d, want %d bytes of exact source content", len(content), want.Len())
	}
	if items, ok := output["items"].(int); !ok || items != fileCount {
		t.Fatalf("rendered items = %T (%v), want %d", output["items"], output["items"], fileCount)
	}
}
