package operators_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexssp/srcpack/bundles/operators"
)

func TestNFlowSummaryIncludesDeclarationsSignaturesAndActions(t *testing.T) {
	root := t.TempDir()
	const source = `@schema CreateRequest {}
@schema CreateResponse {}
@pipeline create_order(order_req: !CreateRequest): !CreateResponse
  orders.create(payload: "SUMMARY_BODY_MARKER")
@end
`
	writeFile(t, root, "main.nflow", source)
	t.Chdir(root)
	path := filepath.Join(root, "main.nflow")

	for _, profile := range []string{"arch", "api"} {
		t.Run(profile, func(t *testing.T) {
			got := nflowSummaryForTest(t, path, profile)
			for _, want := range []string{
				"@schema CreateRequest",
				"@schema CreateResponse",
				"@pipeline create_order(order_req: !CreateRequest): !CreateResponse",
				"actions: orders.create",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("%s summary omitted %q:\n%s", profile, want, got)
				}
			}
			if strings.Contains(got, "SUMMARY_BODY_MARKER") {
				t.Errorf("%s summary exposed pipeline arguments/body:\n%s", profile, got)
			}
		})
	}
}

func TestNFlowSummaryIncludesImportedMacrosAndExpandedActions(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "shared.nflow", `@macro notify() {
  notifications.send(payload: "INCLUDED_MACRO_BODY_MARKER")
}
`)
	writeFile(t, root, "main.nflow", `@include "shared.nflow" AS billing
@macro audit() {
  audit.record(payload: "LOCAL_MACRO_BODY_MARKER")
}
@pipeline run
  @audit() -> billing.@notify()
@end
`)
	t.Chdir(root)
	got := nflowSummaryForTest(t, filepath.Join(root, "main.nflow"), "api")

	for _, want := range []string{
		"includes:\n  - billing",
		"@macro audit()",
		"@macro billing.notify()",
		"@pipeline run",
		"actions: audit.record, notifications.send",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("summary omitted %q:\n%s", want, got)
		}
	}
	for _, secret := range []string{"INCLUDED_MACRO_BODY_MARKER", "LOCAL_MACRO_BODY_MARKER"} {
		if strings.Contains(got, secret) {
			t.Errorf("summary exposed macro arguments/body marker %q:\n%s", secret, got)
		}
	}
}

func TestNFlowAPISummaryPreservesLeadingDocumentationComments(t *testing.T) {
	root := t.TempDir()
	const source = `# Public request documentation.
@schema CreateRequest {}
/*
 * Create-order API documentation.
 */
@pipeline create_order(order_req: !CreateRequest)
  orders.create(payload: "COMMENT_BODY_MARKER")
@end
`
	writeFile(t, root, "main.nflow", source)
	t.Chdir(root)
	path := filepath.Join(root, "main.nflow")

	api := nflowSummaryForTest(t, path, "api")
	for _, want := range []string{
		"# Public request documentation.",
		"* Create-order API documentation.",
		"@pipeline create_order(order_req: !CreateRequest)",
	} {
		if !strings.Contains(api, want) {
			t.Errorf("api summary omitted %q:\n%s", want, api)
		}
	}
	if strings.Contains(api, "COMMENT_BODY_MARKER") {
		t.Fatalf("api summary exposed pipeline body:\n%s", api)
	}
	if !strings.Contains(api, "  */\n  @pipeline create_order(order_req: !CreateRequest)") {
		t.Fatalf("api summary did not align pipeline documentation with its entry:\n%s", api)
	}

	arch := nflowSummaryForTest(t, path, "arch")
	if strings.Contains(arch, "Public request documentation") || strings.Contains(arch, "Create-order API documentation") {
		t.Fatalf("arch summary retained comments:\n%s", arch)
	}
}

func TestNFlowUppercaseExtensionGetsStructuralSummary(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "main.NFLOW", "@pipeline run\n  jobs.run(payload: \"UPPERCASE_BODY_MARKER\")\n@end\n")
	t.Chdir(root)
	path := filepath.Join(root, "main.NFLOW")
	got := nflowSummaryForTest(t, path, "arch")
	if !strings.Contains(got, "NFlow structure (arch)") || !strings.Contains(got, "actions: jobs.run") {
		t.Fatalf("uppercase .NFLOW file was not structurally summarized:\n%s", got)
	}
	if strings.Contains(got, "UPPERCASE_BODY_MARKER") {
		t.Fatalf("uppercase .NFLOW summary exposed pipeline body:\n%s", got)
	}
}

