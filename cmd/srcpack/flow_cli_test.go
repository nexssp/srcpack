package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func captureFlowCLIStreams(t *testing.T, run func() error) (string, string, error) {
	t.Helper()
	stdoutReader, stdoutWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrReader, stderrWriter, err := os.Pipe()
	if err != nil {
		_ = stdoutReader.Close()
		_ = stdoutWriter.Close()
		t.Fatal(err)
	}
	originalStdout, originalStderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdoutWriter, stderrWriter
	defer func() {
		os.Stdout, os.Stderr = originalStdout, originalStderr
		_ = stdoutReader.Close()
		_ = stdoutWriter.Close()
		_ = stderrReader.Close()
		_ = stderrWriter.Close()
	}()
	stdoutResult, stderrResult := make(chan string, 1), make(chan string, 1)
	go func() { data, _ := io.ReadAll(stdoutReader); stdoutResult <- string(data) }()
	go func() { data, _ := io.ReadAll(stderrReader); stderrResult <- string(data) }()
	runErr := run()
	_ = stdoutWriter.Close()
	_ = stderrWriter.Close()
	os.Stdout, os.Stderr = originalStdout, originalStderr
	return <-stdoutResult, <-stderrResult, runErr
}

func TestParseFlowDiagnosticArgs(t *testing.T) {
	commandArgs, options, err := parseFlowDiagnosticArgs([]string{
		"pack", "--profile-actions", "--file", "main.go", "--cpu-profile", "scan.pprof", "--quiet",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := []string{"pack", "--file", "main.go", "--quiet"}
	if !reflect.DeepEqual(commandArgs, wantArgs) || !options.profileActions || options.cpuProfilePath != "scan.pprof" {
		t.Fatalf("parsed args = %v, %+v; want %v, action profiling and CPU profile scan.pprof", commandArgs, options, wantArgs)
	}
	commandArgs, options, err = parseFlowDiagnosticArgs([]string{"pack", "--", "--profile-actions", "--cpu-profile", "ignored.pprof"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(commandArgs, []string{"pack", "--", "--profile-actions", "--cpu-profile", "ignored.pprof"}) || options.profileActions || options.cpuProfilePath != "" {
		t.Fatalf("args following -- must remain command arguments: %v, %+v", commandArgs, options)
	}
	for _, args := range [][]string{
		{"--cpu-profile"},
		{"--cpu-profile="},
		{"--cpu-profile", "--profile-actions"},
		{"--cpu-profile", "one.pprof", "--cpu-profile=two.pprof"},
	} {
		if _, _, err := parseFlowDiagnosticArgs(args); err == nil {
			t.Errorf("invalid profiling args accepted: %v", args)
		}
	}
}

func TestFlowCLIProfileActionsKeepsJSONCleanAndOriginalCommand(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{"main.go": "package main\nfunc Main() {}\n"})
	t.Chdir(root)
	args := []string{"pack", "--file", "main.go", "--json", "--output", "-", "--profile-actions"}
	stdout, stderr, err := captureFlowCLIStreams(t, func() error { return execute(context.Background(), args) })
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Command   string `json:"command"`
		Operation string `json:"operation"`
		Content   string `json:"content"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("profiled --json output is invalid: %v\n%s", err, stdout)
	}
	if result.Command != "srcpack pack --file main.go --json --output - --profile-actions" || result.Operation != "pack" || !strings.Contains(result.Content, "func Main()") {
		t.Fatalf("unexpected profiled JSON result: %+v", result)
	}
	if !strings.Contains(stderr, "ACTION TREE") {
		t.Fatalf("action tree diagnostics missing from stderr: %s", stderr)
	}
	if strings.Contains(stdout, "ACTION TREE") {
		t.Fatal("action diagnostics corrupted JSON stdout")
	}
}

func TestFlowCLICPUProfileWritesArtifactWithoutActionTree(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{"main.go": "package main\nfunc Main() {}\n"})
	t.Chdir(root)
	args := []string{"pack", "--file", "main.go", "--stdout", "--quiet", "--cpu-profile=scan.pprof"}
	stdout, stderr, err := captureFlowCLIStreams(t, func() error { return execute(context.Background(), args) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "func Main()") {
		t.Fatalf("normal pack output missing: %s", stdout)
	}
	info, err := os.Stat("scan.pprof")
	if err != nil {
		t.Fatalf("CPU profile was not created: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("CPU profile file is empty")
	}
	if strings.Contains(stderr, "ACTION TREE") || !strings.Contains(stderr, "CPU PROFILE") {
		t.Fatalf("profiling diagnostics missing from stderr: %s", stderr)
	}
}

func TestFlowCLIPackSummaryStartsWithOriginalCommand(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{"main.go": "package main\nfunc Main() {}\n"})
	t.Chdir(root)
	args := []string{"pack", "--file", "main.go", "--prompt", "review API", "--output", "out.md"}
	_, stderr, err := captureFlowCLIStreams(t, func() error { return execute(context.Background(), args) })
	if err != nil {
		t.Fatal(err)
	}
	want := "Command: srcpack pack --file main.go --prompt 'review API' --output out.md\nSRCPACK"
	if !strings.HasPrefix(stderr, want) {
		t.Fatalf("summary did not start with the original invocation; want prefix %q, got:\n%s", want, stderr)
	}
	content, err := os.ReadFile("out.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "func Main()") || strings.HasPrefix(strings.TrimSpace(string(content)), "{") {
		t.Fatalf("normal output was not the expected rendered Markdown: %s", content)
	}
}

func TestFlowCLIPackExportedOnly(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{
		"main.go": "package main\n\nfunc Public() {}\n\nfunc private() {}\n",
	})
	t.Chdir(root)

	stdout, _, err := captureFlowCLIStreams(t, func() error {
		return execute(context.Background(), []string{
			"pack", "--file", "main.go", "--exported-only", "--output", "-", "--quiet",
		})
	})
	if err != nil {
		t.Fatalf("srcpack pack --exported-only failed: %v", err)
	}
	if !strings.Contains(stdout, "func Public()") {
		t.Fatalf("exported declaration missing from output:\n%s", stdout)
	}
	if strings.Contains(stdout, "func private()") {
		t.Fatalf("unexported declaration unexpectedly included:\n%s", stdout)
	}
}

func TestFlowCLIPackProfileTestFileDefaults(t *testing.T) {
	root := t.TempDir()
	for name, contents := range map[string]string{
		"main.go":      "package sample\nfunc ProductionMarker() {}\n",
		"main_test.go": "package sample\nfunc TestOnlyMarker() {}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)

	for _, tc := range []struct {
		profile   string
		wantTests bool
	}{
		{profile: "source"},
		{profile: "arch"},
		{profile: "api"},
		{profile: "impl"},
		{profile: "compact"},
		{profile: "dense"},
		{profile: "with-tests", wantTests: true},
	} {
		t.Run(tc.profile, func(t *testing.T) {
			stdout, _, err := captureFlowCLIStreams(t, func() error {
				return execute(context.Background(), []string{
					"pack", "--target", ".", "--profile", tc.profile, "--output", "-", "--quiet",
				})
			})
			if err != nil {
				t.Fatalf("srcpack pack --profile %s failed: %v", tc.profile, err)
			}
			if !strings.Contains(stdout, "ProductionMarker") {
				t.Fatalf("profile %s omitted production source:\n%s", tc.profile, stdout)
			}
			gotTests := strings.Contains(stdout, "TestOnlyMarker")
			if gotTests != tc.wantTests {
				t.Fatalf("profile %s includes test source = %t, want %t:\n%s", tc.profile, gotTests, tc.wantTests, stdout)
			}
		})
	}
}

func TestFlowCLIGlobalSourceProfileFiltersDirectoryAndKeepsOverrides(t *testing.T) {
	root := t.TempDir()
	for name, contents := range map[string]string{
		"main.go":      "package sample\nconst sourceMarker = \"fixture-source-marker\"\n",
		"main_test.go": "package sample\nconst testMarker = \"fixture-test-marker\"\n",
		"README.md":    "fixture-readme-marker\n",
		"tool.py":      "tool_marker = \"fixture-tool-marker\"\n",
		"package.json": `{"name":"fixture-config-marker"}`,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)

	run := func(args ...string) string {
		t.Helper()
		stdout, _, err := captureFlowCLIStreams(t, func() error {
			return execute(context.Background(), append([]string{"pack"}, args...))
		})
		if err != nil {
			t.Fatalf("srcpack pack %v failed: %v", args, err)
		}
		return stdout
	}

	for _, tc := range []struct {
		name      string
		args      []string
		wantTests bool
	}{
		{name: "global source", args: []string{"--profile", "source", "--output", "-", "--quiet"}},
		{name: "global source with explicit target", args: []string{"--profile", "source", "--target", ".", "--output", "-", "--quiet"}},
		{name: "selector source", args: []string{".#source", "--output", "-", "--quiet"}},
		{name: "global with-tests", args: []string{"--profile", "with-tests", "--output", "-", "--quiet"}, wantTests: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output := run(tc.args...)
			for _, marker := range []string{"fixture-source-marker", "fixture-tool-marker"} {
				if !strings.Contains(output, marker) {
					t.Errorf("profile output omitted %q", marker)
				}
			}
			for _, marker := range []string{"fixture-readme-marker", "fixture-config-marker"} {
				if strings.Contains(output, marker) {
					t.Errorf("profile output unexpectedly included %q", marker)
				}
			}
			gotTests := strings.Contains(output, "fixture-test-marker")
			if gotTests != tc.wantTests {
				t.Errorf("profile includes tests = %t, want %t", gotTests, tc.wantTests)
			}
		})
	}

	explicitFile := run("README.md#source", "--output", "-", "--quiet")
	if !strings.Contains(explicitFile, "fixture-readme-marker") {
		t.Fatal("explicit Markdown file selector was filtered out")
	}
	extensionOverride := run("--profile", "source", "--ext", "md", "--output", "-", "--quiet")
	if !strings.Contains(extensionOverride, "fixture-readme-marker") {
		t.Fatal("--ext md did not include Markdown in a global source-profile scan")
	}
	if strings.Contains(extensionOverride, "fixture-source-marker") {
		t.Fatal("--ext md unexpectedly included a Go source file")
	}
}

func TestFlowCLIPackWarnsWhenOnlyBinaryFilesAreSelected(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "asset.bin"), []byte{0x00, 0x01, 0xff}, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)

	_, stderr, err := captureFlowCLIStreams(t, func() error {
		return execute(context.Background(), []string{"pack", "--file", "asset.bin", "--stdout", "--quiet"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr, "Warning: no source files were included") {
		t.Fatalf("binary-only selection should explain the empty pack; stderr: %s", stderr)
	}
}

func TestFlowCLIPackWarnsWhenJavaScriptSignaturesAreUnsupported(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.js"), []byte("function createApplication() { return {}; }\nmodule.exports = createApplication();\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)

	_, stderr, err := captureFlowCLIStreams(t, func() error {
		return execute(context.Background(), []string{"pack", "--file", "index.js", "--profile", "arch", "--stdout", "--quiet"})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"JavaScript", "CommonJS", "#source"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("JavaScript signature warning missing %q; stderr: %s", want, stderr)
		}
	}
	if !strings.Contains(stderr, "1 JavaScript file(s)") {
		t.Fatalf("JavaScript signature warning did not report the matched file count: %s", stderr)
	}
}

func TestFlowCLIPackEmitsCommonJSSignatureWithoutWarning(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.js"), []byte("var createApplication = function() { return {}; };\nmodule.exports = createApplication;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)

	stdout, stderr, err := captureFlowCLIStreams(t, func() error {
		return execute(context.Background(), []string{"pack", "--file", "index.js", "--profile", "arch", "--stdout", "--quiet"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "function createApplication() {}") {
		t.Fatalf("CommonJS export signature missing from pack output: %s", stdout)
	}
	if strings.Contains(stderr, "Warning:") {
		t.Fatalf("supported CommonJS export unexpectedly produced a warning: %s", stderr)
	}
}

func TestFlowCLIPackMasksSecretsByDefault(t *testing.T) {
	secret := "sk-proj-" + strings.Repeat("R", 40)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "config.yml"), []byte("api_token: \""+secret+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)

	stdout, _, err := captureFlowCLIStreams(t, func() error {
		return execute(context.Background(), []string{"pack", "--include-config", "--output", "-"})
	})
	if err != nil {
		t.Fatal("srcpack pack failed")
	}
	if !strings.Contains(stdout, "[REDACTED_CREDENTIAL]") || strings.Contains(stdout, secret) {
		t.Fatal("default masking did not redact the included config value")
	}
}

func TestFlowCLINoMaskPreservesIncludedConfigSecret(t *testing.T) {
	const secret = "ghp_0123456789abcdefghijklmnopqrstuvwxyz"
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "config.yml"), []byte("token: "+secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)

	stdout, _, err := captureFlowCLIStreams(t, func() error {
		return execute(context.Background(), []string{"pack", "--include-config", "--no-mask", "--output", "-"})
	})
	if err != nil {
		t.Fatal("srcpack --no-mask failed")
	}
	if !strings.Contains(stdout, "config.yml") || !strings.Contains(stdout, secret) {
		t.Fatal("unmasked config content missing from output")
	}
	if strings.Contains(stdout, "[REDACTED_SECRET]") {
		t.Fatal("--no-mask unexpectedly redacted config content")
	}
}

func TestFlowCLIFindAcceptsStdoutFlag(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{"sample.go": "package sample\ntype UserService struct{}\n"})
	t.Chdir(root)
	stdout, _, err := captureFlowCLIStreams(t, func() error {
		return execute(context.Background(), []string{"find", "UserService", "--stdout"})
	})
	if err != nil {
		t.Fatalf("srcpack find --stdout failed: %v", err)
	}
	if !strings.Contains(stdout, "UserService") || !strings.Contains(stdout, "Found 1 match") {
		t.Fatalf("find stdout result = %q", stdout)
	}
}

func TestFlowCLIPackJSONOutputIsValidJSONWithoutHumanSummary(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{"main.go": "package main\nfunc Main() {}\n"})
	t.Chdir(root)
	args := []string{"pack", "--file", "main.go", "--json", "--output", "-"}
	stdout, stderr, err := captureFlowCLIStreams(t, func() error { return execute(context.Background(), args) })
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		SchemaVersion int    `json:"schema_version"`
		Command       string `json:"command"`
		Operation     string `json:"operation"`
		OutputPath    string `json:"output_path"`
		Content       string `json:"content"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("--json produced invalid JSON: %v\n%s", err, stdout)
	}
	if result.SchemaVersion != 1 || result.Operation != "pack" || result.OutputPath != "-" || !strings.Contains(result.Content, "func Main()") {
		t.Fatalf("unexpected JSON pack result: %#v", result)
	}
	if result.Command != "srcpack pack --file main.go --json --output -" {
		t.Fatalf("JSON command metadata = %q", result.Command)
	}
	if strings.Contains(stderr, "SRCPACK") || strings.Contains(stderr, "Completed in") {
		t.Fatalf("human-readable summary leaked in JSON mode: %s", stderr)
	}
}

func TestFlowCLIPackJSONFileOutputIsValidJSON(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{"main.go": "package main\nfunc Main() {}\n"})
	t.Chdir(root)
	args := []string{"pack", "--file", "main.go", "--json", "--output", "packed.json"}
	stdout, stderr, err := captureFlowCLIStreams(t, func() error { return execute(context.Background(), args) })
	if err != nil {
		t.Fatal(err)
	}
	if stdout != "" || stderr != "" {
		t.Fatalf("JSON file mode wrote unexpected terminal output; stdout=%q stderr=%q", stdout, stderr)
	}
	data, err := os.ReadFile("packed.json")
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("--json output file is invalid JSON: %v\n%s", err, data)
	}
	content, ok := result["content"].(string)
	if result["operation"] != "pack" || !ok || !strings.Contains(content, "func Main()") {
		t.Fatalf("unexpected JSON file result: %#v", result)
	}
}

