package operators

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nexssp/flow/extensions/fs"
	"github.com/nexssp/flow/runner"
	"github.com/nexssp/kernel/action"

	"github.com/nexssp/srcpack/bundles/terminal"
)

const (
	outputFieldContent = "content"
	outputFieldColor   = "color"
)

// OutputPolicy describes the already-resolved output behavior. Actions execute
// the selected operation; they do not choose which operations are appropriate.
type OutputPolicy struct {
	Mode            string `json:"mode"`
	SaveState       bool   `json:"save_state"`
	Path            string `json:"path"`
	Copy            bool   `json:"copy"`
	FailOnChange    bool   `json:"fail_on_change"`
	Preview         bool   `json:"preview"`
	Quiet           bool   `json:"quiet"`
	Color           string `json:"color"`
	JSON            bool   `json:"json"`
	TrailingNewline bool   `json:"trailing_newline"`
	StartedAt       int64  `json:"started_at"`
}

// OutputEnvelope carries the content and policy through output actions.
type OutputEnvelope struct {
	Policy        OutputPolicy     `json:"policy"`
	Content       string           `json:"content"`
	Status        string           `json:"status,omitempty"`
	RenderedItems int              `json:"rendered_items"`
	ReportPrefix  string           `json:"report_prefix,omitempty"`
	ReportSuffix  string           `json:"report_suffix,omitempty"`
	RemoteSources []map[string]any `json:"remote_sources,omitempty"`
}

// OutputDriftError marks a new or modified check result for automation.
type OutputDriftError struct {
	Status string
	Path   string
}

func (e *OutputDriftError) Error() string {
	return fmt.Sprintf("check detected %s output at %q", e.Status, e.Path)
}

// ExitCode returns the dedicated status used for check-mode drift.
func (e *OutputDriftError) ExitCode() int { return 3 }

// joinOutputAction retains empty-stream information without changing content.
func joinOutputAction(_ context.Context, files []fs.FileContent) (map[string]any, error) {
	return map[string]any{outputFieldContent: JoinRendered(files), "items": len(files)}, nil
}

// Flow predicates address JSON field names. Return explicit maps, not nested Go
// structs (expr does not apply json tags when traversing nested struct values).
func outputEffect(name string, effect func(context.Context, OutputEnvelope) (OutputEnvelope, error)) action.AnyAction {
	return action.New(name, func(ctx context.Context, input map[string]any) (map[string]any, error) {
		envelope, err := outputEnvelopeFromMap(input)
		if err != nil {
			return nil, err
		}
		out, err := effect(ctx, envelope)
		if err != nil {
			return nil, err
		}
		return outputEnvelopeMap(out), nil
	}).Build()
}

func outputEnvelopeFromMap(input map[string]any) (OutputEnvelope, error) {
	var content string
	if value, ok := input[outputFieldContent]; ok {
		text, ok := value.(string)
		if !ok {
			return OutputEnvelope{}, fmt.Errorf("output content has type %T, want string", value)
		}
		content = text
	}
	fields := make(map[string]any, len(input))
	for key, value := range input {
		if key != outputFieldContent {
			fields[key] = value
		}
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return OutputEnvelope{}, fmt.Errorf("encode output envelope: %w", err)
	}
	var envelope OutputEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return OutputEnvelope{}, fmt.Errorf("decode output envelope: %w", err)
	}
	envelope.Content = content
	return envelope, nil
}

func outputEnvelopeMap(out OutputEnvelope) map[string]any {
	result := map[string]any{
		outputFieldContent: out.Content, "rendered_items": out.RenderedItems, "status": out.Status,
		"policy": map[string]any{
			"mode": out.Policy.Mode, "path": out.Policy.Path, "copy": out.Policy.Copy, "fail_on_change": out.Policy.FailOnChange, "preview": out.Policy.Preview, "json": out.Policy.JSON, "save_state": out.Policy.SaveState,
			"quiet": out.Policy.Quiet, outputFieldColor: out.Policy.Color, "trailing_newline": out.Policy.TrailingNewline,
			"started_at": out.Policy.StartedAt,
		},
		"report_prefix": out.ReportPrefix, "report_suffix": out.ReportSuffix,
	}
	if len(out.RemoteSources) > 0 {
		result["remote_sources"] = out.RemoteSources
	}
	return result
}

