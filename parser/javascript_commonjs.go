package parser

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/typescript/tsx"
	"github.com/smacker/go-tree-sitter/typescript/typescript"
)

const (
	jsFunctionDeclaration          = "function_declaration"
	jsGeneratorFunctionDeclaration = "generator_function_declaration"
	jsVariableDeclaration          = "variable_declaration"
	jsMethodDefinition             = "method_definition"
	jsIdentifier                   = "identifier"
	jsLexicalDeclaration           = "lexical_declaration"
	jsAbstractClassDeclaration     = "abstract_class_declaration"
	jsClassDeclaration             = "class_declaration"
	jsEnumDeclaration              = "enum_declaration"
	jsShorthandPropertyPattern     = "shorthand_property_identifier_pattern"
	jsForInStatement               = "for_in_statement"
	jsFunctionExpression           = "function_expression"
	jsGeneratorFunction            = "generator_function"
	jsArrowFunction                = "arrow_function"
	jsAssignmentPattern            = "assignment_pattern"
	jsStringLiteral                = "string"
	commonJSExportsName            = "exports"
	commonJSModuleName             = "module"
)

func isJSIdentifier(node *sitter.Node) bool {
	return node != nil && node.Type() == jsIdentifier
}

func isJavaScriptLike(lang string) bool {
	switch strings.ToLower(lang) {
	case "javascript", "jsx", "typescript", "tsx":
		return true
	default:
		return false
	}
}

type commonJSExportKind uint8

const (
	commonJSNoExport commonJSExportKind = iota
	commonJSExportsMember
	commonJSModuleMember
	commonJSWholeModule
)

type commonJSCollector struct {
	src                []byte
	bindings           map[string]*sitter.Node
	signaturesByName   map[string]string
	orderedNames       map[string]struct{}
	order              []string
	exportedNames      map[string]struct{}
	exportsAliasActive bool
	skipDefault        bool
}

func parseCommonJSSignatures(path string, src []byte) ([]string, int) {
	if !bytes.Contains(src, []byte(commonJSExportsName)) && !bytes.Contains(src, []byte("module.exports")) {
		return nil, 0
	}

	p := sitter.NewParser()
	defer p.Close()
	extension := strings.ToLower(filepath.Ext(path))
	if extension == ".jsx" || extension == ".tsx" {
		p.SetLanguage(tsx.GetLanguage())
	} else {
		p.SetLanguage(typescript.GetLanguage())
	}

	tree, err := p.ParseCtx(context.Background(), nil, src)
	if err != nil {
		return nil, 0
	}
	defer tree.Close()

	root := tree.RootNode()
	if root.HasError() || !commonJSAliasesAreUnambiguous(root, src) {
		return nil, 0
	}

	exportedNames, hasDefaultExport := existingESExports(root, src)
	collector := commonJSCollector{
		src:                src,
		bindings:           indexTopLevelJSCallables(root, src),
		signaturesByName:   make(map[string]string),
		orderedNames:       make(map[string]struct{}),
		order:              make([]string, 0),
		exportedNames:      exportedNames,
		exportsAliasActive: true,
		skipDefault:        hasDefaultExport,
	}

	for i := range int(root.NamedChildCount()) {
		if assignment := topLevelJSAssignment(root.NamedChild(i)); assignment != nil {
			collector.collect(assignment)
		}
	}

	signatures := collector.signatures()
	return signatures, len(signatures)
}

func topLevelJSAssignment(statement *sitter.Node) *sitter.Node {
	if statement.Type() != "expression_statement" || statement.NamedChildCount() == 0 {
		return nil
	}
	assignment := statement.NamedChild(0)
	if assignment.Type() != "assignment_expression" {
		return nil
	}
	return assignment
}

