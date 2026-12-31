// Package reflectbinarysize defines the MP5001 analyzer that detects
// reflect.Type/Value Method/MethodByName and text/html/template imports in
// packages using MyGo UI.
package reflectbinarysize

import (
	"fmt"
	"go/ast"
	"go/types"
	"strconv"

	"golang.org/x/tools/go/analysis"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP5001"

// Analyzer detects reflect.Type/Value Method/MethodByName and text/html/template
// imports in UI packages.
var Analyzer = &analysis.Analyzer{
	Name:     Code,
	Doc:      "detect reflect.Type/Value Method/MethodByName and text/html/template imports in UI packages",
	URL:      facts.DocURL(Code),
	Requires: []*analysis.Analyzer{typeindex.Analyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (any, error) {
	if facts.SkipPackage(pass.Pkg) || !facts.ImportsUI(pass.Pkg) {
		return nil, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	rep := facts.NewReporter(pass, Code)

	// Part A: text/template and html/template imports pull in reflect.Value.MethodByName.
	if index.Package("text/template") != nil || index.Package("html/template") != nil {
		for _, f := range pass.Files {
			for _, imp := range f.Imports {
				if imp.Name != nil && imp.Name.Name == "_" {
					continue
				}
				path, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					continue
				}
				if path == "text/template" || path == "html/template" {
					rep.Report(
						imp.Pos(),
						fmt.Sprintf("remove the %s import from packages using ui; use strings.Builder, fmt, or ui components instead", path),
						"importing %q in a package that imports ui pulls in reflect.Value.MethodByName and forces the Go linker to retain all exported methods (+2.5 MB)",
						path,
					)
				}
			}
		}
	}

	// Part B: direct calls or method-value references to reflect.Type/Value Method/MethodByName.
	type reflectTarget struct {
		obj  types.Object
		recv string
		name string
	}
	targets := []reflectTarget{
		{index.Selection("reflect", "Type", "Method"), "Type", "Method"},
		{index.Selection("reflect", "Type", "MethodByName"), "Type", "MethodByName"},
		{index.Selection("reflect", "Value", "Method"), "Value", "Method"},
		{index.Selection("reflect", "Value", "MethodByName"), "Value", "MethodByName"},
	}
	for _, t := range targets {
		if t.obj == nil {
			continue
		}
		for cur := range index.Uses(t.obj) {
			selCur := cur.Parent()
			if !selCur.Valid() || selCur.Node() == nil {
				continue
			}
			sel, ok := selCur.Node().(*ast.SelectorExpr)
			if !ok || sel.Sel != cur.Node() {
				continue
			}
			pos := sel.Pos()
			verb := "referencing"
			selUnp := selCur.UnparenEnclosing()
			if parentCur := selUnp.Parent(); parentCur.Valid() && parentCur.Node() != nil {
				if call, ok := parentCur.Node().(*ast.CallExpr); ok && call.Fun == selUnp.Node() {
					pos = call.Pos()
					verb = "calling"
				}
			}
			rep.Report(
				pos,
				"avoid reflect.Type.Method, reflect.Value.Method, and MethodByName in UI binaries; use interfaces, type switches, or explicit dispatch",
				"%s reflect.%s.%s in a package that imports ui forces the Go linker to retain every exported method (+2.5 MB)",
				verb, t.recv, t.name,
			)
		}
	}
	return nil, nil
}
