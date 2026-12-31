// Package virtualscroll defines the MP2002 analyzer that reports virtualized
// collections nested inside unbounded scrolling containers.
package virtualscroll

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
const Code = "MP2002"

// Analyzer reports virtualized collections nested inside unbounded scrolling containers.
var Analyzer = &analysis.Analyzer{
	Name:     Code,
	Doc:      "report virtualized collections nested inside unbounded scrolling containers",
	URL:      facts.DocURL(Code),
	Requires: []*analysis.Analyzer{typeindex.Analyzer, facts.RolesAnalyzer, facts.MutatedAnalyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (any, error) {
	if facts.SkipPackage(pass.Pkg) {
		return nil, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	if !index.Used(index.Object(facts.UIPath, "ScrollView"), index.Object(facts.StylePath, "Overflow")) {
		return nil, nil
	}
	roles := pass.ResultOf[facts.RolesAnalyzer].(*facts.RoleInfo)
	mut := pass.ResultOf[facts.MutatedAnalyzer].(*facts.MutatedSet)
	rep := facts.NewReporter(pass, Code)

	for _, name := range []string{"List", "Table", "Tree", "TreeBase", "OutlineTable", "GridView"} {
		for cur := range index.Calls(index.Object(facts.UIPath, name)) {
			if virtualCallIsBounded(pass, index, cur) {
				continue
			}
			if !insideUnboundedScroll(pass, index, roles, mut, cur) {
				continue
			}
			rep.Report(
				cur.Node().Pos(),
				fmt.Sprintf("place ui.%s in a height-bounded container (such as a Column with s.Grow(1)), give it an explicit s.Height(...), or use .MadeWhileShown(...) if it must scroll with the page", name),
				"ui.%s inside a scrolling container expands up to 4,096 rows and defeats virtualization",
				name,
			)
		}
	}
	return nil, nil
}

func insideUnboundedScroll(pass *analysis.Pass, index *typeindex.Index, roles *facts.RoleInfo, mut *facts.MutatedSet, cur inspector.Cursor) bool {
	parentCur := cur.Parent()
	if !parentCur.Valid() || parentCur.Node() == nil {
		return false
	}
	for anc := range parentCur.Enclosing((*ast.FuncLit)(nil), (*ast.FuncDecl)(nil)) {
		switch p := anc.Node().(type) {
		case *ast.FuncDecl:
			return false
		case *ast.FuncLit:
			if roles.OwnView(p) {
				return false
			}
			ownerCur := anc.UnparenEnclosing().Parent()
			if !ownerCur.Valid() || ownerCur.Node() == nil {
				continue
			}
			call, ok := ownerCur.Node().(*ast.CallExpr)
			if !ok {
				continue
			}
			fn := facts.CalleeFunc(pass.TypesInfo, call)
			if fn == nil {
				continue
			}
			if facts.IsFunctionNamed(fn, facts.UIPath, "Overlay", "Dialog", "DialogBase", "Popover", "PopoverBase", "AlertDialog", "TooltipBase") {
				return false
			}
			if fn.Name() != "Children" || facts.RecvName(fn) == "" {
				continue
			}
			sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if !ok {
				continue
			}
			if elemChainHasBoundedHeight(pass, index, mut, ownerCur, sel.X) {
				return false
			}
			if elemChainScrollsVertically(pass, index, mut, ownerCur, sel.X) {
				return true
			}
		}
	}
	return false
}

func elemChainScrollsVertically(pass *analysis.Pass, index *typeindex.Index, mut *facts.MutatedSet, fromCur inspector.Cursor, e ast.Expr) bool {
	for steps := 0; e != nil && steps < 16; steps++ {
		e = ast.Unparen(e)
		if id, ok := e.(*ast.Ident); ok {
			if init := resolveLocalInit(index, mut, fromCur, pass.TypesInfo.Uses[id]); init != nil {
				e = init
				continue
			}
			return false
		}
		call, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		fn := facts.CalleeFunc(pass.TypesInfo, call)
		if facts.IsFunctionNamed(fn, facts.UIPath, "ScrollView") {
			return true
		}
		if fn != nil && fn.Name() == "Style" && facts.RecvName(fn) != "" && attrsHaveVerticalScroll(pass.TypesInfo, call.Args) {
			return true
		}
		sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok {
			return false
		}
		e = sel.X
	}
	return false
}

func elemChainHasBoundedHeight(pass *analysis.Pass, index *typeindex.Index, mut *facts.MutatedSet, fromCur inspector.Cursor, e ast.Expr) bool {
	for steps := 0; e != nil && steps < 16; steps++ {
		e = ast.Unparen(e)
		if id, ok := e.(*ast.Ident); ok {
			if init := resolveLocalInit(index, mut, fromCur, pass.TypesInfo.Uses[id]); init != nil {
				e = init
				continue
			}
			return false
		}
		call, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		fn := facts.CalleeFunc(pass.TypesInfo, call)
		if fn != nil && fn.Name() == "Style" && facts.RecvName(fn) != "" && attrsHaveBoundedHeight(pass.TypesInfo, call.Args) {
			return true
		}
		sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok {
			return false
		}
		e = sel.X
	}
	return false
}

func resolveLocalInit(index *typeindex.Index, mut *facts.MutatedSet, fromCur inspector.Cursor, obj types.Object) ast.Expr {
	if obj == nil || !fromCur.Valid() || fromCur.Node() == nil {
		return nil
	}
	for enc := range fromCur.Enclosing((*ast.FuncLit)(nil), (*ast.FuncDecl)(nil)) {
		if init := facts.LocalInitExpr(index, mut, obj, enc); init != nil {
			return init
		}
	}
	return nil
}

func virtualCallIsBounded(pass *analysis.Pass, index *typeindex.Index, callCur inspector.Cursor) bool {
	top := callCur
	for {
		top = top.UnparenEnclosing()
		selCur := top.Parent()
		if !selCur.Valid() || selCur.Node() == nil {
			break
		}
		sel, ok := selCur.Node().(*ast.SelectorExpr)
		if !ok || sel.X != top.Node() {
			break
		}
		selUnp := selCur.UnparenEnclosing()
		parentCallCur := selUnp.Parent()
		if !parentCallCur.Valid() || parentCallCur.Node() == nil {
			break
		}
		parentCall, ok := parentCallCur.Node().(*ast.CallExpr)
		if !ok || parentCall.Fun != selUnp.Node() {
			break
		}
		if fn := facts.CalleeFunc(pass.TypesInfo, parentCall); fn != nil {
			if fn.Name() == "MadeWhileShown" {
				return true
			}
			if fn.Name() == "Style" && attrsHaveBoundedHeight(pass.TypesInfo, parentCall.Args) {
				return true
			}
		}
		top = parentCallCur
	}

	var boundObj types.Object
	if pCur := top.Parent(); pCur.Valid() && pCur.Node() != nil {
		switch p := pCur.Node().(type) {
		case *ast.AssignStmt:
			if len(p.Lhs) == len(p.Rhs) {
				for i, rhs := range p.Rhs {
					if rhs == top.Node() {
						if id, ok := ast.Unparen(p.Lhs[i]).(*ast.Ident); ok {
							boundObj = pass.TypesInfo.Defs[id]
							if boundObj == nil {
								boundObj = pass.TypesInfo.Uses[id]
							}
						}
					}
				}
			}
		case *ast.ValueSpec:
			if len(p.Names) == len(p.Values) {
				for i, val := range p.Values {
					if val == top.Node() {
						boundObj = pass.TypesInfo.Defs[p.Names[i]]
					}
				}
			}
		}
	}
	if boundObj != nil {
		for useCur := range index.Uses(boundObj) {
			useUnp := useCur.UnparenEnclosing()
			selCur := useUnp.Parent()
			if !selCur.Valid() || selCur.Node() == nil {
				continue
			}
			sel, ok := selCur.Node().(*ast.SelectorExpr)
			if !ok || sel.X != useUnp.Node() {
				continue
			}
			selUnp := selCur.UnparenEnclosing()
			mcCur := selUnp.Parent()
			if !mcCur.Valid() || mcCur.Node() == nil {
				continue
			}
			mc, ok := mcCur.Node().(*ast.CallExpr)
			if !ok || mc.Fun != selUnp.Node() {
				continue
			}
			if fn := facts.CalleeFunc(pass.TypesInfo, mc); fn != nil {
				if fn.Name() == "MadeWhileShown" {
					return true
				}
				if fn.Name() == "Style" && attrsHaveBoundedHeight(pass.TypesInfo, mc.Args) {
					return true
				}
			}
		}
	}
	return false
}

func attrsHaveVerticalScroll(info *types.Info, args []ast.Expr) bool {
	for _, arg := range args {
		call, ok := ast.Unparen(arg).(*ast.CallExpr)
		if !ok {
			continue
		}
		fn := facts.CalleeFunc(info, call)
		if facts.IsFunctionNamed(fn, facts.StylePath, "Of") {
			if attrsHaveVerticalScroll(info, call.Args) {
				return true
			}
		} else if facts.IsFunctionNamed(fn, facts.StylePath, "Overflow") && len(call.Args) == 1 {
			if isVerticalScrollMode(info, call.Args[0]) {
				return true
			}
		}
	}
	return false
}

func isVerticalScrollMode(info *types.Info, e ast.Expr) bool {
	e = ast.Unparen(e)
	var id *ast.Ident
	switch x := e.(type) {
	case *ast.Ident:
		id = x
	case *ast.SelectorExpr:
		id = x.Sel
	default:
		return false
	}
	c, ok := info.Uses[id].(*types.Const)
	return ok && c.Pkg() != nil && c.Pkg().Path() == facts.StylePath && (c.Name() == "Scroll" || c.Name() == "ScrollY")
}

func attrsHaveBoundedHeight(info *types.Info, args []ast.Expr) bool {
	for _, arg := range args {
		call, ok := ast.Unparen(arg).(*ast.CallExpr)
		if !ok {
			continue
		}
		fn := facts.CalleeFunc(info, call)
		if facts.IsFunctionNamed(fn, facts.StylePath, "Of") {
			if attrsHaveBoundedHeight(info, call.Args) {
				return true
			}
		} else if facts.IsFunctionNamed(fn, facts.StylePath, "Height", "MaxHeight") {
			if len(call.Args) >= 1 && !isUnboundedLength(info, call.Args[0]) {
				return true
			}
		} else if facts.IsFunctionNamed(fn, facts.StylePath, "Size") {
			if len(call.Args) >= 2 && !isUnboundedLength(info, call.Args[1]) {
				return true
			}
		}
	}
	return false
}

func isUnboundedLength(info *types.Info, e ast.Expr) bool {
	e = ast.Unparen(e)
	switch x := e.(type) {
	case *ast.SelectorExpr:
		if c, ok := info.Uses[x.Sel].(*types.Const); ok && c.Pkg() != nil && c.Pkg().Path() == facts.StylePath {
			switch c.Name() {
			case "Auto", "Fill", "MinContent", "MaxContent", "Fit":
				return true
			}
		}
	case *ast.Ident:
		if c, ok := info.Uses[x].(*types.Const); ok && c.Pkg() != nil && c.Pkg().Path() == facts.StylePath {
			switch c.Name() {
			case "Auto", "Fill", "MinContent", "MaxContent", "Fit":
				return true
			}
		}
	case *ast.CallExpr:
		if facts.IsFunctionNamed(facts.CalleeFunc(info, x), facts.StylePath, "Percent") {
			return true
		}
	}
	return false
}
