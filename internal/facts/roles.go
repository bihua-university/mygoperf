package facts

import (
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// Role describes where a function executes within MyGo's native UI lifecycle.
type Role uint8

const (
	RoleUnknown Role = iota
	RoleBuild
	RoleDynamic
	RoleTracked
	RoleEffect
	RoleHandler
	RoleDraw
	RoleGoroutine
	RoleInit
	RoleUntracked
	RoleInline
	RoleUntrackedView
	RoleUntrackedDraw
)

func (r Role) String() string {
	switch r {
	case RoleBuild:
		return "a view's body"
	case RoleDynamic:
		return "ui.Dynamic"
	case RoleTracked:
		return "a binding"
	case RoleEffect:
		return "an Effect"
	case RoleHandler:
		return "an event handler"
	case RoleDraw, RoleUntrackedDraw:
		return "a Draw function"
	case RoleGoroutine:
		return "a goroutine"
	case RoleInit:
		return "package initialization"
	}
	return "unknown"
}

// RolesAnalyzer precomputes immutable execution roles, AST parent links,
// same-package function declarations, and element-construction facts.
var RolesAnalyzer = &analysis.Analyzer{
	Name:       "uiroles",
	Doc:        "infer MyGo UI execution roles for functions and closures",
	Requires:   []*analysis.Analyzer{inspect.Analyzer, typeindex.Analyzer},
	ResultType: reflect.TypeFor[*RoleInfo](),
	Run:        runRoles,
}

// RoleInfo holds immutable, concurrency-safe UI lifecycle facts for a package.
type RoleInfo struct {
	info    *types.Info
	parents map[ast.Node]ast.Node
	decls   map[*types.Func]*ast.FuncDecl
	roles   map[ast.Node]Role
	makes   map[*ast.FuncDecl]bool
}

// Parent returns the parent AST node of n, or nil.
func (ri *RoleInfo) Parent(n ast.Node) ast.Node { return ri.parents[n] }

// Decl returns the same-package *ast.FuncDecl for fn, or nil.
func (ri *RoleInfo) Decl(fn *types.Func) *ast.FuncDecl { return ri.decls[fn] }

// Decls returns the read-only map of same-package function declarations.
func (ri *RoleInfo) Decls() map[*types.Func]*ast.FuncDecl { return ri.decls }

// RoleOf returns the precomputed execution role of a *ast.FuncDecl or *ast.FuncLit.
func (ri *RoleInfo) RoleOf(fn ast.Node) Role { return ri.roles[fn] }

// MakesElements reports whether d creates UI elements when called.
func (ri *RoleInfo) MakesElements(d *ast.FuncDecl) bool { return ri.makes[d] }

// Enclosing returns the innermost enclosing *ast.FuncDecl or *ast.FuncLit, or nil.
func (ri *RoleInfo) Enclosing(n ast.Node) ast.Node {
	for p := ri.parents[n]; p != nil; p = ri.parents[p] {
		switch p.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return p
		}
	}
	return nil
}

// Context returns the execution role at n for reactive reads (reads == true)
// or for element/subscription creation (reads == false).
func (ri *RoleInfo) Context(n ast.Node, reads bool) Role {
	fn := ri.Enclosing(n)
	for {
		if fn == nil {
			return RoleInit
		}
		r := ri.roles[fn]
		if r == RoleInline || (r == RoleUntracked && !reads) {
			fn = ri.Enclosing(fn)
			continue
		}
		return r
	}
}

// OwnView reports whether lit is passed to a package ui function as the view
// of a window or tester of its own (parameter named "view").
func (ri *RoleInfo) OwnView(lit *ast.FuncLit) bool {
	return ownView(ri.info, ri.parents, lit)
}