func (c *commonJSCollector) collect(assignment *sitter.Node) {
	left := assignment.ChildByFieldName("left")
	right := assignment.ChildByFieldName("right")
	if left == nil || right == nil {
		return
	}

	name, kind := commonJSExportTarget(left, c.src)
	switch kind {
	case commonJSWholeModule:
		c.reset()
		c.exportsAliasActive = false
		if c.skipDefault {
			return
		}
		if right.Type() == "object" {
			for i := range int(right.NamedChildCount()) {
				addCommonJSObjectProperty(right.NamedChild(i), c.src, c.bindings, c.set)
			}
			return
		}
		c.set("module.exports", commonJSDefaultExportSignature(right, c.src, c.bindings))
	case commonJSModuleMember:
		c.set(name, commonJSNamedSignature(name, right, c.src, c.bindings))
	case commonJSExportsMember:
		if c.exportsAliasActive {
			c.set(name, commonJSNamedSignature(name, right, c.src, c.bindings))
		}
	}
}

func (c *commonJSCollector) set(name, signature string) {
	if name == "" {
		return
	}
	if _, exists := c.exportedNames[name]; exists {
		return
	}
	if _, exists := c.orderedNames[name]; !exists {
		c.order = append(c.order, name)
		c.orderedNames[name] = struct{}{}
	}
	if signature == "" {
		delete(c.signaturesByName, name)
		return
	}
	c.signaturesByName[name] = signature
}

func (c *commonJSCollector) reset() {
	c.signaturesByName = make(map[string]string)
	c.orderedNames = make(map[string]struct{})
	c.order = c.order[:0]
}

func (c *commonJSCollector) signatures() []string {
	signatures := make([]string, 0, len(c.order))
	for _, name := range c.order {
		if signature := c.signaturesByName[name]; signature != "" {
			signatures = append(signatures, signature)
		}
	}
	return signatures
}

func indexTopLevelJSCallables(root *sitter.Node, src []byte) map[string]*sitter.Node {
	bindings := make(map[string]*sitter.Node)
	seen := make(map[string]struct{})
	for i := range int(root.NamedChildCount()) {
		indexJSDeclaration(root.NamedChild(i), src, bindings, seen)
	}
	markReassignedJSBindings(root, src, bindings)
	return bindings
}

func indexJSDeclaration(declaration *sitter.Node, src []byte, bindings map[string]*sitter.Node, seen map[string]struct{}) {
	if declaration == nil {
		return
	}
	if declaration.Type() == "export_statement" || declaration.Type() == "ambient_declaration" {
		for i := range int(declaration.NamedChildCount()) {
			indexJSDeclaration(declaration.NamedChild(i), src, bindings, seen)
		}
		return
	}

	switch declaration.Type() {
	case jsFunctionDeclaration, jsGeneratorFunctionDeclaration:
		name := declaration.ChildByFieldName("name")
		if isJSIdentifier(name) {
			addJSBinding(name.Content(src), declaration, bindings, seen)
		}
	case jsLexicalDeclaration, jsVariableDeclaration:
		for i := range int(declaration.NamedChildCount()) {
			declarator := declaration.NamedChild(i)
			if declarator.Type() != "variable_declarator" {
				continue
			}
			name := declarator.ChildByFieldName("name")
			value := declarator.ChildByFieldName("value")
			if isJSIdentifier(name) && value != nil && isJSCallable(value) {
				addJSBinding(name.Content(src), value, bindings, seen)
			} else {
				addJSBindingPattern(name, src, bindings, seen)
			}
		}
	case jsClassDeclaration, jsAbstractClassDeclaration, jsEnumDeclaration:
		name := declaration.ChildByFieldName("name")
		if isJSIdentifier(name) {
			addJSBinding(name.Content(src), nil, bindings, seen)
		}
	}
}

func addJSBindingPattern(pattern *sitter.Node, src []byte, bindings map[string]*sitter.Node, seen map[string]struct{}) {
	if pattern == nil {
		return
	}
	if isJSIdentifier(pattern) || pattern.Type() == jsShorthandPropertyPattern {
		addJSBinding(pattern.Content(src), nil, bindings, seen)
		return
	}
	for i := range int(pattern.NamedChildCount()) {
		addJSBindingPattern(pattern.NamedChild(i), src, bindings, seen)
	}
}

