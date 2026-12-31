// Package rowfanout defines the MP2001 analyzer that reports O(N) selection
// and membership comparisons inside collection row bindings.
package rowfanout

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP2001"

// Analyzer reports O(N) selection and membership comparisons inside collection
// row bindings.
var Analyzer = &analysis.Analyzer{
	Name:     Code,
	Doc:      "report O(N) selection and membership comparisons inside collection row bindings",
	URL:      facts.DocURL(Code),
	Requires: []*analysis.Analyzer{typeindex.Analyzer, facts.RolesAnalyzer, facts.ScopesAnalyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (any, error) {
	if facts.SkipPackage(pass.Pkg) {
		return nil, nil
	}
	scopes := pass.ResultOf[facts.ScopesAnalyzer].(*facts.PerfScopes)
	if len(scopes.AllRows) == 0 {
		return nil, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	roles := pass.ResultOf[facts.RolesAnalyzer].(*facts.RoleInfo)
	rep := facts.NewReporter(pass, Code)

	// 1. Inspect BinaryExpr (== / !=) and map IndexExpr inside indexed row scopes.
	for _, rs := range scopes.AllRows {
		if !rs.Cursor.Valid() || rs.Cursor.Node() == nil {
			continue
		}
		for cur := range rs.Cursor.Preorder((*ast.BinaryExpr)(nil), (*ast.IndexExpr)(nil)) {
			// Ensure nested collection callbacks resolve to their innermost RowScope.
			sc := scopes.EnclosingRow(roles, cur)
			if sc != rs {
				continue
			}
			switch n := cur.Node().(type) {
			case *ast.BinaryExpr:
				if n.Op != token.EQL && n.Op != token.NEQ {
					continue
				}
				if r := roles.Context(n, true); r != facts.RoleTracked && r != facts.RoleEffect {
					continue
				}
				sigRecv, rowExpr, ok := matchRowEqualityFanout(pass, roles, n.X, n.Y, sc)
				if !ok {
					sigRecv, rowExpr, ok = matchRowEqualityFanout(pass, roles, n.Y, n.X, sc)
				}
				if !ok {
					continue
				}
				var hint string
				if sc.HasRowArg && sc.RowParam != nil {
					hint = fmt.Sprintf(
						"use .Select(%s) on ui.%s and %s.Selected() inside the row (or ui.NewSelector(%s) for custom keys) so only the 2 affected rows update",
						facts.Src(sigRecv), sc.FnName, sc.RowParam.Name(), facts.Src(sigRecv),
					)
				} else {
					hint = fmt.Sprintf(
						"create sel := ui.NewSelector(%s) outside ui.%s and call sel.Is(%s) inside the row so only the 2 affected rows update",
						facts.Src(sigRecv), sc.FnName, facts.Src(rowExpr),
					)
				}
				rep.Report(
					n.Pos(),
					hint,
					"comparing %s.Get() against row value %s inside a ui.%s row binding wakes every row (O(N)) whenever %s changes",
					facts.Src(sigRecv), facts.Src(rowExpr), sc.FnName, facts.Src(sigRecv),
				)

			case *ast.IndexExpr:
				if r := roles.Context(n, true); r != facts.RoleTracked && r != facts.RoleEffect {
					continue
				}
				if !roles.ExprUsesAnyObj(n.Index, sc.RowVars) {
					continue
				}
				t := pass.TypesInfo.TypeOf(n.X)
				if t == nil {
					continue
				}
				if _, isMap := types.Unalias(t).Underlying().(*types.Map); !isMap {
					continue
				}
				recv, _, ok := outerReactiveGet(pass, roles, n.X, sc.Node)
				if !ok {
					continue
				}
				rep.Report(
					n.Pos(),
					fmt.Sprintf("use a *ui.Set and call set.Has(%s) (or ui.NewSelector for single selection) so only affected rows update", facts.Src(n.Index)),
					"indexing map %s.Get() inside a ui.%s row binding wakes every row (O(N)) whenever %s changes",
					facts.Src(recv), sc.FnName, facts.Src(recv),
				)
			}
		}
	}

	// 2. Direct typeindex lookup for slices.Contains(outerSig.Get()/outerSet.Keys(), rowKey).
	for cur := range index.Calls(index.Object("slices", "Contains")) {
		call := cur.Node().(*ast.CallExpr)
		if len(call.Args) < 2 {
			continue
		}
		if r := roles.Context(call, true); r != facts.RoleTracked && r != facts.RoleEffect {
			continue
		}
		sc := scopes.EnclosingRow(roles, cur)
		if sc == nil || !roles.ExprUsesAnyObj(call.Args[1], sc.RowVars) {
			continue
		}
		recv, method, ok := outerCollectionRead(pass, roles, call.Args[0], sc.Node)
		if !ok {
			continue
		}
		rep.Report(
			call.Pos(),
			fmt.Sprintf("track membership in a *ui.Set and call set.Has(%s) inside the row so only affected rows update", facts.Src(call.Args[1])),
			"scanning %s.%s() inside a ui.%s row binding wakes every row (O(N)) on every change",
			facts.Src(recv), method, sc.FnName,
		)
	}
	return nil, nil
}

func matchRowEqualityFanout(pass *analysis.Pass, roles *facts.RoleInfo, sigSide, rowSide ast.Expr, sc *facts.RowScope) (sigRecv, rowExpr ast.Expr, ok bool) {
	recv, valType, isOuter := outerReactiveGet(pass, roles, sigSide, sc.Node)
	if !isOuter || facts.IsBoolType(valType) {
		return nil, nil, false
	}
	rowSide = ast.Unparen(rowSide)
	if tv, ok := pass.TypesInfo.Types[rowSide]; ok && tv.Value != nil {
		return nil, nil, false
	}
	if !roles.ExprUsesAnyObj(rowSide, sc.RowVars) {
		return nil, nil, false
	}
	if _, _, alsoOuter := outerReactiveGet(pass, roles, rowSide, sc.Node); alsoOuter {
		return nil, nil, false
	}
	return recv, rowSide, true
}

func outerReactiveGet(pass *analysis.Pass, roles *facts.RoleInfo, e ast.Expr, scopeNode ast.Node) (recv ast.Expr, valType types.Type, ok bool) {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return nil, nil, false
	}
	fn := facts.CalleeFunc(pass.TypesInfo, call)
	if !facts.IsMethodNamed(fn, facts.ReactivePath, "Signal", "Get") &&
		!facts.IsMethodNamed(fn, facts.ReactivePath, "Memo", "Get") &&
		!facts.IsMethodNamed(fn, facts.ReactivePath, "Reader", "Get") {
		return nil, nil, false
	}
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil, nil, false
	}
	recv = ast.Unparen(sel.X)
	if roles.ExprUsesLocalIn(recv, scopeNode) {
		return nil, nil, false
	}
	return recv, pass.TypesInfo.TypeOf(call), true
}

func outerCollectionRead(pass *analysis.Pass, roles *facts.RoleInfo, e ast.Expr, scopeNode ast.Node) (recv ast.Expr, method string, ok bool) {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return nil, "", false
	}
	fn := facts.CalleeFunc(pass.TypesInfo, call)
	if !facts.IsMethodNamed(fn, facts.ReactivePath, "Signal", "Get") &&
		!facts.IsMethodNamed(fn, facts.ReactivePath, "Memo", "Get") &&
		!facts.IsMethodNamed(fn, facts.ReactivePath, "Reader", "Get") &&
		!facts.IsMethodNamed(fn, facts.ReactivePath, "Set", "Keys") {
		return nil, "", false
	}
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil, "", false
	}
	recv = ast.Unparen(sel.X)
	if roles.ExprUsesLocalIn(recv, scopeNode) {
		return nil, "", false
	}
	return recv, fn.Name(), true
}
