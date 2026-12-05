package parser

import (
	"errors"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"sort"
	"strings"
)

const goSnippetPackage = "package srcpack\n"

type goBodyRange struct {
	start int
	end   int
}

func isGoLanguage(lang string) bool {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "go", "golang":
		return true
	default:
		return false
	}
}

// stripGoFunctionLiteralBodies removes callback implementations from retained
// Go value declarations. The shared extractor strips FuncDecl bodies but keeps
// function literals in exported variable initializers, so signature mode must
// sanitize those snippets before they are rendered. Invalid snippets are
// omitted rather than risking an implementation-body leak.
func stripGoFunctionLiteralBodies(snippets []string) []string {
	cleaned := make([]string, 0, len(snippets))
	for _, snippet := range snippets {
		sanitized, changed, err := stripGoFunctionLiteralBodiesFromSnippet(snippet)
		if err != nil {
			continue
		}
		if changed {
			snippet = sanitized
		}
		if strings.TrimSpace(snippet) != "" {
			cleaned = append(cleaned, snippet)
		}
	}
	return cleaned
}

func stripGoFunctionLiteralBodiesFromSnippet(snippet string) (string, bool, error) {
	source := goSnippetPackage + snippet
	fset := token.NewFileSet()
	file, err := goparser.ParseFile(fset, "", source, goparser.ParseComments)
	if err != nil {
		return snippet, false, err
	}
	tokenFile := fset.File(file.Pos())
	if tokenFile == nil {
		return snippet, false, nil
	}

	var bodies []goBodyRange
	var invalidRange bool
	for _, decl := range file.Decls {
		ast.Inspect(decl, func(node ast.Node) bool {
			literal, ok := node.(*ast.FuncLit)
			if !ok || literal.Body == nil {
				return true
			}

			start := tokenFile.Offset(literal.Body.Lbrace) + 1 - len(goSnippetPackage)
			end := tokenFile.Offset(literal.Body.Rbrace) - len(goSnippetPackage)
			if start < 0 || end < start || end > len(snippet) {
				invalidRange = true
				return false
			}
			if end > start {
				bodies = append(bodies, goBodyRange{start: start, end: end})
			}
			// An outer literal's body removal also removes any nested literals.
			return false
		})
	}
	if invalidRange {
		return snippet, false, errors.New("function literal body is outside the Go snippet")
	}
	if len(bodies) == 0 {
		return snippet, false, nil
	}

	sort.Slice(bodies, func(i, j int) bool { return bodies[i].start > bodies[j].start })
	for _, body := range bodies {
		snippet = snippet[:body.start] + snippet[body.end:]
	}
	return snippet, true, nil
}