func addJSBinding(name string, callable *sitter.Node, bindings map[string]*sitter.Node, seen map[string]struct{}) {
	if _, exists := seen[name]; exists {
		bindings[name] = nil
		return
	}
	seen[name] = struct{}{}
	if isJSCallable(callable) {
		bindings[name] = callable
		return
	}
	bindings[name] = nil
}

func markReassignedJSBindings(root *sitter.Node, src []byte, bindings map[string]*sitter.Node) {
	shadowed := make(map[string]int)
	var visit func(*sitter.Node)
	visit = func(node *sitter.Node) {
		if node == nil {
			return
		}
		scopeNames := jsScopeNames(node, src)
		for name := range scopeNames {
			shadowed[name]++
		}
		switch node.Type() {
		case "assignment_expression", "augmented_assignment_expression", jsForInStatement:
			markAssignedJSNames(node.ChildByFieldName("left"), src, bindings, shadowed)
		case jsVariableDeclaration:
			markJSVarInitializers(node, src, bindings, shadowed)
		case "update_expression":
			for i := range int(node.NamedChildCount()) {
				markAssignedJSNames(node.NamedChild(i), src, bindings, shadowed)
			}
		}
		for i := range int(node.NamedChildCount()) {
			visit(node.NamedChild(i))
		}
		for name := range scopeNames {
			shadowed[name]--
			if shadowed[name] == 0 {
				delete(shadowed, name)
			}
		}
	}
	visit(root)
}

func markJSVarInitializers(declaration *sitter.Node, src []byte, bindings map[string]*sitter.Node, shadowed map[string]int) {
	for i := range int(declaration.NamedChildCount()) {
		declarator := declaration.NamedChild(i)
		if declarator.Type() != "variable_declarator" || declarator.ChildByFieldName("value") == nil {
			continue
		}
		name := declarator.ChildByFieldName("name")
		if isJSIdentifier(name) {
			if indexed, exists := bindings[name.Content(src)]; exists && indexed == declarator.ChildByFieldName("value") {
				continue
			}
		}
		markAssignedJSNames(name, src, bindings, shadowed)
	}
}

func jsScopeNames(node *sitter.Node, src []byte) map[string]struct{} {
	names := make(map[string]struct{})
	if node == nil {
		return names
	}
	switch node.Type() {
	case "statement_block", "switch_statement", "for_statement", jsForInStatement:
		collectJSBlockScopeNames(node, node, src, names)
	case "catch_clause":
		parameter := node.ChildByFieldName("parameter")
		if parameter == nil {
			parameter = node.ChildByFieldName("name")
		}
		collectJSBindingNames(parameter, src, names)
	case jsFunctionDeclaration, jsGeneratorFunctionDeclaration, jsFunctionExpression, jsGeneratorFunction, jsArrowFunction, jsMethodDefinition:
		if node.Type() == jsFunctionExpression || node.Type() == jsGeneratorFunction {
			collectJSBindingNames(node.ChildByFieldName("name"), src, names)
		}
		parameters := node.ChildByFieldName("parameters")
		if parameters == nil {
			parameters = node.ChildByFieldName("parameter")
		}
		collectJSBindingNames(parameters, src, names)
		collectJSVarNames(node, node, src, names)
	}
	return names
}

