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

func TestDensifyGoPreservesSourceTypes(t *testing.T) {
	const source = "type Counter struct { Count int }"
	const want = "Counter{Count:int}"
	if got := operators.DensifySnippets("go", []string{source}); got != want {
		t.Fatalf("dense Go struct signature = %q, want %q", got, want)
	}
}

func TestDensifyRustRemovesScopedVisibilityAndFunctionKeyword(t *testing.T) {
	const source = "pub(crate) fn public_api(value: &str) -> Result<(), Error> {}\n" +
		"pub trait Runner {\n" +
		"  fn execute(&self, task: Task) -> Result<(), Error>;\n" +
		"}\n" +
		"impl Runner for Service {\n" +
		"  pub async fn run(&self) {}\n" +
		"  fn internal(&self) {}\n" +
		"}\n" +
		"pub struct Example {\n" +
		"  pub field: bool,\n" +
		"}\n" +
		"pub const DOC: &str = \"pub fn example\";"
	const want = "public_api(value: &str) -> Result<(), Error> {}\n" +
		"trait Runner {\n" +
		"  execute(&self, task: Task) -> Result<(), Error>;\n" +
		"}\n" +
		"impl Runner for Service {\n" +
		"  async run(&self) {}\n" +
		"  internal(&self) {}\n" +
		"}\n" +
		"struct Example {\n" +
		"  field: bool,\n" +
		"}\n" +
		"const DOC: &str = \"pub fn example\";"

	if got := operators.DensifySnippets("rust", []string{source}); got != want {
		t.Fatalf("dense Rust signature = %q, want %q", got, want)
	}
}
