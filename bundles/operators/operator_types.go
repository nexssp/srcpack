package operators

import (
	"encoding/json"
	"fmt"

	"github.com/nexssp/flow/extensions/fs"
)

type StatEntry struct {
	RelPath   string
	Size      int64
	FuncCount int
}

type PackConfig struct {
	Targets        []string          `json:"targets" cli:"targets,target,t"`
	SourceMode     string            `json:"source_mode,omitempty"`
	Files          []string          `json:"files" cli:"files,file,f"`
	TargetProfiles map[string]string `json:"target_profiles"`
	TargetExcludes map[string]string `json:"target_excludes"`
	TargetPrompts  map[string]string `json:"target_prompts"`
	// Remote materialization keeps filesystem roots separate from stable labels.
	TargetRoots        map[string]string `json:"target_roots,omitempty"`
	TargetLabels       map[string]string `json:"target_labels,omitempty"`
	TargetMetadataJSON string            `json:"target_metadata_json,omitempty"`
	Ext                string            `json:"ext" cli:"ext"`
	NeedFuncCount      bool              `json:"need_func_count"`
	Tests              bool              `json:"tests" cli:"tests"`
	NoTests            bool              `json:"no_tests" cli:"no-tests"`
	NoGenerated        bool              `json:"no_generated" cli:"no-generated"`
	NoDeps             bool              `json:"no_deps" cli:"no-deps"`
	NoExamples         bool              `json:"no_examples" cli:"no-examples"`
	Examples           []string          `json:"examples"`
	Comments           bool              `json:"comments" cli:"comments"`
	OnlySig            bool              `json:"only_sig" cli:"only-sig"`
	Dense              bool              `json:"dense" cli:"dense"`
	Mask               bool              `json:"mask" cli:"mask"`
	IncludeConfig      bool              `json:"include_config" cli:"include-config"`
	MaxLines           int               `json:"max_lines" cli:"max-lines"`
	MaxLinesHead       int               `json:"max_lines_head"`
	MaxLinesTail       int               `json:"max_lines_tail"`
	TrimBlankLines     bool              `json:"trim_blank_lines" cli:"trim-blank-lines"`
	TrimIndent         bool              `json:"trim_indent" cli:"trim-indent"`
	ExportedOnly       bool              `json:"exported_only" cli:"exported-only"`
	Exclude            string            `json:"exclude" cli:"exclude,x"`
	Prompt             string            `json:"prompt" cli:"prompt"`
	Editor             string            `json:"editor" cli:"editor,e"`
	Output             string            `json:"output" cli:"o,output"`
	Copy               bool              `json:"copy" cli:"copy,c"`
	Preview            bool              `json:"preview" cli:"preview"`
	NoCopy             bool              `json:"no_copy" cli:"no-copy"`
	TreeOnly           bool              `json:"tree_only" cli:"tree-only"`
	FullTree           bool              `json:"full_tree" cli:"full-tree"`
	Depth              int               `json:"depth" cli:"depth,L"`
	Changed            bool              `json:"changed" cli:"changed,m"`
	Since              string            `json:"since" cli:"since"`
	Modified           bool              `json:"modified"`
	Staged             bool              `json:"staged"`
	// ChangedPaths is the Repo-selected path set handed off by NFlow.
	// ChangedPathsProvided distinguishes an empty result from no handoff.
	ChangedPaths         []string `json:"changed_paths,omitempty"`
	ChangedPathsProvided bool     `json:"changed_paths_provided,omitempty"`
	DiffOnly             bool     `json:"diff_only"`
	DiffContent          string   `json:"diff_content"`
	Quiet                bool     `json:"quiet" cli:"quiet,q"`
	Color                string   `json:"color" cli:"color"`
	CostROI              bool     `json:"cost"`
	DirPrefix            bool     `json:"dir_prefix"`
	NoHeader             bool     `json:"no_header"`
	NoPrompt             bool     `json:"no_prompt"`
	NoStart              bool     `json:"no_start"`
	NoEnd                bool     `json:"no_end"`

	MaxFileSize  int64 `json:"max_file_size"`
	MaxFilesScan int64 `json:"max_files_scan"`
	MaxTokens    int64 `json:"max_tokens"`
	MaxFiles     int64 `json:"max_files"`

	DenseOverride    *bool `json:"dense_override"`
	OnlySigOverride  *bool `json:"only_sig_override"`
	CommentsOverride *bool `json:"comments_override"`
	NoTestsOverride  *bool `json:"no_tests_override"`
}

