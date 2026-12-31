// Package stylefastpath defines the MP4002 analyzer that detects style bindings
// bypassing LivePose, LiveOpacity, single-unit style bindings, or style.When.
package stylefastpath

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"reflect"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP4002"

// Result exposes immutable facts computed by MP4002 for downstream style passes
// (MP4000 and MP4001) to avoid duplicate reporting.
type Result struct {
	PureWhenDynamic map[*ast.CallExpr]bool
}

// Analyzer detects style bindings that bypass LivePose, LiveOpacity,
// single-unit BindEval, or style.When fast paths.
var Analyzer = &analysis.Analyzer{
	Name:       Code,
	Doc:        "detect style bindings that bypass LivePose, LiveOpacity, BindEval single-unit, or style.When fast paths",
	URL:        facts.DocURL(Code),
	Requires:   []*analysis.Analyzer{inspect.Analyzer, typeindex.Analyzer, facts.RolesAnalyzer, facts.MutatedAnalyzer},
	ResultType: reflect.TypeFor[*Result](),
	Run:        run,
}

var poseOrOpacityStyleProps = []string{
	"Opacity", "X", "Y", "Scale", "Rotate", "Translate", "Pose",
	"ScaleX", "ScaleY", "SkewX", "SkewY", "RotateX", "RotateY",
	"TranslateZ", "XPercent", "YPercent",
}

func isPoseOrOpacityStyleProp(name string) bool {
	switch name {
	case "Opacity", "X", "Y", "Scale", "Rotate", "Translate", "Pose",
		"ScaleX", "ScaleY", "SkewX", "SkewY", "RotateX", "RotateY",
		"TranslateZ", "XPercent", "YPercent":
		return true
	}
	return false
}

