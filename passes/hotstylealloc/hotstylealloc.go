// Package hotstylealloc defines the MP4001 analyzer that detects inline
// pointer-compared style objects and constant state/Of bundles in hot scopes.
package hotstylealloc

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
	"github.com/bihua-university/mygoperf/passes/dynamicstaticstyle"
	"github.com/bihua-university/mygoperf/passes/stylefastpath"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP4001"

// Analyzer detects inline pointer-compared style objects and constant state/Of
// bundles allocated in hot scopes (collection rows, row helpers, style.Dynamic).
var Analyzer = &analysis.Analyzer{
	Name: Code,
	Doc:  "detect inline pointer-compared style objects and constant state/Of bundles in hot scopes",
	URL:  facts.DocURL(Code),
	Requires: []*analysis.Analyzer{
		inspect.Analyzer,
		typeindex.Analyzer,
		facts.RolesAnalyzer,
		facts.MutatedAnalyzer,
		facts.ScopesAnalyzer,
		stylefastpath.Analyzer,
		dynamicstaticstyle.Analyzer,
	},
	Run: run,
}

func run(pass *analysis.Pass) (any, error) {
	if facts.SkipPackage(pass.Pkg) {
		return nil, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	scopes := pass.ResultOf[facts.ScopesAnalyzer].(*facts.PerfScopes)
	if len(scopes.AllRows) == 0 && !index.Used(index.Object(facts.StylePath, "Dynamic")) {
		return nil, nil
	}
	roles := pass.ResultOf[facts.RolesAnalyzer].(*facts.RoleInfo)
	mut := pass.ResultOf[facts.MutatedAnalyzer].(*facts.MutatedSet)
	fastPath := pass.ResultOf[stylefastpath.Analyzer].(*stylefastpath.Result)
	mp4000 := pass.ResultOf[dynamicstaticstyle.Analyzer].(*dynamicstaticstyle.Result)
	rep := facts.NewReporter(pass, Code)

	pureStyleHelpers := collectPureAllocatingStyleHelpers(pass, roles, mut)
	coveredStyleHelpers := computeCoveredStyleHelpers(pass, index, roles, mut, scopes, pureStyleHelpers)

	targets := make([]types.Object, 0, 6+len(facts.StateAttrNames)+len(pureStyleHelpers))
	targets = append(targets,
		index.Object(facts.UIPath, "GradientFill"),
		index.Object(facts.UIPath, "BorderGradient"),
		index.Object(facts.UIPath, "Animate"),
		index.Object(facts.UIPath, "Transforms"),
		index.Object(facts.StylePath, "Shadow"),
		index.Object(facts.StylePath, "Of"),
	)
	for _, name := range facts.StateAttrNames {
		targets = append(targets, index.Object(facts.StylePath, name))
	}
	for fnObj := range pureStyleHelpers {
		targets = append(targets, fnObj)
	}

	reported := map[*ast.CallExpr]bool{}
	for cur := range index.CallsAny(targets...) {
		call := cur.Node().(*ast.CallExpr)
		if call.Ellipsis.IsValid() {
			continue
		}
		fn := facts.CalleeFunc(pass.TypesInfo, call)
		if fn == nil || fn.Pkg() == nil {
			continue
		}

		dynCall, dynLit, dynCur := facts.EnclosingStyleDynamic(pass.TypesInfo, cur)
		rowSc := scopes.EnclosingRowBuild(roles, cur)
		if dynLit == nil && rowSc == nil {
			continue
		}
		if dynLit == nil && rowSc != nil && rowSc.IsHelper {
			if d, ok := rowSc.Node.(*ast.FuncDecl); ok && coveredStyleHelpers[d] {
				continue
			}
		}
		if coveredByDynamicStyle(cur, dynCall, fastPath.PureWhenDynamic, mp4000, reported) {
			continue
		}

		var scopeNode ast.Node
		var scopeCur inspector.Cursor
		var invParams map[types.Object]bool
		var scopeDesc, perDesc, hoistWhere string
		inDyn := dynLit != nil
		if inDyn {
			scopeNode = dynLit
			scopeCur = dynCur
			scopeDesc = "style.Dynamic"
			perDesc = "update"
			hoistWhere = "outside style.Dynamic"
		} else {
			scopeNode = rowSc.Node
			scopeCur = rowSc.Cursor
			invParams = rowSc.InvariantParams
			if rowSc.IsHelper {
				scopeDesc = fmt.Sprintf("a ui.%s row helper", rowSc.FnName)
			} else {
				scopeDesc = fmt.Sprintf("a ui.%s row callback", rowSc.FnName)
			}
			perDesc = "row"
			hoistWhere = fmt.Sprintf("outside ui.%s", rowSc.FnName)
		}

		// Case 0: pure allocating style.Attr helper call (e.g. roundButton(p)).
		if helperDecl := pureStyleHelpers[fn]; helperDecl != nil {
			if rowSc != nil && rowSc.Node == helperDecl {
				continue
			}
			argsToCheck := call.Args
			if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok && fn.Signature().Recv() != nil {
				argsToCheck = append([]ast.Expr{sel.X}, call.Args...)
			}
			static, allPkgConst := allClassifyHotStyleExprs(pass, index, roles, mut, argsToCheck, scopeNode, scopeCur, invParams, pureStyleHelpers)
			if !static {
				continue
			}
			reported[call] = true
			var hint string
			if allPkgConst {
				hint = fmt.Sprintf("hoist %s(...) to a package var (or %s) so all %ss share one cached style ID with zero per-%s allocations", fn.Name(), hoistWhere, perDesc, perDesc)
			} else {
				hint = fmt.Sprintf("hoist %s(...) %s (or precompute it once) so all %ss share one cached style ID with zero per-%s allocations", fn.Name(), hoistWhere, perDesc, perDesc)
			}
			rep.Report(
				call.Pos(),
				hint,
				"calling style helper %s(...) inside %s allocates and decodes a new style bundle on every %s",
				fn.Name(), scopeDesc, perDesc,
			)
			continue
		}

		if fn.Signature().Recv() != nil {
			continue
		}
		pkg := fn.Pkg().Path()
		name := fn.Name()
		switch pkg {
		case facts.UIPath:
			switch name {
			case "GradientFill", "BorderGradient":
				if len(call.Args) == 1 {
					if initExpr, ok := inlineAllocatedExpr(pass, index, mut, call.Args[0], scopeNode, scopeCur); ok {
						if static, pkgConst := classifyHotStyleExpr(pass, index, roles, mut, initExpr, scopeNode, scopeCur, invParams, pureStyleHelpers); static {
							reported[call] = true
							hoistTarget := "to a package var"
							if !pkgConst {
								hoistTarget = hoistWhere
							}
							rep.Report(
								call.Pos(),
								fmt.Sprintf("hoist the gradient value (or its enclosing style.Of bundle) %s instead of constructing it inline inside %s", hoistTarget, scopeDesc),
								"ui.%s inside %s boxes a new pointer-compared gradient on every %s, preventing style deduplication and forcing extra repaints",
								name, scopeDesc, perDesc,
							)
						}
					}
				}
			case "Animate":
				if len(call.Args) == 1 {
					if initExpr, ok := inlineTransitionExpr(pass, index, mut, call.Args[0], scopeNode, scopeCur); ok {
						if static, pkgConst := classifyHotStyleExpr(pass, index, roles, mut, initExpr, scopeNode, scopeCur, invParams, pureStyleHelpers); static {
							reported[call] = true
							hoistTarget := "to a package var"
							if !pkgConst {
								hoistTarget = hoistWhere
							}
							rep.Report(
								call.Pos(),
								fmt.Sprintf("hoist the *ui.Transition (or its enclosing style.Of bundle) %s instead of allocating &ui.Transition{...} inside %s", hoistTarget, scopeDesc),
								"ui.Animate inside %s allocates a new pointer-compared *ui.Transition on every %s, preventing style deduplication",
								scopeDesc, perDesc,
							)
						}
					}
				}
			case "Transforms":
				if len(call.Args) > 0 {
					if exprs, ok := inlineTransformsExprs(pass, index, mut, call.Args, scopeNode, scopeCur); ok {
						if static, pkgConst := allClassifyHotStyleExprs(pass, index, roles, mut, exprs, scopeNode, scopeCur, invParams, pureStyleHelpers); static {
							reported[call] = true
							hoistTarget := "to a package var"
							if !pkgConst {
								hoistTarget = hoistWhere
							}
							rep.Report(
								call.Pos(),
								fmt.Sprintf("hoist ui.Transforms(...) (or its enclosing style.Of bundle) %s instead of constructing it inside %s", hoistTarget, scopeDesc),
								"ui.Transforms inside %s allocates a new pointer-compared transform slice on every %s, preventing style deduplication",
								scopeDesc, perDesc,
							)
						}
					}
				}
			}
		case facts.StylePath:
			switch {
			case name == "Shadow":
				if isMultiShadowAlloc(pass.TypesInfo, call.Args) {
					if static, pkgConst := allClassifyHotStyleExprs(pass, index, roles, mut, call.Args, scopeNode, scopeCur, invParams, pureStyleHelpers); static {
						reported[call] = true
						hoistTarget := "to a package var"
						if !pkgConst {
							hoistTarget = hoistWhere
						}
						rep.Report(
							call.Pos(),
							fmt.Sprintf("hoist the multi-shadow style (or its enclosing style.Of bundle) %s instead of constructing it inside %s", hoistTarget, scopeDesc),
							"multi-shadow style.Shadow inside %s allocates a new pointer-compared shadow slice on every %s, preventing style deduplication",
							scopeDesc, perDesc,
						)
					}
				}
			case name == "Of":
				// style.Of inside style.Dynamic is owned by MP4000.
				if inDyn || len(call.Args) < 2 {
					continue
				}
				if static, pkgConst := allClassifyHotStyleExprs(pass, index, roles, mut, call.Args, scopeNode, scopeCur, invParams, pureStyleHelpers); static {
					reported[call] = true
					var hint string
					if pkgConst {
						hint = "hoist this constant style.Of(...) bundle to a package var so all rows share one cached style ID with zero per-row allocations"
					} else {
						hint = fmt.Sprintf("hoist this style.Of(...) bundle %s (or precompute it once) so all rows share one cached style ID with zero per-row allocations", hoistWhere)
					}
					rep.Report(
						call.Pos(),
						hint,
						"constant style.Of(...) inside %s allocates and decodes a new style bundle for every row",
						scopeDesc,
					)
				}
			case facts.StateAttrs[name]:
				if len(call.Args) == 0 {
					continue
				}
				if static, pkgConst := allClassifyHotStyleExprs(pass, index, roles, mut, call.Args, scopeNode, scopeCur, invParams, pureStyleHelpers); static {
					reported[call] = true
					hoistTarget := "to a package var"
					if !pkgConst {
						hoistTarget = hoistWhere
					}
					rep.Report(
						call.Pos(),
						fmt.Sprintf("hoist style.%s(...) (or its enclosing style.Of bundle) %s", name, hoistTarget),
						"style.%s(...) inside %s allocates a new resolved state style on the heap on every %s",
						name, scopeDesc, perDesc,
					)
				}
			}
		}
	}
	return nil, nil
}

func isStyleAttrType(t types.Type) bool {
	return facts.IsTypeNamed(t, facts.StyleAttrPath, "Attr") || facts.IsTypeNamed(t, facts.StylePath, "Attr")
}

func returnsOnlyStyleAttr(fn *types.Func) bool {
	if fn == nil {
		return false
	}
	sig, ok := fn.Type().(*types.Signature)
	return ok && sig.Results().Len() == 1 && isStyleAttrType(sig.Results().At(0).Type())
}

func collectPureAllocatingStyleHelpers(pass *analysis.Pass, roles *facts.RoleInfo, mut *facts.MutatedSet) map[*types.Func]*ast.FuncDecl {
	candidates := map[*types.Func]*ast.FuncDecl{}
	for fnObj, d := range roles.Decls() {
		if d == nil || d.Body == nil || !returnsOnlyStyleAttr(fnObj) {
			continue
		}
		candidates[fnObj] = d
	}
	if len(candidates) == 0 {
		return nil
	}

	pure := map[*types.Func]*ast.FuncDecl{}
	state := map[*types.Func]uint8{} // 1=visiting, 2=pure-alloc, 3=pure-nonalloc, 4=impure

	var check func(fnObj *types.Func) uint8
	check = func(fnObj *types.Func) uint8 {
		if st := state[fnObj]; st != 0 {
			return st
		}
		d := candidates[fnObj]
		if d == nil || d.Body == nil {
			return 4
		}
		state[fnObj] = 1
		isPure := true
		allocates := false

		ast.Inspect(d.Body, func(n ast.Node) bool {
			if !isPure || n == nil {
				return false
			}
			switch n := n.(type) {
			case *ast.FuncLit, *ast.GoStmt, *ast.DeferStmt, *ast.SendStmt:
				isPure = false
				return false
			case *ast.UnaryExpr:
				if n.Op == token.ARROW {
					isPure = false
					return false
				}
			case *ast.AssignStmt:
				for _, lhs := range n.Lhs {
					if id, ok := ast.Unparen(lhs).(*ast.Ident); ok && pass.TypesInfo.Defs[id] != nil {
						continue
					}
					if _, ok := ast.Unparen(lhs).(*ast.SelectorExpr); ok {
						isPure = false
						return false
					}
					if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
						if obj := pass.TypesInfo.Uses[id]; obj != nil && (obj.Pos() < d.Pos() || obj.Pos() >= d.End()) {
							isPure = false
							return false
						}
					}
				}
			case *ast.CallExpr:
				callee := facts.CalleeFunc(pass.TypesInfo, n)
				if callee == nil {
					if tv, ok := pass.TypesInfo.Types[n.Fun]; ok && tv.IsType() {
						return true
					}
					isPure = false
					return false
				}
				if read, write := facts.ReactiveMethod(callee); read || write || facts.WindowValue(callee) {
					isPure = false
					return false
				}
				if facts.IsPureStyleValueHelper(pass.TypesInfo, n, callee) {
					if isAllocatingStyleCall(pass.TypesInfo, n, callee) {
						allocates = true
					}
					return true
				}
				if _, isCand := candidates[callee]; isCand {
					sub := check(callee)
					if sub == 1 || sub == 4 {
						isPure = false
						return false
					}
					if sub == 2 {
						allocates = true
					}
					return true
				}
				isPure = false
				return false
			case *ast.Ident:
				if sel, ok := roles.Parent(n).(*ast.SelectorExpr); ok && sel.Sel == n {
					return true
				}
				if kv, ok := roles.Parent(n).(*ast.KeyValueExpr); ok && kv.Key == n {
					return true
				}
				if v, ok := pass.TypesInfo.Uses[n].(*types.Var); ok && v != nil {
					if v.Pos() < d.Pos() || v.Pos() >= d.End() {
						if mut.Has(v) || facts.ReactiveValue(v.Type()) {
							isPure = false
							return false
						}
					} else if facts.ReactiveValue(v.Type()) {
						isPure = false
						return false
					}
				}
			}
			return true
		})

		if !isPure {
			state[fnObj] = 4
			return 4
		}
		if allocates {
			state[fnObj] = 2
			pure[fnObj] = d
			return 2
		}
		state[fnObj] = 3
		return 3
	}

	for fnObj := range candidates {
		check(fnObj)
	}
	return pure
}

