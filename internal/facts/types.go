package facts

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// UnwrapCompositeLit strips parens and optional & from a composite literal.
func UnwrapCompositeLit(e ast.Expr) *ast.CompositeLit {
	e = ast.Unparen(e)
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.AND {
		e = ast.Unparen(u.X)
	}
	cl, _ := e.(*ast.CompositeLit)
	return cl
}

// UnwrapNamed unaliases t, strips one pointer indirection, and returns *types.Named.
func UnwrapNamed(t types.Type) (*types.Named, bool) {
	if t == nil {
		return nil, false
	}
	t = types.Unalias(t)
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	n, ok := t.(*types.Named)
	return n, ok
}

// IsStoreTypeName reports whether tn is reactive.Store.
func IsStoreTypeName(tn *types.TypeName) bool {
	return tn != nil && tn.Pkg() != nil && tn.Pkg().Path() == ReactivePath && tn.Name() == "Store"
}

// IsStoreBackedForStore reports whether t is *reactive.Store[...] or *ui.Picked[...].
func IsStoreBackedForStore(t types.Type) bool {
	return IsPointerToNamed(t, ReactivePath, "Store") || IsPointerToNamed(t, UIPath, "Picked")
}

// IsStoreOrPicked reports whether t is a store, pointer to store, or *ui.Picked.
func IsStoreOrPicked(t types.Type) bool {
	return IsStoreBackedForStore(t) || StoreElemType(t) != nil
}

// StoreElemType returns T if t is Store[T] or *Store[T], else nil.
func StoreElemType(t types.Type) types.Type {
	n, ok := UnwrapNamed(t)
	if !ok || !IsStoreTypeName(n.Obj()) || n.TypeArgs().Len() < 1 {
		return nil
	}
	return n.TypeArgs().At(0)
}

// RowStoreElemType returns T if t is func(*Store[T], ...), else nil.
func RowStoreElemType(t types.Type) types.Type {
	if t == nil {
		return nil
	}
	sig, ok := types.Unalias(t).Underlying().(*types.Signature)
	if !ok || sig.Params().Len() < 1 {
		return nil
	}
	return StoreElemType(sig.Params().At(0).Type())
}

// FirstFieldObj returns the defining object of the first named field in fl.
func FirstFieldObj(fl *ast.FieldList, info *types.Info) types.Object {
	if fl == nil || len(fl.List) == 0 {
		return nil
	}
	for _, field := range fl.List {
		if len(field.Names) > 0 {
			name := field.Names[0]
			if name.Name == "_" {
				return nil
			}
			return info.Defs[name]
		}
		return nil
	}
	return nil
}

// NthParamObj returns the defining object of parameter idx in ft, or nil.
func NthParamObj(ft *ast.FuncType, idx int, info *types.Info) types.Object {
	if ft == nil || ft.Params == nil {
		return nil
	}
	cur := 0
	for _, field := range ft.Params.List {
		if len(field.Names) == 0 {
			if cur == idx {
				return nil
			}
			cur++
			continue
		}
		for _, name := range field.Names {
			if cur == idx {
				if name.Name == "_" {
					return nil
				}
				return info.Defs[name]
			}
			cur++
		}
	}
	return nil
}

// AllParamObjs returns all positional parameter objects in ft (nil for unnamed/_).
func AllParamObjs(ft *ast.FuncType, info *types.Info) []types.Object {
	if ft == nil || ft.Params == nil {
		return nil
	}
	var out []types.Object
	for _, field := range ft.Params.List {
		if len(field.Names) == 0 {
			out = append(out, nil)
			continue
		}
		for _, name := range field.Names {
			if name.Name == "_" {
				out = append(out, nil)
			} else {
				out = append(out, info.Defs[name])
			}
		}
	}
	return out
}

