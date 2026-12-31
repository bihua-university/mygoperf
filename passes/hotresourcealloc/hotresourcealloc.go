// Package hotresourcealloc defines the MP5000 analyzer that detects
// style.LightDark pool allocations, uncached ui.Shape, and media decoders in
// hot scopes.
package hotresourcealloc

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP5000"

// Analyzer detects style.LightDark pool allocations, uncached ui.Shape, and
// heavy media decoders in hot scopes.
var Analyzer = &analysis.Analyzer{
	Name: Code,
	Doc:  "detect style.LightDark pool allocations, uncached ui.Shape, and media decoders in hot scopes",
	URL:  facts.DocURL(Code),
	Requires: []*analysis.Analyzer{
		typeindex.Analyzer,
		facts.RolesAnalyzer,
		facts.MutatedAnalyzer,
		facts.ScopesAnalyzer,
		facts.LightDarkAnalyzer,
	},
	Run: run,
}

func run(pass *analysis.Pass) (any, error) {
	if facts.SkipPackage(pass.Pkg) {
		return nil, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	roles := pass.ResultOf[facts.RolesAnalyzer].(*facts.RoleInfo)
	mut := pass.ResultOf[facts.MutatedAnalyzer].(*facts.MutatedSet)
	scopes := pass.ResultOf[facts.ScopesAnalyzer].(*facts.PerfScopes)
	lightDark := pass.ResultOf[facts.LightDarkAnalyzer].(*facts.LightDarkSet)
	rep := facts.NewReporter(pass, Code)

	targets := []types.Object{
		index.Object(facts.StylePath, "LightDark"),
		index.Selection(facts.StylePath, "Color", "Mix"),
		index.Selection(facts.StylePath, "Color", "MixOklab"),
		index.Selection(facts.StylePath, "Color", "Over"),
		index.Object(facts.UIPath, "Shape"),
		index.Object(facts.UIPath, "NewBitmap"),
		index.Object(facts.UIPath, "DecodeBitmap"),
		index.Object(facts.UIPath, "DecodeBitmapScaled"),
		index.Object(facts.UIPath, "DecodeImage"),
		index.Object(facts.UIPath, "ParseSVG"),
		index.Object(facts.UIPath, "MustParseSVG"),
		index.Object(facts.UIPath, "ParsePath"),
		index.Object(facts.UIPath, "MustParsePath"),
	}

	for cur := range index.CallsAny(targets...) {
		call := cur.Node().(*ast.CallExpr)
		fn := facts.CalleeFunc(pass.TypesInfo, call)
		if fn == nil || fn.Pkg() == nil {
			continue
		}

		r := roles.Context(call, false)
		rowSc := scopes.EnclosingRowBuild(roles, cur)
		hotDesc := ""
		switch {
		case r == facts.RoleDraw, r == facts.RoleUntrackedDraw:
			hotDesc = "a Draw function"
		case r == facts.RoleTracked:
			hotDesc = "a reactive binding"
		case r == facts.RoleDynamic:
			hotDesc = "ui.Dynamic"
		case rowSc != nil:
			if rowSc.IsHelper {
				hotDesc = fmt.Sprintf("a ui.%s row helper", rowSc.FnName)
			} else {
				hotDesc = fmt.Sprintf("a ui.%s row callback", rowSc.FnName)
			}
		}
		if hotDesc == "" {
			continue
		}

		name := fn.Name()
		// Sub-case A & B: style.LightDark and Mix/MixOklab/Over on LightDark colors.
		if facts.IsFunctionNamed(fn, facts.StylePath, "LightDark") {
			rep.Report(
				call.Pos(),
				"define style.LightDark(...) colors once as package vars (MyGo tracks at most 224 distinct pairs globally)",
				"style.LightDark(...) inside %s locks a global mutex and consumes from the 224-entry process-wide adaptive color pool",
				hotDesc,
			)
			continue
		}
		if facts.IsMethodNamed(fn, facts.StylePath, "Color", "Mix", "MixOklab", "Over") {
			sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if ok && (lightDark.IsExpr(pass.TypesInfo, sel.X) || (len(call.Args) > 0 && lightDark.IsExpr(pass.TypesInfo, call.Args[0]))) {
				rep.Report(
					call.Pos(),
					fmt.Sprintf("precompute .%s(...) on style.LightDark colors once as a package var, or resolve the theme color first", name),
					"calling Color.%s(...) on a style.LightDark color inside %s allocates a new entry in the global 224-pair adaptive color pool",
					name, hotDesc,
				)
			}
			continue
		}

		// Sub-case C: uncached ui.Shape inside Draw.
		if facts.IsFunctionNamed(fn, facts.UIPath, "Shape") {
			if (r == facts.RoleDraw || r == facts.RoleUntrackedDraw) && !isCachedResourceInit(pass, index, cur) {
				rep.Report(
					call.Pos(),
					"cache the []ui.Glyph slice outside Draw and call ui.Shape only when the text or font changes",
					"ui.Shape inside a Draw function does not cache shaping and re-shapes text on every paint frame",
				)
			}
			continue
		}

		// Sub-case D: image/SVG/path decoders & constructors in hot scopes.
		if facts.IsFunctionNamed(fn, facts.UIPath,
			"NewBitmap", "DecodeBitmap", "DecodeBitmapScaled", "DecodeImage",
			"ParseSVG", "MustParseSVG", "ParsePath", "MustParsePath",
		) {
			if isCachedResourceInit(pass, index, cur) {
				continue
			}
			if r == facts.RoleDraw || r == facts.RoleUntrackedDraw || r == facts.RoleTracked || r == facts.RoleDynamic {
				rep.Report(
					call.Pos(),
					fmt.Sprintf("call ui.%s once outside %s (for example in a package var or component state) and reuse the result", name, hotDesc),
					"ui.%s inside %s re-decodes or re-allocates a heavy resource on every run",
					name, hotDesc,
				)
			} else if rowSc != nil && allStaticValuesInScope(pass, roles, mut, call.Args, rowSc.Node) {
				rep.Report(
					call.Pos(),
					fmt.Sprintf("hoist ui.%s(...) outside ui.%s (for example to a package var) so every row shares the decoded resource", name, rowSc.FnName),
					"ui.%s with invariant arguments inside %s re-decodes the same resource for every row",
					name, hotDesc,
				)
			}
		}
	}
	return nil, nil
}

func allStaticValuesInScope(pass *analysis.Pass, roles *facts.RoleInfo, mut *facts.MutatedSet, args []ast.Expr, scope ast.Node) bool {
	for _, arg := range args {
		if !facts.IsStaticValueInScope(pass, roles, mut, arg, scope) {
			return false
		}
	}
	return true
}

type cacheSlot struct {
	base  types.Object
	field types.Object
}

func slotsOverlap(a, b cacheSlot) bool {
	if a.base == nil || a.base != b.base {
		return false
	}
	return a.field == b.field || a.field == nil || b.field == nil
}

func slotSetOverlaps(reads, writes []cacheSlot) bool {
	for _, r := range reads {
		for _, w := range writes {
			if slotsOverlap(r, w) {
				return true
			}
		}
	}
	return false
}

func isCachedResourceInit(pass *analysis.Pass, index *typeindex.Index, callCur inspector.Cursor) bool {
	var fnCur inspector.Cursor
	for anc := range callCur.Enclosing((*ast.FuncLit)(nil), (*ast.FuncDecl)(nil)) {
		fnCur = anc
		break
	}
	if !fnCur.Valid() || fnCur.Node() == nil {
		return false
	}

	// Pattern 1: inside (*sync.Once).Do(func() { ... }) on a persistent sync.Once.
	if lit, ok := fnCur.Node().(*ast.FuncLit); ok {
		argCur := fnCur.UnparenEnclosing()
		doCur := argCur.Parent()
		if doCur.Valid() && doCur.Node() != nil {
			if doCall, ok := doCur.Node().(*ast.CallExpr); ok && len(doCall.Args) == 1 && ast.Unparen(doCall.Args[0]) == lit {
				if facts.IsMethodNamed(facts.CalleeFunc(pass.TypesInfo, doCall), "sync", "Once", "Do") {
					if sel, ok := ast.Unparen(doCall.Fun).(*ast.SelectorExpr); ok {
						var outerFn inspector.Cursor
						for anc := range doCur.Enclosing((*ast.FuncLit)(nil), (*ast.FuncDecl)(nil)) {
							outerFn = anc
							break
						}
						if _, ok := persistentSlotOfAddr(pass, index, sel.X, outerFn); ok {
							return true
						}
					}
				}
			}
		}
	}

	// Pattern 2: call's result flows into persistent storage AND is protected by
	// a guard whose condition reads a persistent slot written on the miss path.
	if !callFlowsToPersistentStorage(pass, index, callCur, fnCur, nil) {
		return false
	}

	for cur := callCur; cur.Valid() && cur.Node() != nil && cur.Index() != fnCur.Index(); cur = cur.Parent() {
		p := cur.Parent()
		if !p.Valid() || p.Node() == nil {
			break
		}
		switch pn := p.Node().(type) {
		case *ast.IfStmt:
			var branch ast.Node
			switch cur.Node() {
			case pn.Body:
				branch = pn.Body
			case pn.Else:
				branch = pn.Else
			default:
				continue
			}
			reads := collectGuardReadSlots(pass, index, fnCur, pn.Init, pn.Cond)
			if len(reads) == 0 {
				continue
			}
			writes := collectPersistentWriteSlots(pass, index, fnCur, branch)
			if slotSetOverlaps(reads, writes) {
				return true
			}
		case *ast.CaseClause:
			p1 := p.Parent()
			if !p1.Valid() || p1.Node() == nil {
				continue
			}
			p2 := p1.Parent()
			if !p2.Valid() || p2.Node() == nil {
				continue
			}
			sw, ok := p2.Node().(*ast.SwitchStmt)
			if !ok {
				continue
			}
			var guardNodes []ast.Node
			if sw.Init != nil {
				guardNodes = append(guardNodes, sw.Init)
			}
			if sw.Tag != nil {
				guardNodes = append(guardNodes, sw.Tag)
			}
			for _, expr := range pn.List {
				guardNodes = append(guardNodes, expr)
			}
			reads := collectGuardReadSlots(pass, index, fnCur, guardNodes...)
			if len(reads) == 0 {
				continue
			}
			var writes []cacheSlot
			for _, st := range pn.Body {
				writes = append(writes, collectPersistentWriteSlots(pass, index, fnCur, st)...)
			}
			if slotSetOverlaps(reads, writes) {
				return true
			}
		case *ast.BlockStmt:
			idx := -1
			for i, st := range pn.List {
				if st == cur.Node() {
					idx = i
					break
				}
			}
			if idx <= 0 {
				continue
			}
			var missWrites []cacheSlot
			for _, st := range pn.List[idx:] {
				missWrites = append(missWrites, collectPersistentWriteSlots(pass, index, fnCur, st)...)
			}
			if len(missWrites) == 0 {
				continue
			}
			for j := range idx {
				switch prev := pn.List[j].(type) {
				case *ast.IfStmt:
					exits := stmtAlwaysReturns(prev.Body) || (prev.Else != nil && stmtAlwaysReturns(prev.Else))
					if !exits {
						continue
					}
					reads := collectGuardReadSlots(pass, index, fnCur, prev.Init, prev.Cond)
					if slotSetOverlaps(reads, missWrites) {
						return true
					}
				case *ast.ForStmt:
					if blockContainsReturn(prev.Body) {
						reads := collectGuardReadSlots(pass, index, fnCur, prev)
						if slotSetOverlaps(reads, missWrites) {
							return true
						}
					}
				case *ast.RangeStmt:
					if blockContainsReturn(prev.Body) {
						reads := collectGuardReadSlots(pass, index, fnCur, prev)
						if slotSetOverlaps(reads, missWrites) {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

func callFlowsToPersistentStorage(pass *analysis.Pass, index *typeindex.Index, callCur, fnCur inspector.Cursor, seen map[types.Object]bool) bool {
	valCur := callCur
	for {
		p := valCur.Parent()
		if !p.Valid() || p.Node() == nil || p.Index() == fnCur.Index() {
			return false
		}
		switch pn := p.Node().(type) {
		case *ast.ParenExpr, *ast.CompositeLit, *ast.StarExpr:
			valCur = p
			continue
		case *ast.KeyValueExpr:
			if pn.Value == valCur.Node() {
				valCur = p
				continue
			}
			return false
		case *ast.IndexExpr:
			if pn.X == valCur.Node() {
				valCur = p
				continue
			}
			return false
		case *ast.SliceExpr:
			if pn.X == valCur.Node() {
				valCur = p
				continue
			}
			return false
		case *ast.SelectorExpr:
			if pn.X == valCur.Node() {
				valCur = p
				continue
			}
			return false
		case *ast.TypeAssertExpr:
			if pn.X == valCur.Node() {
				valCur = p
				continue
			}
			return false
		case *ast.UnaryExpr:
			if pn.Op == token.AND {
				valCur = p
				continue
			}
			return false
		case *ast.CallExpr:
			if isSyncMapStoreCall(pass.TypesInfo, pn) && len(pn.Args) >= 2 && pn.Args[1] == valCur.Node() {
				if sel, ok := ast.Unparen(pn.Fun).(*ast.SelectorExpr); ok {
					_, ok := persistentSlotOfRef(pass, index, sel.X, fnCur)
					return ok
				}
				return false
			}
			if id, ok := ast.Unparen(pn.Fun).(*ast.Ident); ok {
				if b, ok := pass.TypesInfo.Uses[id].(*types.Builtin); ok {
					switch b.Name() {
					case "append":
						valCur = p
						continue
					case "copy":
						if len(pn.Args) == 2 && pn.Args[1] == valCur.Node() {
							_, ok := persistentSlotOfRef(pass, index, pn.Args[0], fnCur)
							return ok
						}
						return false
					}
				}
			}
			if tv, ok := pass.TypesInfo.Types[pn.Fun]; ok && tv.IsType() {
				valCur = p
				continue
			}
			return false
		case *ast.AssignStmt:
			rhsIdx := -1
			for i, rhs := range pn.Rhs {
				if rhs == valCur.Node() {
					rhsIdx = i
					break
				}
			}
			if rhsIdx < 0 {
				return false
			}
			var lhs ast.Expr
			if len(pn.Lhs) == len(pn.Rhs) {
				lhs = pn.Lhs[rhsIdx]
			} else if len(pn.Rhs) == 1 && len(pn.Lhs) >= 1 {
				lhs = pn.Lhs[0]
			}
			if lhs == nil {
				return false
			}
			if _, ok := persistentSlotOfWrite(pass, index, lhs, fnCur); ok {
				return true
			}
			if id, ok := ast.Unparen(lhs).(*ast.Ident); ok && id.Name != "_" {
				obj := pass.TypesInfo.Defs[id]
				if obj == nil {
					obj = pass.TypesInfo.Uses[id]
				}
				return localVarFlowsToPersistentStorage(pass, index, obj, fnCur, seen)
			}
			return false
		case *ast.ValueSpec:
			valIdx := -1
			for i, v := range pn.Values {
				if v == valCur.Node() {
					valIdx = i
					break
				}
			}
			if valIdx < 0 {
				return false
			}
			var name *ast.Ident
			if len(pn.Names) == len(pn.Values) {
				name = pn.Names[valIdx]
			} else if len(pn.Values) == 1 && len(pn.Names) >= 1 {
				name = pn.Names[0]
			}
			if name == nil || name.Name == "_" {
				return false
			}
			obj := pass.TypesInfo.Defs[name]
			if obj != nil && facts.IsPackageLevel(obj) {
				return true
			}
			return localVarFlowsToPersistentStorage(pass, index, obj, fnCur, seen)
		default:
			return false
		}
	}
}

func localVarFlowsToPersistentStorage(pass *analysis.Pass, index *typeindex.Index, obj types.Object, fnCur inspector.Cursor, seen map[types.Object]bool) bool {
	if obj == nil || !fnCur.Valid() || fnCur.Node() == nil {
		return false
	}
	if seen == nil {
		seen = map[types.Object]bool{}
	}
	if seen[obj] {
		return false
	}
	seen[obj] = true
	for useCur := range index.Uses(obj) {
		if !fnCur.Contains(useCur) {
			continue
		}
		if callFlowsToPersistentStorage(pass, index, useCur, fnCur, seen) {
			return true
		}
	}
	return false
}

func isSyncMapStoreCall(info *types.Info, call *ast.CallExpr) bool {
	return facts.IsMethodNamed(facts.CalleeFunc(info, call), "sync", "Map", "Store", "LoadOrStore", "Swap")
}

func persistentSlotOfWrite(pass *analysis.Pass, index *typeindex.Index, lhs ast.Expr, fnCur inspector.Cursor) (cacheSlot, bool) {
	lhs = ast.Unparen(lhs)
	switch x := lhs.(type) {
	case *ast.Ident:
		if x.Name == "_" {
			return cacheSlot{}, false
		}
		if pass.TypesInfo.Defs[x] != nil {
			if obj := pass.TypesInfo.Defs[x]; !facts.IsPackageLevel(obj) {
				return cacheSlot{}, false
			}
		}
		obj := pass.TypesInfo.Uses[x]
		if obj == nil {
			return cacheSlot{}, false
		}
		if isOuterPersistentVar(index, obj, fnCur) {
			return cacheSlot{base: obj}, true
		}
		return cacheSlot{}, false
	case *ast.SelectorExpr:
		fieldObj := pass.TypesInfo.Uses[x.Sel]
		if fieldObj == nil {
			return cacheSlot{}, false
		}
		if id, ok := ast.Unparen(x.X).(*ast.Ident); ok {
			if _, isPkg := pass.TypesInfo.Uses[id].(*types.PkgName); isPkg {
				return cacheSlot{base: fieldObj}, true
			}
		}
		baseSlot, ok := persistentSlotOfAddr(pass, index, x.X, fnCur)
		if !ok {
			return cacheSlot{}, false
		}
		if baseSlot.field != nil {
			return cacheSlot{base: baseSlot.field, field: fieldObj}, true
		}
		return cacheSlot{base: baseSlot.base, field: fieldObj}, true
	case *ast.IndexExpr:
		return persistentSlotOfRef(pass, index, x.X, fnCur)
	case *ast.StarExpr:
		return persistentSlotOfRef(pass, index, x.X, fnCur)
	}
	return cacheSlot{}, false
}

func persistentSlotOfAddr(pass *analysis.Pass, index *typeindex.Index, e ast.Expr, fnCur inspector.Cursor) (cacheSlot, bool) {
	return persistentSlotOfAddrDepth(pass, index, e, fnCur, 0)
}

func persistentSlotOfAddrDepth(pass *analysis.Pass, index *typeindex.Index, e ast.Expr, fnCur inspector.Cursor, depth int) (cacheSlot, bool) {
	if e == nil || depth > 4 {
		return cacheSlot{}, false
	}
	e = ast.Unparen(e)
	switch x := e.(type) {
	case *ast.Ident:
		obj := pass.TypesInfo.Uses[x]
		if obj == nil {
			return cacheSlot{}, false
		}
		if isOuterPersistentVar(index, obj, fnCur) {
			return cacheSlot{base: obj}, true
		}
		if _, isPtr := types.Unalias(obj.Type()).Underlying().(*types.Pointer); !isPtr {
			return cacheSlot{}, false
		}
		if isFuncParamOrRecv(pass.TypesInfo, obj, fnCur) {
			return cacheSlot{base: obj}, true
		}
		if init := localDefInitExpr(index, obj, fnCur); init != nil {
			if isFreshLocalAlloc(pass.TypesInfo, init) {
				return cacheSlot{}, false
			}
			if slot, ok := persistentSlotOfAddrDepth(pass, index, init, fnCur, depth+1); ok {
				return slot, true
			}
			if _, isCall := ast.Unparen(init).(*ast.CallExpr); isCall {
				return cacheSlot{base: obj}, true
			}
		}
		return cacheSlot{}, false
	case *ast.UnaryExpr:
		if x.Op == token.AND {
			return persistentSlotOfAddrDepth(pass, index, x.X, fnCur, depth+1)
		}
	case *ast.SelectorExpr:
		fieldObj := pass.TypesInfo.Uses[x.Sel]
		if fieldObj == nil {
			return cacheSlot{}, false
		}
		if id, ok := ast.Unparen(x.X).(*ast.Ident); ok {
			if _, isPkg := pass.TypesInfo.Uses[id].(*types.PkgName); isPkg {
				return cacheSlot{base: fieldObj}, true
			}
		}
		if baseSlot, ok := persistentSlotOfAddrDepth(pass, index, x.X, fnCur, depth+1); ok {
			if baseSlot.field != nil {
				return cacheSlot{base: baseSlot.field, field: fieldObj}, true
			}
			return cacheSlot{base: baseSlot.base, field: fieldObj}, true
		}
		if _, isPtr := types.Unalias(fieldObj.Type()).Underlying().(*types.Pointer); isPtr {
			if id, ok := ast.Unparen(x.X).(*ast.Ident); ok {
				if baseObj := pass.TypesInfo.Uses[id]; isFuncParamOrRecv(pass.TypesInfo, baseObj, fnCur) {
					return cacheSlot{base: baseObj, field: fieldObj}, true
				}
			}
		}
	case *ast.IndexExpr:
		if t := pass.TypesInfo.TypeOf(x.X); t != nil {
			if _, isSlice := types.Unalias(t).Underlying().(*types.Slice); isSlice {
				return persistentSlotOfRef(pass, index, x.X, fnCur)
			}
		}
	}
	return cacheSlot{}, false
}

func persistentSlotOfRef(pass *analysis.Pass, index *typeindex.Index, e ast.Expr, fnCur inspector.Cursor) (cacheSlot, bool) {
	if slot, ok := persistentSlotOfAddr(pass, index, e, fnCur); ok {
		return slot, true
	}
	e = ast.Unparen(e)
	t := pass.TypesInfo.TypeOf(e)
	if t == nil {
		return cacheSlot{}, false
	}
	switch types.Unalias(t).Underlying().(type) {
	case *types.Map, *types.Slice, *types.Pointer:
	default:
		return cacheSlot{}, false
	}
	switch x := e.(type) {
	case *ast.Ident:
		obj := pass.TypesInfo.Uses[x]
		if obj == nil {
			return cacheSlot{}, false
		}
		if isFuncParamOrRecv(pass.TypesInfo, obj, fnCur) {
			return cacheSlot{base: obj}, true
		}
		if init := localDefInitExpr(index, obj, fnCur); init != nil {
			if isFreshLocalAlloc(pass.TypesInfo, init) {
				return cacheSlot{}, false
			}
			return persistentSlotOfRef(pass, index, init, fnCur)
		}
	case *ast.SelectorExpr:
		fieldObj := pass.TypesInfo.Uses[x.Sel]
		if fieldObj == nil {
			return cacheSlot{}, false
		}
		if id, ok := ast.Unparen(x.X).(*ast.Ident); ok {
			if baseObj := pass.TypesInfo.Uses[id]; isFuncParamOrRecv(pass.TypesInfo, baseObj, fnCur) {
				return cacheSlot{base: baseObj, field: fieldObj}, true
			}
		}
	}
	return cacheSlot{}, false
}

func isOuterPersistentVar(index *typeindex.Index, obj types.Object, fnCur inspector.Cursor) bool {
	if obj == nil {
		return false
	}
	if _, isVar := obj.(*types.Var); !isVar {
		return false
	}
	if facts.IsPackageLevel(obj) {
		return true
	}
	if !fnCur.Valid() || fnCur.Node() == nil {
		return false
	}
	defCur, ok := index.Def(obj)
	return !ok || !defCur.Valid() || defCur.Node() == nil || !fnCur.Contains(defCur)
}

func isFuncParamOrRecv(info *types.Info, obj types.Object, fnCur inspector.Cursor) bool {
	if obj == nil || !fnCur.Valid() || fnCur.Node() == nil {
		return false
	}
	inFieldList := func(fl *ast.FieldList) bool {
		if fl == nil {
			return false
		}
		for _, f := range fl.List {
			for _, name := range f.Names {
				if info.Defs[name] == obj {
					return true
				}
			}
		}
		return false
	}
	switch fn := fnCur.Node().(type) {
	case *ast.FuncDecl:
		return inFieldList(fn.Recv) || (fn.Type != nil && inFieldList(fn.Type.Params))
	case *ast.FuncLit:
		return fn.Type != nil && inFieldList(fn.Type.Params)
	}
	return false
}

func localDefInitExpr(index *typeindex.Index, obj types.Object, fnCur inspector.Cursor) ast.Expr {
	if obj == nil || !fnCur.Valid() || fnCur.Node() == nil {
		return nil
	}
	defCur, ok := index.Def(obj)
	if !ok || !defCur.Valid() || defCur.Node() == nil || !fnCur.Contains(defCur) {
		return nil
	}
	defID, ok := defCur.Node().(*ast.Ident)
	if !ok {
		return nil
	}
	pCur := defCur.UnparenEnclosing().Parent()
	if !pCur.Valid() || pCur.Node() == nil {
		return nil
	}
	switch p := pCur.Node().(type) {
	case *ast.AssignStmt:
		if p.Tok == token.DEFINE && len(p.Lhs) == len(p.Rhs) {
			for i, lhs := range p.Lhs {
				if ast.Unparen(lhs) == defID {
					return p.Rhs[i]
				}
			}
		}
	case *ast.ValueSpec:
		if len(p.Names) == len(p.Values) {
			for i, name := range p.Names {
				if name == defID {
					return p.Values[i]
				}
			}
		}
	}
	return nil
}

func isFreshLocalAlloc(info *types.Info, e ast.Expr) bool {
	e = ast.Unparen(e)
	switch x := e.(type) {
	case *ast.CompositeLit:
		return true
	case *ast.UnaryExpr:
		if x.Op == token.AND {
			_, isCL := ast.Unparen(x.X).(*ast.CompositeLit)
			return isCL
		}
	case *ast.CallExpr:
		if id, ok := ast.Unparen(x.Fun).(*ast.Ident); ok {
			if b, ok := info.Uses[id].(*types.Builtin); ok && (b.Name() == "make" || b.Name() == "new") {
				return true
			}
		}
	}
	return false
}

func collectPersistentWriteSlots(pass *analysis.Pass, index *typeindex.Index, fnCur inspector.Cursor, root ast.Node) []cacheSlot {
	if root == nil {
		return nil
	}
	var slots []cacheSlot
	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		switch n := n.(type) {
		case *ast.AssignStmt:
			for _, lhs := range n.Lhs {
				if slot, ok := persistentSlotOfWrite(pass, index, lhs, fnCur); ok {
					slots = append(slots, slot)
				}
			}
		case *ast.IncDecStmt:
			if slot, ok := persistentSlotOfWrite(pass, index, n.X, fnCur); ok {
				slots = append(slots, slot)
			}
		case *ast.CallExpr:
			if isSyncMapStoreCall(pass.TypesInfo, n) {
				if sel, ok := ast.Unparen(n.Fun).(*ast.SelectorExpr); ok {
					if slot, ok := persistentSlotOfRef(pass, index, sel.X, fnCur); ok {
						slots = append(slots, slot)
					}
				}
			}
		}
		return true
	})
	return slots
}

func collectGuardReadSlots(pass *analysis.Pass, index *typeindex.Index, fnCur inspector.Cursor, nodes ...ast.Node) []cacheSlot {
	var slots []cacheSlot
	expanded := map[types.Object]bool{}
	var walk func(root ast.Node)
	walk = func(root ast.Node) {
		if root == nil {
			return
		}
		ast.Inspect(root, func(n ast.Node) bool {
			if n == nil {
				return false
			}
			if _, isLit := n.(*ast.FuncLit); isLit {
				return false
			}
			switch n := n.(type) {
			case *ast.SelectorExpr:
				if slot, ok := persistentSlotOfWrite(pass, index, n, fnCur); ok {
					slots = append(slots, slot)
					return false
				}
				if slot, ok := persistentSlotOfRef(pass, index, n, fnCur); ok {
					slots = append(slots, slot)
					return false
				}
			case *ast.Ident:
				obj := pass.TypesInfo.Uses[n]
				if obj == nil {
					return true
				}
				if slot, ok := persistentSlotOfWrite(pass, index, n, fnCur); ok {
					slots = append(slots, slot)
					return true
				}
				if slot, ok := persistentSlotOfRef(pass, index, n, fnCur); ok {
					slots = append(slots, slot)
					return true
				}
				if !expanded[obj] {
					if init := localDefInitExpr(index, obj, fnCur); init != nil {
						expanded[obj] = true
						walk(init)
					}
				}
			}
			return true
		})
	}
	for _, n := range nodes {
		walk(n)
	}
	return slots
}

func stmtAlwaysReturns(s ast.Stmt) bool {
	switch s := s.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BlockStmt:
		return len(s.List) > 0 && stmtAlwaysReturns(s.List[len(s.List)-1])
	case *ast.IfStmt:
		return s.Else != nil && stmtAlwaysReturns(s.Body) && stmtAlwaysReturns(s.Else)
	case *ast.LabeledStmt:
		return stmtAlwaysReturns(s.Stmt)
	}
	return false
}

func blockContainsReturn(b *ast.BlockStmt) bool {
	if b == nil {
		return false
	}
	found := false
	ast.Inspect(b, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		if _, isRet := n.(*ast.ReturnStmt); isRet {
			found = true
			return false
		}
		return true
	})
	return found
}