func isAllocatingStyleCall(info *types.Info, call *ast.CallExpr, fn *types.Func) bool {
	if fn == nil || fn.Pkg() == nil || fn.Signature().Recv() != nil {
		return false
	}
	switch fn.Pkg().Path() {
	case facts.StylePath:
		name := fn.Name()
		if name == "Of" && len(call.Args) >= 2 {
			return true
		}
		if facts.StateAttrs[name] && len(call.Args) > 0 {
			return true
		}
		if name == "Shadow" && isMultiShadowAlloc(info, call.Args) {
			return true
		}
	case facts.UIPath:
		switch fn.Name() {
		case "GradientFill", "BorderGradient", "Animate", "Transforms":
			return len(call.Args) > 0
		}
	}
	return false
}

func computeCoveredStyleHelpers(
	pass *analysis.Pass,
	index *typeindex.Index,
	roles *facts.RoleInfo,
	mut *facts.MutatedSet,
	scopes *facts.PerfScopes,
	pureStyleHelpers map[*types.Func]*ast.FuncDecl,
) map[*ast.FuncDecl]bool {
	covered := map[*ast.FuncDecl]bool{}
	for fnObj, d := range pureStyleHelpers {
		if scopes.RowHelperDecls[d] == nil {
			continue
		}
		hasRowCall := false
		allRowCallsInvariant := true
		for cur := range index.Calls(fnObj) {
			call := cur.Node().(*ast.CallExpr)
			rowSc := scopes.EnclosingRowBuild(roles, cur)
			if rowSc == nil || rowSc.Node == d {
				continue
			}
			hasRowCall = true
			if call.Ellipsis.IsValid() {
				allRowCallsInvariant = false
				break
			}
			argsToCheck := call.Args
			if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok && fnObj.Signature().Recv() != nil {
				argsToCheck = append([]ast.Expr{sel.X}, call.Args...)
			}
			static, _ := allClassifyHotStyleExprs(pass, index, roles, mut, argsToCheck, rowSc.Node, rowSc.Cursor, rowSc.InvariantParams, pureStyleHelpers)
			if !static {
				allRowCallsInvariant = false
				break
			}
		}
		if hasRowCall && allRowCallsInvariant {
			covered[d] = true
		}
	}
	return covered
}

