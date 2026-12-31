// Package collectiontypes defines the MP2000 analyzer that reports non-flat or
// non-comparable collection item types without Equal(T) bool and interface or
// float keys on MyGo collections.
package collectiontypes

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
)

// Code is the stable check ID emitted by this analyzer.
const Code = "MP2000"

// Analyzer reports non-flat/non-comparable collection item types without Equal
// and interface/float keys.
var Analyzer = &analysis.Analyzer{
	Name:     Code,
	Doc:      "report non-flat/non-comparable collection item types without Equal and interface/float keys",
	URL:      facts.DocURL(Code),
	Requires: []*analysis.Analyzer{typeindex.Analyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (any, error) {
	if facts.SkipPackage(pass.Pkg) {
		return nil, nil
	}
	index := pass.ResultOf[typeindex.Analyzer].(*typeindex.Index)
	if index.Package(facts.UIPath) == nil {
		return nil, nil
	}
	rep := facts.NewReporter(pass, Code)

	for _, fnName := range []string{"For", "ForStore", "List", "Table", "Tree", "TreeBase", "OutlineTable", "GridView"} {
		for cur := range index.Calls(index.Object(facts.UIPath, fnName)) {
			call := cur.Node().(*ast.CallExpr)
			checkCollectionItemAndKey(pass, rep, call, fnName)
		}
	}

	for cur := range index.Calls(index.Object(facts.UIPath, "DynamicOn")) {
		call := cur.Node().(*ast.CallExpr)
		checkDynamicOnKey(pass, rep, call)
	}
	return nil, nil
}

func checkCollectionItemAndKey(pass *analysis.Pass, rep *facts.Reporter, call *ast.CallExpr, fnName string) {
	itemType, keyType := facts.ForTypeArgs(pass.TypesInfo, call)
	storeBacked := fnName == "ForStore" && len(call.Args) > 0 && facts.IsStoreBackedForStore(pass.TypesInfo.TypeOf(call.Args[0]))

	if itemType != nil && !facts.ContainsTypeParam(itemType, nil) && !facts.HasEqualMethod(itemType) {
		ts := types.TypeString(itemType, types.RelativeTo(pass.Pkg))
		if storeBacked {
			if !facts.IsStoreFastCmp(itemType) {
				var reason, hint string
				if _, isPtr := types.Unalias(itemType).Underlying().(*types.Pointer); isPtr {
					reason = "points to a non-flat type"
					hint = fmt.Sprintf("use a value type implementing Equal(T) bool or replace non-flat fields in %s with flat comparable fields", ts)
				} else if !types.Comparable(itemType) {
					reason = "is not comparable"
					hint = fmt.Sprintf("implement func (%s) Equal(%s) bool or use flat comparable fields", ts, ts)
				} else if facts.ContainsInterface(itemType, nil) {
					reason = "contains an interface"
					hint = fmt.Sprintf("implement func (%s) Equal(%s) bool or replace interface fields with flat comparable types", ts, ts)
				} else {
					reason = "is not flat (contains pointer or channel fields)"
					hint = fmt.Sprintf("implement func (%s) Equal(%s) bool or replace pointer/channel fields with flat comparable values", ts, ts)
				}
				rep.Report(
					call.Pos(),
					hint,
					"store-backed ui.ForStore item type %s %s and has no Equal(%s) bool method, forcing Store cmpDeep mode that wakes all rows on outer updates",
					ts, reason, ts,
				)
			}
		} else {
			if !types.Comparable(itemType) {
				rep.Report(
					call.Pos(),
					fmt.Sprintf("implement func (%s) Equal(%s) bool, use comparable fields, or pass pointer items", ts, ts),
					"ui.%s item type %s is not comparable and has no Equal(%s) bool method, falling back to reflect.DeepEqual on every update",
					fnName, ts, ts,
				)
			} else if facts.ContainsInterface(itemType, nil) {
				rep.Report(
					call.Pos(),
					fmt.Sprintf("implement func (%s) Equal(%s) bool or replace interface fields with concrete comparable types", ts, ts),
					"ui.%s item type %s contains an interface and has no Equal(%s) bool method, forcing guarded equality and reflect.DeepEqual fallback",
					fnName, ts, ts,
				)
			}
		}
	}

	if keyType != nil && !facts.ContainsTypeParam(keyType, nil) {
		keyPos := call.Pos()
		if len(call.Args) > 1 {
			keyPos = call.Args[1].Pos()
		}
		if _, isIface := types.Unalias(keyType).Underlying().(*types.Interface); isIface {
			ks := types.TypeString(keyType, types.RelativeTo(pass.Pkg))
			rep.Report(
				keyPos,
				"return a concrete comparable key type (such as int, int64, or string) from the key function",
				"ui.%s key type %s is an interface, triggering per-key reflection hashability checks and potential fmt.Sprintf fallback",
				fnName, ks,
			)
		} else if storeBacked && facts.IsFloatBasic(keyType) {
			ks := types.TypeString(keyType, types.RelativeTo(pass.Pkg))
			rep.Report(
				keyPos,
				"use an integer, string, or bool key type so ui.ForStore can use its contiguous flatSnap diff fast path",
				"store-backed ui.ForStore key type %s can be NaN, disabling the flatSnap diff fast path",
				ks,
			)
		}
	}
}

func checkDynamicOnKey(pass *analysis.Pass, rep *facts.Reporter, call *ast.CallExpr) {
	var keyType types.Type
	if id := facts.CalleeIdent(call.Fun); id != nil {
		if inst, ok := pass.TypesInfo.Instances[id]; ok && inst.TypeArgs != nil && inst.TypeArgs.Len() >= 1 {
			keyType = inst.TypeArgs.At(0)
		}
	}
	if keyType == nil && len(call.Args) >= 1 {
		if t := pass.TypesInfo.TypeOf(call.Args[0]); t != nil {
			if sig, ok := types.Unalias(t).Underlying().(*types.Signature); ok && sig.Results().Len() == 1 {
				keyType = sig.Results().At(0).Type()
			}
		}
	}
	if keyType == nil || facts.ContainsTypeParam(keyType, nil) {
		return
	}
	if _, isIface := types.Unalias(keyType).Underlying().(*types.Interface); isIface {
		keyPos := call.Pos()
		if len(call.Args) >= 1 {
			keyPos = call.Args[0].Pos()
		}
		ks := types.TypeString(keyType, types.RelativeTo(pass.Pkg))
		rep.Report(
			keyPos,
			"return a concrete comparable key type (such as int, int64, or string) from the key function",
			"ui.DynamicOn key type %s is an interface, triggering per-key reflection hashability checks and potential fmt.Sprintf fallback",
			ks,
		)
	}
}
