package parser

import (
	"reflect"
	"testing"

	"github.com/nexssp/lang/extract"
)

func TestParseCommonJSExportSignatures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
		want   []string
	}{
		{
			name: "property assignments preserve generic and return types",
			source: `function helper<T>(id: T): T { return id }
exports.create = function<U>(options: U): U { return options }
module.exports.fetch = async (id: string): Promise<string> => id
exports.run = helper
`,
			want: []string{
				"function create<U>(options: U): U {}",
				"async function fetch(id: string): Promise<string> {}",
				"function run<T>(id: T): T {}",
			},
		},
		{
			name: "object export keeps callable methods and shorthand bindings",
			source: `function helper<T>(id: T): T { return id }
module.exports = { start: (input: string): string => input, load<T>(path: T): T { return path }, helper, hidden: 42 }
`,
			want: []string{
				"function start(input: string): string {}",
				"function load<T>(path: T): T {}",
				"function helper<T>(id: T): T {}",
			},
		},
		{
			name:   "default function export",
			source: `module.exports = function<T>(value: T): T { return value }`,
			want:   []string{"module.exports = function<T>(value: T): T {}"},
		},
		{
			name: "replacement semantics",
			source: `exports.stale = function () { return false }
module.exports = { live: function () { return true } }
exports.ignored = function () { return false }
module.exports.extra = function () { return true }
`,
			want: []string{
				"function live() {}",
				"function extra() {}",
			},
		},
		{
			name: "default ESM function name does not suppress CommonJS named export",
			source: `export default function helper() {}
exports.helper = () => true`,
			want: []string{"export default function helper() {}", "function helper() {}"},
		},
		{
			name: "quoted names and accessors are conservative",
			source: `module.exports = {
  "safe": () => true,
  "foo-bar": () => false,
  get value() { return 1 },
  set value(next) {},
  get() { return true },
}`,
			want: []string{"function safe() {}", "function get() {}"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse("index.ts", []byte(tc.source), "typescript", Options{RemoveBodyFunc: true, ExportedOnly: true})
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}
			if !reflect.DeepEqual(got.Snippets, tc.want) {
				t.Fatalf("CommonJS snippets = %#v, want %#v", got.Snippets, tc.want)
			}
			if got.FuncCount != len(tc.want) {
				t.Fatalf("function count = %d, want %d", got.FuncCount, len(tc.want))
			}
			if len(got.Snippets) > 0 && got.Content != "" {
				t.Fatalf("raw source content remains beside signatures: %q", got.Content)
			}
		})
	}
}

func TestParseCommonJSSkipsShadowedAndReboundAliases(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
		want   []string
	}{
		{
			name:   "exports shadowed by a declaration",
			source: `const exports = {}; exports.run = () => true`,
		},
		{
			name:   "module shadowed by a declaration",
			source: `const module = {}; module.exports = { run() {} }`,
		},
		{
			name:   "exports rebound",
			source: `exports.run = () => true; exports = {}`,
		},
		{
			name:   "exports rebound by destructuring",
			source: `({ exports } = aliases); exports.run = () => true`,
		},
		{
			name:   "module rebound in a block",
			source: `if (replace) { module = {}; } module.exports = { run() {} }`,
		},
		{
			name:   "exports shadowed by a hoisted var",
			source: `if (replace) { var exports = {}; } exports.run = () => true`,
		},
		{
			name: "nested parameter does not shadow module scope",
			source: `function local(exports) { exports.fake = () => false }
exports.real = () => true`,
			want: []string{"function real() {}"},
		},
		{
			name: "nested parameter does not invalidate top-level callable",
			source: `function helper() {}
	function local(helper) { helper = () => false }
	exports.run = helper`,
			want: []string{"function run() {}"},
		},
		{
			name: "block-local callable reassignment does not invalidate outer callable",
			source: `function helper() {}
{ let helper = () => false; helper = () => true }
exports.run = helper`,
			want: []string{"function run() {}"},
		},
		{
			name: "module-scope var initializer invalidates outer callable",
			source: `function helper() {}
{ var helper = () => false }
exports.run = helper`,
		},
		{
			name: "top-level var initializer remains indexed as callable",
			source: `var helper = () => true
exports.run = helper`,
			want: []string{"function run() {}"},
		},
		{
			name: "nested function var initializer does not invalidate module callable",
			source: `function helper() {}
function local() { var helper = () => false }
exports.run = helper`,
			want: []string{"function run() {}"},
		},
		{
			name: "block-local exports binding does not shadow module exports",
			source: `{ let exports; exports = other }
exports.run = () => true`,
			want: []string{"function run() {}"},
		},
		{
			name: "block-local module binding does not shadow module exports",
			source: `{ let module; module = other }
module.exports = { run() {} }`,
			want: []string{"function run() {}"},
		},
		{
			name:   "reassigned callable binding is omitted",
			source: `function helper() {} helper = () => false; exports.run = helper`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse("index.js", []byte(tc.source), "javascript", Options{RemoveBodyFunc: true, ExportedOnly: true})
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}
			if !reflect.DeepEqual(got.Snippets, tc.want) {
				t.Fatalf("CommonJS snippets = %#v, want %#v", got.Snippets, tc.want)
			}
			if got.FuncCount != len(tc.want) {
				t.Fatalf("function count = %d, want %d", got.FuncCount, len(tc.want))
			}
		})
	}
}