func run(pass *analysis.Pass) (any, error) {
	res := &Result{
		PureWhenDynamic: map[*ast.CallExpr]bool{},
	}
	if facts.SkipPackage(pass.Pkg) {
		return res, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	if index.Package(facts.StylePath) == nil {
		return res, nil
	}
	roles := pass.ResultOf[facts.RolesAnalyzer].(*facts.RoleInfo)
	mut := pass.ResultOf[facts.MutatedAnalyzer].(*facts.MutatedSet)
	rep := facts.NewReporter(pass, Code)

	// Part A: direct s.Opacity / s.X / ... bound to *ui.Animated.Get.
	if index.Used(index.Selection(facts.UIPath, "Animated", "Get")) {
		targets := make([]types.Object, 0, len(poseOrOpacityStyleProps))
		for _, prop := range poseOrOpacityStyleProps {
			targets = append(targets, index.Object(facts.StylePath, prop))
		}
		for cur := range index.CallsAny(targets...) {
			checkStyleAttrAnimatedBypass(pass, rep, cur)
		}
	}

	// Part B: style.Dynamic calls that bypass style.When, LivePose/LiveOpacity, or single-unit BindEval.
	for cur := range index.Calls(index.Object(facts.StylePath, "Dynamic")) {
		checkDynamicStyleFastPath(pass, rep, roles, mut, cur, res)
	}
	return res, nil
}

func checkStyleAttrAnimatedBypass(pass *analysis.Pass, rep *facts.Reporter, cur inspector.Cursor) {
	call := cur.Node().(*ast.CallExpr)
	if len(call.Args) != 1 {
		return
	}
	if _, dynLit, _ := facts.EnclosingStyleDynamic(pass.TypesInfo, cur); dynLit != nil {
		return
	}
	if facts.InsideConstantStyleWrapper(pass.TypesInfo, cur, inspector.Cursor{}) {
		return
	}
	fn := facts.CalleeFunc(pass.TypesInfo, call)
	if fn == nil {
		return
	}
	prop := fn.Name()
	arg := ast.Unparen(call.Args[0])

	// Direct method value: s.X(anim.Get) or s.Opacity(fade.Get).
	if sel, ok := arg.(*ast.SelectorExpr); ok {
		if m, ok := pass.TypesInfo.Uses[sel.Sel].(*types.Func); ok && m.Name() == "Get" && facts.IsAnimatedType(pass.TypesInfo.TypeOf(sel.X)) {
			animSrc := facts.Src(sel.X)
			rep.Report(
				call.Pos(),
				facts.LivePoseOrOpacityHint(prop, animSrc, true),
				"s.%s(%s.Get) runs a style binding and style diff every frame instead of painting at paint time",
				prop, animSrc,
			)
			return
		}
	}

	// Closure reading *ui.Animated: s.Rotate(func() float32 { return turn.Get() * 360 }).
	lit, ok := arg.(*ast.FuncLit)
	if !ok || lit.Body == nil {
		return
	}
	if animRecv, direct := extractAnimatedGet(pass.TypesInfo, lit.Body); animRecv != nil {
		animSrc := facts.Src(animRecv)
		rep.Report(
			call.Pos(),
			facts.LivePoseOrOpacityHint(prop, animSrc, direct),
			"s.%s closure reading *ui.Animated %s runs a style binding and style diff every frame instead of painting at paint time",
			prop, animSrc,
		)
	}
}

func checkDynamicStyleFastPath(pass *analysis.Pass, rep *facts.Reporter, roles *facts.RoleInfo, mut *facts.MutatedSet, callCur inspector.Cursor, res *Result) {
	call := callCur.Node().(*ast.CallExpr)
	if len(call.Args) != 1 {
		return
	}
	lit, ok := ast.Unparen(call.Args[0]).(*ast.FuncLit)
	if !ok || lit.Body == nil {
		return
	}

	// Case 1: Pure boolean toggle with empty style.Attr{} -> style.When(...).
	if cond, staticAttr, negated, ok := matchPureWhenDynamic(pass, roles, mut, lit); ok {
		res.PureWhenDynamic[call] = true
		condHint := whenCondHint(pass.TypesInfo, cond, negated)
		rep.Report(
			call.Pos(),
			fmt.Sprintf("use s.When(%s, %s) instead of style.Dynamic so the style bundle is decoded once", condHint, facts.Src(staticAttr)),
			"style.Dynamic toggles a constant style on a boolean condition instead of using style.When",
		)
		return
	}

	// Case 2: Single return of a direct style.<Prop>(expr).
	if len(lit.Body.List) == 1 {
		if ret, ok := lit.Body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
			if propCall, ok := ast.Unparen(ret.Results[0]).(*ast.CallExpr); ok && !propCall.Ellipsis.IsValid() {
				propFn := facts.CalleeFunc(pass.TypesInfo, propCall)
				if propFn != nil && propFn.Pkg() != nil && propFn.Pkg().Path() == facts.StylePath && propFn.Signature().Recv() == nil {
					prop := propFn.Name()
					// 2a: Single pose/opacity prop reading *ui.Animated -> LivePose / LiveOpacity.
					if isPoseOrOpacityStyleProp(prop) {
						if animRecv, direct := extractAnimatedGetFromArgs(pass.TypesInfo, propCall.Args); animRecv != nil {
							rep.Report(
								call.Pos(),
								facts.LivePoseOrOpacityHint(prop, facts.Src(animRecv), direct && len(propCall.Args) == 1),
								"style.Dynamic returning s.%s over *ui.Animated %s decodes and diffs styles every frame instead of using paint-time values",
								prop, facts.Src(animRecv),
							)
							return
						}
					}
					// 2b: Single reactive property wrapped in style.Dynamic -> direct s.<Prop>(...).
					if prop != "Of" && prop != "Dynamic" && prop != "When" && !facts.StateAttrs[prop] && len(propCall.Args) == 1 {
						if st, _ := facts.ClassifyStaticStyleExpr(pass, roles, mut, propCall.Args[0], lit); !st {
							argExpr := ast.Unparen(propCall.Args[0])
							var hint string
							if getCall, ok := argExpr.(*ast.CallExpr); ok {
								if recv, rt, ok := facts.ReactiveGetCall(pass.TypesInfo, getCall); ok {
									acceptsDirect, acceptsFunc := facts.ParamAcceptsReactive(propFn, 0, rt)
									if _, isPtr := types.Unalias(rt).(*types.Pointer); !isPtr {
										acceptsDirect = false
									}
									if acceptsDirect {
										hint = fmt.Sprintf("use s.%s(%s) directly instead of style.Dynamic to hit the single-unit style fast path", prop, facts.Src(recv))
									} else if acceptsFunc {
										hint = fmt.Sprintf("use s.%s(%s.Get) directly instead of style.Dynamic to hit the single-unit style fast path", prop, facts.Src(recv))
									}
								}
							}
							if hint == "" {
								if _, acceptsFunc := facts.ParamAcceptsReactive(propFn, 0, nil); acceptsFunc {
									hint = fmt.Sprintf("pass a function directly to s.%s(...) instead of wrapping it in style.Dynamic to hit the single-unit style fast path", prop)
								}
							}
							if hint != "" {
								rep.Report(
									call.Pos(),
									hint,
									"style.Dynamic wraps a single reactive property s.%s(...), bypassing the single-unit style layer fast path",
									prop,
								)
								return
							}
						}
					}
				}
			}
		}
	}

	// Case 3: Pose/opacity style calls reading *ui.Animated inside a larger style.Dynamic.
	bodyCur, ok := callCur.FindNode(lit.Body)
	if !ok {
		return
	}
	bodyCur.Inspect([]ast.Node{(*ast.FuncLit)(nil), (*ast.CallExpr)(nil)}, func(c inspector.Cursor) bool {
		if _, isLit := c.Node().(*ast.FuncLit); isLit {
			return false
		}
		subCall := c.Node().(*ast.CallExpr)
		if subCall.Ellipsis.IsValid() {
			return true
		}
		fn := facts.CalleeFunc(pass.TypesInfo, subCall)
		if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != facts.StylePath || fn.Signature().Recv() != nil {
			return true
		}
		prop := fn.Name()
		if !isPoseOrOpacityStyleProp(prop) {
			return true
		}
		if animRecv, direct := extractAnimatedGetFromArgs(pass.TypesInfo, subCall.Args); animRecv != nil {
			rep.Report(
				subCall.Pos(),
				facts.LivePoseOrOpacityHint(prop, facts.Src(animRecv), direct && len(subCall.Args) == 1),
				"s.%s over *ui.Animated %s inside style.Dynamic runs a binding and style diff every frame instead of painting at paint time",
				prop, facts.Src(animRecv),
			)
			return false
		}
		return true
	})
}

