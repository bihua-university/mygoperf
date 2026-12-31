package facts

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
)

const docBaseURL = "https://github.com/bihua-university/mygoperf#"

// DocURL returns the documentation anchor URL for a check code (e.g. MP1000).
func DocURL(code string) string {
	return docBaseURL + code
}

// Reporter emits deduplicated diagnostics tagged with a Staticcheck-style rule
// code (e.g. MP1000) and optional hint through an [analysis.Pass].
type Reporter struct {
	pass *analysis.Pass
	code string
	seen map[token.Pos]bool
}

// NewReporter constructs a pass-local reporter for rule code.
func NewReporter(pass *analysis.Pass, code string) *Reporter {
	return &Reporter{
		pass: pass,
		code: code,
		seen: make(map[token.Pos]bool),
	}
}

// Report emits a diagnostic at pos if one has not already been emitted at pos
// in this pass.
func (r *Reporter) Report(pos token.Pos, hint, format string, args ...any) {
	if r.seen[pos] {
		return
	}
	r.seen[pos] = true
	msg := fmt.Sprintf(format, args...)
	if hint != "" {
		msg += "; hint: " + hint
	}
	msg += fmt.Sprintf(" (%s)", r.code)
	r.pass.Report(analysis.Diagnostic{
		Pos:      pos,
		Category: r.code,
		Message:  msg,
	})
}

// Src renders e as a compact expression string truncated to 60 runes.
func Src(e ast.Expr) string {
	return TruncateRunes(types.ExprString(e), 60)
}

// TruncateRunes shortens s to at most maxRunes runes, appending "..." if cut.
func TruncateRunes(s string, maxRunes int) string {
	if len(s) <= maxRunes {
		return s
	}
	n := 0
	cut := 0
	for i := range s {
		if n == maxRunes-3 {
			cut = i
		}
		if n >= maxRunes {
			return s[:cut] + "..."
		}
		n++
	}
	return s
}