func TestParseCommonJSComputedStringKeys(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
		want   []string
	}{
		{
			name:   "exports literal computed key",
			source: `exports["quoted"] = () => true; exports[dynamic] = () => false`,
			want:   []string{"function quoted() {}"},
		},
		{
			name:   "module exports literal computed key",
			source: `module.exports["quoted"] = () => true; module.exports[dynamic] = () => false`,
			want:   []string{"function quoted() {}"},
		},
		{
			name:   "object export literal computed key",
			source: `module.exports = { ["computed"]: () => true, [dynamic]: () => false }`,
			want:   []string{"function computed() {}"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse("index.js", []byte(tc.source), "javascript", Options{RemoveBodyFunc: true, ExportedOnly: true})
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}
			if !reflect.DeepEqual(got.Snippets, tc.want) {
				t.Fatalf("computed-key signatures = %#v, want %#v", got.Snippets, tc.want)
			}
			if got.FuncCount != len(tc.want) {
				t.Fatalf("function count = %d, want %d", got.FuncCount, len(tc.want))
			}
		})
	}
}

func TestParseCommonJSExportedOnlyAvoidsDuplicatesAndOvercounts(t *testing.T) {
	const source = `function run(input) { return input }
exports.run = run
`
	shared, err := extract.Parse("index.js", []byte(source), "javascript", Options{RemoveBodyFunc: true})
	if err != nil {
		t.Fatalf("extract.Parse() error = %v", err)
	}
	allSymbols, err := Parse("index.js", []byte(source), "javascript", Options{RemoveBodyFunc: true})
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if !reflect.DeepEqual(allSymbols.Snippets, shared.Snippets) || allSymbols.FuncCount != shared.FuncCount {
		t.Fatalf("ExportedOnly=false changed shared result: got snippets %#v, count %d; want %#v, count %d", allSymbols.Snippets, allSymbols.FuncCount, shared.Snippets, shared.FuncCount)
	}
	if allSymbols.FuncCount != 1 {
		t.Fatalf("ExportedOnly=false function count = %d, want 1", allSymbols.FuncCount)
	}

	exported, err := Parse("index.js", []byte(source), "javascript", Options{RemoveBodyFunc: true, ExportedOnly: true})
	if err != nil {
		t.Fatalf("Parse(ExportedOnly=true) error = %v", err)
	}
	want := []string{"function run(input) {}"}
	if !reflect.DeepEqual(exported.Snippets, want) || exported.FuncCount != 1 {
		t.Fatalf("exported-only CommonJS result = %#v, count %d; want %#v, count 1", exported.Snippets, exported.FuncCount, want)
	}
}

func TestParseCommonJSDeduplicatesESExportedNames(t *testing.T) {
	const source = `export function run(input: string): string { return input }
exports.run = (input: string): string => input
`
	got, err := Parse("index.ts", []byte(source), "typescript", Options{RemoveBodyFunc: true, ExportedOnly: true})
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	want := []string{"export function run(input: string): string {}"}
	if !reflect.DeepEqual(got.Snippets, want) {
		t.Fatalf("signatures = %#v, want %#v", got.Snippets, want)
	}
	if got.FuncCount != 1 {
		t.Fatalf("function count = %d, want 1", got.FuncCount)
	}
}

func TestParseCommonJSImplementationRetainsSource(t *testing.T) {
	const source = `exports.run = function (options) { return options }
module.exports.fetch = async (id) => { return id }
`
	want, err := extract.Parse("index.js", []byte(source), "javascript", Options{})
	if err != nil {
		t.Fatalf("extract.Parse() error = %v", err)
	}
	got, err := Parse("index.js", []byte(source), "javascript", Options{})
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if got.Content != source {
		t.Fatalf("implementation content = %q, want original source %q", got.Content, source)
	}
	if len(got.Snippets) != 0 {
		t.Fatalf("implementation snippets = %#v, want none", got.Snippets)
	}
	if got.FuncCount != want.FuncCount {
		t.Fatalf("implementation function count = %d, want shared extractor count %d", got.FuncCount, want.FuncCount)
	}
}

func TestParseCommonJSExportsFromTSX(t *testing.T) {
	const source = `type Props = { value: string }
module.exports = { render: (props: Props) => <div>{props.value}</div> }
`
	got, err := Parse("component.tsx", []byte(source), "tsx", Options{RemoveBodyFunc: true, ExportedOnly: true})
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	want := []string{"function render(props: Props) {}"}
	if !reflect.DeepEqual(got.Snippets, want) {
		t.Fatalf("TSX CommonJS snippets = %#v, want %#v", got.Snippets, want)
	}
}