func collectJSBlockScopeNames(scope, node *sitter.Node, src []byte, names map[string]struct{}) {
	if node == nil {
		return
	}
	if node != scope && isJSFunctionScope(node) {
		if node.Type() == jsFunctionDeclaration || node.Type() == jsGeneratorFunctionDeclaration {
			collectJSBindingNames(node.ChildByFieldName("name"), src, names)
		}
		return
	}
	if node != scope && (node.Type() == "statement_block" || node.Type() == "switch_statement" || node.Type() == "for_statement" || node.Type() == jsForInStatement || node.Type() == "catch_clause") {
		return
	}
	switch node.Type() {
	case jsLexicalDeclaration:
		collectJSDeclaratorNames(node, src, names)
	case jsFunctionDeclaration, jsGeneratorFunctionDeclaration, jsClassDeclaration, jsAbstractClassDeclaration, jsEnumDeclaration:
		collectJSBindingNames(node.ChildByFieldName("name"), src, names)
	}
	for i := range int(node.NamedChildCount()) {
		collectJSBlockScopeNames(scope, node.NamedChild(i), src, names)
	}
}

func collectJSDeclaratorNames(declaration *sitter.Node, src []byte, names map[string]struct{}) {
	for i := range int(declaration.NamedChildCount()) {
		declarator := declaration.NamedChild(i)
		if declarator.Type() == "variable_declarator" {
			collectJSBindingNames(declarator.ChildByFieldName("name"), src, names)
		}
	}
}

func collectJSBindingNames(pattern *sitter.Node, src []byte, names map[string]struct{}) {
	if pattern == nil {
		return
	}
	switch pattern.Type() {
	case jsIdentifier, jsShorthandPropertyPattern:
		names[pattern.Content(src)] = struct{}{}
	case "required_parameter", "optional_parameter":
		binding := pattern.ChildByFieldName("pattern")
		if binding == nil {
			binding = pattern.ChildByFieldName("name")
		}
		collectJSBindingNames(binding, src, names)
	case "pair_pattern":
		value := pattern.ChildByFieldName("value")
		if value == nil && pattern.NamedChildCount() > 1 {
			value = pattern.NamedChild(int(pattern.NamedChildCount()) - 1)
		}
		collectJSBindingNames(value, src, names)
	case jsAssignmentPattern:
		collectJSBindingNames(pattern.ChildByFieldName("left"), src, names)
	default:
		for i := range int(pattern.NamedChildCount()) {
			collectJSBindingNames(pattern.NamedChild(i), src, names)
		}
	}
}

func collectJSVarNames(scope, node *sitter.Node, src []byte, names map[string]struct{}) {
	if node == nil {
		return
	}
	if node != scope && isJSFunctionScope(node) {
		return
	}
	if node.Type() == jsVariableDeclaration {
		collectJSDeclaratorNames(node, src, names)
	}
	for i := range int(node.NamedChildCount()) {
		collectJSVarNames(scope, node.NamedChild(i), src, names)
	}
}

func markAssignedJSNames(left *sitter.Node, src []byte, bindings map[string]*sitter.Node, shadowed map[string]int) {
	if left == nil {
		return
	}
	if isJSIdentifier(left) {
		name := left.Content(src)
		if _, exists := bindings[name]; exists && shadowed[name] == 0 {
			bindings[name] = nil
		}
		return
	}
	if left.Type() != "object_pattern" && left.Type() != "array_pattern" && left.Type() != jsAssignmentPattern {
		return
	}
	for i := range int(left.NamedChildCount()) {
		markAssignedJSNames(left.NamedChild(i), src, bindings, shadowed)
	}
}

func commonJSAliasesAreUnambiguous(root *sitter.Node, src []byte) bool {
	for i := range int(root.NamedChildCount()) {
		statement := root.NamedChild(i)
		if declaresCommonJSAlias(statement, src) || declaresHoistedCommonJSAlias(statement, src) || writesCommonJSAlias(statement, src) {
			return false
		}
	}
	return true
}

func declaresHoistedCommonJSAlias(statement *sitter.Node, src []byte) bool {
	if statement == nil || isJSFunctionScope(statement) {
		return false
	}
	if statement.Type() == jsVariableDeclaration {
		for i := range int(statement.NamedChildCount()) {
			name := statement.NamedChild(i).ChildByFieldName("name")
			if bindingPatternHasCommonJSAlias(name, src) {
				return true
			}
		}
	}
	for i := range int(statement.NamedChildCount()) {
		if declaresHoistedCommonJSAlias(statement.NamedChild(i), src) {
			return true
		}
	}
	return false
}