func TestFlowCLIPackJSONCheckWritesJSONStatus(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{"main.go": "package main\nfunc Main() {}\n"})
	t.Chdir(root)
	args := []string{"pack", "--file", "main.go", "--json", "--output", "packed.json", "--check"}
	stdout, stderr, err := captureFlowCLIStreams(t, func() error { return execute(context.Background(), args) })
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Status string `json:"status"`
		Path   string `json:"path"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("--json --check produced invalid JSON: %v\n%s", err, stdout)
	}
	if result.Status != "NEW" || result.Path != "packed.json" || stderr != "" {
		t.Fatalf("unexpected JSON check result: %#v, stderr=%q", result, stderr)
	}
	if _, err := os.Stat("packed.json"); !os.IsNotExist(err) {
		t.Fatalf("check mode unexpectedly wrote packed.json: %v", err)
	}
}

func TestFlowCLIPackFailOnCheckDriftReturnsExitCode3(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{"main.go": "package main\nfunc Main() {}\n"})
	t.Chdir(root)
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"srcpack", "pack", "--file", "main.go", "--json", "--output", "packed.json", "--check", "--fail-on-change", "--no-start", "--quiet"}
	var exitCode int
	stdout, stderr, err := captureFlowCLIStreams(t, func() error {
		exitCode = run()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != 3 {
		t.Fatalf("exit code = %d, want 3; stderr=%s", exitCode, stderr)
	}
	var result struct {
		Status string `json:"status"`
		Path   string `json:"path"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("--json --check --fail-on-change produced invalid JSON: %v\n%s", err, stdout)
	}
	if result.Status != "NEW" || result.Path != "packed.json" {
		t.Fatalf("unexpected JSON status: %#v", result)
	}
	if stderr != "srcpack: check detected NEW output at \"packed.json\"\n" {
		t.Fatalf("unexpected drift diagnostic: %q", stderr)
	}
	if _, err := os.Stat("packed.json"); !os.IsNotExist(err) {
		t.Fatalf("check mode unexpectedly created packed.json: %v", err)
	}
}

