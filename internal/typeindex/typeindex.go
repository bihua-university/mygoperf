// Package typeindex provides an [analysis.Analyzer] that indexes package
// symbols, definitions, uses, and call sites on top of [inspect.Analyzer].
package typeindex

import (
	"encoding/binary"
	"go/ast"
	"go/types"
	"iter"
	"reflect"
	"slices"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/edge"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/types/typeutil"
)

// Analyzer builds a [*Index] for the package being analyzed.
var Analyzer = &analysis.Analyzer{
	Name:             "typeindex",
	Doc:              "index package symbols, definitions, uses, and call sites",
	Requires:         []*analysis.Analyzer{inspect.Analyzer},
	RunDespiteErrors: true,
	ResultType:       reflect.TypeFor[*Index](),
	Run:              run,
}

func run(pass *analysis.Pass) (any, error) {
	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	return New(insp, pass.Pkg, pass.TypesInfo), nil
}

// Index maps [types.Object] symbols to their definition and use cursors,
// enabling O(matching uses) symbol and call-site queries across a package.
type Index struct {
	inspect  *inspector.Inspector
	info     *types.Info
	pkg      *types.Package
	packages map[string]*types.Package
	defs     map[types.Object]inspector.Cursor
	uses     map[types.Object]*uses
}

type uses struct {
	code    []byte  // varint-encoded deltas of successive Cursor.Index values
	last    int32   // most recent Cursor.Index value
	initial [4]byte // inline buffer for common 1-2 use symbols
}

// New constructs an Index for a type-checked package.
func New(insp *inspector.Inspector, pkg *types.Package, info *types.Info) *Index {
	ix := &Index{
		inspect:  insp,
		info:     info,
		pkg:      pkg,
		packages: make(map[string]*types.Package, 16),
		defs:     make(map[types.Object]inspector.Cursor, len(info.Defs)),
		uses:     make(map[types.Object]*uses, 64),
	}
	addPkg := func(p *types.Package) {
		if p != nil {
			ix.packages[p.Path()] = p
		}
	}
	addPkg(pkg)
	if pkg != nil {
		for _, imp := range pkg.Imports() {
			addPkg(imp)
		}
	}

	for cur := range insp.Root().Preorder((*ast.ImportSpec)(nil), (*ast.Ident)(nil)) {
		switch n := cur.Node().(type) {
		case *ast.ImportSpec:
			if pkgName := info.PkgNameOf(n); pkgName != nil {
				addPkg(pkgName.Imported())
			}
		case *ast.Ident:
			if obj := info.Defs[n]; obj != nil {
				ix.defs[obj] = cur
			}
			if obj := info.Uses[n]; obj != nil {
				addPkg(obj.Pkg())
				for {
					us, ok := ix.uses[obj]
					if !ok {
						us = &uses{}
						us.code = us.initial[:0]
						ix.uses[obj] = us
					}
					delta := cur.Index() - us.last
					us.code = binary.AppendUvarint(us.code, uint64(delta))
					us.last = cur.Index()

					orig, ok := objectOrigin(obj)
					if !ok {
						break
					}
					addPkg(orig.Pkg())
					obj = orig
				}
			}
		}
	}
	return ix
}

func objectOrigin(obj types.Object) (types.Object, bool) {
	var origin types.Object
	switch o := obj.(type) {
	case *types.Func:
		if o != nil {
			origin = o.Origin()
		}
	case *types.Var:
		if o != nil && o.IsField() {
			origin = o.Origin()
		}
	}
	if origin != nil && origin != obj {
		return origin, true
	}
	return nil, false
}

// Package returns the package with the given import path if referenced by or
// equal to the indexed package.
func (ix *Index) Package(path string) *types.Package {
	return ix.packages[path]
}

// Object returns the package-level symbol named name in package path, or nil.
func (ix *Index) Object(path, name string) types.Object {
	if pkg := ix.packages[path]; pkg != nil {
		return pkg.Scope().Lookup(name)
	}
	return nil
}

// Selection returns the named field or method on typeName in package path, or nil.
func (ix *Index) Selection(path, typeName, name string) types.Object {
	if obj := ix.Object(path, typeName); obj != nil {
		if tn, ok := obj.(*types.TypeName); ok {
			sel, _, _ := types.LookupFieldOrMethod(tn.Type(), true, obj.Pkg(), name)
			return sel
		}
	}
	return nil
}

// Def returns the cursor of the defining *ast.Ident for obj, if any.
func (ix *Index) Def(obj types.Object) (inspector.Cursor, bool) {
	cur, ok := ix.defs[obj]
	return cur, ok
}

// Used reports whether any non-nil object in objs is referenced in the package.
func (ix *Index) Used(objs ...types.Object) bool {
	for _, obj := range objs {
		if obj != nil && ix.uses[obj] != nil {
			return true
		}
	}
	return false
}

// Uses yields cursors for every *ast.Ident referring to obj (including uses of
// instantiated fields and methods via their generic origin).
func (ix *Index) Uses(obj types.Object) iter.Seq[inspector.Cursor] {
	return func(yield func(inspector.Cursor) bool) {
		us := ix.uses[obj]
		if us == nil {
			return
		}
		var last int32
		for code := us.code; len(code) > 0; {
			delta, n := binary.Uvarint(code)
			last += int32(delta)
			if !yield(ix.inspect.At(last)) {
				return
			}
			code = code[n:]
		}
	}
}

// Calls yields the *ast.CallExpr cursor for every call to callee (including
// parens, selectors, generic instantiations, and interface method calls).
func (ix *Index) Calls(callee types.Object) iter.Seq[inspector.Cursor] {
	return func(yield func(inspector.Cursor) bool) {
		if callee == nil {
			return
		}
		for cur := range ix.Uses(callee) {
			cur = cur.UnparenEnclosing()
			if cur.ParentEdgeKind() == edge.SelectorExpr_Sel {
				cur = cur.Parent().UnparenEnclosing()
			}
			if ek := cur.ParentEdgeKind(); ek == edge.IndexExpr_X || ek == edge.IndexListExpr_X {
				cur = cur.Parent().UnparenEnclosing()
			}
			if cur.ParentEdgeKind() == edge.CallExpr_Fun {
				curCall := cur.Parent()
				call := curCall.Node().(*ast.CallExpr)
				if typeutil.Callee(ix.info, call) == callee {
					if !yield(curCall) {
						return
					}
				}
			}
		}
	}
}

// CallsAny yields all calls to any non-nil callee in callees, in preorder
// source order without duplicates.
func (ix *Index) CallsAny(callees ...types.Object) iter.Seq[inspector.Cursor] {
	return func(yield func(inspector.Cursor) bool) {
		var curs []inspector.Cursor
		for _, c := range callees {
			if c == nil {
				continue
			}
			for cur := range ix.Calls(c) {
				curs = append(curs, cur)
			}
		}
		slices.SortFunc(curs, func(a, b inspector.Cursor) int {
			return int(a.Index() - b.Index())
		})
		var prev int32 = -1
		for _, cur := range curs {
			if cur.Index() == prev {
				continue
			}
			prev = cur.Index()
			if !yield(cur) {
				return
			}
		}
	}
}
