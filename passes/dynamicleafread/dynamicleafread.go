// Package dynamicleafread defines the MP3002 analyzer that reports leaf-only
// reactive .Get() calls directly inside ui.Dynamic causing unnecessary full
// subtree teardowns.
package dynamicleafread

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP3002"

// Analyzer reports leaf-only reactive .Get() calls directly inside ui.Dynamic.
var Analyzer = &analysis.Analyzer{
	Name:     Code,
	Doc:      "report leaf-only reactive .Get() calls directly inside ui.Dynamic",
	URL:      facts.DocURL(Code),
	Requires: []*analysis.Analyzer{inspect.Analyzer, typeindex.Analyzer, facts.RolesAnalyzer, facts.MutatedAnalyzer},
	Run:      run,
}

type dynamicLeafRead struct {
	pos           token.Pos
	recvKey       string
	recvSrc       string
	outerName     string
	acceptsDirect bool
	isTextfFmt    bool
	textfHint     string
	liveHint      string
}

func run(pass *analysis.Pass) (any, error) {
	if facts.SkipPackage(pass.Pkg) {
		return nil, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	roles := pass.ResultOf[facts.RolesAnalyzer].(*facts.RoleInfo)
	mut := pass.ResultOf[facts.MutatedAnalyzer].(*facts.MutatedSet)
	rep := facts.NewReporter(pass, Code)

	for cur := range index.Calls(index.Object(facts.UIPath, "Dynamic")) {
		bodyCur, ok := facts.DynamicBodyCursor(pass.TypesInfo, roles, insp, cur)
		if !ok {
			continue
		}
		body := bodyCur.Node().(*ast.BlockStmt)

		var leaves []dynamicLeafRead
		structural := map[string]bool{}
		seenFmt := map[*ast.CallExpr]bool{}

		bodyCur.Inspect([]ast.Node{(*ast.FuncLit)(nil), (*ast.CallExpr)(nil)}, func(c inspector.Cursor) bool {
			if lit, ok := c.Node().(*ast.FuncLit); ok {
				return !roles.OwnView(lit) && roles.RoleOf(lit) == facts.RoleInline
			}
			callExpr := c.Node().(*ast.CallExpr)
			recv, recvType, ok := facts.ReactiveGetCall(pass.TypesInfo, callExpr)
			if !ok {
				return true
			}
			key := exprIdentityKey(pass.TypesInfo, recv)
			if leaf, isLeaf := classifyDynamicLeafGet(pass, roles, mut, c, recv, recvType, bodyCur, body, seenFmt); isLeaf {
				leaf.recvKey = key
				leaves = append(leaves, leaf)
			} else {
				structural[key] = true
			}
			return false
		})

		for _, leaf := range leaves {
			if structural[leaf.recvKey] {
				continue
			}
			if leaf.isTextfFmt {
				rep.Report(
					leaf.pos,
					leaf.textfHint,
					"reading %s.Get() inside ui.Dynamic rebuilds the entire ui.Dynamic subtree whenever %s changes",
					leaf.recvSrc, leaf.recvSrc,
				)
				continue
			}
			hint := leaf.liveHint
			if hint == "" {
				if leaf.acceptsDirect {
					hint = fmt.Sprintf("pass %s directly to %s(...) instead of calling %s.Get() inside ui.Dynamic (or isolate structural keys with ui.DynamicOn)", leaf.recvSrc, leaf.outerName, leaf.recvSrc)
				} else {
					hint = fmt.Sprintf("pass %s.Get (or a binding closure) to %s(...) instead of calling %s.Get() inside ui.Dynamic (or isolate structural keys with ui.DynamicOn)", leaf.recvSrc, leaf.outerName, leaf.recvSrc)
				}
			}
			rep.Report(
				leaf.pos,
				hint,
				"reading %s.Get() directly for %s(...) inside ui.Dynamic tears down and rebuilds the entire subtree whenever %s changes",
				leaf.recvSrc, leaf.outerName, leaf.recvSrc,
			)
		}
	}
	return nil, nil
}

func exprIdentityKey(info *types.Info, e ast.Expr) string {
	e = ast.Unparen(e)
	if k, ok := facts.StoreKeyOf(info, e, nil, nil); ok {
		return fmt.Sprintf("obj:%p:%p", k.Base, k.Obj)
	}
	return "src:" + types.ExprString(e)
}

func classifyDynamicLeafGet(
	pass *analysis.Pass,
	roles *facts.RoleInfo,
	mut *facts.MutatedSet,
	getCur inspector.Cursor,
	recv ast.Expr,
	recvType types.Type,
	dynBodyCur inspector.Cursor,
	dynBody *ast.BlockStmt,
	seenFmt map[*ast.CallExpr]bool,
) (dynamicLeafRead, bool) {
	argCur := getCur.UnparenEnclosing()
	outerCur := argCur.Parent()
	if !outerCur.Valid() || outerCur.Node() == nil {
		return dynamicLeafRead{}, false
	}
	outer, ok := outerCur.Node().(*ast.CallExpr)
	if !ok {
		return dynamicLeafRead{}, false
	}
	argIdx := -1
	for i, arg := range outer.Args {
		if arg == argCur.Node() {
			argIdx = i
			break
		}
	}
	if argIdx < 0 {
		return dynamicLeafRead{}, false
	}
	outerFn := facts.CalleeFunc(pass.TypesInfo, outer)
	if outerFn == nil || outerFn.Pkg() == nil {
		return dynamicLeafRead{}, false
	}

	// ui.Text(fmt.Sprintf/Sprint(..., sig.Get())) inside ui.Dynamic.
	if facts.IsFunctionNamed(outerFn, "fmt", "Sprintf", "Sprint") && !outer.Ellipsis.IsValid() {
		if enclosingDirectTextCall(pass.TypesInfo, outerCur) != nil {
			if _, isPtr := types.Unalias(recvType).(*types.Pointer); isPtr && facts.ReactiveValue(recvType) {
				if hint, ok := dynamicTextfHint(pass, roles, mut, outer, outerFn.Name(), dynBody); ok {
					seenFmt[outer] = true
					return dynamicLeafRead{pos: outer.Pos(), recvSrc: facts.Src(recv), isTextfFmt: true, textfHint: hint}, true
				}
			}
		}
		return dynamicLeafRead{}, false
	}

	pkg := outerFn.Pkg().Path()
	if !facts.IsUI(outerFn.Pkg()) && pkg != facts.StylePath {
		return dynamicLeafRead{}, false
	}
	if pkg == facts.StylePath {
		if facts.InsideConstantStyleWrapper(pass.TypesInfo, outerCur, dynBodyCur) {
			return dynamicLeafRead{}, false
		}
		if len(outer.Args) > 1 {
			switch outerFn.Name() {
			case "Padding", "Margin", "BorderWidth", "Radius", "Shadow":
				return dynamicLeafRead{}, false
			}
		}
	}
	acceptsDirect, acceptsFunc := facts.ParamAcceptsReactive(outerFn, argIdx, recvType)
	if !acceptsDirect && !acceptsFunc {
		return dynamicLeafRead{}, false
	}
	if _, isPtr := types.Unalias(recvType).(*types.Pointer); !isPtr {
		acceptsDirect = false
	}
	liveHint := ""
	if pkg == facts.StylePath && facts.IsAnimatedType(recvType) {
		liveHint = facts.LivePoseOrOpacityHint(outerFn.Name(), facts.Src(recv), true)
	}
	return dynamicLeafRead{
		pos:           getCur.Node().Pos(),
		recvSrc:       facts.Src(recv),
		outerName:     facts.QualifiedCallName(outerFn),
		acceptsDirect: acceptsDirect,
		liveHint:      liveHint,
	}, true
}

func enclosingDirectTextCall(info *types.Info, fmtCur inspector.Cursor) *ast.CallExpr {
	argCur := fmtCur.UnparenEnclosing()
	parentCur := argCur.Parent()
	if !parentCur.Valid() || parentCur.Node() == nil {
		return nil
	}
	textCall, ok := parentCur.Node().(*ast.CallExpr)
	if !ok || len(textCall.Args) != 1 || textCall.Args[0] != argCur.Node() {
		return nil
	}
	if facts.IsFunctionNamed(facts.CalleeFunc(info, textCall), facts.UIPath, "Text") {
		return textCall
	}
	return nil
}

func dynamicTextfHint(pass *analysis.Pass, roles *facts.RoleInfo, mut *facts.MutatedSet, fmtCall *ast.CallExpr, fmtName string, scope ast.Node) (string, bool) {
	var fmtExpr ast.Expr
	var valArgs []ast.Expr
	switch fmtName {
	case "Sprintf":
		if len(fmtCall.Args) < 2 {
			return "", false
		}
		fmtExpr = fmtCall.Args[0]
		tv, ok := pass.TypesInfo.Types[fmtExpr]
		if !ok || tv.Value == nil || tv.Value.Kind() != constant.String {
			return "", false
		}
		if facts.FormatUnsafeForTextf(constant.StringVal(tv.Value)) {
			return "", false
		}
		valArgs = fmtCall.Args[1:]
	case "Sprint":
		if len(fmtCall.Args) < 1 {
			return "", false
		}
		valArgs = fmtCall.Args
	default:
		return "", false
	}
	rewritten := make([]string, 0, len(valArgs))
	var singleElem types.Type
	for _, arg := range valArgs {
		if c, ok := ast.Unparen(arg).(*ast.CallExpr); ok {
			if recv, rt, ok := facts.ReactiveGetCall(pass.TypesInfo, c); ok {
				if _, isPtr := types.Unalias(rt).(*types.Pointer); isPtr && facts.ReactiveValue(rt) {
					rewritten = append(rewritten, facts.Src(recv))
					singleElem = pass.TypesInfo.TypeOf(c)
					continue
				}
			}
		}
		if facts.IsStaticValueInScope(pass, roles, mut, arg, scope) {
			rewritten = append(rewritten, facts.Src(arg))
			continue
		}
		return "", false
	}
	if fmtName == "Sprintf" {
		return fmt.Sprintf("use ui.Textf(%s, %s) instead of formatting inside ui.Dynamic", facts.Src(fmtExpr), strings.Join(rewritten, ", ")), true
	}
	if len(valArgs) == 1 && facts.IsExactStringType(singleElem) {
		return fmt.Sprintf("use ui.Text(%s) directly instead of formatting inside ui.Dynamic", rewritten[0]), true
	}
	if len(valArgs) == 1 && facts.IsExactTextfIntType(singleElem) {
		return fmt.Sprintf(`use ui.Textf("%%d", %s) instead of formatting inside ui.Dynamic`, rewritten[0]), true
	}
	return fmt.Sprintf("use ui.Textf(...) passing %s directly instead of formatting inside ui.Dynamic", strings.Join(rewritten, ", ")), true
}
