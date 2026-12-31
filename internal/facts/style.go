package facts

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/inspector"
)

// StateAttrNames lists package style's state, Enter, and Exit attribute wrappers.
var StateAttrNames = []string{
	"Hover", "Pressed", "Focused", "FocusVisible", "Disabled", "Checked",
	"Invalid", "FocusWithin", "GroupHover", "GroupPressed", "GroupFocusWithin",
	"Enter", "Exit",
}

// StateAttrs is a lookup set for StateAttrNames.
var StateAttrs = map[string]bool{
	"Hover": true, "Pressed": true, "Focused": true, "FocusVisible": true, "Disabled": true, "Checked": true,
	"Invalid": true, "FocusWithin": true, "GroupHover": true, "GroupPressed": true, "GroupFocusWithin": true,
	"Enter": true, "Exit": true,
}

// LivePoseOrOpacityHint returns the recommended LiveOpacity or LivePose hint
// for an animated style property prop.
func LivePoseOrOpacityHint(prop, animSrc string, direct bool) string {
	switch prop {
	case "Opacity":
		if direct {
			return fmt.Sprintf("use ui.LiveOpacity(%s) instead of binding s.Opacity so opacity updates at paint time with 0 bindings", animSrc)
		}
		return "use ui.LiveOpacity(func() float32 { ... }) instead of binding s.Opacity so opacity updates at paint time without restyling"
	case "X", "Y", "Scale", "Rotate":
		if direct {
			return fmt.Sprintf("use ui.LivePose(ui.AnimatedPose{%s: %s}) instead of binding s.%s so the pose updates at paint time with 0 bindings", prop, animSrc, prop)
		}
		return fmt.Sprintf("use ui.LivePose(func() s.Transform { return s.Transform{%s: ...} }) instead of binding s.%s so the pose updates at paint time without restyling", prop, prop)
	default:
		return fmt.Sprintf("use ui.LivePose(...) instead of binding s.%s with *ui.Animated so the pose updates at paint time without restyling", prop)
	}
}

// EnclosingStyleDynamic returns the enclosing style.Dynamic(func() s.Attr {...})
// call, literal, and literal cursor if cur lies inside its closure body.
func EnclosingStyleDynamic(info *types.Info, cur inspector.Cursor) (*ast.CallExpr, *ast.FuncLit, inspector.Cursor) {
	if !cur.Valid() || cur.Node() == nil {
		return nil, nil, inspector.Cursor{}
	}
	for anc := range cur.Enclosing((*ast.FuncLit)(nil), (*ast.FuncDecl)(nil)) {
		if _, isDecl := anc.Node().(*ast.FuncDecl); isDecl {
			return nil, nil, inspector.Cursor{}
		}
		lit := anc.Node().(*ast.FuncLit)
		argCur := anc.UnparenEnclosing()
		parentCur := argCur.Parent()
		if !parentCur.Valid() || parentCur.Node() == nil {
			continue
		}
		call, ok := parentCur.Node().(*ast.CallExpr)
		if !ok || len(call.Args) != 1 || call.Args[0] != argCur.Node() {
			continue
		}
		if IsFunctionNamed(CalleeFunc(info, call), StylePath, "Dynamic") {
			return call, lit, anc
		}
	}
	return nil, nil, inspector.Cursor{}
}

// InsideConstantStyleWrapper reports whether cur sits inside a constant-only
// style wrapper (s.Hover, s.Pressed, ..., or the attribute body of s.When)
// before reaching stopCur.
func InsideConstantStyleWrapper(info *types.Info, cur, stopCur inspector.Cursor) bool {
	if !cur.Valid() || cur.Node() == nil {
		return false
	}
	hasStop := stopCur.Valid() && stopCur.Node() != nil
	prev := cur
	for p := cur.Parent(); p.Valid() && p.Node() != nil && (!hasStop || p.Index() != stopCur.Index()); prev, p = p, p.Parent() {
		call, ok := p.Node().(*ast.CallExpr)
		if !ok {
			continue
		}
		fn := CalleeFunc(info, call)
		if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != StylePath || fn.Signature().Recv() != nil {
			continue
		}
		if StateAttrs[fn.Name()] {
			return true
		}
		if fn.Name() == "When" && len(call.Args) > 1 {
			if prevExpr, ok := prev.Node().(ast.Expr); ok && ast.Unparen(call.Args[0]) != ast.Unparen(prevExpr) {
				return true
			}
		}
	}
	return false
}

// IsPureStyleHelper reports whether call to fn is a pure non-reactive style
// attribute constructor (or ui.Animate).
func IsPureStyleHelper(info *types.Info, call *ast.CallExpr, fn *types.Func) bool {
	if fn.Pkg() == nil {
		return false
	}
	switch fn.Pkg().Path() {
	case StylePath:
		if fn.Signature().Recv() == nil {
			if fn.Name() == "Dynamic" || fn.Name() == "When" {
				return false
			}
			if len(call.Args) > 0 && Changes(info, call.Args[0]) {
				return false
			}
		}
		return true
	case UIPath:
		return fn.Signature().Recv() == nil && fn.Name() == "Animate"
	}
	return false
}

// IsPureStyleValueHelper extends IsPureStyleHelper with pure ui style value helpers.
func IsPureStyleValueHelper(info *types.Info, call *ast.CallExpr, fn *types.Func) bool {
	if IsPureStyleHelper(info, call, fn) {
		return true
	}
	return IsFunctionNamed(fn, UIPath, "GradientFill", "BorderGradient", "Transforms", "TextStroke", "TextShadow")
}

// ClassifyStaticStyleExpr reports whether e inside dynLit evaluates strictly
// from constants and immutable outer variables (and whether it depends only on
// package-level constants/vars).
func ClassifyStaticStyleExpr(pass *analysis.Pass, roles *RoleInfo, mut *MutatedSet, e ast.Expr, dynLit *ast.FuncLit) (static bool, pkgConst bool) {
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
			fn := CalleeFunc(pass.TypesInfo, n)
			if fn == nil {
				static = false
				return false
			}
			if read, write := ReactiveMethod(fn); read || write {
				static = false
				return false
			}
			if WindowValue(fn) {
				static = false
				return false
			}
			if !IsPureStyleHelper(pass.TypesInfo, n, fn) {
				static = false
				return false
			}
		case *ast.SelectorExpr:
			if ReactiveValue(pass.TypesInfo.TypeOf(n)) {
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
			obj := pass.TypesInfo.Uses[n]
			if obj == nil {
				return true
			}
			if v, ok := obj.(*types.Var); ok {
				if v.Pos() >= dynLit.Pos() && v.Pos() < dynLit.End() {
					static = false
					return false
				}
				if mut.Has(v) || ReactiveValue(v.Type()) {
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
