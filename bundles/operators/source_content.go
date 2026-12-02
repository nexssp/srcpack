package operators

import (
	"bytes"
	"context"
	"sort"
	"strings"
	"unicode/utf8"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/rust"
)

const (
	pythonLanguage = "python"
	phpLanguage    = "php"
)

type sourceByteRange struct {
	start int
	end   int
}

func isBinaryContent(content []byte) bool {
	if bytes.IndexByte(content, 0) >= 0 {
		return true
	}
	return !utf8.Valid(content)
}

// stripHashComments removes Python and PHP hash comments outside quoted strings.
// Python's triple-quoted strings are kept intact; PHP's #[attribute] syntax is
// not interpreted as a comment.
//
//nolint:gocyclo // One state machine is clearer than parallel scanners for each language.
func stripHashComments(source []byte, lang string) []byte {
	if lang != pythonLanguage && lang != phpLanguage {
		return source
	}

	out := make([]byte, 0, len(source))
	var quote byte
	triple := false
	escape := false
	for i := 0; i < len(source); i++ {
		b := source[i]
		if quote != 0 {
			out = append(out, b)
			if escape {
				escape = false
				continue
			}
			if b == '\\' {
				escape = true
				continue
			}
			if b == quote {
				if triple && i+2 < len(source) && source[i+1] == quote && source[i+2] == quote {
					out = append(out, source[i+1], source[i+2])
					i += 2
					quote = 0
					triple = false
				} else if !triple {
					quote = 0
				}
			}
			continue
		}

		if isHashCommentStart(source, i, lang) {
			for i < len(source) && source[i] != '\n' {
				i++
			}
			if i < len(source) {
				out = append(out, '\n')
			}
			continue
		}

		if b == '\'' || b == '"' || (lang == phpLanguage && b == '`') {
			quote = b
			if lang == pythonLanguage && i+2 < len(source) && source[i+1] == b && source[i+2] == b {
				triple = true
				out = append(out, b, b, b)
				i += 2
				continue
			}
		}
		out = append(out, b)
	}
	return out
}

func isHashCommentStart(source []byte, index int, lang string) bool {
	if source[index] != '#' {
		return false
	}
	return lang != phpLanguage || index+1 >= len(source) || source[index+1] != '['
}

// stripRustTestItems removes items gated by #[cfg(test)] or #[test] while
// preserving line endings so source coordinates after a removed test block
// remain stable.
func stripRustTestItems(ctx context.Context, source []byte) []byte {
	parser := sitter.NewParser()
	defer parser.Close()
	parser.SetLanguage(rust.GetLanguage())

	tree, err := parser.ParseCtx(ctx, nil, source)
	if err != nil || tree == nil {
		return source
	}
	defer tree.Close()

	var ranges []sourceByteRange
	collectRustTestRanges(tree.RootNode(), source, &ranges)
	if len(ranges) == 0 {
		return source
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].start < ranges[j].start })

	filtered := make([]byte, 0, len(source))
	cursor := 0
	for _, span := range ranges {
		if span.start < cursor || span.start < 0 || span.end > len(source) || span.end < span.start {
			continue
		}
		filtered = append(filtered, source[cursor:span.start]...)
		for _, b := range source[span.start:span.end] {
			if b == '\n' || b == '\r' {
				filtered = append(filtered, b)
			}
		}
		cursor = span.end
	}
	filtered = append(filtered, source[cursor:]...)
	return filtered
}

func collectRustTestRanges(node *sitter.Node, source []byte, ranges *[]sourceByteRange) {
	for i := 0; i < int(node.ChildCount()); {
		child := node.Child(i)
		if child.Type() == "attribute_item" {
			start := int(child.StartByte())
			isTest := isRustTestAttribute(child.Content(source))
			next := i + 1
			for next < int(node.ChildCount()) && node.Child(next).Type() == "attribute_item" {
				isTest = isTest || isRustTestAttribute(node.Child(next).Content(source))
				next++
			}
			if isTest && next < int(node.ChildCount()) {
				item := node.Child(next)
				*ranges = append(*ranges, sourceByteRange{start: start, end: int(item.EndByte())})
				i = next + 1
				continue
			}
		}

		collectRustTestRanges(child, source, ranges)
		i++
	}
}

func isRustTestAttribute(attribute string) bool {
	normalized := strings.Join(strings.Fields(attribute), "")
	return normalized == "#[test]" || normalized == "#[cfg(test)]"
}
