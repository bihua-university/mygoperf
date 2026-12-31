// Package forstoreupdate defines the MP1000 analyzer that reports O(N) outer
// Store.Update or Store.Set calls inside store-backed ui.ForStore row handlers.
package forstoreupdate

import (
	"fmt"
	"go/ast"
	"go/types"
	"slices"

	"golang.org/x/tools/go/analysis"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP1000"

// Analyzer reports O(N) outer Store.Update/Set calls inside store-backed
// ui.ForStore row handlers.
var Analyzer = &analysis.Analyzer{
	Name: Code,
	Doc:  "report O(N) outer Store.Update/Set calls inside store-backed ui.ForStore row handlers",
	URL:  facts.DocURL(Code),
	Requires: []*analysis.Analyzer{
		typeindex.Analyzer,
		facts.RolesAnalyzer,
		facts.StoreOriginsAnalyzer,
		facts.ScopesAnalyzer,
	},
	Run: run,
}

func run(pass *analysis.Pass) (any, error) {
	if facts.SkipPackage(pass.Pkg) {
		return nil, nil
	}
	scopes := pass.ResultOf[facts.ScopesAnalyzer].(*facts.PerfScopes)
	if len(scopes.ForStoreLits) == 0 && len(scopes.ForStoreDecls) == 0 {
		return nil, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	roles := pass.ResultOf[facts.RolesAnalyzer].(*facts.RoleInfo)
	origins := pass.ResultOf[facts.StoreOriginsAnalyzer].(*facts.StoreOriginMap)
	rep := facts.NewReporter(pass, Code)

	storeUpdate := index.Selection(facts.ReactivePath, "Store", "Update")
	storeSet := index.Selection(facts.ReactivePath, "Store", "Set")
	for cur := range index.CallsAny(storeUpdate, storeSet) {
		call := cur.Node().(*ast.CallExpr)
		if roles.Context(call, false) != facts.RoleHandler {
			continue
		}
		scope := scopes.EnclosingForStore(cur)
		if scope == nil {
			continue
		}
		sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok {
			continue
		}
		recv := ast.Unparen(sel.X)
		if tv, ok := pass.TypesInfo.Types[recv]; !ok || !tv.IsValue() {
			continue
		}
		if isRowScopedStore(pass.TypesInfo, recv, scope, origins) {
			continue
		}
		recvElem := facts.StoreElemType(pass.TypesInfo.TypeOf(recv))
		if recvElem == nil {
			continue
		}
		matched := false
		for _, b := range scope.Bindings {
			if sameStoreRef(pass.TypesInfo, recv, b.ItemsArg, scope.RecvParam, b.RecvObj) ||
				matchesStoreAncestors(pass.TypesInfo, recv, b.Ancestors, scope.RecvParam, b.RecvObj, origins) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		method := facts.CalleeFunc(pass.TypesInfo, call).Name()
		if method == "Update" && isStructuralSliceMutation(pass.TypesInfo, roles, call, scope.ItemType) {
			continue
		}
		var hint string
		if method == "Update" && !facts.IsSliceOf(recvElem, scope.ItemType) && !touchesSliceOf(pass.TypesInfo, roles, call, scope.ItemType) {
			hint = fmt.Sprintf("move unrelated sibling state out of %s into a separate *ui.Store or *ui.Signal instead of calling %s.Update(...), which diffs all rows", facts.Src(recv), facts.Src(recv))
		} else if scope.RowParam != nil {
			hint = fmt.Sprintf("call %s.Update(...) on the row's *ui.Store directly instead of calling %s.%s(...)", scope.RowParam.Name(), facts.Src(recv), method)
		} else {
			hint = fmt.Sprintf("update the row's *ui.Store directly instead of calling %s.%s(...)", facts.Src(recv), method)
		}
		rep.Report(
			call.Pos(),
			hint,
			"%s.%s(...) inside a ui.ForStore row handler diffs the outer store across all rows (O(N)) instead of updating the row's store directly",
			facts.Src(recv), method,
		)
	}
	return nil, nil
}

func sameStoreRef(info *types.Info, x, y ast.Expr, recvParam, recvObj types.Object) bool {
	kx, okX := facts.StoreKeyOf(info, x, recvParam, recvObj)
	ky, okY := facts.StoreKeyOf(info, y, nil, nil)
	return okX && okY && kx == ky
}

func matchesStoreAncestors(info *types.Info, recv ast.Expr, anc map[facts.StoreRefKey]bool, recvParam, recvObj types.Object, origins *facts.StoreOriginMap) bool {
	if len(anc) == 0 {
		return false
	}
	seen := map[facts.StoreRefKey]bool{}
	var check func(e ast.Expr) bool
	check = func(e ast.Expr) bool {
		e = ast.Unparen(e)
		switch x := e.(type) {
		case *ast.Ident, *ast.SelectorExpr:
			k, ok := facts.StoreKeyOf(info, x, recvParam, recvObj)
			if !ok || seen[k] {
				return false
			}
			seen[k] = true
			if anc[k] {
				return true
			}
			return slices.ContainsFunc(origins.Lookup(k), check)
		case *ast.CallExpr:
			fn := facts.CalleeFunc(info, x)
			if facts.IsMethodNamed(fn, facts.ReactivePath, "Store", "Field") {
				if sel, ok := ast.Unparen(x.Fun).(*ast.SelectorExpr); ok {
					return check(sel.X)
				}
			} else if facts.IsFunctionNamed(fn, facts.UIPath, "Pick") && len(x.Args) > 0 {
				return check(x.Args[0])
			}
		}
		return false
	}
	return check(recv)
}

func isRowScopedStore(info *types.Info, recv ast.Expr, scope *facts.ForStoreScope, origins *facts.StoreOriginMap) bool {
	if scope.RowParam == nil {
		return false
	}
	seen := map[facts.StoreRefKey]bool{}
	var check func(e ast.Expr) bool
	check = func(e ast.Expr) bool {
		e = ast.Unparen(e)
		switch x := e.(type) {
		case *ast.Ident, *ast.SelectorExpr:
			k, ok := facts.StoreKeyOf(info, x, nil, nil)
			if !ok {
				return false
			}
			if k.Base == nil && k.Obj == scope.RowParam {
				return true
			}
			if seen[k] {
				return false
			}
			seen[k] = true
			srcs := origins.Lookup(k)
			if len(srcs) == 0 {
				return false
			}
			for _, src := range srcs {
				if !check(src) {
					return false
				}
			}
			return true
		case *ast.CallExpr:
			if facts.IsMethodNamed(facts.CalleeFunc(info, x), facts.ReactivePath, "Store", "Field") {
				if sel, ok := ast.Unparen(x.Fun).(*ast.SelectorExpr); ok {
					return check(sel.X)
				}
			}
		}
		return false
	}
	return check(recv)
}

func updateCallbackBody(info *types.Info, roles *facts.RoleInfo, call *ast.CallExpr) *ast.BlockStmt {
	if len(call.Args) != 1 {
		return nil
	}
	arg := ast.Unparen(call.Args[0])
	switch x := arg.(type) {
	case *ast.FuncLit:
		return x.Body
	default:
		if fn := facts.ExprFunc(info, arg); fn != nil {
			if d := roles.Decl(fn); d != nil {
				return d.Body
			}
		}
	}
	return nil
}

func touchesSliceOf(info *types.Info, roles *facts.RoleInfo, call *ast.CallExpr, itemType types.Type) bool {
	body := updateCallbackBody(info, roles, call)
	if body == nil {
		return true
	}
	touched := false
	ast.Inspect(body, func(n ast.Node) bool {
		if touched || n == nil {
			return false
		}
		if e, ok := n.(ast.Expr); ok && facts.IsSliceOf(info.TypeOf(e), itemType) {
			touched = true
			return false
		}
		return true
	})
	return touched
}

func isStructuralSliceMutation(info *types.Info, roles *facts.RoleInfo, call *ast.CallExpr, itemType types.Type) bool {
	body := updateCallbackBody(info, roles, call)
	if body == nil {
		return false
	}
	structural := false
	ast.Inspect(body, func(n ast.Node) bool {
		if structural || n == nil {
			return false
		}
		switch n := n.(type) {
		case *ast.SliceExpr:
			if facts.IsSliceOf(info.TypeOf(n.X), itemType) {
				structural = true
				return false
			}
		case *ast.AssignStmt:
			if len(n.Lhs) == len(n.Rhs) {
				if len(n.Lhs) >= 2 {
					swapped := 0
					var baseSlice string
					for i, lhs := range n.Lhs {
						ixL, okL := ast.Unparen(lhs).(*ast.IndexExpr)
						ixR, okR := ast.Unparen(n.Rhs[i]).(*ast.IndexExpr)
						if !okL || !okR || !facts.IsSliceOf(info.TypeOf(ixL.X), itemType) || !facts.IsSliceOf(info.TypeOf(ixR.X), itemType) {
							continue
						}
						lx := types.ExprString(ast.Unparen(ixL.X))
						rx := types.ExprString(ast.Unparen(ixR.X))
						if lx != rx || types.ExprString(ast.Unparen(ixL.Index)) == types.ExprString(ast.Unparen(ixR.Index)) {
							continue
						}
						if baseSlice == "" {
							baseSlice = lx
						}
						if lx == baseSlice {
							swapped++
						}
					}
					if swapped >= 2 {
						structural = true
						return false
					}
				}
				for i, lhs := range n.Lhs {
					if !facts.IsSliceOf(info.TypeOf(lhs), itemType) {
						continue
					}
					rhs := ast.Unparen(n.Rhs[i])
					if id, ok := rhs.(*ast.Ident); ok {
						if _, isNil := info.Uses[id].(*types.Nil); isNil {
							structural = true
							return false
						}
					}
					if lit, ok := rhs.(*ast.CompositeLit); ok && len(lit.Elts) == 0 {
						structural = true
						return false
					}
				}
			}
		case *ast.CallExpr:
			if id, ok := ast.Unparen(n.Fun).(*ast.Ident); ok {
				if b, ok := info.Uses[id].(*types.Builtin); ok {
					switch b.Name() {
					case "append", "make":
						if facts.IsSliceOf(info.TypeOf(n), itemType) {
							structural = true
							return false
						}
					case "copy", "clear":
						if len(n.Args) > 0 && facts.IsSliceOf(info.TypeOf(n.Args[0]), itemType) {
							structural = true
							return false
						}
					}
				}
			}
			if fn := facts.CalleeFunc(info, n); fn != nil {
				if facts.IsFunctionNamed(fn, "slices",
					"Delete", "DeleteFunc", "Insert", "Replace", "Compact", "CompactFunc",
					"Sort", "SortFunc", "SortStableFunc", "Reverse", "Clip", "Concat") {
					if len(n.Args) > 0 && facts.IsSliceOf(info.TypeOf(n.Args[0]), itemType) {
						structural = true
						return false
					}
				}
				if (facts.IsFunctionNamed(fn, facts.UIPath, "Reconcile", "ReconcileByIndex") ||
					facts.IsFunctionNamed(fn, facts.ReactivePath, "Reconcile", "ReconcileByIndex")) && len(n.Args) > 0 {
					arg0 := info.TypeOf(n.Args[0])
					if p, ok := types.Unalias(arg0).Underlying().(*types.Pointer); ok && facts.IsSliceOf(p.Elem(), itemType) {
						structural = true
						return false
					}
				}
			}
		}
		return true
	})
	return structural
}
