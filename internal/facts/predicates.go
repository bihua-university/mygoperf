package facts

import (
	"go/ast"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

// CalleeFunc returns the *types.Func (at its generic origin) called by call,
// including both concrete calls and interface method calls. Returns nil for
// builtins, type conversions, and dynamic function-value calls.
func CalleeFunc(info *types.Info, call *ast.CallExpr) *types.Func {
	fn, _ := typeutil.Callee(info, call).(*types.Func)
	return fn
}

// ExprFunc returns the *types.Func (at its generic origin) denoted by e
// (handling parens, selectors, and generic instantiations), or nil.
func ExprFunc(info *types.Info, e ast.Expr) *types.Func {
	e = ast.Unparen(e)
	switch x := e.(type) {
	case *ast.IndexExpr:
		e = x.X
	case *ast.IndexListExpr:
		e = x.X
	}
	var id *ast.Ident
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		id = x
	case *ast.SelectorExpr:
		id = x.Sel
	default:
		return nil
	}
	fn, _ := info.Uses[id].(*types.Func)
	if fn != nil {
		fn = fn.Origin()
	}
	return fn
}

// CalleeIdent returns the identifier naming the function or method in fun.
func CalleeIdent(fun ast.Expr) *ast.Ident {
	fun = ast.Unparen(fun)
	switch f := fun.(type) {
	case *ast.IndexExpr:
		fun = f.X
	case *ast.IndexListExpr:
		fun = f.X
	}
	switch f := ast.Unparen(fun).(type) {
	case *ast.Ident:
		return f
	case *ast.SelectorExpr:
		return f.Sel
	}
	return nil
}

// IsPackageLevel reports whether obj is declared in its package's top-level scope.
func IsPackageLevel(obj types.Object) bool {
	return obj != nil && obj.Pkg() != nil && obj.Parent() == obj.Pkg().Scope()
}

// IsTypeNamed reports whether t (after unaliasing) is a package-level named
// type in pkgPath with one of names.
func IsTypeNamed(t types.Type, pkgPath string, names ...string) bool {
	if t == nil {
		return false
	}
	if named, ok := types.Unalias(t).(*types.Named); ok && named != nil {
		tn := named.Obj()
		return tn != nil && IsPackageLevel(tn) && tn.Pkg().Path() == pkgPath && slices.Contains(names, tn.Name())
	}
	return false
}

// IsPointerToNamed reports whether t (after unaliasing) is a pointer to a
// package-level named type in pkgPath with one of names.
func IsPointerToNamed(t types.Type, pkgPath string, names ...string) bool {
	if t == nil {
		return false
	}
	p, ok := types.Unalias(t).(*types.Pointer)
	return ok && p != nil && IsTypeNamed(p.Elem(), pkgPath, names...)
}

// IsFunctionNamed reports whether obj is a package-level function in pkgPath
// with one of names.
func IsFunctionNamed(obj types.Object, pkgPath string, names ...string) bool {
	fn, ok := obj.(*types.Func)
	return ok && fn != nil && IsPackageLevel(fn) && fn.Pkg().Path() == pkgPath &&
		fn.Signature().Recv() == nil && slices.Contains(names, fn.Name())
}

// IsMethodNamed reports whether obj is a method on typeName (value or pointer
// receiver) in pkgPath with one of names.
func IsMethodNamed(obj types.Object, pkgPath, typeName string, names ...string) bool {
	fn, ok := obj.(*types.Func)
	if !ok || fn == nil || fn.Signature().Recv() == nil {
		return false
	}
	t := fn.Signature().Recv().Type()
	if p, ok := types.Unalias(t).(*types.Pointer); ok && p != nil {
		t = p.Elem()
	}
	return IsTypeNamed(t, pkgPath, typeName) && slices.Contains(names, fn.Name())
}

// RecvName returns the receiver type name of method fn, or "" for functions.
func RecvName(fn *types.Func) string {
	sig, _ := fn.Type().(*types.Signature)
	if sig == nil || sig.Recv() == nil {
		return ""
	}
	t := sig.Recv().Type()
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	switch t := types.Unalias(t).(type) {
	case *types.Named:
		return t.Obj().Name()
	case *types.Interface:
		return ""
	}
	return ""
}

// RecvNamed returns the named receiver type object of method fn, or nil.
func RecvNamed(fn *types.Func) *types.TypeName {
	sig, _ := fn.Type().(*types.Signature)
	if sig == nil || sig.Recv() == nil {
		return nil
	}
	t := sig.Recv().Type()
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	if n, ok := types.Unalias(t).(*types.Named); ok {
		return n.Obj()
	}
	return nil
}

