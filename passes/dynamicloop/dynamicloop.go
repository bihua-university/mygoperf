// Package dynamicloop defines the MP3001 analyzer that reports element-creating
// loops inside ui.Dynamic that rebuild the entire subtree on every change.
package dynamicloop

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP3001"

// Analyzer reports element-creating loops inside ui.Dynamic.
var Analyzer = &analysis.Analyzer{
	Name:     Code,
	Doc:      "report element-creating loops inside ui.Dynamic that rebuild the entire subtree",
	URL:      facts.DocURL(Code),
	Requires: []*analysis.Analyzer{inspect.Analyzer, typeindex.Analyzer, facts.RolesAnalyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (any, error) {
	if facts.SkipPackage(pass.Pkg) {
		return nil, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	roles := pass.ResultOf[facts.RolesAnalyzer].(*facts.RoleInfo)
	rep := facts.NewReporter(pass, Code)

	for cur := range index.Calls(index.Object(facts.UIPath, "Dynamic")) {
		bodyCur, ok := facts.DynamicBodyCursor(pass.TypesInfo, roles, insp, cur)
		if !ok {
			continue
		}
		bodyCur.Inspect([]ast.Node{(*ast.FuncLit)(nil), (*ast.ForStmt)(nil), (*ast.RangeStmt)(nil)}, func(c inspector.Cursor) bool {
			switch n := c.Node().(type) {
			case *ast.FuncLit:
				if roles.OwnView(n) || isKeyedListRowLit(pass.TypesInfo, c) {
					return false
				}
				r := roles.RoleOf(n)
				return r == facts.RoleBuild || r == facts.RoleInline || r == facts.RoleUntracked
			case *ast.ForStmt:
				if createsElements(pass.TypesInfo, roles, n.Body, nil) {
					rep.Report(
						n.Pos(),
						"use ui.For, ui.ForStore, or ui.List for keyed row updates, or ui.DynamicOn to key full rebuilds explicitly",
						"loop creating UI elements inside ui.Dynamic tears down and rebuilds the entire subtree on every change",
					)
					return false
				}
			case *ast.RangeStmt:
				if createsElements(pass.TypesInfo, roles, n.Body, nil) {
					rep.Report(
						n.Pos(),
						"use ui.For, ui.ForStore, or ui.List for keyed row updates, or ui.DynamicOn to key full rebuilds explicitly",
						"range loop creating UI elements inside ui.Dynamic tears down and rebuilds the entire subtree on every change",
					)
					return false
				}
			}
			return true
		})
	}
	return nil, nil
}

func isKeyedListRowLit(info *types.Info, litCur inspector.Cursor) bool {
	unp := litCur.UnparenEnclosing()
	parentCur := unp.Parent()
	if !parentCur.Valid() || parentCur.Node() == nil {
		return false
	}
	call, ok := parentCur.Node().(*ast.CallExpr)
	if !ok {
		return false
	}
	fn := facts.CalleeFunc(info, call)
	if !facts.IsFunctionNamed(fn, facts.UIPath, "For", "ForStore", "List", "GridView", "Table", "Tree", "TreeBase", "OutlineTable", "DynamicOn", "DynamicOnFunc") {
		return false
	}
	lit := litCur.Node()
	switch fn.Name() {
	case "For", "ForStore", "List", "GridView":
		return len(call.Args) >= 3 && ast.Unparen(call.Args[2]) == lit
	case "Table", "Tree", "TreeBase":
		return len(call.Args) >= 4 && ast.Unparen(call.Args[3]) == lit
	case "OutlineTable":
		return len(call.Args) >= 5 && ast.Unparen(call.Args[4]) == lit
	case "DynamicOn", "DynamicOnFunc":
		return len(call.Args) >= 2 && ast.Unparen(call.Args[1]) == lit
	}
	return false
}

func createsElements(info *types.Info, roles *facts.RoleInfo, root ast.Node, seen map[*ast.FuncDecl]bool) bool {
	if root == nil {
		return false
	}
	found := false
	ast.Inspect(root, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		if lit, ok := n.(*ast.FuncLit); ok {
			if roles.OwnView(lit) {
				return false
			}
			r := roles.RoleOf(lit)
			return r == facts.RoleBuild || r == facts.RoleInline || r == facts.RoleUntracked
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		fn := facts.CalleeFunc(info, call)
		if fn == nil {
			return true
		}
		if facts.IsConstructor(fn) || facts.IsFunctionNamed(fn, facts.UIPath, "ForStore", "DynamicOn", "DynamicOnFunc") {
			found = true
			return false
		}
		if other := roles.Decl(fn); other != nil {
			if seen == nil {
				seen = map[*ast.FuncDecl]bool{}
			}
			if !seen[other] {
				seen[other] = true
				if roles.MakesElements(other) || createsElements(info, roles, other.Body, seen) {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}