// ExprUsesAnyObj reports whether e references any object in objs (ignoring
// selector field names when they are not the referenced object).
func (ri *RoleInfo) ExprUsesAnyObj(e ast.Expr, objs map[types.Object]bool) bool {
	if e == nil || len(objs) == 0 {
		return false
	}
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		if id, ok := n.(*ast.Ident); ok {
			if sel, ok := ri.parents[id].(*ast.SelectorExpr); ok && sel.Sel == id {
				return true
			}
			if obj := ri.info.Uses[id]; obj != nil && objs[obj] {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// ExprUsesLocalIn reports whether e references any object declared inside scopeNode.
func (ri *RoleInfo) ExprUsesLocalIn(e ast.Expr, scopeNode ast.Node) bool {
	if e == nil || scopeNode == nil {
		return false
	}
	local := false
	ast.Inspect(e, func(n ast.Node) bool {
		if local || n == nil {
			return false
		}
		if id, ok := n.(*ast.Ident); ok {
			if sel, ok := ri.parents[id].(*ast.SelectorExpr); ok && sel.Sel == id {
				return true
			}
			if obj := ri.info.Uses[id]; obj != nil {
				if pos := obj.Pos(); pos.IsValid() && pos >= scopeNode.Pos() && pos < scopeNode.End() {
					local = true
					return false
				}
			}
		}
		return true
	})
	return local
}

// SelectsSliceOf reports whether expr is immediately chained with field
// selections yielding a slice of itemType.
func (ri *RoleInfo) SelectsSliceOf(expr ast.Expr, itemType types.Type) bool {
	var cur ast.Node = expr
	for {
		p := ri.parents[cur]
		switch x := p.(type) {
		case *ast.ParenExpr:
			cur = x
			continue
		case *ast.SelectorExpr:
			if x.X == cur {
				if IsSliceOf(ri.info.TypeOf(x), itemType) {
					return true
				}
				cur = x
				continue
			}
		}
		return false
	}
}

type roleResult struct {
	role    Role
	pending bool
}

type roleBuilder struct {
	pkg      *types.Package
	info     *types.Info
	index    *typeindex.Index
	parents  map[ast.Node]ast.Node
	decls    map[*types.Func]*ast.FuncDecl
	roles    map[ast.Node]roleResult
	objRoles map[types.Object]roleResult
	makes    map[*ast.FuncDecl]int8
}

func runRoles(pass *analysis.Pass) (any, error) {
	if SkipPackage(pass.Pkg) {
		return &RoleInfo{
			info:    pass.TypesInfo,
			parents: map[ast.Node]ast.Node{},
			decls:   map[*types.Func]*ast.FuncDecl{},
			roles:   map[ast.Node]Role{},
			makes:   map[*ast.FuncDecl]bool{},
		}, nil
	}

	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)

	b := &roleBuilder{
		pkg:      pass.Pkg,
		info:     pass.TypesInfo,
		index:    index,
		parents:  make(map[ast.Node]ast.Node, 256),
		decls:    make(map[*types.Func]*ast.FuncDecl, 32),
		roles:    make(map[ast.Node]roleResult, 64),
		objRoles: make(map[types.Object]roleResult, 64),
		makes:    make(map[*ast.FuncDecl]int8, 32),
	}

	var funcNodes []ast.Node
	var declNodes []*ast.FuncDecl
	for cur := range insp.Root().Preorder() {
		n := cur.Node()
		if p := cur.Parent(); p.Valid() && p.Node() != nil {
			b.parents[n] = p.Node()
		}
		switch fn := n.(type) {
		case *ast.FuncDecl:
			if obj, ok := pass.TypesInfo.Defs[fn.Name].(*types.Func); ok {
				b.decls[obj] = fn
			}
			funcNodes = append(funcNodes, fn)
			declNodes = append(declNodes, fn)
		case *ast.FuncLit:
			funcNodes = append(funcNodes, fn)
		}
	}

	// Precompute every role and makesElements value so RoleInfo is immutable
	// and safe for concurrent access across downstream analyzers.
	for _, fn := range funcNodes {
		b.roleOf(fn)
	}
	for _, d := range declNodes {
		b.makesElements(d)
	}

	resolvedRoles := make(map[ast.Node]Role, len(b.roles))
	for fn, res := range b.roles {
		resolvedRoles[fn] = res.role
	}
	resolvedMakes := make(map[*ast.FuncDecl]bool, len(b.makes))
	for d, v := range b.makes {
		if v == 1 {
			resolvedMakes[d] = true
		}
	}
	return &RoleInfo{
		info:    pass.TypesInfo,
		parents: b.parents,
		decls:   b.decls,
		roles:   resolvedRoles,
		makes:   resolvedMakes,
	}, nil
}

func (b *roleBuilder) enclosing(n ast.Node) ast.Node {
	for p := b.parents[n]; p != nil; p = b.parents[p] {
		switch p.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return p
		}
	}
	return nil
}

func (b *roleBuilder) context(n ast.Node, reads bool) Role {
	fn := b.enclosing(n)
	for {
		if fn == nil {
			return RoleInit
		}
		r := b.roleOf(fn).role
		if r == RoleInline || (r == RoleUntracked && !reads) {
			fn = b.enclosing(fn)
			continue
		}
		return r
	}
}

func (b *roleBuilder) roleOf(fn ast.Node) roleResult {
	if r, ok := b.roles[fn]; ok {
		return r
	}
	b.roles[fn] = roleResult{pending: true}
	var r roleResult
	switch fn := fn.(type) {
	case *ast.FuncDecl:
		r = b.declRole(fn)
	case *ast.FuncLit:
		r = b.exprRole(fn)
	}
	b.roles[fn] = r
	return r
}

func (b *roleBuilder) declRole(d *ast.FuncDecl) roleResult {
	if d.Recv == nil && (d.Name.Name == "init" || (d.Name.Name == "main" && b.pkg.Name() == "main")) {
		return roleResult{role: RoleInit}
	}
	obj, _ := b.info.Defs[d.Name].(*types.Func)
	if obj == nil {
		return roleResult{}
	}
	r := b.objectRole(obj, d)
	if r.pending && b.makesElements(d) {
		return roleResult{role: RoleBuild}
	}
	if r.pending {
		return roleResult{}
	}
	return r
}

func (b *roleBuilder) objectRole(obj types.Object, self ast.Node) roleResult {
	if r, ok := b.objRoles[obj]; ok {
		return r
	}
	b.objRoles[obj] = roleResult{pending: true}
	merged := roleResult{pending: true}
	for cur := range b.index.Uses(obj) {
		id := cur.Node().(*ast.Ident)
		if self != nil && withinNode(id, self, b.parents) {
			continue
		}
		merged = mergeRole(merged, b.useRole(id))
		if !merged.pending && merged.role == RoleUnknown {
			break
		}
	}
	b.objRoles[obj] = merged
	return merged
}

func mergeRole(a, b roleResult) roleResult {
	switch {
	case b.pending:
		return a
	case a.pending:
		return b
	case a.role == b.role:
		return a
	}
	return roleResult{role: RoleUnknown}
}

func withinNode(n, outer ast.Node, parents map[ast.Node]ast.Node) bool {
	for p := n; p != nil; p = parents[p] {
		if p == outer {
			return true
		}
	}
	return false
}

func (b *roleBuilder) useRole(id *ast.Ident) roleResult {
	var e ast.Node = id
	if sel, ok := b.parents[id].(*ast.SelectorExpr); ok && sel.Sel == id {
		e = sel
	}
	return b.valueRole(e.(ast.Expr))
}

func (b *roleBuilder) valueRole(e ast.Expr) roleResult {
	p := b.parents[e]
	for {
		switch x := p.(type) {
		case *ast.ParenExpr:
			e, p = x, b.parents[x]
			continue
		case *ast.IndexExpr:
			if x.X == e {
				e, p = x, b.parents[x]
				continue
			}
		case *ast.IndexListExpr:
			if x.X == e {
				e, p = x, b.parents[x]
				continue
			}
		}
		break
	}
	switch p := p.(type) {
	case *ast.CallExpr:
		if p.Fun == e {
			if _, isGo := b.parents[p].(*ast.GoStmt); isGo {
				return roleResult{role: RoleGoroutine}
			}
			r := b.context(p, true)
			if r == RoleUntracked {
				switch r = b.context(p, false); r {
				case RoleBuild, RoleDynamic, RoleUntrackedView:
					r = RoleUntrackedView
				case RoleDraw, RoleUntrackedDraw:
					r = RoleUntrackedDraw
				}
			}
			if r == RoleUnknown {
				return roleResult{}
			}
			return roleResult{role: r}
		}
		for i, arg := range p.Args {
			if arg == e {
				return b.argRole(p, i)
			}
		}
	case *ast.AssignStmt:
		if p.Tok == token.DEFINE && len(p.Lhs) == len(p.Rhs) {
			for i, rhs := range p.Rhs {
				if rhs != e {
					continue
				}
				if id, ok := p.Lhs[i].(*ast.Ident); ok {
					if obj := b.info.Defs[id]; obj != nil {
						return b.objectRole(obj, nil)
					}
				}
			}
		}
		return roleResult{}
	case *ast.ValueSpec:
		for i, v := range p.Values {
			if v == e && len(p.Names) == len(p.Values) {
				if obj := b.info.Defs[p.Names[i]]; obj != nil && b.enclosing(p) != nil {
					return b.objectRole(obj, nil)
				}
			}
		}
		return roleResult{}
	case *ast.KeyValueExpr:
		if p.Value == e {
			if key, ok := p.Key.(*ast.Ident); ok && strings.HasPrefix(key.Name, "On") {
				if lit, ok := b.parents[p].(*ast.CompositeLit); ok {
					if t := b.info.TypeOf(lit); t != nil && IsUINamed(t) {
						return roleResult{role: RoleHandler}
					}
				}
			}
			return roleResult{pending: true}
		}
	case *ast.CompositeLit:
		return roleResult{pending: true}
	}
	return roleResult{}
}

func (b *roleBuilder) exprRole(lit *ast.FuncLit) roleResult {
	p := b.parents[lit]
	if call, ok := p.(*ast.CallExpr); ok && call.Fun == lit {
		if _, isGo := b.parents[call].(*ast.GoStmt); isGo {
			return roleResult{role: RoleGoroutine}
		}
		return roleResult{role: RoleInline}
	}
	return b.valueRole(lit)
}

func (b *roleBuilder) argRole(call *ast.CallExpr, i int) roleResult {
	fn := CalleeFunc(b.info, call)
	if fn == nil {
		return roleResult{}
	}
	sig, _ := fn.Type().(*types.Signature)
	if sig == nil || sig.Params().Len() == 0 {
		return roleResult{}
	}
	pi := min(i, sig.Params().Len()-1)
	param := sig.Params().At(pi)
	if IsUI(fn.Pkg()) {
		return roleResult{role: uiArgRole(fn, param)}
	}
	if fn.Pkg() != nil && fn.Pkg().Path() == StylePath {
		if _, ok := param.Type().(*types.TypeParam); ok {
			return roleResult{role: RoleTracked}
		}
		return roleResult{}
	}
	if fn.Pkg() == b.pkg {
		if d := b.decls[fn]; d != nil {
			r := b.objectRole(param, nil)
			if r.pending {
				return roleResult{}
			}
			return r
		}
		return roleResult{}
	}
	if fn.Pkg() != nil && fn.Pkg().Path() == MyGoPath && fn.Name() == "Update" && RecvName(fn) == "Window" {
		return roleResult{role: RoleHandler}
	}
	return roleResult{}
}

var buildParams = map[string]bool{
	"fn": true, "view": true, "then": true, "otherwise": true, "first": true, "second": true,
	"panels": true, "row": true, "cell": true, "viewport": true, "toast": true, "fallback": true,
}

func uiArgRole(fn *types.Func, param *types.Var) Role {
	name, recv := fn.Name(), RecvName(fn)
	if _, ok := param.Type().(*types.TypeParam); ok {
		return RoleTracked
	}
	if _, ok := param.Type().Underlying().(*types.Signature); !ok {
		return RoleUnknown
	}
	switch {
	case recv == "" && name == "Effect":
		return RoleEffect
	case recv == "" && (name == "Watch" || name == "WatchFunc"):
		if param.Name() == "compute" {
			return RoleTracked
		}
		return RoleUnknown
	case recv == "" && (name == "NewMemo" || name == "NewMemoFunc"):
		if param.Name() == "fn" {
			return RoleTracked
		}
		return RoleUnknown
	case recv == "" && (name == "NewAsync" || name == "NewAsyncFunc"):
		switch param.Name() {
		case "source":
			return RoleTracked
		case "fetch":
			return RoleGoroutine
		}
		return RoleUnknown
	case recv == "" && name == "Dynamic":
		return RoleDynamic
	case recv == "" && name == "IsPending":
		return RoleInline
	case recv == "" && (name == "Loading" || name == "Errored"):
		return RoleBuild
	case recv == "" && name == "Untrack":
		return RoleUntracked
	case recv == "" && (name == "Spring" || name == "AnimateTo" || name == "AnimateColorTo"):
		return RoleTracked
	case name == "MaterialFunc":
		return RoleTracked
	case recv == "" && (name == "OnCleanup" || name == "Shortcut" || name == "OnFrame" || name == "AfterFrame"):
		return RoleHandler
	case recv == "Context":
		return RoleHandler
	case recv == "" && name == "RichText":
		return RoleBuild
	case name == "Draw" || name == "DrawOver":
		return RoleDraw
	case recv == "Painter":
		return RoleInline
	case name == "PullToRefresh", name == "DragFrom", name == "DragDataFrom", name == "CopyData",
		name == "Breadcrumbs" && param.Name() == "choose":
		return RoleHandler
	case strings.HasPrefix(name, "On"), name == "OverlayShortcut", name == "ObserveInput", name == "EndReached", name == "Reorder":
		return RoleHandler
	case name == "Content" && recv == "MenuItem", name == "Measure", name == "AccessText", name == "AccessChildren",
		name == "Do" || name == "Frame" || name == "FindBar":
		return RoleUnknown
	}
	if sig := param.Type().Underlying().(*types.Signature); sig.Results().Len() == 0 && buildParams[param.Name()] {
		return RoleBuild
	}
	return RoleUnknown
}

func (b *roleBuilder) makesElements(d *ast.FuncDecl) bool {
	switch b.makes[d] {
	case 1:
		return true
	case -1, 2:
		return false
	}
	b.makes[d] = 2
	found := false
	if d.Body != nil {
		ast.Inspect(d.Body, func(n ast.Node) bool {
			if found {
				return false
			}
			if lit, ok := n.(*ast.FuncLit); ok {
				if ownView(b.info, b.parents, lit) {
					return false
				}
				r := b.roleOf(lit).role
				return r == RoleInline || r == RoleBuild || r == RoleUntracked
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fn := CalleeFunc(b.info, call)
			if fn == nil {
				return true
			}
			if IsConstructor(fn) {
				found = true
			} else if other := b.decls[fn]; other != nil && other != d && b.makesElements(other) {
				found = true
			}
			return true
		})
	}
	if found {
		b.makes[d] = 1
	} else {
		b.makes[d] = -1
	}
	return found
}

func ownView(info *types.Info, parents map[ast.Node]ast.Node, lit *ast.FuncLit) bool {
	call, ok := parents[lit].(*ast.CallExpr)
	if !ok {
		return false
	}
	fn := CalleeFunc(info, call)
	if fn == nil || !IsUI(fn.Pkg()) || RecvName(fn) != "" {
		return false
	}
	sig, _ := fn.Type().(*types.Signature)
	for i, arg := range call.Args {
		if arg == lit && i < sig.Params().Len() {
			return sig.Params().At(i).Name() == "view"
		}
	}
	return false
}
