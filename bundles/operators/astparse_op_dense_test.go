package operators_test

import (
	"testing"

	"github.com/nexssp/srcpack/bundles/operators"
)

func TestDensifySnippetsPreservesTypeScriptGenericArguments(t *testing.T) {
	const source = "export function index(entries: Map<string, number>, values: Array<Result | Error>): Promise<Record<string, Result>> {}"
	const want = "index(entries: Map<string, number>, values: Array<Result | Error>):Promise<Record<string, Result>>"

	if got := operators.DensifySnippets("typescript", []string{source}); got != want {
		t.Fatalf("dense TypeScript signature = %q, want %q", got, want)
	}
}