// OutputActions exposes output effects and their data-only rendering adapter.
func OutputActions() []action.AnyAction {
	return outputActionsWithClipboardWriter(writeSystemClipboard)
}

func outputActionsWithClipboardWriter(writeClipboard func(string) error) []action.AnyAction {
	return []action.AnyAction{
		action.New("srcpack.join_output", joinOutputAction).Build(),
		outputEffect("srcpack.sanitize_output", sanitizeOutputAction),
		outputEffect("srcpack.write_output", writeOutputAction),
		outputEffect("srcpack.check_output", checkOutputAction),
		outputEffect("srcpack.print_output", printOutputAction),
		outputEffect("srcpack.copy_output", func(ctx context.Context, envelope OutputEnvelope) (OutputEnvelope, error) {
			return copyOutputActionWithWriter(ctx, envelope, writeClipboard)
		}),
		action.New("srcpack.report_output", reportOutputMapAction).Build(),
	}
}

func sanitizeOutputAction(ctx context.Context, envelope OutputEnvelope) (OutputEnvelope, error) {
	envelope.Content = runner.SanitizeOutputText(ctx, envelope.Content)
	return envelope, nil
}

func writeOutputAction(_ context.Context, envelope OutputEnvelope) (OutputEnvelope, error) {
	parent := filepath.Dir(envelope.Policy.Path)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return envelope, fmt.Errorf("create output directory: %w", err)
	}
	if err := os.WriteFile(envelope.Policy.Path, []byte(envelope.Content), 0o600); err != nil {
		return envelope, fmt.Errorf("write output: %w", err)
	}
	return envelope, nil
}

func checkOutputAction(_ context.Context, envelope OutputEnvelope) (OutputEnvelope, error) {
	current, err := os.ReadFile(envelope.Policy.Path)
	switch {
	case err != nil && !os.IsNotExist(err):
		return envelope, fmt.Errorf("read existing output: %w", err)
	case os.IsNotExist(err):
		envelope.Status = "NEW"
	case bytes.Equal(current, []byte(envelope.Content)):
		envelope.Status = "UNCHANGED"
	default:
		envelope.Status = "MODIFIED"
	}
	if envelope.Policy.JSON {
		payload, err := json.Marshal(struct {
			Status string `json:"status"`
			Path   string `json:"path"`
		}{Status: envelope.Status, Path: envelope.Policy.Path})
		if err != nil {
			return envelope, fmt.Errorf("encode JSON check result: %w", err)
		}
		if _, err := fmt.Fprintln(os.Stdout, string(payload)); err != nil {
			return envelope, err
		}
		if envelope.Policy.FailOnChange && envelope.Status != "UNCHANGED" {
			return envelope, &OutputDriftError{Status: envelope.Status, Path: envelope.Policy.Path}
		}
		return envelope, nil
	}
	if _, err := fmt.Fprintf(os.Stdout, "[%s] %s\n", envelope.Status, envelope.Policy.Path); err != nil {
		return envelope, err
	}
	if envelope.Policy.FailOnChange && envelope.Status != "UNCHANGED" {
		return envelope, &OutputDriftError{Status: envelope.Status, Path: envelope.Policy.Path}
	}
	return envelope, nil
}

func printOutputAction(_ context.Context, envelope OutputEnvelope) (OutputEnvelope, error) {
	content := envelope.Content
	if envelope.Policy.TrailingNewline {
		content += "\n"
	}
	if _, err := fmt.Fprint(os.Stdout, content); err != nil {
		return envelope, err
	}
	return envelope, nil
}

func copyOutputActionWithWriter(_ context.Context, envelope OutputEnvelope, writeClipboard func(string) error) (OutputEnvelope, error) {
	input := func(yield func(fs.FileContent, error) bool) {
		if envelope.RenderedItems > 0 {
			yield(fs.FileContent{Content: []byte(envelope.Content)}, nil)
		}
	}
	for _, err := range clipboardWithWriter(ClipboardConfig{Enabled: true, Quiet: envelope.Policy.Quiet}, writeClipboard)(input) {
		if err != nil {
			return envelope, err
		}
	}
	return envelope, nil
}

