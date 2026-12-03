package operators_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexssp/srcpack/bundles/operators"
)

func TestSource_ProfileCommentsMatchDocumentedDefaults(t *testing.T) {
	root := t.TempDir()
	const source = "package sample\n\n// PROFILE_API_COMMENT\nfunc Public() string { return \"PROFILE_IMPL_BODY\" }\n"
	writeFile(t, root, "api.go", source)
	t.Chdir(root)

	for _, tc := range []struct {
		profile     string
		wantComment bool
		wantBody    bool
	}{
		{profile: "api", wantComment: true},
		{profile: "arch"},
		{profile: "impl", wantBody: true},
	} {
		t.Run(tc.profile, func(t *testing.T) {
			files := collectSource(t, operators.PackConfig{
				Targets:        []string{"."},
				TargetProfiles: map[string]string{root: tc.profile},
			})
			if len(files) != 1 {
				t.Fatalf("source emitted %d files, want one", len(files))
			}
			parsed := runASTParse(t, files[0])
			got := combinedContent(parsed)
			if strings.Contains(got, "PROFILE_API_COMMENT") != tc.wantComment {
				t.Errorf("profile %s comment presence = %t, want %t:\n%s", tc.profile, strings.Contains(got, "PROFILE_API_COMMENT"), tc.wantComment, got)
			}
			if strings.Contains(got, "PROFILE_IMPL_BODY") != tc.wantBody {
				t.Errorf("profile %s body presence = %t, want %t:\n%s", tc.profile, strings.Contains(got, "PROFILE_IMPL_BODY"), tc.wantBody, got)
			}
		})
	}
}

func TestSource_ImplStripsCommentsAcrossSupportedLanguages(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{
		"go/service.go":         "package service\n// IMPL_COMMENT_GO\nfunc Run() string { return \"IMPL_BODY_GO\" }\n",
		"python/service.py":     "# IMPL_COMMENT_PY\ndef run():\n    return 'IMPL_BODY_PY'\n",
		"rust/src/lib.rs":       "// IMPL_COMMENT_RS\npub fn run() -> &'static str { \"IMPL_BODY_RS\" }\n",
		"typescript/service.ts": "// IMPL_COMMENT_TS\nexport function run(): string { return 'IMPL_BODY_TS'; }\n",
		"php/Service.php":       "<?php\n// IMPL_COMMENT_PHP\nfunction run() { return 'IMPL_BODY_PHP'; }\n",
	} {
		writeFile(t, root, name, content)
	}
	t.Chdir(root)

	files := collectSource(t, operators.PackConfig{
		Targets:        []string{"."},
		TargetProfiles: map[string]string{root: "impl"},
	})
	parsed := make(map[string]string, len(files))
	for _, file := range files {
		items := runASTParse(t, file)
		parsed[filepath.ToSlash(file.RelPath)] = combinedContent(items)
	}
	for _, lang := range []string{"GO", "PY", "RS", "TS", "PHP"} {
		if strings.Contains(strings.Join(mapValues(parsed), "\n"), "IMPL_COMMENT_"+lang) {
			t.Errorf("impl profile retained %s comments", lang)
		}
		if !strings.Contains(strings.Join(mapValues(parsed), "\n"), "IMPL_BODY_"+lang) {
			t.Errorf("impl profile lost %s implementation body", lang)
		}
	}
}

