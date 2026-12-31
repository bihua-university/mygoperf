// Package coarsestoreread defines the MP1003 analyzer that reports flat-field
// reads via Store.Get() on non-flat stores and store-derived closures/memos
// passed to ui.ForStore.
package coarsestoreread

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP1003"

// Analyzer reports flat-field reads via Store.Get() on non-flat stores and
// store-derived closures passed to ui.ForStore.
var Analyzer = &analysis.Analyzer{
	Name:     Code,
	Doc:      "report flat-field reads via Store.Get() on non-flat stores and store-derived closures passed to ui.ForStore",
	URL:      facts.DocURL(Code),
	Requires: []*analysis.Analyzer{typeindex.Analyzer, facts.RolesAnalyzer, facts.MutatedAnalyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (any, error) {
	if facts.SkipPackage(pass.Pkg) {
		return nil, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	roles := pass.ResultOf[facts.RolesAnalyzer].(*facts.RoleInfo)
	mut := pass.ResultOf[facts.MutatedAnalyzer].(*facts.MutatedSet)
	rep := facts.NewReporter(pass, Code)

	// Part A: cmpDeep Store.Get().FlatField in a tracked binding or effect.
	for cur := range index.Calls(index.Selection(facts.ReactivePath, "Store", "Get")) {
		call := cur.Node().(*ast.CallExpr)
		if r := roles.Context(call, true); r != facts.RoleTracked && r != facts.RoleEffect {
			continue
		}
		sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok {
			continue
		}
		recv := ast.Unparen(sel.X)
		elemT := facts.StoreElemType(pass.TypesInfo.TypeOf(recv))
		if elemT == nil || facts.ContainsTypeParam(elemT, nil) || facts.HasEqualMethod(elemT) || facts.IsStoreFastCmp(elemT) {
			continue
		}
		outerCur := cur.UnparenEnclosing()
		parentCur := outerCur.Parent()
		if !parentCur.Valid() || parentCur.Node() == nil {
			continue
		}
		outerSel, ok := parentCur.Node().(*ast.SelectorExpr)
		if !ok || outerSel.X != outerCur.Node() {
			continue
		}
		fieldObj, ok := pass.TypesInfo.Uses[outerSel.Sel].(*types.Var)
		if !ok || !fieldObj.IsField() || !facts.IsFlatType(fieldObj.Type(), nil) {
			continue
		}
		elemStr := types.TypeString(elemT, types.RelativeTo(pass.Pkg))
		fieldStr := types.TypeString(fieldObj.Type(), types.RelativeTo(pass.Pkg))
		rep.Report(
			outerSel.Pos(),
			fmt.Sprintf("use %s.Field(func(v *%s) *%s { return &v.%s }) or %s.Select(...) so unrelated store updates do not wake this binding",
				facts.Src(recv), elemStr, fieldStr, outerSel.Sel.Name, facts.Src(recv)),
			"%s reads field %s via %s.Get() on non-flat store type %s, waking this binding on every unrelated store Update",
			facts.Src(outerSel), outerSel.Sel.Name, facts.Src(recv), elemStr,
		)
	}

	// Part B: ui.ForStore passed a closure or memo derived from a *ui.Store.
	for cur := range index.Calls(index.Object(facts.UIPath, "ForStore")) {
		call := cur.Node().(*ast.CallExpr)
		if len(call.Args) < 3 {
			continue
		}
		arg0 := ast.Unparen(call.Args[0])
		if facts.IsStoreBackedForStore(pass.TypesInfo.TypeOf(arg0)) {
			continue
		}
		itemType, _ := facts.ForTypeArgs(pass.TypesInfo, call)
		if itemType == nil || facts.ContainsTypeParam(itemType, nil) {
			continue
		}
		storeRecv, via := forStoreDerivedFromStore(pass, index, roles, mut, cur, arg0, itemType)
		if storeRecv == nil {
			continue
		}
		ts := types.TypeString(itemType, types.RelativeTo(pass.Pkg))
		rep.Report(
			arg0.Pos(),
			fmt.Sprintf("pass ui.Pick(sliceStore, func(items []%s) []int { ... }) (or the slice *ui.Store directly) to ui.ForStore instead of %s", ts, via),
			"ui.ForStore receives %s derived from %s, turning rows into read-only copies and disabling store-backed diffing",
			via, facts.Src(storeRecv),
		)
	}
	return nil, nil
}

func forStoreDerivedFromStore(pass *analysis.Pass, index *typeindex.Index, roles *facts.RoleInfo, mut *facts.MutatedSet, callCur inspector.Cursor, arg0 ast.Expr, itemType types.Type) (storeRecv ast.Expr, desc string) {
	var body *ast.BlockStmt
	switch x := arg0.(type) {
	case *ast.FuncLit:
		body = x.Body
		desc = "a closure"
	case *ast.CallExpr:
		if st, ok := memoFromStoreCall(pass, roles, x, itemType); ok {
			return st, "a memo"
		}
		return nil, ""
	default:
		if fn := facts.ExprFunc(pass.TypesInfo, arg0); fn != nil {
			if d := roles.Decl(fn); d != nil {
				body = d.Body
				desc = "a function"
			}
		} else if id, ok := arg0.(*ast.Ident); ok {
			for enc := range callCur.Enclosing((*ast.FuncLit)(nil), (*ast.FuncDecl)(nil)) {
				if init := facts.LocalInitExpr(index, mut, pass.TypesInfo.Uses[id], enc); init != nil {
					if c, ok := ast.Unparen(init).(*ast.CallExpr); ok {
						if st, ok := memoFromStoreCall(pass, roles, c, itemType); ok {
							return st, fmt.Sprintf("memo %s", facts.Src(arg0))
						}
					}
					break
				}
			}
		}
	}
	if body == nil {
		return nil, ""
	}
	if st := bodyReadsStoreSlice(pass, roles, body, itemType); st != nil {
		return st, desc
	}
	return nil, ""
}

func memoFromStoreCall(pass *analysis.Pass, roles *facts.RoleInfo, call *ast.CallExpr, itemType types.Type) (ast.Expr, bool) {
	fn := facts.CalleeFunc(pass.TypesInfo, call)
	if fn == nil || len(call.Args) == 0 {
		return nil, false
	}
	if facts.IsMethodNamed(fn, facts.ReactivePath, "Store", "Select", "SelectFunc") {
		if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
			stElem := facts.StoreElemType(pass.TypesInfo.TypeOf(sel.X))
			if facts.IsSliceOf(stElem, itemType) || facts.IsSliceOf(pass.TypesInfo.TypeOf(call), itemType) {
				return ast.Unparen(sel.X), true
			}
			if n, ok := facts.UnwrapNamed(pass.TypesInfo.TypeOf(call)); ok && n.TypeArgs().Len() == 1 && facts.IsSliceOf(n.TypeArgs().At(0), itemType) {
				return ast.Unparen(sel.X), true
			}
		}
		return nil, false
	}
	if facts.IsFunctionNamed(fn, facts.UIPath, "NewMemo", "NewMemoFunc") {
		var body *ast.BlockStmt
		arg := ast.Unparen(call.Args[0])
		if lit, ok := arg.(*ast.FuncLit); ok {
			body = lit.Body
		} else if f := facts.ExprFunc(pass.TypesInfo, arg); f != nil {
			if d := roles.Decl(f); d != nil {
				body = d.Body
			}
		}
		if body != nil {
			if st := bodyReadsStoreSlice(pass, roles, body, itemType); st != nil {
				return st, true
			}
		}
	}
	return nil, false
}

func bodyReadsStoreSlice(pass *analysis.Pass, roles *facts.RoleInfo, body *ast.BlockStmt, itemType types.Type) ast.Expr {
	var storeRecv ast.Expr
	ast.Inspect(body, func(n ast.Node) bool {
		if storeRecv != nil || n == nil {
			return false
		}
		if lit, ok := n.(*ast.FuncLit); ok {
			r := roles.RoleOf(lit)
			return r == facts.RoleInline || r == facts.RoleUntracked
		}
		c, ok := n.(*ast.CallExpr)
		if !ok || len(c.Args) != 0 {
			return true
		}
		if !facts.IsMethodNamed(facts.CalleeFunc(pass.TypesInfo, c), facts.ReactivePath, "Store", "Get") {
			return true
		}
		sel, ok := ast.Unparen(c.Fun).(*ast.SelectorExpr)
		if !ok {
			return true
		}
		stElem := facts.StoreElemType(pass.TypesInfo.TypeOf(sel.X))
		if facts.IsSliceOf(stElem, itemType) || roles.SelectsSliceOf(c, itemType) {
			storeRecv = ast.Unparen(sel.X)
			return false
		}
		return true
	})
	return storeRecv
}