func reportOutputMapAction(ctx context.Context, input map[string]any) (map[string]any, error) {
	envelope, err := outputEnvelopeFromMap(input)
	if err != nil {
		return nil, err
	}
	reportOutputAction(ctx, envelope)
	return input, nil
}

func reportOutputAction(_ context.Context, envelope OutputEnvelope) {
	if envelope.Policy.Quiet || envelope.Policy.JSON {
		return
	}
	color := terminal.ColorEnabled(envelope.Policy.Color, os.Stderr)
	if envelope.ReportPrefix != "" {
		duration := time.Since(time.Unix(0, envelope.Policy.StartedAt)).Round(time.Millisecond).String()
		status := envelope.ReportPrefix + duration
		if envelope.Policy.Copy && color {
			status = "\x1b[1;32m" + status + "\x1b[0m"
		}
		fmt.Fprint(os.Stderr, status, envelope.ReportSuffix)
	}
	reportRemoteSources(envelope.RemoteSources)
	if envelope.Policy.Copy && envelope.Policy.Preview && envelope.RenderedItems > 0 {
		heading := "Preview:"
		if color {
			heading = "\x1b[1;36m" + heading + "\x1b[0m"
		}
		preview, truncated := boundedOutputPreview(envelope.Content)
		fmt.Fprintln(os.Stderr, heading)
		if preview == "" {
			fmt.Fprintln(os.Stderr, "(empty package)")
		} else {
			fmt.Fprintln(os.Stderr, preview)
		}
		if truncated {
			fmt.Fprintln(os.Stderr, "… preview truncated; only the preview is shortened, not the full destination output.")
		}
	}
}

func reportRemoteSources(sources []map[string]any) {
	if len(sources) == 0 {
		return
	}
	fmt.Fprintln(os.Stderr, "GitHub selector sources:")
	for _, source := range sources {
		reportRemoteSource(source)
	}
}

type sourceStringField struct {
	key   string
	label string
}

func reportRemoteSource(source map[string]any) {
	locator := sourceString(source, "source")
	if locator == "" {
		locator = "(unknown source)"
	}
	details := remoteSourceDetails(source)
	if len(details) == 0 {
		fmt.Fprintf(os.Stderr, "  - %s\n", locator)
		return
	}
	fmt.Fprintf(os.Stderr, "  - %s (%s)\n", locator, strings.Join(details, "; "))
}

func remoteSourceDetails(source map[string]any) []string {
	details := make([]string, 0, 12)
	details = appendSourceStrings(details, source,
		sourceStringField{"source_mode", "mode="},
		sourceStringField{"requested_mode", "requested="},
		sourceStringField{"resolution", ""},
		sourceStringField{"local_path", "checkout="},
		sourceStringField{"branch", "branch="},
		sourceStringField{"working_tree", "working-tree="},
	)
	if dirtyPaths := numericCount(source["dirty_paths"]); dirtyPaths > 0 {
		details = append(details, fmt.Sprintf("changed-paths=%d", dirtyPaths))
	}
	details = appendSourceStrings(details, source,
		sourceStringField{"ecosystem", "ecosystem="},
		sourceStringField{"package", "package="},
		sourceStringField{"package_version", "package-version="},
	)
	modulePath := sourceString(source, "module_path")
	moduleVersion := sourceString(source, "module_version")
	if modulePath != "" || moduleVersion != "" {
		module := modulePath
		if moduleVersion != "" {
			module += "@" + moduleVersion
		}
		details = append(details, "module="+module)
	}
	return appendSourceStrings(details, source,
		sourceStringField{"resolved_ref", "ref="},
		sourceStringField{"commit", "commit="},
	)
}

func appendSourceStrings(details []string, source map[string]any, fields ...sourceStringField) []string {
	for _, field := range fields {
		if value := sourceString(source, field.key); value != "" {
			if field.label == "" {
				details = append(details, value)
			} else {
				details = append(details, field.label+value)
			}
		}
	}
	return details
}

func sourceString(source map[string]any, key string) string {
	value, _ := source[key].(string)
	return value
}

func numericCount(value any) int {
	switch n := value.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		if n >= 0 && n <= float64(int(^uint(0)>>1)) {
			return int(n)
		}
	}
	return 0
}