func TestFlowCLIBareSelectorUsesPackDefaultRoute(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{"main.go": "package main\nfunc main() {}\n"})
	t.Chdir(root)
	stdout, stderr, err := captureFlowCLIStreams(t, func() error {
		return execute(context.Background(), []string{"main.go", "--stdout", "--no-start", "--no-end", "--quiet"})
	})
	if err != nil {
		t.Fatalf("selector-first pack route failed: %v; stderr: %s", err, stderr)
	}
	if !strings.Contains(stdout, "func main()") {
		t.Fatalf("selector-first route did not pack the file:\n%s", stdout)
	}
}

func TestFlowCLICommandAliases(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{
		"main.go":           "package main\nfunc main() {}\n",
		"nexss.srcpack.yml": "targets: {}\n",
	})
	t.Chdir(root)
	for _, args := range [][]string{
		{"p", "main.go", "--stdout", "--no-start", "--no-end", "--quiet"},
		{"profiles"},
		{"help"},
		{"validate"},
		{"type-list"},
		{"--version"},
	} {
		stdout, stderr, err := captureFlowCLIStreams(t, func() error {
			return execute(context.Background(), args)
		})
		if err != nil {
			t.Fatalf("alias %q failed: %v; stderr: %s", args, err, stderr)
		}
		if strings.TrimSpace(stdout) == "" {
			t.Errorf("alias %q produced no output", args)
		}
	}
}