func TestNFlowSourceAndImplementationProfilesRemainVerbatim(t *testing.T) {
	root := t.TempDir()
	const source = `# FULL_SOURCE_COMMENT
@pipeline execute
  jobs.run(payload: "FULL_BODY_MARKER")
@end
`
	writeFile(t, root, "main.nflow", source)
	t.Chdir(root)
	path := filepath.Join(root, "main.nflow")

	for _, profile := range []string{"source", "impl"} {
		t.Run(profile, func(t *testing.T) {
			got := nflowSummaryForTest(t, path, profile)
			if !bytes.Equal([]byte(got), []byte(source)) {
				t.Fatalf("%s profile changed NFlow source:\n got: %q\nwant: %q", profile, got, source)
			}
		})
	}
}

func TestNFlowOnlySigUsesStructuralSummaryAndCountsPipelines(t *testing.T) {
	root := t.TempDir()
	const source = `# Documentation is opt-in for ad-hoc signature-only runs.
@schema OrderRequest {}
@schema OrderResult {}
@pipeline create_order(order_req: !OrderRequest): !OrderResult
  orders.create(payload: "ONLY_SIG_BODY_MARKER")
@end
@pipeline cancel_order(order_id: string)
  orders.cancel(payload: "ONLY_SIG_BODY_MARKER")
@end
`
	writeFile(t, root, "main.nflow", source)
	t.Chdir(root)
	path := filepath.Join(root, "main.nflow")

	files := collectSource(t, operators.PackConfig{
		Targets:      []string{path},
		OnlySig:      true,
		ExportedOnly: true,
	})
	if len(files) != 1 {
		t.Fatalf("source emitted %d files, want one", len(files))
	}
	parsed := runASTParse(t, files[0])
	if len(parsed) != 1 {
		t.Fatalf("AST parser emitted %d files, want one", len(parsed))
	}
	got := string(parsed[0].Content)
	for _, want := range []string{
		"@schema OrderRequest",
		"@schema OrderResult",
		"@pipeline create_order(order_req: !OrderRequest): !OrderResult",
		"@pipeline cancel_order(order_id: string)",
		"actions: orders.create",
		"actions: orders.cancel",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("only-sig NFlow summary omitted %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"ONLY_SIG_BODY_MARKER", "Documentation is opt-in"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("only-sig NFlow summary retained %q:\n%s", unwanted, got)
		}
	}
	if parsed[0].FuncCount != 2 {
		t.Errorf("pipeline count = %d, want 2", parsed[0].FuncCount)
	}
	if len(parsed[0].Snippets) != 0 {
		t.Errorf("only-sig NFlow summary returned %d raw snippets, want none", len(parsed[0].Snippets))
	}
}

func TestNFlowOnlySigCommentsFollowCommentsOption(t *testing.T) {
	root := t.TempDir()
	const source = `# Request documentation.
@schema Request {}
# Pipeline documentation.
@pipeline run(req: !Request)
  jobs.run(payload: "ONLY_SIG_DOCUMENTED_BODY")
@end
`
	writeFile(t, root, "main.nflow", source)
	t.Chdir(root)
	path := filepath.Join(root, "main.nflow")

	for _, tc := range []struct {
		name     string
		comments bool
		wantDocs bool
	}{
		{name: "comments off", wantDocs: false},
		{name: "comments on", comments: true, wantDocs: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := collectSource(t, operators.PackConfig{
				Targets:      []string{path},
				OnlySig:      true,
				ExportedOnly: true,
				Comments:     tc.comments,
			})
			if len(files) != 1 {
				t.Fatalf("source emitted %d files, want one", len(files))
			}
			parsed := runASTParse(t, files[0])
			if len(parsed) != 1 {
				t.Fatalf("AST parser emitted %d files, want one", len(parsed))
			}
			got := string(parsed[0].Content)
			if strings.Contains(got, "ONLY_SIG_DOCUMENTED_BODY") {
				t.Fatalf("only-sig NFlow summary exposed the pipeline body:\n%s", got)
			}
			for _, doc := range []string{"# Request documentation.", "# Pipeline documentation."} {
				if strings.Contains(got, doc) != tc.wantDocs {
					t.Errorf("docs present = %v, want %v for %q:\n%s", strings.Contains(got, doc), tc.wantDocs, doc, got)
				}
			}
		})
	}
}

func nflowSummaryForTest(t *testing.T, path, profile string) string {
	t.Helper()
	files := collectSource(t, operators.PackConfig{
		Targets:        []string{path},
		TargetProfiles: map[string]string{path: profile},
	})
	if len(files) != 1 {
		t.Fatalf("source emitted %d files, want one", len(files))
	}
	parsed := runASTParse(t, files[0])
	if len(parsed) != 1 {
		t.Fatalf("AST parser emitted %d files, want one", len(parsed))
	}
	return string(parsed[0].Content)
}