type packTargetMetadata struct {
	Profiles map[string]string `json:"target_profiles"`
	Excludes map[string]string `json:"target_excludes"`
	Prompts  map[string]string `json:"target_prompts"`
	Roots    map[string]string `json:"target_roots"`
	Labels   map[string]string `json:"target_labels"`
}

// EncodeFlowTargetMetadata keeps case-sensitive path keys opaque while PackConfig
// crosses Flow projections, which also expose snake_case aliases for map keys.
func (cfg *PackConfig) EncodeFlowTargetMetadata() error {
	if cfg == nil {
		return nil
	}
	data, err := json.Marshal(packTargetMetadata{
		Profiles: cfg.TargetProfiles,
		Excludes: cfg.TargetExcludes,
		Prompts:  cfg.TargetPrompts,
		Roots:    cfg.TargetRoots,
		Labels:   cfg.TargetLabels,
	})
	if err != nil {
		return fmt.Errorf("encode target metadata: %w", err)
	}
	cfg.TargetMetadataJSON = string(data)
	cfg.TargetProfiles = nil
	cfg.TargetExcludes = nil
	cfg.TargetPrompts = nil
	cfg.TargetRoots = nil
	cfg.TargetLabels = nil
	return nil
}

// DecodeFlowTargetMetadata restores path-keyed maps after the Flow boundary.
func (cfg *PackConfig) DecodeFlowTargetMetadata() error {
	if cfg == nil || cfg.TargetMetadataJSON == "" {
		return nil
	}
	var metadata packTargetMetadata
	if err := json.Unmarshal([]byte(cfg.TargetMetadataJSON), &metadata); err != nil {
		return fmt.Errorf("decode target metadata: %w", err)
	}
	cfg.TargetProfiles = metadata.Profiles
	cfg.TargetExcludes = metadata.Excludes
	cfg.TargetPrompts = metadata.Prompts
	cfg.TargetRoots = metadata.Roots
	cfg.TargetLabels = metadata.Labels
	cfg.TargetMetadataJSON = ""
	return nil
}

type ParsedFile struct {
	fs.FileMeta
	Content         []byte
	Snippets        []string
	FuncCount       int
	Lines           int
	SourceStartLine int  `json:"source_start_line,omitempty"`
	SourceEndLine   int  `json:"source_end_line,omitempty"`
	Sliced          bool `json:"sliced,omitempty"`
	// SourceURL is an optional immutable, human-clickable source citation.
	// Remote sources use a commit-pinned GitHub blob URL with line anchors.
	SourceURL       string           `json:"source_url,omitempty"`
	SymbolSpans     []SymbolSpan     `json:"symbol_spans,omitempty"`
	LineSpans       []SourceLineSpan `json:"line_spans,omitempty"`
	IsRaw           bool
	IsFull          bool
	Omitted         bool
	OmitReason      string
	ExpandTree      bool
	Hash            string
	AbsPath         string
	Profile         string
	Prompt          string
	ParseOptions    ParseOptions
	ParseOptionsSet bool
}

type SymbolSpan struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Receiver  string `json:"receiver,omitempty"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

// SourceLineSpan maps one nonblank rendered body line back to its original file range.
type SourceLineSpan struct {
	OutputLine      int `json:"output_line"`
	SourceStartLine int `json:"source_start_line"`
	SourceEndLine   int `json:"source_end_line"`
}

type ParseOptions struct {
	OnlySig        bool
	Dense          bool
	Comments       bool
	NeedFuncCount  bool
	Mask           bool
	IncludeConfig  bool
	MaxLines       int
	MaxLinesHead   int
	MaxLinesTail   int
	ExportedOnly   bool
	TrimIndent     bool
	TrimBlankLines bool
}