func TestFlowCLIInitConfigAndNoJSONLeak(t *testing.T) {
	t.Chdir(t.TempDir())
	stdout, err := capturePolicyStdout(t, func() error { return execute(context.Background(), []string{"init"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "Next steps:") || strings.Contains(stdout, "\nnull\n") || strings.Contains(stdout, "\"config_body\"") {
		t.Fatalf("unexpected init output %q", stdout)
	}
	if _, err := os.Stat("nexss.srcpack.yml"); err != nil {
		t.Fatal(err)
	}
	stdout, err = capturePolicyStdout(t, func() error { return execute(context.Background(), []string{"config", "path"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.TrimSpace(stdout), "nexss.srcpack.yml") {
		t.Fatalf("unexpected config path output %q", stdout)
	}
}

func TestFlowCLIDashboardFormatsAndSortsWorkspaceFacts(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{
		"nexss.srcpack.yml": "targets:\n  zebra:\n    paths: [.]\n  alpha:\n    paths: [.]\nviews:\n  zeta: [z.go]\n  alpha: [a.go]\n",
	})
	t.Chdir(root)
	stdout, err := capturePolicyStdout(t, func() error {
		return execute(context.Background(), []string{"dashboard"})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Working in:  " + root,
		"Config:      nexss.srcpack.yml",
		"Targets:     alpha, zebra",
		"Views:       alpha, zeta",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("dashboard output omitted %q:\n%s", want, stdout)
		}
	}
}

func TestFlowCLIInitUnknownFlagAndFalseDoNotOverwrite(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if err := execute(context.Background(), []string{"init", "--does-not-exist"}); err == nil {
		t.Fatal("unknown flag accepted")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatal("invalid flags wrote files")
	}
	if err := os.WriteFile("nexss.srcpack.yml", []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := execute(context.Background(), []string{"init", "--force=false"}); err == nil {
		t.Fatal("false override ignored")
	}
	data, err := os.ReadFile("nexss.srcpack.yml")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "keep\n" {
		t.Fatalf("existing config changed %q", data)
	}
}

func TestFlowCLIInitInvalidTargetsDoesNotReset(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{"_srcpack/context.md": "keep generated\n", "_srcpack/notes.txt": "keep handwritten\n"})
	t.Chdir(root)
	if err := execute(context.Background(), []string{"init", "--reset", "targets", "missing-dir"}); err == nil {
		t.Fatal("missing target accepted")
	}
	for _, name := range []string{"context.md", "notes.txt"} {
		if _, err := os.Stat(filepath.Join("_srcpack", name)); err != nil {
			t.Fatalf("validation removed %s: %v", name, err)
		}
	}
}

func TestFlowCLIMixedCommaSelectorsKeepPerTargetProfiles(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{
		"a/a.go": "package a\nfunc A() string { return \"BODY_A\" }\n",
		"b/b.go": "package b\nfunc B() string { return \"BODY_B\" }\n",
		"c/c.go": "package c\nfunc C() string { return \"BODY_C\" }\n",
	})
	t.Chdir(root)
	if err := execute(context.Background(), []string{"pack", "a,b#arch", "c#source", "--output", "out.md", "--quiet"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("out.md")
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, name := range []string{"A() string", "B() string", "func C()"} {
		if !strings.Contains(s, name) {
			t.Fatalf("missing %s in output:\n%s", name, s)
		}
	}
	if strings.Contains(s, "BODY_A") || strings.Contains(s, "BODY_B") || !strings.Contains(s, "BODY_C") {
		t.Fatalf("per-target profiles lost: %s", s)
	}
}

func TestFlowCLIOpenEndedLineSelectorKeepsProfile(t *testing.T) {
	root := materializeWorkspace(t, map[string]string{
		"main.go": "package main\n\nfunc Selected() string {\n\treturn \"selected body\"\n}\n",
	})
	t.Chdir(root)
	if err := execute(context.Background(), []string{"main.go:1-#source", "--output", "out.md", "--quiet"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("out.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `return "selected body"`) {
		t.Fatalf("open-ended selector lost its source profile:\n%s", data)
	}
}
