package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/nexssp/kernel/xtest/ktest"

	"github.com/nexssp/srcpack/bundles/config"
)

func TestTreeDepthProductionRoot(t *testing.T) {
	// Exercise each production CLI route once. Defaults, aliases, and config
	// precedence are covered without recompiling the full Flow root per case.
	for _, tc := range []struct {
		name string
		args []string
		yaml string
		want int
	}{
		{
			name: "document context default",
			args: []string{"pack"},
			yaml: "options:\n  tree: true\n",
			want: config.DefaultTreeDepth,
		},
		{
			name: "document full override",
			args: []string{"pack", "--full-tree", "--tree-depth", "2"},
			want: 2,
		},
		{
			name: "tree context alias",
			args: []string{"tree", "--depth", "3"},
			want: 3,
		},
		{
			name: "tree full last flag wins",
			args: []string{"tree", "--full-tree", "--tree-depth", "3", "-L", "1"},
			want: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"top/second/third/leaf.go": "package sample\nfunc Public() {}\n"}
			if tc.yaml != "" {
				files["nexss.srcpack.yml"] = tc.yaml
			}
			t.Chdir(materializeWorkspace(t, files))

			args := append([]string{}, tc.args...)
			args = append(args, "--target", "top", "--output", "_srcpack/depth.md", "--quiet")
			ktest.RequireNoError(t, execute(context.Background(), args))

			data, err := os.ReadFile("_srcpack/depth.md")
			ktest.RequireNoError(t, err)
			output := string(data)
			ktest.RequireCondition(t, strings.Contains(output, "📁 top/"), "first level missing from root output")
			ktest.RequireCondition(t, strings.Contains(output, "📁 second/") == (tc.want >= 2), "second level visibility must match configured depth")
			ktest.RequireCondition(t, strings.Contains(output, "📁 third/") == (tc.want >= 3), "third level visibility must match configured depth")
		})
	}
}

func TestTreeDepthHelpUsesSharedDefault(t *testing.T) {
	var out bytes.Buffer
	printHelp(&out)
	ktest.RequireCondition(t, strings.Contains(out.String(), "Folder tree depth (default: 1)"), "help must show the shared default")
}
