package facts

import (
	"go/ast"
	"go/types"
	"reflect"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// LightDarkSet holds style.Color objects known to derive from style.LightDark.
type LightDarkSet struct {
	vars map[types.Object]bool
}

// IsExpr reports whether e evaluates to a style.Color derived from style.LightDark.
func (ld *LightDarkSet) IsExpr(info *types.Info, e ast.Expr) bool {
	if ld == nil {
		return isLightDarkExpr(info, e, nil)
	}
	return isLightDarkExpr(info, e, ld.vars)
}

// LightDarkAnalyzer traces variables initialized from style.LightDark(...) or
// derived via Mix/MixOklab/Over/Alpha. Skips in O(1) when LightDark is unused.
var LightDarkAnalyzer = &analysis.Analyzer{
	Name:       "lightdark",
	Doc:        "trace style.Color variables derived from style.LightDark",
	Requires:   []*analysis.Analyzer{inspect.Analyzer, typeindex.Analyzer},
	ResultType: reflect.TypeFor[*LightDarkSet](),
	Run:        runLightDark,
}

func runLightDark(pass *analysis.Pass) (any, error) {
	vars := map[types.Object]bool{}
	if SkipPackage(pass.Pkg) {
		return &LightDarkSet{vars: vars}, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	if !index.Used(index.Object(StylePath, "LightDark")) {
		return &LightDarkSet{vars: vars}, nil
	}
	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)

	type colorBinding struct {
		obj types.Object
		rhs ast.Expr
	}
	var bindings []colorBinding
	record := func(lhs, rhs ast.Expr) {
		if rhs == nil || !IsTypeNamed(pass.TypesInfo.TypeOf(rhs), StylePath, "Color") {
			return
		}
		var obj types.Object
		switch x := ast.Unparen(lhs).(type) {
		case *ast.Ident:
			obj = pass.TypesInfo.Defs[x]
			if obj == nil {
				obj = pass.TypesInfo.Uses[x]
			}
		case *ast.SelectorExpr:
			obj = pass.TypesInfo.Uses[x.Sel]
		}
		if obj != nil {
			bindings = append(bindings, colorBinding{obj: obj, rhs: rhs})
		}
	}
	for cur := range insp.Root().Preorder((*ast.AssignStmt)(nil), (*ast.ValueSpec)(nil), (*ast.KeyValueExpr)(nil)) {
		switch n := cur.Node().(type) {
		case *ast.AssignStmt:
			if len(n.Lhs) == len(n.Rhs) {
				for i, lhs := range n.Lhs {
					record(lhs, n.Rhs[i])
				}
			}
		case *ast.ValueSpec:
			if len(n.Names) == len(n.Values) {
				for i, name := range n.Names {
					record(name, n.Values[i])
				}
			}
		case *ast.KeyValueExpr:
			record(n.Key, n.Value)
		}
	}
	for range 6 {
		changed := false
		for _, b := range bindings {
			if vars[b.obj] {
				continue
			}
			if isLightDarkExpr(pass.TypesInfo, b.rhs, vars) {
				vars[b.obj] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return &LightDarkSet{vars: vars}, nil
}

func isLightDarkExpr(info *types.Info, e ast.Expr, vars map[types.Object]bool) bool {
	if e == nil {
		return false
	}
	e = ast.Unparen(e)
	switch x := e.(type) {
	case *ast.Ident:
		return vars[info.Uses[x]]
	case *ast.SelectorExpr:
		return vars[info.Uses[x.Sel]]
	case *ast.CallExpr:
		fn := CalleeFunc(info, x)
		if IsFunctionNamed(fn, StylePath, "LightDark") {
			return true
		}
		if IsMethodNamed(fn, StylePath, "Color", "Alpha") {
			if sel, ok := ast.Unparen(x.Fun).(*ast.SelectorExpr); ok {
				return isLightDarkExpr(info, sel.X, vars)
			}
		}
		if IsMethodNamed(fn, StylePath, "Color", "Mix", "MixOklab", "Over") {
			if sel, ok := ast.Unparen(x.Fun).(*ast.SelectorExpr); ok && isLightDarkExpr(info, sel.X, vars) {
				return true
			}
			if len(x.Args) > 0 && isLightDarkExpr(info, x.Args[0], vars) {
				return true
			}
		}
	}
	return false
}