// ForTypeArgs extracts (T, K) from a generic collection call (For, ForStore, List, etc.).
func ForTypeArgs(info *types.Info, call *ast.CallExpr) (itemType, keyType types.Type) {
	if id := CalleeIdent(call.Fun); id != nil {
		if inst, ok := info.Instances[id]; ok && inst.TypeArgs != nil && inst.TypeArgs.Len() >= 2 {
			return inst.TypeArgs.At(0), inst.TypeArgs.At(1)
		}
	}
	if len(call.Args) >= 2 {
		if t := info.TypeOf(call.Args[1]); t != nil {
			if sig, ok := types.Unalias(t).Underlying().(*types.Signature); ok && sig.Params().Len() == 1 && sig.Results().Len() == 1 {
				return sig.Params().At(0).Type(), sig.Results().At(0).Type()
			}
		}
	}
	return nil, nil
}

// StoreKeyOf computes the StoreRefKey identifying e, optionally normalizing
// a method receiver parameter recvParam to call-site receiver object recvObj.
func StoreKeyOf(info *types.Info, e ast.Expr, recvParam, recvObj types.Object) (StoreRefKey, bool) {
	e = ast.Unparen(e)
	switch x := e.(type) {
	case *ast.Ident:
		if obj := info.Uses[x]; obj != nil {
			return StoreRefKey{Obj: obj}, true
		}
	case *ast.SelectorExpr:
		fObj := info.Uses[x.Sel]
		if fObj == nil {
			return StoreRefKey{}, false
		}
		var base types.Object
		if id, ok := ast.Unparen(x.X).(*ast.Ident); ok {
			base = info.Uses[id]
			if base != nil && recvParam != nil && base == recvParam && recvObj != nil {
				base = recvObj
			}
		}
		return StoreRefKey{Base: base, Obj: fObj}, true
	}
	return StoreRefKey{}, false
}

// StoreAncestors returns all StoreRefKeys reachable backwards from expr through
// aliases, Field(...), and ui.Pick(...) provenance chains.
func StoreAncestors(info *types.Info, expr ast.Expr, origins *StoreOriginMap) map[StoreRefKey]bool {
	anc := map[StoreRefKey]bool{}
	var walk func(e ast.Expr)
	walk = func(e ast.Expr) {
		e = ast.Unparen(e)
		switch x := e.(type) {
		case *ast.Ident, *ast.SelectorExpr:
			k, ok := StoreKeyOf(info, x, nil, nil)
			if !ok || anc[k] {
				return
			}
			anc[k] = true
			for _, src := range origins.Lookup(k) {
				walk(src)
			}
		case *ast.CallExpr:
			fn := CalleeFunc(info, x)
			if IsMethodNamed(fn, ReactivePath, "Store", "Field") {
				if sel, ok := ast.Unparen(x.Fun).(*ast.SelectorExpr); ok {
					walk(sel.X)
				}
			} else if IsFunctionNamed(fn, UIPath, "Pick") && len(x.Args) > 0 {
				walk(x.Args[0])
			}
		}
	}
	walk(expr)
	return anc
}

// LocalInitExpr returns the initializer RHS for an immutable local variable
// defined within scopeCur, or nil.
func LocalInitExpr(index *typeindex.Index, mut *MutatedSet, obj types.Object, scopeCur inspector.Cursor) ast.Expr {
	if obj == nil || !scopeCur.Valid() || scopeCur.Node() == nil || mut.Has(obj) {
		return nil
	}
	defCur, ok := index.Def(obj)
	if !ok || !defCur.Valid() || defCur.Node() == nil || !scopeCur.Contains(defCur) {
		return nil
	}
	defID, ok := defCur.Node().(*ast.Ident)
	if !ok {
		return nil
	}
	pCur := defCur.UnparenEnclosing().Parent()
	if !pCur.Valid() || pCur.Node() == nil {
		return nil
	}
	switch n := pCur.Node().(type) {
	case *ast.AssignStmt:
		if n.Tok == token.DEFINE && len(n.Lhs) == len(n.Rhs) {
			for i, lhs := range n.Lhs {
				if ast.Unparen(lhs) == defID {
					return n.Rhs[i]
				}
			}
		}
	case *ast.ValueSpec:
		if len(n.Names) == len(n.Values) {
			for i, name := range n.Names {
				if name == defID {
					return n.Values[i]
				}
			}
		}
	}
	return nil
}

