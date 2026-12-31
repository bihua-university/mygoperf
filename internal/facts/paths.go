// Package facts provides shared prerequisite analyzers, symbol/type predicates,
// and reporting helpers for MyGo performance lint passes.
package facts

import (
	"go/types"
	"slices"
	"strings"
)

const (
	UIPath        = "github.com/egoist/mygo/ui"
	ReactivePath  = "github.com/egoist/mygo/internal/reactive"
	MyGoPath      = "github.com/egoist/mygo"
	StylePath     = "github.com/egoist/mygo/style"
	StyleAttrPath = "github.com/egoist/mygo/internal/styleattr"
)

// SkipPackage reports whether pkg is part of MyGo's own UI or reactive
// implementation and should not be linted by performance passes.
func SkipPackage(pkg *types.Package) bool {
	if pkg == nil {
		return true
	}
	path := pkg.Path()
	return path == UIPath || strings.HasPrefix(path, UIPath+"/") || path == ReactivePath
}

// IsUI reports whether p is package ui or one of its subpackages.
func IsUI(p *types.Package) bool {
	return p != nil && (p.Path() == UIPath || strings.HasPrefix(p.Path(), UIPath+"/"))
}

// ImportsUI reports whether pkg directly imports package ui or a subpackage.
func ImportsUI(pkg *types.Package) bool {
	if pkg == nil {
		return false
	}
	return slices.ContainsFunc(pkg.Imports(), IsUI)
}

// IsUINamed reports whether t is a named type (or pointer to one) from package ui.
func IsUINamed(t types.Type) bool {
	if t == nil {
		return false
	}
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := types.Unalias(t).(*types.Named)
	return ok && IsUI(n.Obj().Pkg())
}