// ElementType reports whether t is a MyGo UI element or parts type.
func ElementType(t types.Type) bool {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || !IsUI(n.Obj().Pkg()) {
		return false
	}
	name := n.Obj().Name()
	return strings.HasSuffix(name, "Element") || strings.HasSuffix(name, "Parts")
}

// makers are package ui functions that construct elements without returning one.
var makers = map[string]bool{
	"Show": true, "For": true, "Dynamic": true, "Shortcut": true, "Overlay": true, "Dialog": true,
	"DialogBase": true, "Popover": true, "PopoverBase": true, "AttachTo": true, "TooltipBase": true,
	"ToastViewportBase": true, "FindBar": true, "Errored": true, "Loading": true, "AlertDialog": true,
}

// IsConstructor reports whether fn constructs UI elements into the current parent.
func IsConstructor(fn *types.Func) bool {
	if !IsUI(fn.Pkg()) {
		return false
	}
	recv := RecvName(fn)
	if recv != "" {
		return (recv == "Router" || recv == "Route") && fn.Name() == "View"
	}
	if fn.Pkg().Path() == UIPath && makers[fn.Name()] {
		return true
	}
	sig := fn.Type().(*types.Signature)
	for i := range sig.Results().Len() {
		if ElementType(sig.Results().At(i).Type()) {
			return true
		}
	}
	return false
}

// ReactiveMethod classifies a method of a reactive primitive as read and/or write.
func ReactiveMethod(fn *types.Func) (read, write bool) {
	tn := RecvNamed(fn)
	if tn == nil || tn.Pkg() == nil {
		return false, false
	}
	name := fn.Name()
	switch tn.Pkg().Path() {
	case ReactivePath:
		switch tn.Name() {
		case "Signal", "Memo", "Reader":
			return name == "Get" || name == "Any", name == "Set" || name == "Update" || name == "Notify"
		case "Selector":
			return name == "Is", false
		case "Set":
			return name == "Has" || name == "Len" || name == "Keys",
				name == "Set" || name == "Add" || name == "Delete" || name == "Toggle" || name == "Clear" || name == "Replace"
		}
	case UIPath:
		switch tn.Name() {
		case "Animated", "AnimatedColor":
			return name == "Get" || name == "Any" || name == "Settled",
				name == "Set" || name == "Animate" || name == "Jump" || name == "Play"
		case "VideoPlayer":
			switch name {
			case "IsPlaying", "Ended", "Ready", "Buffering", "Size", "Err", "Duration", "Position":
				return true, false
			}
		case "Async":
			return name == "Get" || name == "Any", false
		case "Router":
			return name == "CanGoBack" || name == "CanGoForward" || name == "Path" || name == "Location" || name == "Query" || name == "Title", false
		}
	}
	return false, false
}

// WindowValue reports whether fn reads a reactive window value on *ui.Context.
func WindowValue(fn *types.Func) bool {
	tn := RecvNamed(fn)
	if tn == nil || tn.Pkg() == nil || tn.Pkg().Path() != UIPath || tn.Name() != "Context" {
		return false
	}
	switch fn.Name() {
	case "Theme", "Preferences", "Zoom", "Modifiers", "Direction", "PopoverMenuOpen":
		return true
	}
	return false
}

// ReactiveValue reports whether t is a Signal, Memo, Animated, or Async value
// (or pointer to one) that fmt reads with Get while formatting.
func ReactiveValue(t types.Type) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj().Pkg() == nil {
		return false
	}
	switch n.Obj().Pkg().Path() {
	case ReactivePath:
		return n.Obj().Name() == "Signal" || n.Obj().Name() == "Memo"
	case UIPath:
		return n.Obj().Name() == "Animated" || n.Obj().Name() == "Async"
	}
	return false
}

// Changes reports whether e has a function, *Signal, or *Memo type that a
// style attribute tracks reactively.
func Changes(info *types.Info, e ast.Expr) bool {
	t := info.TypeOf(e)
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	if _, ok := t.Underlying().(*types.Signature); ok {
		return true
	}
	if p, ok := t.(*types.Pointer); ok {
		if n, ok := types.Unalias(p.Elem()).(*types.Named); ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == ReactivePath {
			return n.Obj().Name() == "Signal" || n.Obj().Name() == "Memo"
		}
	}
	return false
}

// QualifiedCallName formats fn as "ui.Name", "s.Name", "Recv.Name", or "pkg.Name".
func QualifiedCallName(fn *types.Func) string {
	recv := RecvName(fn)
	if recv != "" {
		return recv + "." + fn.Name()
	}
	switch fn.Pkg().Path() {
	case UIPath:
		return "ui." + fn.Name()
	case StylePath:
		return "s." + fn.Name()
	default:
		return fn.Pkg().Name() + "." + fn.Name()
	}
}