// DynamicBodyCursor returns the cursor of the *ast.BlockStmt executed by a
// ui.Dynamic(...) call (either a function literal or a same-package function).
func DynamicBodyCursor(info *types.Info, roles *RoleInfo, insp *inspector.Inspector, callCur inspector.Cursor) (inspector.Cursor, bool) {
	call, ok := callCur.Node().(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return inspector.Cursor{}, false
	}
	arg := ast.Unparen(call.Args[0])
	if lit, ok := arg.(*ast.FuncLit); ok {
		if lit.Body == nil {
			return inspector.Cursor{}, false
		}
		return callCur.FindNode(lit.Body)
	}
	if fn := ExprFunc(info, arg); fn != nil {
		if d := roles.Decl(fn); d != nil && d.Body != nil {
			return insp.Root().FindNode(d.Body)
		}
	}
	return inspector.Cursor{}, false
}

// IsSliceOf reports whether t is a slice with element type identical to elem.
func IsSliceOf(t, elem types.Type) bool {
	if t == nil || elem == nil {
		return false
	}
	s, ok := types.Unalias(t).Underlying().(*types.Slice)
	return ok && types.Identical(s.Elem(), elem)
}

// HasEqualMethod reports whether concrete non-pointer type t defines Equal(T) bool.
func HasEqualMethod(t types.Type) bool {
	if t == nil {
		return false
	}
	u := types.Unalias(t).Underlying()
	if _, isPtr := u.(*types.Pointer); isPtr {
		return false
	}
	if _, isIface := u.(*types.Interface); isIface {
		return false
	}
	obj, _, _ := types.LookupFieldOrMethod(t, true, nil, "Equal")
	fn, ok := obj.(*types.Func)
	if !ok {
		return false
	}
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Recv() == nil || sig.Variadic() || sig.Params().Len() != 1 || sig.Results().Len() != 1 {
		return false
	}
	return types.Identical(sig.Params().At(0).Type(), t) && IsBoolType(sig.Results().At(0).Type())
}

// IsStoreFastCmp reports whether Store compares t with fast flat equality
// (a flat type or a pointer to a flat type).
func IsStoreFastCmp(t types.Type) bool {
	if IsFlatType(t, nil) {
		return true
	}
	if p, ok := types.Unalias(t).Underlying().(*types.Pointer); ok {
		return IsFlatType(p.Elem(), nil)
	}
	return false
}

// IsFlatType mirrors reactive.KindOf's flatType predicate.
func IsFlatType(t types.Type, seen map[types.Type]bool) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	if _, isTP := t.(*types.TypeParam); isTP {
		return false
	}
	if seen == nil {
		seen = map[types.Type]bool{}
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.Underlying().(type) {
	case *types.Basic:
		switch u.Kind() {
		case types.Bool, types.Int, types.Int8, types.Int16, types.Int32, types.Int64,
			types.Uint, types.Uint8, types.Uint16, types.Uint32, types.Uint64, types.Uintptr,
			types.Float32, types.Float64, types.Complex64, types.Complex128, types.String:
			return true
		}
		return false
	case *types.Array:
		return u.Len() == 0 || IsFlatType(u.Elem(), seen)
	case *types.Struct:
		for i := range u.NumFields() {
			if !IsFlatType(u.Field(i).Type(), seen) {
				return false
			}
		}
		return true
	}
	return false
}

// IsBoolType reports whether t's underlying type is bool.
func IsBoolType(t types.Type) bool {
	if t == nil {
		return false
	}
	b, ok := types.Unalias(t).Underlying().(*types.Basic)
	return ok && b.Kind() == types.Bool
}

// IsFloatBasic reports whether t's underlying type is float32 or float64.
func IsFloatBasic(t types.Type) bool {
	if t == nil {
		return false
	}
	b, ok := types.Unalias(t).Underlying().(*types.Basic)
	return ok && (b.Kind() == types.Float32 || b.Kind() == types.Float64)
}

