// Package reactivescopeleak defines the MP1001 analyzer that detects reactive
// subscriptions, frame loops, and derived stores created without an owner in
// handlers, Draw functions, or reactive bindings.
package reactivescopeleak

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"

	"golang.org/x/tools/go/analysis"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP1001"

// Analyzer detects reactive subscriptions, frame loops, and derived stores
// created in handlers, Draw, or bindings.
var Analyzer = &analysis.Analyzer{
	Name:     Code,
	Doc:      "detect reactive subscriptions, frame loops, and derived stores created in handlers, Draw, or bindings",
	URL:      facts.DocURL(Code),
	Requires: []*analysis.Analyzer{typeindex.Analyzer, facts.RolesAnalyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (any, error) {
	if facts.SkipPackage(pass.Pkg) {
		return nil, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	roles := pass.ResultOf[facts.RolesAnalyzer].(*facts.RoleInfo)
	rep := facts.NewReporter(pass, Code)

	targets := []types.Object{
		index.Selection(facts.ReactivePath, "Store", "Field"),
		index.Selection(facts.ReactivePath, "Store", "Select"),
		index.Selection(facts.ReactivePath, "Store", "SelectFunc"),
		index.Object(facts.UIPath, "Effect"),
		index.Object(facts.UIPath, "Watch"),
		index.Object(facts.UIPath, "WatchFunc"),
		index.Object(facts.UIPath, "NewSelector"),
		index.Object(facts.UIPath, "AfterFrame"),
		index.Object(facts.UIPath, "Loop"),
		index.Object(facts.UIPath, "AnimateTo"),
		index.Object(facts.UIPath, "Spring"),
		index.Object(facts.UIPath, "Keyframes"),
		index.Object(facts.UIPath, "OnFrame"),
	}

	for cur := range index.CallsAny(targets...) {
		call := cur.Node().(*ast.CallExpr)
		r := roles.Context(call, false)
		if r != facts.RoleHandler && r != facts.RoleDraw && r != facts.RoleTracked {
			continue
		}
		fn := facts.CalleeFunc(pass.TypesInfo, call)
		if fn == nil {
			continue
		}
		name := fn.Name()

		if facts.IsMethodNamed(fn, facts.ReactivePath, "Store", "Field", "Select", "SelectFunc") {
			recvSrc := "store"
			if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
				recvSrc = facts.Src(sel.X)
			}
			switch name {
			case "Field":
				if r == facts.RoleTracked {
					rep.Report(
						call.Pos(),
						fmt.Sprintf("create %s.Field(...) once in the component's body instead of inside a binding", recvSrc),
						"%s.Field(...) in a binding allocates a new child store and churns %s's diff list on every run",
						recvSrc, recvSrc,
					)
				} else {
					rep.Report(
						call.Pos(),
						fmt.Sprintf("create %s.Field(...) in the component's body, or update %s directly in the handler", recvSrc, recvSrc),
						"%s.Field(...) in %s has no reactive owner (OnCleanup is a no-op), permanently leaking a child store into %s's diff list on every call",
						recvSrc, r, recvSrc,
					)
				}
			case "Select", "SelectFunc":
				if r == facts.RoleTracked {
					rep.Report(
						call.Pos(),
						fmt.Sprintf("create %s.%s(...) once in the component's body and read its .Get() inside the binding", recvSrc, name),
						"%s.%s(...) in a binding allocates a new memo on every run, defeating memoization",
						recvSrc, name,
					)
				} else {
					rep.Report(
						call.Pos(),
						fmt.Sprintf("create %s.%s(...) in the component's body so it is owned and disposed on unmount", recvSrc, name),
						"%s.%s(...) in %s creates an unowned memo that is never disposed when the component unmounts",
						recvSrc, name, r,
					)
				}
			}
			continue
		}

		if fn.Pkg() == nil || fn.Pkg().Path() != facts.UIPath || fn.Signature().Recv() != nil {
			continue
		}
		switch name {
		case "Effect", "Watch", "WatchFunc", "NewSelector", "AfterFrame", "Loop", "AnimateTo", "Spring":
			if r == facts.RoleTracked {
				rep.Report(
					call.Pos(),
					fmt.Sprintf("create ui.%s in the component's body instead of inside a binding", name),
					"ui.%s in a binding registers a new subscription or hook on every run",
					name,
				)
			} else {
				rep.Report(
					call.Pos(),
					fmt.Sprintf("register ui.%s in the component's body so it is owned and disposed on unmount", name),
					"ui.%s in %s has no reactive owner and is never disposed when the component unmounts",
					name, r,
				)
			}
		case "Keyframes":
			if r == facts.RoleTracked {
				rep.Report(
					call.Pos(),
					"create ui.Keyframes in the component's body and call .Play(...) from handlers",
					"ui.Keyframes in a binding creates a new animation loop on every run",
				)
			} else if keyframesRepeatsForever(pass.TypesInfo, call) {
				rep.Report(
					call.Pos(),
					"create repeating ui.Keyframes in the component's body so it stops on unmount",
					"ui.Keyframes with RepeatForever in %s has no reactive owner and leaks a perpetual frame loop",
					r,
				)
			}
		case "OnFrame":
			if r == facts.RoleTracked {
				rep.Report(
					call.Pos(),
					"register ui.OnFrame once in the component's body instead of inside a binding",
					"ui.OnFrame in a binding starts a new frame loop on every run",
				)
			} else {
				pCur := cur.UnparenEnclosing().Parent()
				if pCur.Valid() && pCur.Node() != nil {
					if _, discarded := pCur.Node().(*ast.ExprStmt); discarded {
						rep.Report(
							call.Pos(),
							"register ui.OnFrame in the component's body or store the returned *ui.FrameLoop to Stop it",
							"ui.OnFrame in %s discards the returned *ui.FrameLoop without an owner cleanup, leaking it for the lifetime of the window",
							r,
						)
					}
				}
			}
		}
	}
	return nil, nil
}

func keyframesRepeatsForever(info *types.Info, call *ast.CallExpr) bool {
	if len(call.Args) < 2 {
		return false
	}
	found := false
	ast.Inspect(call.Args[1], func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		kv, ok := n.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok || key.Name != "Repeat" {
			return true
		}
		if tv, ok := info.Types[kv.Value]; ok && tv.Value != nil && tv.Value.Kind() == constant.Int {
			if v, ok := constant.Int64Val(tv.Value); ok && v < 0 {
				found = true
				return false
			}
		}
		return false
	})
	return found
}