func extractAnimatedGet(info *types.Info, body *ast.BlockStmt) (animRecv ast.Expr, direct bool) {
	if len(body.List) == 1 {
		if ret, ok := body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
			return extractAnimatedGetFromExpr(info, ret.Results[0])
		}
	}
	var found ast.Expr
	ast.Inspect(body, func(n ast.Node) bool {
		if found != nil || n == nil {
			return false
		}
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		if c, ok := n.(*ast.CallExpr); ok {
			if recv, rt, ok := facts.ReactiveGetCall(info, c); ok && facts.IsAnimatedType(rt) {
				found = recv
				return false
			}
		}
		return true
	})
	return found, false
}

func extractAnimatedGetFromArgs(info *types.Info, args []ast.Expr) (animRecv ast.Expr, direct bool) {
	if len(args) == 1 {
		return extractAnimatedGetFromExpr(info, args[0])
	}
	for _, arg := range args {
		if recv, _ := extractAnimatedGetFromExpr(info, arg); recv != nil {
			return recv, false
		}
	}
	return nil, false
}

func extractAnimatedGetFromExpr(info *types.Info, e ast.Expr) (animRecv ast.Expr, direct bool) {
	e = ast.Unparen(e)
	if c, ok := e.(*ast.CallExpr); ok {
		if recv, rt, ok := facts.ReactiveGetCall(info, c); ok && facts.IsAnimatedType(rt) {
			return recv, true
		}
	}
	var found ast.Expr
	ast.Inspect(e, func(n ast.Node) bool {
		if found != nil || n == nil {
			return false
		}
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		if c, ok := n.(*ast.CallExpr); ok {
			if recv, rt, ok := facts.ReactiveGetCall(info, c); ok && facts.IsAnimatedType(rt) {
				found = recv
				return false
			}
		}
		return true
	})
	return found, false
}

