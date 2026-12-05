# srcpack cheat sheet

## Selector grammar

```
path[,path...][~exclude[,exclude...]][#profile][@prompt]
```

| Slot | Example |
|---|---|
| Path | `src`, `main.go`, `backend` |
| Expand one folder in the summary tree | `src/...` |
| Exclude | `~tests,vendor` |
| Profile | `#arch`, `#impl`, `#source`, `#dense` |
| Prompt | `@find auth bugs`, `@prompt.md` |
| Line range | `file.go:10-40`, `file.go:10-`, `file.go:-40`, `file.go:10` |

Compose:
```sh
srcpack "src#arch" "internal/auth#source@review" "cmd~tests#impl"
srcpack "../flow#source" "../../nexss_ecosystem/kernel/...#arch"
srcpack cookbook
```

Folder selectors already include files recursively. The default summary tree shows each selected folder as a top-level entry; `--tree-depth N` reveals additional levels under every selected folder, while a trailing `/...` (or `\...` on Windows) recursively expands only that selector's branch in the summary.

## GitHub source mode

```sh
srcpack --source-mode auto   'github:OWNER/REPO//PATH#source'       # matching nearby checkout, else GitHub (default)
srcpack --source-mode local  'github:OWNER/REPO//PATH#source'       # require one matching checkout
srcpack --source-mode remote 'github:OWNER/REPO//PATH?ref=TAG#source' # always fetch; explicit refs stay remote in auto
```

The `source_mode` config key also accepts `auto`, `local`, or `remote`. Local provenance includes the checkout, commit, branch, and clean/dirty state. `local` rejects explicit `?ref=` selectors.

## Profiles

| Profile | Bodies | Comments | Tests |
|---|:---:|:---:|:---:|
| `arch` | — | — | — |
| `api` | — | ✓ | — |
| `impl` | ✓ | — | — |
| `source` | ✓ | ✓ | — |
| `with-tests` | ✓ | ✓ | ✓ |
| `compact` | ✓ | — | — |
| `dense` | — | — | — |

## Everyday commands

```sh
# First look
srcpack arch

# One subsystem, full source
srcpack impl -t auth

# Mixed fidelity
srcpack "framework#dense" "app#source"

# Opt-in config context (secrets masked by default)
srcpack arch --include-config

# Prompt attached
srcpack "auth~tests#impl@find auth bugs"

# Only changed files
srcpack arch --modified
srcpack arch --staged
srcpack arch --since HEAD~3

# Full diff prepended
srcpack impl --modified --diff-only

# Tests matching local style
srcpack with-tests -t payments

# Tree only, no content
srcpack tree --tree-only

# Regenerate every target
srcpack update
srcpack update arch
srcpack update --check
```

`srcpack tree` writes `_srcpack/tree.md` by default; use `-o PATH` or `--stdout` to choose another destination.

## Views

```sh
srcpack "src#arch" "auth#source" --save-view auth-review
srcpack auth-review
srcpack view list
srcpack view show auth-review
srcpack view delete auth-review
```

## Setup

```sh
srcpack init                    # starter config + ignore file
srcpack init targets cmd internal pkg # starter config with named targets
srcpack init --force            # overwrite existing config
srcpack init --reset            # also clean _srcpack/
srcpack doctor                  # validate
```

## Config CRUD

```sh
srcpack target list
srcpack target show backend
srcpack target add auth internal/auth main.go
srcpack target delete auth

srcpack prompt list
srcpack prompt add security "Audit for auth bypasses."
srcpack prompt show security
srcpack prompt delete security

srcpack profile list
srcpack profile show arch

srcpack editor list
srcpack editor show zed
```

## Inspection

```sh
srcpack                          # dashboard
srcpack list                     # built-in profiles
srcpack info arch                # profile details
srcpack config path              # config file path
srcpack config show              # effective merged config
srcpack types                    # file-type aliases
srcpack . --ext json,yaml        # pass extension suffixes, not type labels
srcpack health                   # service status
srcpack demo                     # small AST demo
srcpack clean --dry-run          # preview cleanup
```

