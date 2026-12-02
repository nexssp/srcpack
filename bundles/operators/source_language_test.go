package operators

import "testing"

func TestDetectLangJavaScriptExtensions(t *testing.T) {
	for _, extension := range []string{".js", ".jsx", ".mjs", ".cjs"} {
		t.Run(extension, func(t *testing.T) {
			if got := detectLang("example" + extension); got != "javascript" {
				t.Fatalf("detectLang(example%s) = %q, want javascript", extension, got)
			}
		})
	}
}