func coveredByDynamicStyle(
	cur inspector.Cursor,
	dynCall *ast.CallExpr,
	pureWhen map[*ast.CallExpr]bool,
	mp4000 *dynamicstaticstyle.Result,
	reported map[*ast.CallExpr]bool,
) bool {
	if dynCall != nil && (mp4000.ReportedCalls[dynCall] || pureWhen[dynCall]) {
		return true
	}
	self := cur.Node()
	for p := cur; p.Valid() && p.Node() != nil; p = p.Parent() {
		if expr, ok := p.Node().(ast.Expr); ok && mp4000.HoistedArgs[expr] {
			return true
		}
		if c, ok := p.Node().(*ast.CallExpr); ok && c != self {
			if mp4000.ReportedCalls[c] || reported[c] {
				return true
			}
		}
	}
	return false
}

func inlineAllocatedExpr(pass *analysis.Pass, index *typeindex.Index, mut *facts.MutatedSet, arg ast.Expr, scopeNode ast.Node, scopeCur inspector.Cursor) (ast.Expr, bool) {
	arg = ast.Unparen(arg)
	if facts.UnwrapCompositeLit(arg) != nil {
		return arg, true
	}
	if id, ok := arg.(*ast.Ident); ok {
		if obj := pass.TypesInfo.Uses[id]; obj != nil && obj.Pos().IsValid() && obj.Pos() >= scopeNode.Pos() && obj.Pos() < scopeNode.End() {
			if init := facts.LocalInitExpr(index, mut, obj, scopeCur); init != nil && facts.UnwrapCompositeLit(init) != nil {
				return init, true
			}
		}
	}
	return nil, false
}

