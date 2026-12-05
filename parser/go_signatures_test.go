package parser

import (
	"strings"
	"testing"
)

func TestParseGoSignatureModeRemovesFunctionLiteralBodies(t *testing.T) {
	const source = `package sample

// PublicAction documents the public action.
var PublicAction = action.NewStream("sample", func(ctx context.Context) error {
	return errors.New("GO_API_CLOSURE_BODY_MARKER")
})
`
	got, err := Parse("action.go", []byte(source), "go", Options{RemoveBodyFunc: true, ExportedOnly: true})
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	joined := strings.Join(got.Snippets, "\n")
	for _, want := range []string{"PublicAction documents the public action.", "var PublicAction", "action.NewStream", "func(ctx context.Context) error"} {
		if !strings.Contains(joined, want) {
			t.Errorf("signature snippets omitted %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, "GO_API_CLOSURE_BODY_MARKER") || strings.Contains(joined, "return errors.New") {
		t.Fatalf("signature snippets retained a function-literal body: %s", joined)
	}
}

func TestParseGoWithoutSignatureBodyRemovalPreservesFunctionLiteralBody(t *testing.T) {
	const source = `package sample
var PublicAction = action.NewStream("sample", func() int { return implementationMarker() })
`
	got, err := Parse("action.go", []byte(source), "go", Options{})
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if !strings.Contains(strings.Join(got.Snippets, "\n"), "implementationMarker()") {
		t.Fatalf("regular parser mode unexpectedly removed the function-literal body: %#v", got)
	}
}
