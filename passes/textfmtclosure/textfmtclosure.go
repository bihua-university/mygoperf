// Package textfmtclosure defines the MP3000 analyzer that detects ui.Text
// closures wrapping fmt.Sprintf or fmt.Sprint over reactive values.
package textfmtclosure

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP3000"

// Analyzer detects ui.Text closures wrapping fmt.Sprintf or fmt.Sprint over reactive values.
var Analyzer = &analysis.Analyzer{
	Name:     Code,
	Doc:      "detect ui.Text closures wrapping fmt.Sprintf or fmt.Sprint over reactive values",
	URL:      facts.DocURL(Code),
	Requires: []*analysis.Analyzer{typeindex.Analyzer, facts.RolesAnalyzer, facts.MutatedAnalyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (any, error) {
	if facts.SkipPackage(pass.Pkg) {
		return nil, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	sprintfObj := index.Object("fmt", "Sprintf")
	sprintObj := index.Object("fmt", "Sprint")
	textObj := index.Object(facts.UIPath, "Text")
	if !index.Used(textObj) || !index.Used(sprintfObj, sprintObj) {
		return nil, nil
	}
	roles := pass.ResultOf[facts.RolesAnalyzer].(*facts.RoleInfo)
	mut := pass.ResultOf[facts.MutatedAnalyzer].(*facts.MutatedSet)
	rep := facts.NewReporter(pass, Code)

	for cur := range index.Calls(textObj) {
		call := cur.Node().(*ast.CallExpr)
		if len(call.Args) != 1 {
			continue
		}
		lit, ok := ast.Unparen(call.Args[0]).(*ast.FuncLit)
		if !ok || lit.Body == nil || len(lit.Body.List) != 1 {
			continue
		}
		ret, ok := lit.Body.List[0].(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			continue
		}
		fmtCall, ok := ast.Unparen(ret.Results[0]).(*ast.CallExpr)
		if !ok || fmtCall.Ellipsis.IsValid() {
			continue
		}
		fmtFn := facts.CalleeFunc(pass.TypesInfo, fmtCall)
		if !facts.IsFunctionNamed(fmtFn, "fmt", "Sprintf", "Sprint") {
			continue
		}

		var fmtExpr ast.Expr
		var valArgs []ast.Expr
		switch fmtFn.Name() {
		case "Sprintf":
			if len(fmtCall.Args) < 2 {
				continue
			}
			fmtExpr = fmtCall.Args[0]
			tv, ok := pass.TypesInfo.Types[fmtExpr]
			if !ok || tv.Value == nil || tv.Value.Kind() != constant.String {
				continue
			}
			if facts.FormatUnsafeForTextf(constant.StringVal(tv.Value)) {
				continue
			}
			valArgs = fmtCall.Args[1:]
		case "Sprint":
			if len(fmtCall.Args) < 1 {
				continue
			}
			valArgs = fmtCall.Args
		}

		reactiveCount := 0
		rewritten := make([]string, 0, len(valArgs))
		var singleReactiveElemType types.Type
		allOK := true
		for _, arg := range valArgs {
			if recv, elemType, ok := directReactiveArg(pass, roles, mut, arg, lit); ok {
				reactiveCount++
				rewritten = append(rewritten, facts.Src(recv))
				singleReactiveElemType = elemType
				continue
			}
			if facts.IsStaticValueInScope(pass, roles, mut, arg, lit) {
				rewritten = append(rewritten, facts.Src(arg))
				continue
			}
			allOK = false
			break
		}
		if !allOK || reactiveCount == 0 {
			continue
		}

		var hint string
		switch {
		case fmtFn.Name() == "Sprintf":
			hint = fmt.Sprintf("use ui.Textf(%s, %s) instead of wrapping fmt.Sprintf in a closure", facts.Src(fmtExpr), strings.Join(rewritten, ", "))
		case len(valArgs) == 1 && facts.IsExactStringType(singleReactiveElemType):
			hint = fmt.Sprintf("use ui.Text(%s) directly instead of wrapping fmt.Sprint in a closure", rewritten[0])
		case len(valArgs) == 1 && facts.IsExactTextfIntType(singleReactiveElemType):
			hint = fmt.Sprintf(`use ui.Textf("%%d", %s) to hit the scalar-slot fast path`, rewritten[0])
		case len(valArgs) == 1:
			hint = fmt.Sprintf(`use ui.Textf("%%v", %s) instead of wrapping fmt.Sprint in a closure`, rewritten[0])
		default:
			hint = fmt.Sprintf("use ui.Textf(...) passing %s directly instead of wrapping fmt.Sprint in a closure", strings.Join(rewritten, ", "))
		}
		rep.Report(
			call.Pos(),
			hint,
			"ui.Text wraps fmt.%s over reactive value(s) in a closure instead of using ui.Textf",
			fmtFn.Name(),
		)
	}
	return nil, nil
}

// directReactiveArg matches sig.Get() or sig where sig is a pointer signal,
// memo, animated, or async value whose receiver expression is static inside lit.
func directReactiveArg(pass *analysis.Pass, roles *facts.RoleInfo, mut *facts.MutatedSet, arg ast.Expr, lit *ast.FuncLit) (ast.Expr, types.Type, bool) {
	arg = ast.Unparen(arg)
	if call, ok := arg.(*ast.CallExpr); ok && len(call.Args) == 0 {
		fn := facts.CalleeFunc(pass.TypesInfo, call)
		if fn != nil && fn.Name() == "Get" {
			if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
				recv := ast.Unparen(sel.X)
				rt := pass.TypesInfo.TypeOf(recv)
				if _, isPtr := types.Unalias(rt).(*types.Pointer); isPtr && facts.ReactiveValue(rt) && facts.IsStaticValueInScope(pass, roles, mut, recv, lit) {
					return recv, pass.TypesInfo.TypeOf(call), true
				}
			}
		}
		return nil, nil, false
	}
	at := pass.TypesInfo.TypeOf(arg)
	if _, isPtr := types.Unalias(at).(*types.Pointer); isPtr && facts.ReactiveValue(at) && facts.IsStaticValueInScope(pass, roles, mut, arg, lit) {
		return arg, facts.ReactiveValueElemType(at), true
	}
	return nil, nil, false
}