func inlineTransitionExpr(pass *analysis.Pass, index *typeindex.Index, mut *facts.MutatedSet, arg ast.Expr, scopeNode ast.Node, scopeCur inspector.Cursor) (ast.Expr, bool) {
	arg = ast.Unparen(arg)
	if id, ok := arg.(*ast.Ident); ok {
		if _, isNil := pass.TypesInfo.Uses[id].(*types.Nil); isNil {
			return nil, false
		}
		if obj := pass.TypesInfo.Uses[id]; obj != nil && obj.Pos().IsValid() && obj.Pos() >= scopeNode.Pos() && obj.Pos() < scopeNode.End() {
			if init := facts.LocalInitExpr(index, mut, obj, scopeCur); init != nil {
				if u, ok := ast.Unparen(init).(*ast.UnaryExpr); ok && u.Op == token.AND && facts.UnwrapCompositeLit(u.X) != nil {
					return init, true
				}
			}
		}
		return nil, false
	}
	if u, ok := arg.(*ast.UnaryExpr); ok && u.Op == token.AND && facts.UnwrapCompositeLit(u.X) != nil {
		return arg, true
	}
	return nil, false
}

func inlineTransformsExprs(pass *analysis.Pass, index *typeindex.Index, mut *facts.MutatedSet, args []ast.Expr, scopeNode ast.Node, scopeCur inspector.Cursor) ([]ast.Expr, bool) {
	if len(args) != 1 {
		return nil, false
	}
	t := pass.TypesInfo.TypeOf(args[0])
	if t == nil {
		return nil, false
	}
	if _, isSlice := types.Unalias(t).Underlying().(*types.Slice); !isSlice {
		return nil, false
	}
	if init, ok := inlineAllocatedExpr(pass, index, mut, args[0], scopeNode, scopeCur); ok {
		return []ast.Expr{init}, true
	}
	return args, true
}