## All flags

```sh
# Selection
-t, --target PATH
-f, --file PATH
-p, --profile NAME
    --source-mode MODE   auto|local|remote (default: auto)
    --ext LIST
    --exclude LIST
    --max-files N        (default: 4,096 included source files)
    --max-tokens N       (default: 1,100,000 estimated tokens)

# Transformation
    --dense
    --only-sig
    --comments / --no-comments
    --exported-only
    --mask / --mask-secrets / --no-mask
    --include-config
    --max-lines N
    --max-lines-head N
    --max-lines-tail N
    --trim-blank-lines
    --trim-indent

# Filters
    --no-tests / --tests
    --no-generated
    --no-deps
    --no-examples / --examples

# Prompt
    --prompt TEXT

# Views
    --save-view NAME
    --as NAME             (alias for --save-view)

# Output
-e, --editor NAME     markdown|zed|claude|fold|raw
-o, --output PATH     save to a file; - prints the full result to stdout
    --stdout          print the full result to stdout (same as -o -; conflicts with -o FILE)
    --copy             copy the full result to the clipboard (default without a destination)
    --preview          show a short preview when copying (off by default)
    --no-copy          disable clipboard output; without a destination, use stdout
    --dir-prefix
    --color auto|always|never
-q, --quiet

# Tree
    --tree
    --tree-only
    --tree-files
    --full-tree
    --tree-depth N
-L, --depth N

# Git
    --modified, -m
    --staged
    --since REF
    --changed, --incremental
    --diff-only

# Control
    --check
    --cost, --roi       selected-source savings only; excludes framing and added diffs
    --plan, --explain   resolved settings only; no file list or final-size estimate
    --no-header
    --no-prompt
    --no-start
    --no-end
    --config PATH
-C, --cwd DIR
    --save-view NAME

# Diagnostics (host-side; diagnostics go to stderr)
    --profile-actions      nested action tree with inclusive/self wall time
    --cpu-profile FILE     Go CPU pprof for the Flow runner execution; does not attach the action hook
```

The profiling flags are removed before srcpack's NFlow CLI normalization, but
the original invocation remains in command metadata. `--cpu-profile` profiles
the Flow runner in the same srcpack process without attaching the action-tree
hook; use `--profile-actions` separately when that tree is needed. CPU profiling
does not include earlier argv normalization or runner configuration setup, and
an existing CPU-profile file is replaced.

Genuinely sliced file headers inline their inclusive 1-based source range, such as `## internal/auth/service.go:80-140`; whole-file headers keep the plain path, and one-line slices collapse to `:N`. The `${SOURCE_RANGE}` placeholder is available to custom `file_start` templates; raw, none, and text presets remain empty. Structured source records retain complete `line_spans`, `symbol_spans`, and commit-pinned `source_url` provenance, and custom templates can use `${SOURCE_URL}` for a clickable citation. Coordinates are per-file and never refer to positions in the concatenated pack. Blank, synthetic, ambiguous, or unmatched lines may be unmapped. GitHub links retain their required `#Lx-Ly` anchors. Go signature profiles also include per-symbol original line spans; symbol selection is not yet supported.

## Config file shape

```yaml
# nexss.srcpack.yml

source_mode: auto

prompts:
  security: "Audit for auth bypasses."
  review:   "Find logic errors and cite file paths."

options:
  strip_comments: true
  remove_body_func: true
  no_tests: true
  no_generated: true
  no_deps: true

targets:
  backend:
    dir:  [cmd, internal]
    files: [main.go]
  auth:
    dir: [internal/auth]
    targets: [backend]

profiles:
  arch:
    options: { exported_only: true }

views:
  auth-review:
    - "src#arch"
    - "internal/auth#source@review"
```

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success |
| 1 | Runtime error (pack failed, config invalid) |
| 2 | Usage error (bad flag, missing argument) |
