package operators

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/nexssp/kernel/xerr"
)

const (
	defaultMaxFileSize          int64 = 10 << 20 // 10 MiB
	defaultMaxFilesScan         int64 = 200_000
	defaultMaxFilesPerSelection int64 = 4096 // Bound per-file memory amplification in pack runs.
	defaultMaxTokens            int64 = 1_100_000
)

const estimatedBytesPerToken = 3.5

// Guardrails enforces per-scan safety limits. A non-positive limit is
// treated as "use the default" rather than "unlimited" — an unbounded
// scan is never the caller's intent.
type Guardrails struct {
	MaxFileSize  int64
	MaxFilesScan int64

	scanned atomic.Int64
}

// NewGuardrails returns a Guardrails with defaults applied for any
// non-positive limit.
func NewGuardrails(maxFileSize, maxFilesScan int64) *Guardrails {
	if maxFileSize <= 0 {
		maxFileSize = defaultMaxFileSize
	}
	if maxFilesScan <= 0 {
		maxFilesScan = defaultMaxFilesScan
	}
	return &Guardrails{MaxFileSize: maxFileSize, MaxFilesScan: maxFilesScan}
}

// CheckFile counts the file against MaxFilesScan and rejects files
// larger than MaxFileSize with xerr.Forbidden. A nil receiver is a
// no-op so callers can disable the limits.
func (g *Guardrails) CheckFile(path string, info os.FileInfo) error {
	if g == nil {
		return nil
	}
	if g.scanned.Add(1) > g.MaxFilesScan {
		return xerr.Forbidden("scan runaway prevented: exceeded maximum scan limit")
	}
	if info != nil && info.Size() > g.MaxFileSize {
		return xerr.Forbidden("file " + filepath.Base(path) + " exceeds maximum allowed size")
	}
	return nil
}

// selectionBudget bounds the source bytes and file count materialized by one
// pack run. The byte-to-token ratio matches srcpack's existing rough estimate.
type selectionBudget struct {
	maxTokens     int64
	maxFiles      int64
	selectedSize  int64
	selectedFiles int64
}

func newSelectionBudget(maxTokens, maxFiles int64) *selectionBudget {
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	if maxFiles <= 0 {
		maxFiles = defaultMaxFilesPerSelection
	}
	return &selectionBudget{maxTokens: maxTokens, maxFiles: maxFiles}
}

func (b *selectionBudget) checkFile() error {
	if b == nil || b.selectedFiles < b.maxFiles {
		return nil
	}
	return fmt.Errorf("selection exceeds --max-files=%d; narrow the selector or raise --max-files", b.maxFiles)
}

func (b *selectionBudget) check(size int64) error {
	if b == nil || size <= 0 {
		return nil
	}
	const maxInt64 = int64(^uint64(0) >> 1)
	nextSize := b.selectedSize
	if nextSize > maxInt64-size {
		nextSize = maxInt64
	} else {
		nextSize += size
	}
	estimatedTokens := int64(float64(nextSize) / estimatedBytesPerToken)
	if estimatedTokens <= b.maxTokens {
		return nil
	}
	return fmt.Errorf(
		"selection is estimated at ~%d tokens (%s of source), above --max-tokens=%d; narrow the selector or raise --max-tokens",
		estimatedTokens,
		formatBudgetBytes(nextSize),
		b.maxTokens,
	)
}

func (b *selectionBudget) addFile(size int64) error {
	if err := b.checkFile(); err != nil {
		return err
	}
	if err := b.check(size); err != nil {
		return err
	}
	b.selectedFiles++
	if size > 0 {
		const maxInt64 = int64(^uint64(0) >> 1)
		if b.selectedSize > maxInt64-size {
			b.selectedSize = maxInt64
		} else {
			b.selectedSize += size
		}
	}
	return nil
}

func formatBudgetBytes(size int64) string {
	switch {
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(size)/(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(size)/(1<<10))
	default:
		return fmt.Sprintf("%d B", size)
	}
}