func isMultiShadowAlloc(info *types.Info, args []ast.Expr) bool {
	if len(args) >= 2 {
		return true
	}
	if len(args) == 1 {
		if cl := facts.UnwrapCompositeLit(args[0]); cl != nil {
			if t := info.TypeOf(cl); t != nil {
				if _, isSlice := types.Unalias(t).Underlying().(*types.Slice); isSlice && len(cl.Elts) >= 2 {
					return true
				}
			}
		}
	}
	return false
}

func allClassifyHotStyleExprs(
	pass *analysis.Pass,
	index *typeindex.Index,
	roles *facts.RoleInfo,
	mut *facts.MutatedSet,
	args []ast.Expr,
	scopeNode ast.Node,
	scopeCur inspector.Cursor,
	invariantParams map[types.Object]bool,
	pureStyleHelpers map[*types.Func]*ast.FuncDecl,
) (static bool, allPkgConst bool) {
	allPkgConst = true
	for _, arg := range args {
		st, pc := classifyHotStyleExpr(pass, index, roles, mut, arg, scopeNode, scopeCur, invariantParams, pureStyleHelpers)
		if !st {
			return false, false
		}
		if !pc {
			allPkgConst = false
		}
	}
	return true, allPkgConst
}

func classifyHotStyleExpr(
	pass *analysis.Pass,
	index *typeindex.Index,
	roles *facts.RoleInfo,
	mut *facts.MutatedSet,
	e ast.Expr,
	scopeNode ast.Node,
	scopeCur inspector.Cursor,
	invariantParams map[types.Object]bool,
	pureStyleHelpers map[*types.Func]*ast.FuncDecl,
) (static bool, pkgConst bool) {
	return classifyHotStyleExprSeen(pass, index, roles, mut, e, scopeNode, scopeCur, invariantParams, pureStyleHelpers, nil)
}