func declaresCommonJSAlias(statement *sitter.Node, src []byte) bool {
	if statement == nil {
		return false
	}
	if statement.Type() == "export_statement" || statement.Type() == "ambient_declaration" {
		for i := range int(statement.NamedChildCount()) {
			if declaresCommonJSAlias(statement.NamedChild(i), src) {
				return true
			}
		}
		return false
	}

	switch statement.Type() {
	case jsFunctionDeclaration, jsGeneratorFunctionDeclaration, jsClassDeclaration, jsAbstractClassDeclaration, jsEnumDeclaration:
		name := statement.ChildByFieldName("name")
		return isJSIdentifier(name) && isCommonJSAliasName(name.Content(src))
	case jsLexicalDeclaration, jsVariableDeclaration:
		for i := range int(statement.NamedChildCount()) {
			name := statement.NamedChild(i).ChildByFieldName("name")
			if bindingPatternHasCommonJSAlias(name, src) {
				return true
			}
		}
	case "import_statement":
		return importDeclaresCommonJSAlias(statement, src)
	}
	return false
}

func bindingPatternHasCommonJSAlias(pattern *sitter.Node, src []byte) bool {
	if pattern == nil {
		return false
	}
	switch pattern.Type() {
	case jsIdentifier, jsShorthandPropertyPattern:
		return isCommonJSAliasName(pattern.Content(src))
	case "required_parameter", "optional_parameter":
		binding := pattern.ChildByFieldName("pattern")
		if binding == nil {
			binding = pattern.ChildByFieldName("name")
		}
		return bindingPatternHasCommonJSAlias(binding, src)
	case "pair_pattern":
		value := pattern.ChildByFieldName("value")
		if value == nil && pattern.NamedChildCount() > 1 {
			value = pattern.NamedChild(int(pattern.NamedChildCount()) - 1)
		}
		return bindingPatternHasCommonJSAlias(value, src)
	case jsAssignmentPattern:
		return bindingPatternHasCommonJSAlias(pattern.ChildByFieldName("left"), src)
	}
	for i := range int(pattern.NamedChildCount()) {
		if bindingPatternHasCommonJSAlias(pattern.NamedChild(i), src) {
			return true
		}
	}
	return false
}

func importDeclaresCommonJSAlias(statement *sitter.Node, src []byte) bool {
	var visit func(*sitter.Node) bool
	visit = func(node *sitter.Node) bool {
		if node == nil {
			return false
		}
		if node.Type() == jsStringLiteral || node.Type() == "string_fragment" {
			return false
		}
		if (isJSIdentifier(node) || node.Type() == "shorthand_property_identifier") && isCommonJSAliasName(node.Content(src)) {
			return true
		}
		for i := range int(node.NamedChildCount()) {
			if visit(node.NamedChild(i)) {
				return true
			}
		}
		return false
	}
	return visit(statement)
}

func writesCommonJSAlias(statement *sitter.Node, src []byte) bool {
	return hasCommonJSAliasWrite(statement, src, make(map[string]int))
}

func hasCommonJSAliasWrite(node *sitter.Node, src []byte, shadowed map[string]int) bool {
	if node == nil || isJSFunctionScope(node) {
		return false
	}
	scopeNames := jsScopeNames(node, src)
	for name := range scopeNames {
		shadowed[name]++
	}
	defer func() {
		for name := range scopeNames {
			shadowed[name]--
			if shadowed[name] == 0 {
				delete(shadowed, name)
			}
		}
	}()
	if commonJSAliasWriteAtNode(node, src, shadowed) {
		return true
	}
	for i := range int(node.NamedChildCount()) {
		if hasCommonJSAliasWrite(node.NamedChild(i), src, shadowed) {
			return true
		}
	}
	return false
}

