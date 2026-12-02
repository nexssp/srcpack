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

func TestDocumentRenderLargeContentAndSnippetsWithPresetInterpolation(t *testing.T) {
	const (
		fileCount       = 893
		totalBodyBytes  = 2_700_000
		snippetFileStep = 20
		source          = `@include "document.nflow" AS document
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

		content := ""
		var snippets []any
		var body string
		if i%snippetFileStep == 0 {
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

	for _, tc := range []struct {
		editor    string
		wantItems int
		start     string
		fileStart func(path string) string
		fileEnd   string
		end       string
	}{
		{
			editor:    "claude",
			wantItems: fileCount,
			fileStart: func(path string) string {
				return fmt.Sprintf("<file path=\"%s:1-3\" language=\"go\">\n```go\n", path)
			},
			fileEnd: "```\n</file>\n\n",
		},
		{
			editor:    "zed",
			wantItems: fileCount,
			fileStart: func(path string) string {
				return fmt.Sprintf("```go %s:1-3\n", path)
			},
			fileEnd: "```\n\n",
		},
		{
			editor:    "fold",
			wantItems: fileCount + 2,
			start:     "<details>\n<summary>📦 Packed Context</summary>\n",
			fileStart: func(path string) string {
				return fmt.Sprintf("<details>\n<summary>%s:1-3</summary>\n\n```go\n", path)
			},
			fileEnd: "```\n</details>\n\n",
			end:     "</details>\n",
		},
	} {
		t.Run(tc.editor, func(t *testing.T) {
			execution, err := runner.Execute(ctx, cfg, source, "document-large-snippets-test.nflow", map[string]any{
				"config": map[string]any{"editor": tc.editor},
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
			want.WriteString(tc.start)
			for i, body := range bodies {
				want.WriteString(tc.fileStart(paths[i]))
				want.WriteString(body)
				want.WriteString(tc.fileEnd)
			}
			want.WriteString(tc.end)
			expected := want.String()
			if content != expected {
				mismatch := firstDifferentByte(content, expected)
				t.Fatalf("rendered content differs at byte %d (got %d bytes, want %d)", mismatch, len(content), len(expected))
			}

			if items, ok := output["items"].(int); !ok || items != tc.wantItems {
				t.Fatalf("rendered items = %T (%v), want %d", output["items"], output["items"], tc.wantItems)
			}
		})
	}
}

func firstDifferentByte(got, want string) int {
	for i := 0; i < len(got) && i < len(want); i++ {
		if got[i] != want[i] {
			return i
		}
	}
	return min(len(got), len(want))
}