func classifyHotStyleExprSeen(
	pass *analysis.Pass,
	index *typeindex.Index,
	roles *facts.RoleInfo,
	mut *facts.MutatedSet,
	e ast.Expr,
	scopeNode ast.Node,
	scopeCur inspector.Cursor,
	invariantParams map[types.Object]bool,
	pureStyleHelpers map[*types.Func]*ast.FuncDecl,
	seen map[types.Object]bool,
) (static bool, pkgConst bool) {
	static = true
	pkgConst = true
	ast.Inspect(e, func(n ast.Node) bool {
		if !static || n == nil {
			return false
		}
		switch n := n.(type) {
		case *ast.FuncLit, *ast.IndexExpr, *ast.SliceExpr, *ast.StarExpr:
			static = false
			return false
		case *ast.UnaryExpr:
			if n.Op == token.ARROW {
				static = false
				return false
			}
		case *ast.CallExpr:
			fn := facts.CalleeFunc(pass.TypesInfo, n)
			if fn == nil {
				if tv, ok := pass.TypesInfo.Types[n.Fun]; ok && tv.IsType() {
					return true
				}
				static = false
				return false
			}
			if read, write := facts.ReactiveMethod(fn); read || write {
				static = false
				return false
			}
			if facts.WindowValue(fn) {
				static = false
				return false
			}
			if !facts.IsPureStyleValueHelper(pass.TypesInfo, n, fn) && pureStyleHelpers[fn] == nil {
				static = false
				return false
			}
		case *ast.SelectorExpr:
			if facts.ReactiveValue(pass.TypesInfo.TypeOf(n)) {
				static = false
				return false
			}
			if v, ok := pass.TypesInfo.Uses[n.Sel].(*types.Var); ok && mut.Has(v) {
				static = false
				return false
			}
		case *ast.Ident:
			if sel, ok := roles.Parent(n).(*ast.SelectorExpr); ok && sel.Sel == n {
				return true
			}
			if kv, ok := roles.Parent(n).(*ast.KeyValueExpr); ok && kv.Key == n {
				return true
			}
			obj := pass.TypesInfo.Uses[n]
			if obj == nil {
				return true
			}
			if v, ok := obj.(*types.Var); ok {
				if mut.Has(v) || facts.ReactiveValue(v.Type()) {
					static = false
					return false
				}
				if v.Pos().IsValid() && v.Pos() >= scopeNode.Pos() && v.Pos() < scopeNode.End() {
					if invariantParams[v] {
						pkgConst = false
						return true
					}
					if init := facts.LocalInitExpr(index, mut, v, scopeCur); init != nil {
						if seen == nil {
							seen = map[types.Object]bool{}
						}
						if !seen[v] {
							seen[v] = true
							st, pc := classifyHotStyleExprSeen(pass, index, roles, mut, init, scopeNode, scopeCur, invariantParams, pureStyleHelpers, seen)
							if st {
								if !pc {
									pkgConst = false
								}
								return true
							}
						}
					}
					static = false
					return false
				}
				if v.Pkg() == pass.Pkg && v.Parent() != pass.Pkg.Scope() {
					pkgConst = false
				}
			}
		}
		return true
	})
	return static, pkgConst
}