// IsExactTextfIntType reports whether t (after unaliasing) is exactly int or int64.
func IsExactTextfIntType(t types.Type) bool {
	if t == nil {
		return false
	}
	b, ok := types.Unalias(t).(*types.Basic)
	return ok && (b.Kind() == types.Int || b.Kind() == types.Int64)
}

// IsExactStringType reports whether t (after unaliasing) is exactly string.
func IsExactStringType(t types.Type) bool {
	if t == nil {
		return false
	}
	b, ok := types.Unalias(t).(*types.Basic)
	return ok && b.Kind() == types.String
}

// IsAnimatedType reports whether t is ui.Animated or *ui.Animated.
func IsAnimatedType(t types.Type) bool {
	return IsPointerToNamed(t, UIPath, "Animated") || IsTypeNamed(t, UIPath, "Animated")
}

// ReactiveValueElemType returns the value type T of a reactive container.
func ReactiveValueElemType(t types.Type) types.Type {
	n, ok := UnwrapNamed(t)
	if !ok || n.Obj().Pkg() == nil {
		return nil
	}
	if n.Obj().Pkg().Path() == UIPath && n.Obj().Name() == "Animated" {
		return types.Typ[types.Float32]
	}
	if n.TypeArgs().Len() >= 1 {
		return n.TypeArgs().At(0)
	}
	return nil
}

// ContainsTypeParam reports whether t transitively references any type parameter.
func ContainsTypeParam(t types.Type, seen map[types.Type]bool) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	if _, ok := t.(*types.TypeParam); ok {
		return true
	}
	if seen == nil {
		seen = map[types.Type]bool{}
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		return ContainsTypeParam(u.Elem(), seen)
	case *types.Slice:
		return ContainsTypeParam(u.Elem(), seen)
	case *types.Array:
		return ContainsTypeParam(u.Elem(), seen)
	case *types.Map:
		return ContainsTypeParam(u.Key(), seen) || ContainsTypeParam(u.Elem(), seen)
	case *types.Chan:
		return ContainsTypeParam(u.Elem(), seen)
	case *types.Struct:
		for i := range u.NumFields() {
			if ContainsTypeParam(u.Field(i).Type(), seen) {
				return true
			}
		}
	case *types.Signature:
		for i := range u.Params().Len() {
			if ContainsTypeParam(u.Params().At(i).Type(), seen) {
				return true
			}
		}
		for i := range u.Results().Len() {
			if ContainsTypeParam(u.Results().At(i).Type(), seen) {
				return true
			}
		}
	case *types.Interface:
		for i := range u.NumMethods() {
			if ContainsTypeParam(u.Method(i).Type(), seen) {
				return true
			}
		}
		for i := range u.NumEmbeddeds() {
			if ContainsTypeParam(u.EmbeddedType(i), seen) {
				return true
			}
		}
	case *types.Union:
		for i := range u.Len() {
			if ContainsTypeParam(u.Term(i).Type(), seen) {
				return true
			}
		}
	}
	return false
}

// ContainsInterface reports whether t is or embeds an interface in structs/arrays.
func ContainsInterface(t types.Type, seen map[types.Type]bool) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	if _, isTP := t.(*types.TypeParam); isTP {
		return false
	}
	if seen == nil {
		seen = map[types.Type]bool{}
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.Underlying().(type) {
	case *types.Interface:
		return true
	case *types.Struct:
		for i := range u.NumFields() {
			if ContainsInterface(u.Field(i).Type(), seen) {
				return true
			}
		}
	case *types.Array:
		return ContainsInterface(u.Elem(), seen)
	}
	return false
}

