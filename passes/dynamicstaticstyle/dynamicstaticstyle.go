// Package dynamicstaticstyle defines the MP4000 analyzer that detects constant
// style.Of bundles or static attributes rebuilt inside style.Dynamic.
package dynamicstaticstyle

import (
	"fmt"
	"go/ast"
	"go/types"
	"reflect"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
	"github.com/bihua-university/mygoperf/passes/stylefastpath"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP4000"

// Result exposes immutable reported sites computed by MP4000 so MP4001 can
// avoid duplicating findings on already-reported expressions.
type Result struct {
	ReportedCalls map[*ast.CallExpr]bool
	HoistedArgs   map[ast.Expr]bool
}

// Analyzer detects constant style.Of bundles or static attributes rebuilt
// inside style.Dynamic.
var Analyzer = &analysis.Analyzer{
	Name: Code,
	Doc:  "detect constant style.Of bundles or static attributes rebuilt inside style.Dynamic",
	URL:  facts.DocURL(Code),
	Requires: []*analysis.Analyzer{
		inspect.Analyzer,
		typeindex.Analyzer,
		facts.RolesAnalyzer,
		facts.MutatedAnalyzer,
		stylefastpath.Analyzer,
	},
	ResultType: reflect.TypeFor[*Result](),
	Run:        run,
}

func run(pass *analysis.Pass) (any, error) {
	res := &Result{
		ReportedCalls: map[*ast.CallExpr]bool{},
		HoistedArgs:   map[ast.Expr]bool{},
	}
	if facts.SkipPackage(pass.Pkg) {
		return res, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	dynObj := index.Object(facts.StylePath, "Dynamic")
	if !index.Used(dynObj) {
		return res, nil
	}
	roles := pass.ResultOf[facts.RolesAnalyzer].(*facts.RoleInfo)
	mut := pass.ResultOf[facts.MutatedAnalyzer].(*facts.MutatedSet)
	fastPath := pass.ResultOf[stylefastpath.Analyzer].(*stylefastpath.Result)
	rep := facts.NewReporter(pass, Code)

	for cur := range index.Calls(dynObj) {
		call := cur.Node().(*ast.CallExpr)
		if fastPath.PureWhenDynamic[call] || len(call.Args) != 1 {
			continue
		}
		lit, ok := ast.Unparen(call.Args[0]).(*ast.FuncLit)
		if !ok || lit.Body == nil {
			continue
		}
		litCur, ok := cur.FindNode(lit)
		if !ok {
			continue
		}
		bodyCur := litCur.Child(lit.Body)

		reportedOf := false
		bodyCur.Inspect([]ast.Node{(*ast.FuncLit)(nil), (*ast.CallExpr)(nil)}, func(c inspector.Cursor) bool {
			if _, isLit := c.Node().(*ast.FuncLit); isLit {
				return false
			}
			ofCall := c.Node().(*ast.CallExpr)
			if ofCall.Ellipsis.IsValid() || !facts.IsFunctionNamed(facts.CalleeFunc(pass.TypesInfo, ofCall), facts.StylePath, "Of") {
				return true
			}
			if len(ofCall.Args) == 0 {
				return false
			}
			isStatic := make([]bool, len(ofCall.Args))
			staticCount := 0
			allPkgConst := true
			for i, arg := range ofCall.Args {
				st, pkgConst := facts.ClassifyStaticStyleExpr(pass, roles, mut, arg, lit)
				isStatic[i] = st
				if st {
					staticCount++
					if !pkgConst {
						allPkgConst = false
					}
				}
			}
			if staticCount == len(ofCall.Args) {
				reportedOf = true
				res.ReportedCalls[ofCall] = true
				hoistOnly := inBranchWithin(c, litCur) || enclosedInStyleOf(pass.TypesInfo, c, litCur)
				var hint string
				switch {
				case hoistOnly && allPkgConst:
					hint = "hoist this style.Of(...) bundle to a package var"
				case hoistOnly:
					hint = "hoist this style.Of(...) bundle outside style.Dynamic"
				case allPkgConst:
					hint = "hoist this style.Of(...) bundle to a package var or apply static attributes directly in .Style(...)"
				default:
					hint = "hoist this style.Of(...) bundle outside style.Dynamic or pass its attributes statically to .Style(...)"
				}
				rep.Report(
					ofCall.Pos(),
					hint,
					"style.Of(...) inside style.Dynamic has only constant attributes and allocates a new bundle on every update",
				)
				return false
			}
			if staticCount > 0 && !inBranchWithin(c, litCur) && !enclosedInStyleOf(pass.TypesInfo, c, litCur) {
				var hoistable []string
				for i, arg := range ofCall.Args {
					if !isStatic[i] {
						continue
					}
					if canHoistStaticStyleArg(pass.TypesInfo, ofCall.Args[:i], isStatic[:i], arg) {
						hoistable = append(hoistable, facts.Src(arg))
						res.HoistedArgs[arg] = true
					}
				}
				if len(hoistable) > 0 {
					reportedOf = true
					listed := facts.TruncateRunes(strings.Join(hoistable, ", "), 80)
					rep.Report(
						ofCall.Pos(),
						fmt.Sprintf("move static attribute(s) (%s) out of style.Dynamic into static .Style(...) or a package var", listed),
						"style.Of(...) inside style.Dynamic rebuilds constant style attribute(s) (%s) on every update",
						listed,
					)
					return false
				}
			}
			return true
		})

		if !reportedOf && len(lit.Body.List) == 1 {
			if ret, ok := lit.Body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
				if st, _ := facts.ClassifyStaticStyleExpr(pass, roles, mut, ret.Results[0], lit); st {
					res.ReportedCalls[call] = true
					rep.Report(
						call.Pos(),
						"pass the static attribute directly to .Style(...) instead of wrapping it in style.Dynamic",
						"style.Dynamic returns a constant style attribute with no reactive reads",
					)
				}
			}
		}
	}
	return res, nil
}

// Overlapping style constructor unit groups so MP4000 never suggests hoisting
// a static shorthand/sub-property past an earlier dynamic call that writes the
// same underlying style unit(s).
const (
	sgPadT uint64 = 1 << iota
	sgPadR
	sgPadB
	sgPadL
	sgMarT
	sgMarR
	sgMarB
	sgMarL
	sgSlopT
	sgSlopR
	sgSlopB
	sgSlopL
	sgWidth
	sgHeight
	sgTop
	sgRight
	sgBottom
	sgLeft
	sgStart
	sgEnd
	sgPoseX
	sgPoseY
	sgPoseScale
	sgPoseRotate
	sgPoseSkew
	sgPoseOrigin
	sgPose3D
	sgGapX
	sgGapY
	sgUnderline
	sgBorderW
	sgBorderC
	sgBorderS
	sgRadius
	sgShrink
	sgWrap
	sgLineHeight
	sgSnapX
	sgSnapY
	sgBg
)

const (
	sgPadAll    = sgPadT | sgPadR | sgPadB | sgPadL
	sgMarAll    = sgMarT | sgMarR | sgMarB | sgMarL
	sgSlopAll   = sgSlopT | sgSlopR | sgSlopB | sgSlopL
	sgInsetsAll = sgTop | sgRight | sgBottom | sgLeft | sgStart | sgEnd
	sgPoseAll   = sgPoseX | sgPoseY | sgPoseScale | sgPoseRotate | sgPoseSkew | sgPoseOrigin | sgPose3D
)

func stylePropConflictMask(name string) uint64 {
	switch name {
	case "Padding":
		return sgPadAll
	case "PaddingX", "PaddingStart", "PaddingEnd":
		return sgPadL | sgPadR
	case "PaddingY":
		return sgPadT | sgPadB
	case "PaddingTop":
		return sgPadT
	case "PaddingRight":
		return sgPadR
	case "PaddingBottom":
		return sgPadB
	case "PaddingLeft":
		return sgPadL
	case "Margin":
		return sgMarAll
	case "MarginX", "MarginStart", "MarginEnd":
		return sgMarL | sgMarR
	case "MarginY":
		return sgMarT | sgMarB
	case "MarginTop":
		return sgMarT
	case "MarginRight":
		return sgMarR
	case "MarginBottom":
		return sgMarB
	case "MarginLeft":
		return sgMarL
	case "HitSlop":
		return sgSlopAll
	case "HitSlopX", "HitSlopStart", "HitSlopEnd":
		return sgSlopL | sgSlopR
	case "HitSlopY":
		return sgSlopT | sgSlopB
	case "HitSlopTop":
		return sgSlopT
	case "HitSlopRight":
		return sgSlopR
	case "HitSlopBottom":
		return sgSlopB
	case "HitSlopLeft":
		return sgSlopL
	case "Size":
		return sgWidth | sgHeight
	case "Width":
		return sgWidth
	case "Height":
		return sgHeight
	case "Insets":
		return sgInsetsAll
	case "Top":
		return sgTop
	case "Bottom":
		return sgBottom
	case "Left":
		return sgLeft | sgStart | sgEnd
	case "Right":
		return sgRight | sgStart | sgEnd
	case "InsetStart":
		return sgStart | sgLeft | sgRight
	case "InsetEnd":
		return sgEnd | sgLeft | sgRight
	case "Pose", "Transform", "Transforms":
		return sgPoseAll
	case "Translate", "TranslatePercent":
		return sgPoseX | sgPoseY
	case "X", "XPercent":
		return sgPoseX
	case "Y", "YPercent":
		return sgPoseY
	case "Scale", "ScaleX", "ScaleY":
		return sgPoseScale
	case "Rotate", "RotateX", "RotateY":
		return sgPoseRotate
	case "Skew", "SkewX", "SkewY":
		return sgPoseSkew
	case "Origin", "OriginX", "OriginY":
		return sgPoseOrigin
	case "TranslateZ", "Perspective":
		return sgPose3D
	case "Gap":
		return sgGapX | sgGapY
	case "GapX":
		return sgGapX
	case "GapY":
		return sgGapY
	case "Underline", "WavyUnderline", "DottedUnderline":
		return sgUnderline
	case "Border":
		return sgBorderW | sgBorderC | sgBorderS
	case "BorderWidth", "Borders", "BorderTop", "BorderRight", "BorderBottom", "BorderLeft", "BorderStart", "BorderEnd":
		return sgBorderW
	case "BorderColor", "BorderGradient":
		return sgBorderC
	case "BorderStyle":
		return sgBorderS
	case "Radius", "Corners":
		return sgRadius
	case "Shrink", "NoShrink":
		return sgShrink
	case "Wrap", "WrapReverse":
		return sgWrap
	case "LineHeight", "FixedLineHeight":
		return sgLineHeight
	case "SnapAlign":
		return sgSnapX | sgSnapY
	case "SnapAlignX":
		return sgSnapX
	case "SnapAlignY":
		return sgSnapY
	case "Background", "Gradient":
		return sgBg
	}
	return 0
}

func canHoistStaticStyleArg(info *types.Info, prevArgs []ast.Expr, prevStatic []bool, arg ast.Expr) bool {
	hasPrevDyn := false
	for j := range prevArgs {
		if !prevStatic[j] {
			hasPrevDyn = true
			break
		}
	}
	if !hasPrevDyn {
		return true
	}
	prop, mask, ok := singlePropStyleCall(info, arg)
	if !ok {
		return false
	}
	for j, prev := range prevArgs {
		if prevStatic[j] {
			continue
		}
		prevProp, prevMask, ok := singlePropStyleCall(info, prev)
		if !ok || prevProp == prop || (mask&prevMask) != 0 {
			return false
		}
	}
	return true
}

func singlePropStyleCall(info *types.Info, e ast.Expr) (string, uint64, bool) {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok {
		return "", 0, false
	}
	fn := facts.CalleeFunc(info, call)
	if fn == nil || fn.Pkg() == nil || fn.Signature().Recv() != nil {
		return "", 0, false
	}
	switch fn.Pkg().Path() {
	case facts.StylePath:
		switch fn.Name() {
		case "Of", "Dynamic", "When":
			return "", 0, false
		}
		return "style." + fn.Name(), stylePropConflictMask(fn.Name()), true
	case facts.UIPath:
		if fn.Name() == "Animate" {
			return "ui.Animate", 0, true
		}
	}
	return "", 0, false
}

func enclosedInStyleOf(info *types.Info, cur, outer inspector.Cursor) bool {
	for p := cur.Parent(); p.Valid() && p.Node() != nil && p.Index() != outer.Index(); p = p.Parent() {
		if call, ok := p.Node().(*ast.CallExpr); ok {
			if facts.IsFunctionNamed(facts.CalleeFunc(info, call), facts.StylePath, "Of") {
				return true
			}
		}
	}
	return false
}

func inBranchWithin(cur, outer inspector.Cursor) bool {
	for p := cur.Parent(); p.Valid() && p.Node() != nil && p.Index() != outer.Index(); p = p.Parent() {
		switch p.Node().(type) {
		case *ast.IfStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt, *ast.ForStmt, *ast.RangeStmt:
			return true
		}
	}
	return false
}