func commonJSAliasWriteAtNode(node *sitter.Node, src []byte, shadowed map[string]int) bool {
	switch node.Type() {
	case "assignment_expression", "augmented_assignment_expression", jsForInStatement:
		left := node.ChildByFieldName("left")
		if isJSIdentifier(left) {
			name := left.Content(src)
			return isCommonJSAliasName(name) && shadowed[name] == 0
		}
		if left != nil && (left.Type() == "object_pattern" || left.Type() == "array_pattern" || left.Type() == jsAssignmentPattern) {
			return patternWritesUnshadowedCommonJSAlias(left, src, shadowed)
		}
	case "update_expression":
		for i := range int(node.NamedChildCount()) {
			child := node.NamedChild(i)
			if isJSIdentifier(child) {
				name := child.Content(src)
				if isCommonJSAliasName(name) && shadowed[name] == 0 {
					return true
				}
			}
		}
	}
	return false
}

func patternWritesUnshadowedCommonJSAlias(pattern *sitter.Node, src []byte, shadowed map[string]int) bool {
	if pattern == nil {
		return false
	}
	switch pattern.Type() {
	case jsIdentifier, jsShorthandPropertyPattern:
		name := pattern.Content(src)
		return isCommonJSAliasName(name) && shadowed[name] == 0
	case "pair_pattern":
		value := pattern.ChildByFieldName("value")
		if value == nil && pattern.NamedChildCount() > 1 {
			value = pattern.NamedChild(int(pattern.NamedChildCount()) - 1)
		}
		return patternWritesUnshadowedCommonJSAlias(value, src, shadowed)
	case jsAssignmentPattern:
		return patternWritesUnshadowedCommonJSAlias(pattern.ChildByFieldName("left"), src, shadowed)
	}
	for i := range int(pattern.NamedChildCount()) {
		if patternWritesUnshadowedCommonJSAlias(pattern.NamedChild(i), src, shadowed) {
			return true
		}
	}
	return false
}

func isJSFunctionScope(node *sitter.Node) bool {
	switch node.Type() {
	case jsFunctionDeclaration, jsGeneratorFunctionDeclaration, jsFunctionExpression, jsGeneratorFunction, jsArrowFunction, jsMethodDefinition:
		return true
	default:
		return false
	}
}

func isCommonJSAliasName(name string) bool {
	return name == commonJSExportsName || name == commonJSModuleName
}

func existingESExports(root *sitter.Node, src []byte) (map[string]struct{}, bool) {
	names := make(map[string]struct{})
	hasDefault := false
	for i := range int(root.NamedChildCount()) {
		statement := root.NamedChild(i)
		if statement.Type() != "export_statement" {
			continue
		}
		isDefault := false
		for j := range int(statement.ChildCount()) {
			if statement.Child(j).Type() == "default" {
				isDefault = true
			}
		}
		if isDefault {
			hasDefault = true
			continue
		}
		for j := range int(statement.NamedChildCount()) {
			collectESExportNames(statement.NamedChild(j), src, names)
		}
	}
	return names, hasDefault
}

func collectESExportNames(node *sitter.Node, src []byte, names map[string]struct{}) {
	if node == nil {
		return
	}
	switch node.Type() {
	case jsFunctionDeclaration, jsGeneratorFunctionDeclaration, jsClassDeclaration, jsAbstractClassDeclaration, jsEnumDeclaration:
		if name := node.ChildByFieldName("name"); isJSIdentifier(name) {
			names[name.Content(src)] = struct{}{}
		}
	case jsLexicalDeclaration, jsVariableDeclaration:
		for i := range int(node.NamedChildCount()) {
			name := node.NamedChild(i).ChildByFieldName("name")
			if isJSIdentifier(name) {
				names[name.Content(src)] = struct{}{}
			}
		}
	case "export_clause":
		for i := range int(node.NamedChildCount()) {
			specifier := node.NamedChild(i)
			if specifier.Type() != "export_specifier" {
				continue
			}
			name := specifier.ChildByFieldName("alias")
			if name == nil {
				name = specifier.ChildByFieldName("name")
			}
			if name != nil {
				names[name.Content(src)] = struct{}{}
			}
		}
	}
}

