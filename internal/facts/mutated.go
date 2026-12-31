package facts

import (
	"go/ast"
	"go/token"
	"go/types"
	"reflect"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

// MutatedAnalyzer records variables and struct fields conservatively treated
// as mutated via assignments, address-taking (&v), inc/dec, or indexed/sliced
// writes.
var MutatedAnalyzer = &analysis.Analyzer{
	Name:       "mutated",
	Doc:        "collect variables and fields conservatively treated as mutated",
	Requires:   []*analysis.Analyzer{inspect.Analyzer},
	ResultType: reflect.TypeFor[*MutatedSet](),
	Run:        runMutated,
}

// MutatedSet is an immutable set of objects conservatively treated as mutated.
type MutatedSet struct {
	objs map[types.Object]bool
}

// Has reports whether obj is conservatively treated as mutated.
func (m *MutatedSet) Has(obj types.Object) bool {
	return m != nil && m.objs[obj]
}

func runMutated(pass *analysis.Pass) (any, error) {
	objs := make(map[types.Object]bool)
	if SkipPackage(pass.Pkg) {
		return &MutatedSet{objs: objs}, nil
	}
	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	note := func(e ast.Expr) {
		for e != nil {
			switch x := ast.Unparen(e).(type) {
			case *ast.Ident:
				if obj := pass.TypesInfo.Uses[x]; obj != nil {
					objs[obj] = true
				}
				return
			case *ast.SelectorExpr:
				if obj := pass.TypesInfo.Uses[x.Sel]; obj != nil {
					objs[obj] = true
				}
				e = x.X
			case *ast.IndexExpr:
				e = x.X
			case *ast.SliceExpr:
				e = x.X
			default:
				return
			}
		}
	}
	for cur := range insp.Root().Preorder((*ast.IncDecStmt)(nil), (*ast.UnaryExpr)(nil), (*ast.AssignStmt)(nil)) {
		switch n := cur.Node().(type) {
		case *ast.IncDecStmt:
			note(n.X)
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				note(n.X)
			}
		case *ast.AssignStmt:
			for _, lhs := range n.Lhs {
				note(lhs)
			}
		}
	}
	return &MutatedSet{objs: objs}, nil
}