// ParamAcceptsReactive checks whether parameter argIdx of fn has a generic
// type-parameter constraint accepting valType directly and/or a 0-arg func().
func ParamAcceptsReactive(fn *types.Func, argIdx int, valType types.Type) (acceptsDirect, acceptsFunc bool) {
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Params().Len() == 0 {
		return false, false
	}
	pi := argIdx
	if pi >= sig.Params().Len() {
		if !sig.Variadic() {
			return false, false
		}
		pi = sig.Params().Len() - 1
	}
	pt := sig.Params().At(pi).Type()
	if sig.Variadic() && pi == sig.Params().Len()-1 {
		if sl, ok := pt.(*types.Slice); ok {
			pt = sl.Elem()
		}
	}
	tp, ok := pt.(*types.TypeParam)
	if !ok {
		return false, false
	}
	iface, ok := tp.Constraint().Underlying().(*types.Interface)
	if !ok {
		return false, false
	}
	valNamed, valHasNamed := UnwrapNamed(valType)
	for i := range iface.NumEmbeddeds() {
		checkConstraintTerm(iface.EmbeddedType(i), valNamed, valHasNamed, &acceptsDirect, &acceptsFunc)
	}
	return acceptsDirect, acceptsFunc
}

func checkConstraintTerm(t types.Type, valNamed *types.Named, valHasNamed bool, acceptsDirect, acceptsFunc *bool) {
	switch u := types.Unalias(t).(type) {
	case *types.Union:
		for i := range u.Len() {
			checkConstraintTerm(u.Term(i).Type(), valNamed, valHasNamed, acceptsDirect, acceptsFunc)
		}
	case *types.Signature:
		if u.Params().Len() == 0 && u.Results().Len() == 1 {
			*acceptsFunc = true
		}
	case *types.Pointer:
		if valHasNamed {
			if n, ok := UnwrapNamed(u); ok && n.Obj() == valNamed.Obj() {
				*acceptsDirect = true
			}
		}
	case *types.Interface:
		for i := range u.NumEmbeddeds() {
			checkConstraintTerm(u.EmbeddedType(i), valNamed, valHasNamed, acceptsDirect, acceptsFunc)
		}
	}
}

// ReactiveGetCall matches zero-arg .Get() calls on reactive values and returns
// the receiver expression and its type.
func ReactiveGetCall(info *types.Info, call *ast.CallExpr) (recv ast.Expr, recvType types.Type, ok bool) {
	if len(call.Args) != 0 {
		return nil, nil, false
	}
	fn := CalleeFunc(info, call)
	if fn == nil || fn.Name() != "Get" {
		return nil, nil, false
	}
	if !IsMethodNamed(fn, ReactivePath, "Signal", "Get") &&
		!IsMethodNamed(fn, ReactivePath, "Memo", "Get") &&
		!IsMethodNamed(fn, ReactivePath, "Reader", "Get") &&
		!IsMethodNamed(fn, ReactivePath, "Store", "Get") &&
		!IsMethodNamed(fn, UIPath, "Animated", "Get") &&
		!IsMethodNamed(fn, UIPath, "AnimatedColor", "Get") &&
		!IsMethodNamed(fn, UIPath, "Async", "Get") {
		return nil, nil, false
	}
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil, nil, false
	}
	recv = ast.Unparen(sel.X)
	return recv, info.TypeOf(recv), true
}

// IsStaticValueInScope reports whether e evaluates purely from constants and
// immutable variables declared outside scope.
func IsStaticValueInScope(pass *analysis.Pass, roles *RoleInfo, mut *MutatedSet, e ast.Expr, scope ast.Node) bool {
	static := true
	ast.Inspect(e, func(n ast.Node) bool {
		if !static || n == nil {
			return false
		}
		switch n := n.(type) {
		case *ast.CallExpr, *ast.FuncLit, *ast.IndexExpr, *ast.SliceExpr, *ast.StarExpr:
			static = false
			return false
		case *ast.UnaryExpr:
			if n.Op == token.ARROW {
				static = false
				return false
			}
		case *ast.SelectorExpr:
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
			if v, ok := pass.TypesInfo.Uses[n].(*types.Var); ok {
				if scope != nil && v.Pos().IsValid() && v.Pos() >= scope.Pos() && v.Pos() < scope.End() {
					static = false
					return false
				}
				if mut.Has(v) {
					static = false
					return false
				}
			}
		}
		return true
	})
	return static
}
