// Package loopstoreupdate defines the MP1002 analyzer that reports invariant
// Store.Update/Set and ui.Flush calls directly inside loops.
package loopstoreupdate

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP1002"

// Analyzer reports invariant Store.Update/Set and ui.Flush calls directly inside loops.
var Analyzer = &analysis.Analyzer{
	Name:     Code,
	Doc:      "report invariant Store.Update/Set and ui.Flush calls directly inside loops",
	URL:      facts.DocURL(Code),
	Requires: []*analysis.Analyzer{typeindex.Analyzer, facts.RolesAnalyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (any, error) {
	if facts.SkipPackage(pass.Pkg) {
		return nil, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	roles := pass.ResultOf[facts.RolesAnalyzer].(*facts.RoleInfo)
	rep := facts.NewReporter(pass, Code)

	storeUpdate := index.Selection(facts.ReactivePath, "Store", "Update")
	storeSet := index.Selection(facts.ReactivePath, "Store", "Set")
	for cur := range index.CallsAny(storeUpdate, storeSet) {
		loopCur, ok := enclosingDirectLoopCursor(cur)
		if !ok || exitsLoopUnconditionallyAfter(cur, loopCur) {
			continue
		}
		call := cur.Node().(*ast.CallExpr)
		sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok {
			continue
		}
		recv := ast.Unparen(sel.X)
		if exprDependsOnLoop(roles, recv, loopCur.Node()) {
			continue
		}
		method := facts.CalleeFunc(pass.TypesInfo, call).Name()
		rep.Report(
			call.Pos(),
			fmt.Sprintf("move the loop inside a single %s.Update(...) call so the store diffs once instead of once per iteration", facts.Src(recv)),
			"%s.%s(...) inside a loop runs a synchronous store diff on every iteration (O(K*N))",
			facts.Src(recv), method,
		)
	}

	for cur := range index.Calls(index.Object(facts.UIPath, "Flush")) {
		loopCur, ok := enclosingDirectLoopCursor(cur)
		if !ok || exitsLoopUnconditionallyAfter(cur, loopCur) {
			continue
		}
		rep.Report(
			cur.Node().Pos(),
			"move ui.Flush() after the loop so all reactive writes flush once",
			"ui.Flush() inside a loop forces a synchronous reactive graph flush on every iteration",
		)
	}
	return nil, nil
}

func enclosingDirectLoopCursor(cur inspector.Cursor) (inspector.Cursor, bool) {
	p := cur.Parent()
	if !p.Valid() || p.Node() == nil {
		return inspector.Cursor{}, false
	}
	for anc := range p.Enclosing((*ast.ForStmt)(nil), (*ast.RangeStmt)(nil), (*ast.FuncLit)(nil), (*ast.FuncDecl)(nil)) {
		switch anc.Node().(type) {
		case *ast.FuncLit, *ast.FuncDecl:
			return inspector.Cursor{}, false
		case *ast.ForStmt, *ast.RangeStmt:
			return anc, true
		}
	}
	return inspector.Cursor{}, false
}

func exprDependsOnLoop(roles *facts.RoleInfo, e ast.Expr, loop ast.Node) bool {
	if roles.ExprUsesLocalIn(e, loop) {
		return true
	}
	hasCall := false
	ast.Inspect(e, func(n ast.Node) bool {
		if hasCall || n == nil {
			return false
		}
		if _, ok := n.(*ast.CallExpr); ok {
			hasCall = true
			return false
		}
		return true
	})
	return hasCall
}

// exitsLoopUnconditionallyAfter reports whether control flow after cur inside
// loopCur always exits loopCur via return or break without reaching continue.
func exitsLoopUnconditionallyAfter(cur, loopCur inspector.Cursor) bool {
	var loopLabel string
	if p := loopCur.Parent(); p.Valid() && p.Node() != nil {
		if lbl, ok := p.Node().(*ast.LabeledStmt); ok && lbl.Stmt == loopCur.Node() {
			loopLabel = lbl.Label.Name
		}
	}
	for c := cur; c.Valid() && c.Node() != nil && c.Index() != loopCur.Index(); c = c.Parent() {
		stmt, ok := c.Node().(ast.Stmt)
		if !ok {
			continue
		}
		blkCur := c.Parent()
		if !blkCur.Valid() || blkCur.Node() == nil {
			continue
		}
		blk, ok := blkCur.Node().(*ast.BlockStmt)
		if !ok {
			continue
		}
		idx := slices.Index(blk.List, stmt)
		if idx < 0 {
			continue
		}
		if stmtsAlwaysExitLoop(blk.List[idx+1:], loopLabel, !hasIntermediateBreakable(blkCur, loopCur)) {
			return true
		}
	}
	return false
}

func stmtsAlwaysExitLoop(stmts []ast.Stmt, loopLabel string, unlabeledBreaksLoop bool) bool {
	for _, st := range stmts {
		switch s := st.(type) {
		case *ast.ReturnStmt:
			return true
		case *ast.BranchStmt:
			if s.Tok == token.CONTINUE {
				return false
			}
			if s.Tok == token.BREAK {
				if s.Label == nil && unlabeledBreaksLoop {
					return true
				}
				if s.Label != nil && loopLabel != "" && s.Label.Name == loopLabel {
					return true
				}
				return false
			}
		case *ast.BlockStmt:
			if stmtsAlwaysExitLoop(s.List, loopLabel, unlabeledBreaksLoop) {
				return true
			}
			if stmtHasContinue(s) {
				return false
			}
		case *ast.IfStmt:
			if s.Else != nil {
				thenExit := stmtsAlwaysExitLoop(s.Body.List, loopLabel, unlabeledBreaksLoop)
				var elseExit bool
				switch eb := s.Else.(type) {
				case *ast.BlockStmt:
					elseExit = stmtsAlwaysExitLoop(eb.List, loopLabel, unlabeledBreaksLoop)
				case *ast.IfStmt:
					elseExit = stmtsAlwaysExitLoop([]ast.Stmt{eb}, loopLabel, unlabeledBreaksLoop)
				}
				if thenExit && elseExit {
					return true
				}
			}
			if stmtHasContinue(s) {
				return false
			}
		default:
			if stmtHasContinue(st) {
				return false
			}
		}
	}
	return false
}

func stmtHasContinue(s ast.Stmt) bool {
	found := false
	ast.Inspect(s, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		switch x := n.(type) {
		case *ast.FuncLit, *ast.ForStmt, *ast.RangeStmt:
			return false
		case *ast.BranchStmt:
			if x.Tok == token.CONTINUE {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func hasIntermediateBreakable(from, loopCur inspector.Cursor) bool {
	for c := from; c.Valid() && c.Node() != nil && c.Index() != loopCur.Index(); c = c.Parent() {
		switch c.Node().(type) {
		case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			return true
		}
	}
	return false
}