func commonJSExportTarget(left *sitter.Node, src []byte) (name string, kind commonJSExportKind) {
	if left == nil {
		return "", commonJSNoExport
	}
	object := left.ChildByFieldName("object")
	property := left.ChildByFieldName("property")
	computed := false
	if left.Type() == "subscript_expression" {
		property = left.ChildByFieldName("index")
		computed = true
	} else if left.Type() != "member_expression" {
		return "", commonJSNoExport
	}
	if object == nil || property == nil {
		return "", commonJSNoExport
	}
	propertyName := commonJSPropertyName(property, src)
	if computed && property.Type() != jsStringLiteral {
		propertyName = ""
	}

	if isJSIdentifier(object) && object.Content(src) == commonJSExportsName {
		return propertyName, commonJSExportsMember
	}
	if isModuleExportsMember(object, src) {
		return propertyName, commonJSModuleMember
	}
	if isJSIdentifier(object) && object.Content(src) == commonJSModuleName && property.Type() == "property_identifier" && property.Content(src) == commonJSExportsName {
		return "", commonJSWholeModule
	}
	return "", commonJSNoExport
}

func isModuleExportsMember(node *sitter.Node, src []byte) bool {
	if node == nil || node.Type() != "member_expression" {
		return false
	}
	object := node.ChildByFieldName("object")
	property := node.ChildByFieldName("property")
	return isJSIdentifier(object) && object.Content(src) == commonJSModuleName &&
		property != nil && property.Type() == "property_identifier" && property.Content(src) == commonJSExportsName
}

func commonJSPropertyName(node *sitter.Node, src []byte) string {
	if node == nil {
		return ""
	}
	switch node.Type() {
	case "property_identifier", jsIdentifier, "shorthand_property_identifier":
		return node.Content(src)
	case jsStringLiteral:
		return simpleQuotedIdentifier(node.Content(src))
	case "computed_property_name":
		if node.NamedChildCount() == 1 && node.NamedChild(0).Type() == jsStringLiteral {
			return commonJSPropertyName(node.NamedChild(0), src)
		}
		return ""
	default:
		return ""
	}
}

func simpleQuotedIdentifier(raw string) string {
	if len(raw) < 3 || (raw[0] != '\'' && raw[0] != '"') || raw[len(raw)-1] != raw[0] {
		return ""
	}
	name := raw[1 : len(raw)-1]
	if strings.ContainsAny(name, "\\\"'") || !isSafeSignatureName(name) {
		return ""
	}
	return name
}

func addCommonJSObjectProperty(property *sitter.Node, src []byte, bindings map[string]*sitter.Node, set func(string, string)) {
	switch property.Type() {
	case "pair":
		key := property.ChildByFieldName("key")
		value := property.ChildByFieldName("value")
		name := commonJSPropertyName(key, src)
		if name != "" && value != nil {
			set(name, commonJSNamedSignature(name, value, src, bindings))
		}
	case jsMethodDefinition:
		name := commonJSPropertyName(property.ChildByFieldName("name"), src)
		if name != "" {
			set(name, formatCommonJSNamedCallable(name, property, src))
		}
	case "shorthand_property_identifier":
		name := property.Content(src)
		if callable := bindings[name]; callable != nil {
			set(name, formatCommonJSNamedCallable(name, callable, src))
		} else {
			set(name, "")
		}
	}
}

func commonJSNamedSignature(name string, value *sitter.Node, src []byte, bindings map[string]*sitter.Node) string {
	if isJSCallable(value) {
		return formatCommonJSNamedCallable(name, value, src)
	}
	if isJSIdentifier(value) {
		if callable := bindings[value.Content(src)]; callable != nil {
			return formatCommonJSNamedCallable(name, callable, src)
		}
	}
	return ""
}

