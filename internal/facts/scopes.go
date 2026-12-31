package facts

import (
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"strconv"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// ForStoreBinding records one store-backed ui.ForStore call site targeting a row callback.
type ForStoreBinding struct {
	ItemsArg  ast.Expr
	RecvObj   types.Object
	Ancestors map[StoreRefKey]bool
}

// ForStoreScope describes a store-backed ui.ForStore row callback.
type ForStoreScope struct {
	RowNode   ast.Node
	RowParam  types.Object
	RecvParam types.Object
	ItemType  types.Type
	Bindings  []ForStoreBinding
}

// RowScope describes a collection row callback or transitive row helper function.
type RowScope struct {
	Node            ast.Node // *ast.FuncLit or *ast.FuncDecl
	Cursor          inspector.Cursor
	FnName          string
	ItemParam       types.Object
	RowParam        types.Object
	HasRowArg       bool
	IsHelper        bool
	RowVars         map[types.Object]bool
	InvariantParams map[types.Object]bool
}

// PerfScopes holds immutable indexed collection callback scopes and transitive
// row helpers for a package.
type PerfScopes struct {
	ForStoreLits   map[*ast.FuncLit]*ForStoreScope
	ForStoreDecls  map[*ast.FuncDecl]*ForStoreScope
	RowLits        map[*ast.FuncLit]*RowScope
	RowDecls       map[*ast.FuncDecl]*RowScope
	RowHelperDecls map[*ast.FuncDecl]*RowScope
	AllRows        []*RowScope
}

// EnclosingForStore returns the innermost enclosing store-backed ForStoreScope.
func (s *PerfScopes) EnclosingForStore(cur inspector.Cursor) *ForStoreScope {
	if s == nil || !cur.Valid() || cur.Node() == nil {
		return nil
	}
	for anc := range cur.Enclosing((*ast.FuncLit)(nil), (*ast.FuncDecl)(nil)) {
		switch fn := anc.Node().(type) {
		case *ast.FuncLit:
			if sc, ok := s.ForStoreLits[fn]; ok {
				return sc
			}
		case *ast.FuncDecl:
			if sc, ok := s.ForStoreDecls[fn]; ok {
				return sc
			}
		}
	}
	return nil
}

// EnclosingRow returns the innermost enclosing collection RowScope, stopping
// at ownView literals or non-row declared functions.
func (s *PerfScopes) EnclosingRow(roles *RoleInfo, cur inspector.Cursor) *RowScope {
	if s == nil || !cur.Valid() || cur.Node() == nil {
		return nil
	}
	for anc := range cur.Enclosing((*ast.FuncLit)(nil), (*ast.FuncDecl)(nil)) {
		switch fn := anc.Node().(type) {
		case *ast.FuncLit:
			if roles.OwnView(fn) {
				return nil
			}
			if sc, ok := s.RowLits[fn]; ok {
				return sc
			}
		case *ast.FuncDecl:
			if sc, ok := s.RowDecls[fn]; ok {
				return sc
			}
			return nil
		}
	}
	return nil
}

// EnclosingRowBuild returns the enclosing row callback or transitive row helper
// when cur executes during row construction (stopping at event handlers, Draw,
// Effects, goroutines, and tracked bindings).
func (s *PerfScopes) EnclosingRowBuild(roles *RoleInfo, cur inspector.Cursor) *RowScope {
	if s == nil || !cur.Valid() || cur.Node() == nil {
		return nil
	}
	for anc := range cur.Enclosing((*ast.FuncLit)(nil), (*ast.FuncDecl)(nil)) {
		switch fn := anc.Node().(type) {
		case *ast.FuncLit:
			if roles.OwnView(fn) {
				return nil
			}
			if sc, ok := s.RowLits[fn]; ok {
				return sc
			}
			switch roles.RoleOf(fn) {
			case RoleBuild, RoleInline, RoleUntracked, RoleDynamic, RoleUntrackedView:
				continue
			default:
				return nil
			}
		case *ast.FuncDecl:
			if sc, ok := s.RowDecls[fn]; ok {
				return sc
			}
			if sc, ok := s.RowHelperDecls[fn]; ok {
				return sc
			}
			return nil
		}
	}
	return nil
}

// ScopesAnalyzer indexes collection row callbacks, transitive row helpers, and
// store-backed ui.ForStore scopes.
var ScopesAnalyzer = &analysis.Analyzer{
	Name:       "uiscopes",
	Doc:        "index collection row callbacks, transitive row helpers, and store-backed ForStore scopes",
	Requires:   []*analysis.Analyzer{inspect.Analyzer, typeindex.Analyzer, RolesAnalyzer, StoreOriginsAnalyzer, MutatedAnalyzer},
	ResultType: reflect.TypeFor[*PerfScopes](),
	Run:        runScopes,
}

func runScopes(pass *analysis.Pass) (any, error) {
	sc := &PerfScopes{
		ForStoreLits:   map[*ast.FuncLit]*ForStoreScope{},
		ForStoreDecls:  map[*ast.FuncDecl]*ForStoreScope{},
		RowLits:        map[*ast.FuncLit]*RowScope{},
		RowDecls:       map[*ast.FuncDecl]*RowScope{},
		RowHelperDecls: map[*ast.FuncDecl]*RowScope{},
	}
	if SkipPackage(pass.Pkg) {
		return sc, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	if index.Package(UIPath) == nil {
		return sc, nil
	}
	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	roles := pass.ResultOf[RolesAnalyzer].(*RoleInfo)
	origins := pass.ResultOf[StoreOriginsAnalyzer].(*StoreOriginMap)
	mut := pass.ResultOf[MutatedAnalyzer].(*MutatedSet)

	// 1. Index store-backed ForStore scopes (for MP1000).
	declConflict := map[*ast.FuncDecl]bool{}
	for cur := range index.Calls(index.Object(UIPath, "ForStore")) {
		call := cur.Node().(*ast.CallExpr)
		if len(call.Args) < 3 {
			continue
		}
		storeBacked := IsStoreBackedForStore(pass.TypesInfo.TypeOf(call.Args[0]))
		itemType, _ := ForTypeArgs(pass.TypesInfo, call)
		if itemType == nil {
			itemType = RowStoreElemType(pass.TypesInfo.TypeOf(call.Args[2]))
		}
		rowArg := ast.Unparen(call.Args[2])
		switch r := rowArg.(type) {
		case *ast.FuncLit:
			if storeBacked && itemType != nil {
				sc.ForStoreLits[r] = &ForStoreScope{
					RowNode:  r,
					RowParam: NthParamObj(r.Type, 0, pass.TypesInfo),
					ItemType: itemType,
					Bindings: []ForStoreBinding{{
						ItemsArg:  call.Args[0],
						Ancestors: StoreAncestors(pass.TypesInfo, call.Args[0], origins),
					}},
				}
			}
		default:
			if rowFn := ExprFunc(pass.TypesInfo, rowArg); rowFn != nil {
				if d := roles.Decl(rowFn); d != nil {
					if !storeBacked || itemType == nil {
						declConflict[d] = true
						delete(sc.ForStoreDecls, d)
					} else if !declConflict[d] {
						var recvObj types.Object
						if sel, ok := rowArg.(*ast.SelectorExpr); ok {
							if id, ok := ast.Unparen(sel.X).(*ast.Ident); ok {
								recvObj = pass.TypesInfo.Uses[id]
							}
						}
						binding := ForStoreBinding{
							ItemsArg:  call.Args[0],
							RecvObj:   recvObj,
							Ancestors: StoreAncestors(pass.TypesInfo, call.Args[0], origins),
						}
						if prev, exists := sc.ForStoreDecls[d]; exists {
							if !types.Identical(prev.ItemType, itemType) {
								declConflict[d] = true
								delete(sc.ForStoreDecls, d)
							} else {
								prev.Bindings = append(prev.Bindings, binding)
							}
						} else {
							sc.ForStoreDecls[d] = &ForStoreScope{
								RowNode:   d,
								RowParam:  NthParamObj(d.Type, 0, pass.TypesInfo),
								RecvParam: FirstFieldObj(d.Recv, pass.TypesInfo),
								ItemType:  itemType,
								Bindings:  []ForStoreBinding{binding},
							}
						}
					}
				}
			}
		}
	}

	// 2. Index all collection row/cell callbacks (for MP2001, MP4001, MP5000).
	type collSpec struct {
		name      string
		rowArgIdx int
		hasRowArg bool
	}
	specs := []collSpec{
		{"For", 2, false},
		{"ForStore", 2, false},
		{"List", 2, true},
		{"GridView", 2, true},
		{"Table", 3, false},
		{"Tree", 3, true},
		{"TreeBase", 3, true},
		{"OutlineTable", 4, false},
	}
	for _, sp := range specs {
		for cur := range index.Calls(index.Object(UIPath, sp.name)) {
			call := cur.Node().(*ast.CallExpr)
			if len(call.Args) <= sp.rowArgIdx {
				continue
			}
			arg := ast.Unparen(call.Args[sp.rowArgIdx])
			switch r := arg.(type) {
			case *ast.FuncLit:
				rcur, _ := cur.FindNode(r)
				rs := &RowScope{
					Node:      r,
					Cursor:    rcur,
					FnName:    sp.name,
					ItemParam: NthParamObj(r.Type, 0, pass.TypesInfo),
					HasRowArg: sp.hasRowArg,
				}
				if sp.hasRowArg {
					rs.RowParam = NthParamObj(r.Type, 1, pass.TypesInfo)
				}
				rs.RowVars = collectRowDerivedVars(pass, roles, rcur, rs.ItemParam, rs.RowParam)
				sc.RowLits[r] = rs
				sc.AllRows = append(sc.AllRows, rs)
			default:
				if rowFn := ExprFunc(pass.TypesInfo, arg); rowFn != nil {
					if d := roles.Decl(rowFn); d != nil {
						if prev, exists := sc.RowDecls[d]; exists {
							if !sp.hasRowArg {
								prev.HasRowArg = false
								prev.RowParam = nil
							}
						} else {
							rcur, _ := declCursor(insp, index, rowFn, d)
							rs := &RowScope{
								Node:      d,
								Cursor:    rcur,
								FnName:    sp.name,
								ItemParam: NthParamObj(d.Type, 0, pass.TypesInfo),
								HasRowArg: sp.hasRowArg,
							}
							if sp.hasRowArg {
								rs.RowParam = NthParamObj(d.Type, 1, pass.TypesInfo)
							}
							rs.RowVars = collectRowDerivedVars(pass, roles, rcur, rs.ItemParam, rs.RowParam)
							sc.RowDecls[d] = rs
							sc.AllRows = append(sc.AllRows, rs)
						}
					}
				}
			}
		}
	}

	// 3. Propagate row-build reachability to same-package helper functions.
	propagateRowHelpers(pass, insp, index, roles, mut, sc)
	return sc, nil
}

func declCursor(insp *inspector.Inspector, index *typeindex.Index, fn *types.Func, d *ast.FuncDecl) (inspector.Cursor, bool) {
	if defCur, ok := index.Def(fn); ok && defCur.Valid() && defCur.Node() != nil {
		p := defCur.Parent()
		if p.Valid() && p.Node() == d {
			return p, true
		}
	}
	return insp.Root().FindNode(d)
}

func propagateRowHelpers(pass *analysis.Pass, insp *inspector.Inspector, index *typeindex.Index, roles *RoleInfo, mut *MutatedSet, sc *PerfScopes) {
	if len(sc.AllRows) == 0 {
		return
	}
	type helperAcc struct {
		rs          *RowScope
		params      []types.Object
		paramStatus []uint8 // 0=unseen, 1=single invariant, 2=varying or multi-value
		paramKey    []string
		recvObj     types.Object
		recvStatus  uint8
		recvKey     string
	}
	accs := map[*ast.FuncDecl]*helperAcc{}
	queue := make([]*RowScope, 0, len(sc.AllRows)+8)
	inQueue := map[*RowScope]bool{}
	enqueue := func(rs *RowScope) {
		if rs != nil && !inQueue[rs] {
			inQueue[rs] = true
			queue = append(queue, rs)
		}
	}
	for _, rs := range sc.AllRows {
		enqueue(rs)
	}

	updateSlot := func(status *uint8, key *string, inv bool, exprKey string) bool {
		if !inv {
			if *status != 2 {
				*status = 2
				return true
			}
			return false
		}
		switch *status {
		case 0:
			*status = 1
			*key = exprKey
			return true
		case 1:
			if *key != exprKey {
				*status = 2
				return true
			}
		}
		return false
	}

	for len(queue) > 0 {
		caller := queue[0]
		queue = queue[1:]
		inQueue[caller] = false
		if !caller.Cursor.Valid() || caller.Cursor.Node() == nil {
			continue
		}

		caller.Cursor.Inspect([]ast.Node{(*ast.FuncLit)(nil), (*ast.CallExpr)(nil)}, func(c inspector.Cursor) bool {
			if lit, isLit := c.Node().(*ast.FuncLit); isLit {
				if c.Index() == caller.Cursor.Index() {
					return true
				}
				if roles.OwnView(lit) {
					return false
				}
				r := roles.RoleOf(lit)
				return r == RoleBuild || r == RoleInline || r == RoleUntracked || r == RoleDynamic || r == RoleUntrackedView
			}
			call := c.Node().(*ast.CallExpr)
			callee := CalleeFunc(pass.TypesInfo, call)
			if callee == nil {
				return true
			}
			d := roles.Decl(callee)
			if d == nil || d.Body == nil || sc.RowDecls[d] != nil {
				return true
			}

			acc, exists := accs[d]
			changed := false
			if !exists {
				dCur, ok := declCursor(insp, index, callee, d)
				if !ok {
					return true
				}
				params := AllParamObjs(d.Type, pass.TypesInfo)
				rs := &RowScope{
					Node:            d,
					Cursor:          dCur,
					FnName:          caller.FnName,
					IsHelper:        true,
					InvariantParams: map[types.Object]bool{},
				}
				acc = &helperAcc{
					rs:          rs,
					params:      params,
					paramStatus: make([]uint8, len(params)),
					paramKey:    make([]string, len(params)),
					recvObj:     FirstFieldObj(d.Recv, pass.TypesInfo),
				}
				accs[d] = acc
				sc.RowHelperDecls[d] = rs
				changed = true
			}

			if acc.recvObj != nil {
				var recvExpr ast.Expr
				if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
					recvExpr = sel.X
				}
				inv := recvExpr != nil && isExprRowInvariant(pass, index, roles, mut, recvExpr, caller)
				ek := ""
				if inv {
					ek = invariantExprKey(pass.TypesInfo, recvExpr)
				}
				if updateSlot(&acc.recvStatus, &acc.recvKey, inv, ek) {
					changed = true
				}
			}

			for i := range acc.params {
				if acc.params[i] == nil {
					continue
				}
				if call.Ellipsis.IsValid() || i >= len(call.Args) {
					if updateSlot(&acc.paramStatus[i], &acc.paramKey[i], false, "") {
						changed = true
					}
					continue
				}
				arg := call.Args[i]
				inv := isExprRowInvariant(pass, index, roles, mut, arg, caller)
				ek := ""
				if inv {
					ek = invariantExprKey(pass.TypesInfo, arg)
				}
				if updateSlot(&acc.paramStatus[i], &acc.paramKey[i], inv, ek) {
					changed = true
				}
			}

			if changed {
				invMap := map[types.Object]bool{}
				if acc.recvObj != nil && acc.recvStatus == 1 {
					invMap[acc.recvObj] = true
				}
				for i, p := range acc.params {
					if p != nil && acc.paramStatus[i] == 1 {
						invMap[p] = true
					}
				}
				acc.rs.InvariantParams = invMap
				enqueue(acc.rs)
			}
			return true
		})
	}
}

func isExprRowInvariant(pass *analysis.Pass, index *typeindex.Index, roles *RoleInfo, mut *MutatedSet, e ast.Expr, caller *RowScope) bool {
	return isExprRowInvariantSeen(pass, index, roles, mut, e, caller, nil)
}

func isExprRowInvariantSeen(pass *analysis.Pass, index *typeindex.Index, roles *RoleInfo, mut *MutatedSet, e ast.Expr, caller *RowScope, seen map[types.Object]bool) bool {
	if e == nil || caller == nil {
		return false
	}
	ok := true
	ast.Inspect(e, func(n ast.Node) bool {
		if !ok || n == nil {
			return false
		}
		switch n := n.(type) {
		case *ast.FuncLit, *ast.IndexExpr, *ast.SliceExpr, *ast.StarExpr:
			ok = false
			return false
		case *ast.UnaryExpr:
			if n.Op == token.ARROW {
				ok = false
				return false
			}
		case *ast.CallExpr:
			fn := CalleeFunc(pass.TypesInfo, n)
			if fn == nil {
				if tv, isT := pass.TypesInfo.Types[n.Fun]; isT && tv.IsType() {
					return true
				}
				ok = false
				return false
			}
			if read, write := ReactiveMethod(fn); read || write || WindowValue(fn) {
				ok = false
				return false
			}
			if !IsPureStyleValueHelper(pass.TypesInfo, n, fn) {
				ok = false
				return false
			}
		case *ast.SelectorExpr:
			if ReactiveValue(pass.TypesInfo.TypeOf(n)) {
				ok = false
				return false
			}
			if v, isVar := pass.TypesInfo.Uses[n.Sel].(*types.Var); isVar && mut.Has(v) {
				ok = false
				return false
			}
		case *ast.Ident:
			if sel, isSel := roles.Parent(n).(*ast.SelectorExpr); isSel && sel.Sel == n {
				return true
			}
			if kv, isKV := roles.Parent(n).(*ast.KeyValueExpr); isKV && kv.Key == n {
				return true
			}
			v, isVar := pass.TypesInfo.Uses[n].(*types.Var)
			if !isVar || v == nil {
				return true
			}
			if mut.Has(v) || ReactiveValue(v.Type()) {
				ok = false
				return false
			}
			if v.Pos().IsValid() && v.Pos() >= caller.Node.Pos() && v.Pos() < caller.Node.End() {
				if caller.InvariantParams[v] {
					return true
				}
				if init := LocalInitExpr(index, mut, v, caller.Cursor); init != nil {
					if seen == nil {
						seen = map[types.Object]bool{}
					}
					if !seen[v] {
						seen[v] = true
						if isExprRowInvariantSeen(pass, index, roles, mut, init, caller, seen) {
							return true
						}
					}
				}
				ok = false
				return false
			}
		}
		return true
	})
	return ok
}

func invariantExprKey(info *types.Info, e ast.Expr) string {
	e = ast.Unparen(e)
	switch x := e.(type) {
	case *ast.Ident:
		if obj := info.Uses[x]; obj != nil {
			return types.ObjectString(obj, nil) + "|" + strconv.Itoa(int(obj.Pos()))
		}
	case *ast.SelectorExpr:
		if obj := info.Uses[x.Sel]; obj != nil {
			return invariantExprKey(info, x.X) + "." + obj.Name()
		}
	}
	return "src:" + types.ExprString(e)
}

func collectRowDerivedVars(pass *analysis.Pass, roles *RoleInfo, rowCur inspector.Cursor, itemParam, rowParam types.Object) map[types.Object]bool {
	derived := map[types.Object]bool{}
	if itemParam != nil {
		derived[itemParam] = true
	}
	if rowParam != nil {
		derived[rowParam] = true
	}
	if !rowCur.Valid() || rowCur.Node() == nil || len(derived) == 0 {
		return derived
	}
	type binding struct {
		obj types.Object
		rhs ast.Expr
	}
	var bindings []binding
	for cur := range rowCur.Preorder((*ast.AssignStmt)(nil), (*ast.ValueSpec)(nil)) {
		switch n := cur.Node().(type) {
		case *ast.AssignStmt:
			if len(n.Lhs) == len(n.Rhs) {
				for i, lhs := range n.Lhs {
					if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
						obj := pass.TypesInfo.Defs[id]
						if obj == nil {
							obj = pass.TypesInfo.Uses[id]
						}
						if obj != nil {
							bindings = append(bindings, binding{obj: obj, rhs: n.Rhs[i]})
						}
					}
				}
			}
		case *ast.ValueSpec:
			if len(n.Names) == len(n.Values) {
				for i, name := range n.Names {
					if obj := pass.TypesInfo.Defs[name]; obj != nil {
						bindings = append(bindings, binding{obj: obj, rhs: n.Values[i]})
					}
				}
			}
		}
	}
	for range 4 {
		changed := false
		for _, b := range bindings {
			if derived[b.obj] {
				continue
			}
			if roles.ExprUsesAnyObj(b.rhs, derived) {
				derived[b.obj] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return derived
}