func TestSource_ImplStripsGoCommentFormsAndKeepsBodies(t *testing.T) {
	root := t.TempDir()
	const source = `// IMPL_PACKAGE_COMMENT
package sample

// IMPL_TYPE_DOC_COMMENT
type Service struct {
	Name string // IMPL_FIELD_COMMENT
}

// IMPL_FUNC_DOC_COMMENT
func (s Service) Run() string { // IMPL_FUNC_INLINE_COMMENT
	// IMPL_INTERNAL_COMMENT
	return "IMPL_BODY_MARKER" // IMPL_RETURN_INLINE_COMMENT
}
`
	writeFile(t, root, "service.go", source)
	t.Chdir(root)

	files := collectSource(t, operators.PackConfig{
		Targets:        []string{"."},
		TargetProfiles: map[string]string{root: "impl"},
	})
	if len(files) != 1 {
		t.Fatalf("source emitted %d files, want one", len(files))
	}
	got := combinedContent(runASTParse(t, files[0]))
	for _, marker := range []string{
		"IMPL_PACKAGE_COMMENT",
		"IMPL_TYPE_DOC_COMMENT",
		"IMPL_FIELD_COMMENT",
		"IMPL_FUNC_DOC_COMMENT",
		"IMPL_FUNC_INLINE_COMMENT",
		"IMPL_INTERNAL_COMMENT",
		"IMPL_RETURN_INLINE_COMMENT",
	} {
		if strings.Contains(got, marker) {
			t.Errorf("impl profile retained comment marker %q:\n%s", marker, got)
		}
	}
	for _, marker := range []string{"package sample", "type Service struct", "Name string", "func (s Service) Run() string", `return "IMPL_BODY_MARKER"`} {
		if !strings.Contains(got, marker) {
			t.Errorf("impl profile omitted source marker %q:\n%s", marker, got)
		}
	}
}

func TestSource_CompactKeepsBodiesAndCompactsFullSource(t *testing.T) {
	root := t.TempDir()
	const source = `package sample
// COMPACT_PACKAGE_COMMENT

// COMPACT_PUBLIC_DOC
func Public() string {
	// COMPACT_INTERNAL_COMMENT
	return "COMPACT_PUBLIC_BODY" // COMPACT_INLINE_COMMENT
}

func private() string { return "COMPACT_PRIVATE_BODY" }
`
	writeFile(t, root, "service.go", source)
	t.Chdir(root)

	files := collectSource(t, operators.PackConfig{
		Targets:        []string{"."},
		TargetProfiles: map[string]string{root: "compact"},
	})
	if len(files) != 1 {
		t.Fatalf("source emitted %d files, want one", len(files))
	}
	got := combinedContent(runASTParse(t, files[0]))
	for _, marker := range []string{"COMPACT_PUBLIC_BODY", "COMPACT_PRIVATE_BODY"} {
		if !strings.Contains(got, marker) {
			t.Errorf("compact profile omitted full-source body marker %q:\n%s", marker, got)
		}
	}
	for _, marker := range []string{
		"COMPACT_PACKAGE_COMMENT",
		"COMPACT_PUBLIC_DOC",
		"COMPACT_INTERNAL_COMMENT",
		"COMPACT_INLINE_COMMENT",
	} {
		if strings.Contains(got, marker) {
			t.Errorf("compact profile retained comment marker %q:\n%s", marker, got)
		}
	}
	if strings.Contains(got, "\n\n") || strings.Contains(got, "\t") || strings.Contains(got, "\n ") {
		t.Errorf("compact profile did not compress blank lines and indentation:\n%s", got)
	}
}

func TestSource_ArchPreservesGoParameterNamesAndTypes(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "math.go", "package math\ntype Counter struct { Count int }\nfunc Add(a, b int) int { return a + b }\n")
	t.Chdir(root)

	files := collectSource(t, operators.PackConfig{
		Targets:        []string{"."},
		TargetProfiles: map[string]string{root: "arch"},
	})
	if len(files) != 1 {
		t.Fatalf("source emitted %d files, want one", len(files))
	}
	got := combinedContent(runASTParse(t, files[0]))
	if !strings.Contains(got, "Count int") || strings.Contains(got, "Count:i32") {
		t.Errorf("arch profile did not preserve Go struct field type:\n%s", got)
	}
	if !strings.Contains(got, "Add(a, b int) int") {
		t.Fatalf("arch profile did not preserve Go parameter names and source types:\n%s", got)
	}
	if strings.Contains(got, "return a + b") {
		t.Errorf("arch profile included a function body:\n%s", got)
	}
}