func commonJSDefaultExportSignature(value *sitter.Node, src []byte, bindings map[string]*sitter.Node) string {
	if isJSCallable(value) {
		expression := formatCommonJSCallableExpression(value, src)
		if expression != "" {
			return "module.exports = " + expression
		}
	}
	if isJSIdentifier(value) {
		if callable := bindings[value.Content(src)]; callable != nil {
			return formatCommonJSNamedCallable(value.Content(src), callable, src)
		}
	}
	return ""
}

func isJSCallable(node *sitter.Node) bool {
	if node == nil {
		return false
	}
	switch node.Type() {
	case jsFunctionExpression, jsGeneratorFunction, jsFunctionDeclaration, jsGeneratorFunctionDeclaration, jsArrowFunction, jsMethodDefinition:
		return !isJSAccessor(node)
	default:
		return false
	}
}

func isJSAccessor(node *sitter.Node) bool {
	if node == nil || node.Type() != jsMethodDefinition {
		return false
	}
	for i := range int(node.ChildCount()) {
		switch node.Child(i).Type() {
		case "get", "set":
			return true
		}
	}
	return false
}

func formatCommonJSNamedCallable(name string, callable *sitter.Node, src []byte) string {
	if !isSafeSignatureName(name) || !isJSCallable(callable) || callable.ChildByFieldName("body") == nil {
		return ""
	}
	parameters := commonJSParameters(callable, src)
	if parameters == "" {
		return ""
	}

	var signature strings.Builder
	if hasJSChild(callable, "async") {
		signature.WriteString("async ")
	}
	signature.WriteString("function")
	if hasJSChild(callable, "*") {
		signature.WriteByte('*')
	}
	signature.WriteByte(' ')
	signature.WriteString(name)
	if typeParameters := callable.ChildByFieldName("type_parameters"); typeParameters != nil {
		signature.WriteString(typeParameters.Content(src))
	}
	signature.WriteString(parameters)
	if returnType := callable.ChildByFieldName("return_type"); returnType != nil {
		signature.WriteString(returnType.Content(src))
	}
	signature.WriteString(" {}")
	return signature.String()
}

func formatCommonJSCallableExpression(callable *sitter.Node, src []byte) string {
	body := callable.ChildByFieldName("body")
	if body == nil || int(body.StartByte()) < int(callable.StartByte()) {
		return ""
	}
	head := strings.TrimSpace(string(src[int(callable.StartByte()):int(body.StartByte())]))
	if head == "" {
		return ""
	}
	return head + " {}"
}

func commonJSParameters(callable *sitter.Node, src []byte) string {
	parameters := callable.ChildByFieldName("parameters")
	if parameters != nil {
		if parameters.Type() == "formal_parameters" {
			return parameters.Content(src)
		}
		return "(" + parameters.Content(src) + ")"
	}
	parameter := callable.ChildByFieldName("parameter")
	if parameter != nil {
		return "(" + parameter.Content(src) + ")"
	}
	return ""
}

func hasJSChild(node *sitter.Node, childType string) bool {
	for i := range int(node.ChildCount()) {
		if node.Child(i).Type() == childType {
			return true
		}
	}
	return false
}

func isSafeSignatureName(name string) bool {
	if name == "" || isReservedJSWord(name) {
		return false
	}
	for i, char := range name {
		valid := char == '_' || char == '$' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
		if i > 0 {
			valid = valid || char >= '0' && char <= '9'
		}
		if !valid {
			return false
		}
	}
	return true
}

func isReservedJSWord(word string) bool {
	switch word {
	case "arguments", "await", "break", "case", "catch", "class", "const", "continue", "debugger", "default", "delete", "do", "else", "enum", "eval", "export", "extends", "false", "finally", "for", "function", "if", "implements", "import", "in", "instanceof", "interface", "let", "new", "null", "package", "private", "protected", "public", "return", "static", "super", "switch", "this", "throw", "true", "try", "typeof", "var", "void", "while", "with", "yield":
		return true
	default:
		return false
	}
}