func matchPureWhenDynamic(pass *analysis.Pass, roles *facts.RoleInfo, mut *facts.MutatedSet, lit *ast.FuncLit) (cond ast.Expr, staticAttr ast.Expr, negated bool, ok bool) {
	if lit.Body == nil {
		return nil, nil, false, false
	}
	var ifStmt *ast.IfStmt
	var thenRet, elseRet ast.Expr
	switch len(lit.Body.List) {
	case 2:
		var isIf bool
		ifStmt, isIf = lit.Body.List[0].(*ast.IfStmt)
		ret2, isRet := lit.Body.List[1].(*ast.ReturnStmt)
		if !isIf || !isRet || ifStmt.Init != nil || ifStmt.Else != nil || len(ret2.Results) != 1 {
			return nil, nil, false, false
		}
		r1, ok1 := singleReturnExpr(ifStmt.Body)
		if !ok1 {
			return nil, nil, false, false
		}
		thenRet, elseRet = r1, ret2.Results[0]
	case 1:
		var isIf bool
		ifStmt, isIf = lit.Body.List[0].(*ast.IfStmt)
		if !isIf || ifStmt.Init != nil || ifStmt.Else == nil {
			return nil, nil, false, false
		}
		elseBlock, isBlock := ifStmt.Else.(*ast.BlockStmt)
		if !isBlock {
			return nil, nil, false, false
		}
		r1, ok1 := singleReturnExpr(ifStmt.Body)
		r2, ok2 := singleReturnExpr(elseBlock)
		if !ok1 || !ok2 {
			return nil, nil, false, false
		}
		thenRet, elseRet = r1, r2
	default:
		return nil, nil, false, false
	}
	if !exprHasReactiveRead(pass.TypesInfo, ifStmt.Cond) {
		return nil, nil, false, false
	}
	thenEmpty := isEmptyStyleAttr(pass.TypesInfo, thenRet)
	elseEmpty := isEmptyStyleAttr(pass.TypesInfo, elseRet)
	if thenEmpty == elseEmpty {
		return nil, nil, false, false
	}
	if thenEmpty {
		staticAttr = elseRet
		negated = true
	} else {
		staticAttr = thenRet
	}
	if st, _ := facts.ClassifyStaticStyleExpr(pass, roles, mut, staticAttr, lit); !st {
		return nil, nil, false, false
	}
	if !validInWhen(pass.TypesInfo, staticAttr) {
		return nil, nil, false, false
	}
	return ifStmt.Cond, staticAttr, negated, true
}

func singleReturnExpr(block *ast.BlockStmt) (ast.Expr, bool) {
	if block == nil || len(block.List) != 1 {
		return nil, false
	}
	ret, ok := block.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil, false
	}
	return ret.Results[0], true
}

func isEmptyStyleAttr(info *types.Info, e ast.Expr) bool {
	cl, ok := ast.Unparen(e).(*ast.CompositeLit)
	if !ok || len(cl.Elts) != 0 {
		return false
	}
	t := info.TypeOf(cl)
	return facts.IsTypeNamed(t, facts.StyleAttrPath, "Attr") || facts.IsTypeNamed(t, facts.StylePath, "Attr")
}

func validInWhen(info *types.Info, e ast.Expr) bool {
	valid := true
	ast.Inspect(e, func(n ast.Node) bool {
		if !valid || n == nil {
			return false
		}
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		fn := facts.CalleeFunc(info, c)
		if facts.IsFunctionNamed(fn, facts.StylePath, "When", "Dynamic") ||
			facts.IsFunctionNamed(fn, facts.UIPath, "LiveOpacity", "LivePose") {
			valid = false
			return false
		}
		return true
	})
	return valid
}

func exprHasReactiveRead(info *types.Info, e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		if c, ok := n.(*ast.CallExpr); ok {
			if fn := facts.CalleeFunc(info, c); fn != nil {
				if read, _ := facts.ReactiveMethod(fn); read || facts.WindowValue(fn) {
					found = true
					return false
				}
				if facts.IsMethodNamed(fn, facts.ReactivePath, "Store", "Get") {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

func whenCondHint(info *types.Info, cond ast.Expr, negated bool) string {
	c := ast.Unparen(cond)
	if negated {
		if u, ok := c.(*ast.UnaryExpr); ok && u.Op == token.NOT {
			c = ast.Unparen(u.X)
			negated = false
		}
	}
	if !negated {
		if call, ok := c.(*ast.CallExpr); ok {
			if recv, rt, ok := facts.ReactiveGetCall(info, call); ok {
				if _, isPtr := types.Unalias(rt).(*types.Pointer); isPtr && facts.ReactiveValue(rt) {
					return facts.Src(recv)
				}
			}
		}
		return fmt.Sprintf("func() bool { return %s }", facts.Src(c))
	}
	return fmt.Sprintf("func() bool { return !(%s) }", facts.Src(c))
}