func TestSource_ProfileTestFileDefaultsAcrossLanguages(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{
		"go/service.go":                           "package service\nfunc Run() {}\n",
		"go/service_test.go":                      "package service\nfunc TestGoProfileMarker() {}\n",
		"python/service.py":                       "def run():\n    return True\n",
		"python/test_service.py":                  "def test_python_profile_marker():\n    pass\n",
		"python/tests/conftest.py":                "PYTHON_TEST_DIRECTORY_MARKER = True\n",
		"rust/src/lib.rs":                         "pub fn run() {}\n\n#[cfg(test)]\nmod tests {\n    #[test]\n    fn rust_inline_profile_marker() {}\n}\n",
		"rust/tests/integration.rs":               "fn rust_path_profile_marker() {}\n",
		"typescript/service.ts":                   "export function run() {}\n",
		"typescript/service.test.ts":              "export const TYPESCRIPT_TEST_PROFILE_MARKER = true;\n",
		"typescript/__tests__/service-support.ts": "export const TYPESCRIPT_TEST_DIRECTORY_MARKER = true;\n",
		"php/Service.php":                         "<?php\nfunction run() {}\n",
		"php/tests/ServiceTest.php":               "<?php\nfunction php_test_profile_marker() {}\n",
	} {
		writeFile(t, root, name, content)
	}
	t.Chdir(root)

	for _, profile := range []string{"source", "impl", "with-tests"} {
		t.Run(profile, func(t *testing.T) {
			files := collectSource(t, operators.PackConfig{
				Targets:        []string{"."},
				TargetProfiles: map[string]string{root: profile},
			})
			included := make(map[string]bool)
			var combined strings.Builder
			for _, file := range files {
				if file.Omitted {
					continue
				}
				included[filepath.ToSlash(file.RelPath)] = true
				parsed := runASTParse(t, file)
				combined.WriteString(combinedContent(parsed))
			}
			wantTests := profile == "with-tests"
			for _, testPath := range []string{
				"go/service_test.go",
				"python/test_service.py",
				"python/tests/conftest.py",
				"rust/tests/integration.rs",
				"typescript/service.test.ts",
				"typescript/__tests__/service-support.ts",
				"php/tests/ServiceTest.php",
			} {
				if included[testPath] != wantTests {
					t.Errorf("profile %s includes %s = %t, want %t", profile, testPath, included[testPath], wantTests)
				}
			}
			inlineRustTest := strings.Contains(combined.String(), "rust_inline_profile_marker")
			if inlineRustTest != wantTests {
				t.Errorf("profile %s includes Rust #[cfg(test)] item = %t, want %t", profile, inlineRustTest, wantTests)
			}
		})
	}
}

func TestSource_ProfileNoTestsExplicitOverrides(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "main.go", "package main\n")
	writeFile(t, root, "main_test.go", "package main\nfunc TestProfileOverride() {}\n")
	t.Chdir(root)

	for _, tc := range []struct {
		name      string
		profile   string
		noTests   bool
		wantTests bool
	}{
		{name: "tests opts source in", profile: "source", noTests: false, wantTests: true},
		{name: "no-tests opts with-tests out", profile: "with-tests", noTests: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := collectSource(t, operators.PackConfig{
				Targets:         []string{"."},
				TargetProfiles:  map[string]string{root: tc.profile},
				NoTestsOverride: &tc.noTests,
			})
			included := false
			for _, file := range files {
				if !file.Omitted && filepath.ToSlash(file.RelPath) == "main_test.go" {
					included = true
				}
			}
			if included != tc.wantTests {
				t.Fatalf("profile %s includes tests = %t, want %t", tc.profile, included, tc.wantTests)
			}
		})
	}
}

