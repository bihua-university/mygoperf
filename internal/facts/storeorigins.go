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

// StoreRefKey identifies a plain variable (Base == nil, Obj == v), an
// instance-qualified struct field (Base == receiverVar, Obj == fieldVar), or
// an unattributed struct field (Base == nil, Obj == fieldVar).
type StoreRefKey struct {
	Base types.Object
	Obj  types.Object
}

// StoreOriginMap is an immutable provenance map for *ui.Store and *ui.Picked
// bindings across variables and struct fields.
type StoreOriginMap struct {
	byKey map[StoreRefKey][]ast.Expr
}

// Lookup returns the recorded RHS provenance expressions for k.
func (m *StoreOriginMap) Lookup(k StoreRefKey) []ast.Expr {
	if m == nil {
		return nil
	}
	if k.Base != nil {
		if srcs := m.byKey[k]; len(srcs) > 0 {
			return srcs
		}
		// Only fall back to unattributed composite literals, never another
		// receiver instance's field origins.
		return m.byKey[StoreRefKey{Obj: k.Obj}]
	}
	return m.byKey[k]
}

// StoreOriginsAnalyzer indexes provenance chains for *ui.Store and *ui.Picked.
var StoreOriginsAnalyzer = &analysis.Analyzer{
	Name:       "storeorigins",
	Doc:        "index variable and struct-field provenance chains for *ui.Store and *ui.Picked",
	Requires:   []*analysis.Analyzer{inspect.Analyzer, typeindex.Analyzer},
	ResultType: reflect.TypeFor[*StoreOriginMap](),
	Run:        runStoreOrigins,
}

func runStoreOrigins(pass *analysis.Pass) (any, error) {
	origins := &StoreOriginMap{byKey: map[StoreRefKey][]ast.Expr{}}
	if SkipPackage(pass.Pkg) {
		return origins, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	if index.Package(ReactivePath) == nil && index.Package(UIPath) == nil {
		return origins, nil
	}
	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	recordedLit := map[*ast.CompositeLit]bool{}

	recordExpr := func(k StoreRefKey, rhs ast.Expr) {
		if k.Obj == nil || rhs == nil || !IsStoreOrPicked(pass.TypesInfo.TypeOf(rhs)) {
			return
		}
		origins.byKey[k] = append(origins.byKey[k], rhs)
	}
	recordComposite := func(base types.Object, cl *ast.CompositeLit) {
		t := pass.TypesInfo.TypeOf(cl)
		if t == nil {
			return
		}
		st, ok := types.Unalias(t).Underlying().(*types.Struct)
		if !ok {
			return
		}
		for i, elt := range cl.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok {
					recordExpr(StoreRefKey{Base: base, Obj: pass.TypesInfo.Uses[id]}, kv.Value)
				}
			} else if i < st.NumFields() {
				recordExpr(StoreRefKey{Base: base, Obj: st.Field(i)}, elt)
			}
		}
	}
	recordBinding := func(lhs, rhs ast.Expr) {
		lhs = ast.Unparen(lhs)
		switch x := lhs.(type) {
		case *ast.Ident:
			obj := pass.TypesInfo.Defs[x]
			if obj == nil {
				obj = pass.TypesInfo.Uses[x]
			}
			if obj == nil {
				return
			}
			if cl := UnwrapCompositeLit(rhs); cl != nil {
				recordedLit[cl] = true
				recordComposite(obj, cl)
				return
			}
			recordExpr(StoreRefKey{Obj: obj}, rhs)
		case *ast.SelectorExpr:
			fObj := pass.TypesInfo.Uses[x.Sel]
			if fObj == nil {
				return
			}
			var base types.Object
			if id, ok := ast.Unparen(x.X).(*ast.Ident); ok {
				base = pass.TypesInfo.Uses[id]
			}
			recordExpr(StoreRefKey{Base: base, Obj: fObj}, rhs)
		}
	}

	for cur := range insp.Root().Preorder((*ast.AssignStmt)(nil), (*ast.ValueSpec)(nil), (*ast.CompositeLit)(nil)) {
		switch n := cur.Node().(type) {
		case *ast.AssignStmt:
			if len(n.Lhs) == len(n.Rhs) {
				for i, lhs := range n.Lhs {
					recordBinding(lhs, n.Rhs[i])
				}
			}
		case *ast.ValueSpec:
			if len(n.Names) == len(n.Values) {
				for i, name := range n.Names {
					recordBinding(name, n.Values[i])
				}
			}
		case *ast.CompositeLit:
			if !recordedLit[n] {
				recordComposite(nil, n)
			}
		}
	}
	return origins, nil
}
