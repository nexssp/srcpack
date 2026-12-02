package main

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestTreeFullTreeSavedOutputDoesNotDuplicateTree(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{
		"src/main.go":      "package main\nfunc Main() {}\n",
		"src/main_test.go": "package main\nfunc TestMain() {}\n",
		"README.md":        "# Tiny project\n",
	})
	t.Chdir(root)

	args := []string{"tree", "--full-tree", "--tree-files", "--depth", "2", "--color", "never", "-o", "tree.md"}
	if err := execute(context.Background(), args); err != nil {
		t.Fatalf("execute(%v): %v", args, err)
	}

	data, err := os.ReadFile("tree.md")
	if err != nil {
		t.Fatal(err)
	}
	output := string(data)
	if got := strings.Count(output, "📦 Full Project Tree"); got != 1 {
		t.Fatalf("saved output has %d full project tree sections, want 1:\n%s", got, output)
	}
	if !strings.Contains(output, "2 in context · 2 excluded") {
		t.Fatalf("saved output is missing the consistent full-tree counts:\n%s", output)
	}
}