func TestSource_SourceProfilesSelectCodeAndKeepConfigOptIn(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{
		"src/main.go":                   "package main\nfunc main() {}\n",
		"src/client.mjs":                "export function start() {}\n",
		"scripts/build.sh":              "#!/bin/sh\necho build\n",
		"README.md":                     "Project documentation\n",
		"History.md":                    "Release history\n",
		"LICENSE":                       "License text\n",
		".editorconfig":                 "root = true\n",
		".github/workflows/ci.yml":      "name: CI\n",
		"package.json":                  `{"name":"sample"}`,
		".github/ISSUE_TEMPLATE/bug.md": "Issue template\n",
	} {
		writeFile(t, root, name, content)
	}
	t.Chdir(root)

	for _, profile := range []string{"source", "impl", "with-tests"} {
		t.Run(profile, func(t *testing.T) {
			files := collectSource(t, operators.PackConfig{
				Targets:        []string{"."},
				TargetProfiles: map[string]string{root: profile},
			})
			included := includedSourcePaths(files)
			for _, want := range []string{"src/main.go", "src/client.mjs", "scripts/build.sh"} {
				if !included[want] {
					t.Errorf("profile %s omitted source file %q", profile, want)
				}
			}
			for _, excluded := range []string{"README.md", "History.md", "LICENSE", ".editorconfig", ".github/workflows/ci.yml", "package.json", ".github/ISSUE_TEMPLATE/bug.md"} {
				if included[excluded] {
					t.Errorf("profile %s included non-source file %q by default", profile, excluded)
				}
			}
		})
	}

	withConfig := collectSource(t, operators.PackConfig{
		Targets:        []string{"."},
		TargetProfiles: map[string]string{root: "source"},
		IncludeConfig:  true,
	})
	included := includedSourcePaths(withConfig)
	for _, want := range []string{".editorconfig", ".github/workflows/ci.yml", "package.json"} {
		if !included[want] {
			t.Errorf("--include-config omitted curated config %q", want)
		}
	}
	for _, excluded := range []string{"README.md", "History.md", "LICENSE", ".github/ISSUE_TEMPLATE/bug.md"} {
		if included[excluded] {
			t.Errorf("--include-config included non-curated documentation %q", excluded)
		}
	}

	explicit := collectSource(t, operators.PackConfig{
		Targets:        []string{"README.md"},
		TargetProfiles: map[string]string{filepath.Join(root, "README.md"): "source"},
	})
	if len(includedSourcePaths(explicit)) != 1 || !includedSourcePaths(explicit)["README.md"] {
		t.Fatalf("explicit README selector was filtered out: %#v", explicit)
	}

	customExt := collectSource(t, operators.PackConfig{
		Targets:        []string{"."},
		TargetProfiles: map[string]string{root: "source"},
		Ext:            "md",
	})
	if !includedSourcePaths(customExt)["README.md"] {
		t.Fatal("explicit --ext md did not include Markdown source")
	}
}

func includedSourcePaths(files []operators.ParsedFile) map[string]bool {
	included := make(map[string]bool, len(files))
	for _, file := range files {
		if !file.Omitted {
			included[filepath.ToSlash(file.RelPath)] = true
		}
	}
	return included
}

func TestSource_SkipsBinaryContentEvenWithTextExtension(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "main.go", "package main\n")
	writeFile(t, root, "media/logo.ai", []byte("%PDF\x00binary illustrator payload"))
	writeFile(t, root, "data/embedded.txt", []byte("text before\x00binary payload"))
	writeFile(t, root, "data/invalid-utf8.txt", []byte{0xff, 0xfe, 'x'})
	t.Chdir(root)

	for _, editor := range []string{"markdown", "raw"} {
		t.Run(editor, func(t *testing.T) {
			files := collectSource(t, operators.PackConfig{Targets: []string{"."}, Editor: editor})
			for _, file := range files {
				if file.Omitted {
					continue
				}
				if filepath.ToSlash(file.RelPath) != "main.go" {
					t.Errorf("binary file %q was included with %s editor", file.RelPath, editor)
				}
				if strings.ContainsRune(string(file.Content), '\x00') {
					t.Errorf("binary NUL byte was emitted from %q with %s editor", file.RelPath, editor)
				}
			}
		})
	}
}

func TestSource_PreservesUTF8AtBinaryDetectionBoundary(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "main.go", "package main\n")
	content := append(bytes.Repeat([]byte{' '}, (8<<10)-1), []byte("// valid Unicode: é\npackage main\n")...)
	writeFile(t, root, "unicode.go", content)
	t.Chdir(root)

	files := collectSource(t, operators.PackConfig{Targets: []string{"."}})
	for _, file := range files {
		if !file.Omitted && filepath.ToSlash(file.RelPath) == "unicode.go" {
			return
		}
	}
	t.Fatal("valid UTF-8 source was classified as binary")
}

func mapValues(values map[string]string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}
