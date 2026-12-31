// Package mygoperf provides Staticcheck-style static performance analyzers
// (MP1000–MP5001) for MyGo native UI applications, built on
// [golang.org/x/tools/go/analysis].
//
// Each check lives in its own descriptive package under passes/ with a stable
// Staticcheck-style check ID (MP1xxx–MP5xxx) as both Analyzer.Name and
// Diagnostic.Category. Shared prerequisite passes (inspect, typeindex, uiroles,
// mutated, storeorigins, uiscopes, lightdark) are declared via Analyzer.Requires
// and execute once per package in DAG order.
//
// # Checks
//
// MP1 - Store and reactive state:
//   - MP1000 (passes/forstoreupdate): O(N) outer Store.Update/Set inside store-backed ui.ForStore row handlers
//   - MP1001 (passes/reactivescopeleak): unowned or per-run reactive subscriptions, frame loops, and derived stores
//   - MP1002 (passes/loopstoreupdate): invariant Store.Update/Set and ui.Flush calls directly inside loops
//   - MP1003 (passes/coarsestoreread): flat-field reads via Store.Get() on non-flat stores and store-derived ForStore closures
//
// MP2 - Collections and virtualization:
//   - MP2000 (passes/collectiontypes): non-flat/non-comparable collection item types without Equal and interface/float keys
//   - MP2001 (passes/rowfanout): O(N) selection and membership comparisons inside collection row bindings
//   - MP2002 (passes/virtualscroll): virtualized collections nested inside unbounded scrolling containers
//
// MP3 - Dynamic subtrees and text:
//   - MP3000 (passes/textfmtclosure): ui.Text closures wrapping fmt.Sprintf/fmt.Sprint over reactive values
//   - MP3001 (passes/dynamicloop): element-creating loops inside ui.Dynamic
//   - MP3002 (passes/dynamicleafread): leaf-only reactive .Get() calls directly inside ui.Dynamic
//
// MP4 - Style and animation fast paths:
//   - MP4000 (passes/dynamicstaticstyle): constant style.Of bundles or static attributes rebuilt inside style.Dynamic
//   - MP4001 (passes/hotstylealloc): pointer-identity style objects and constant state/Of bundles in hot scopes
//   - MP4002 (passes/stylefastpath): style bindings bypassing LivePose, LiveOpacity, single-unit bindings, or style.When
//
// MP5 - Resources, painting, and binary size:
//   - MP5000 (passes/hotresourcealloc): style.LightDark pool allocations, uncached ui.Shape, and media decoders in hot scopes
//   - MP5001 (passes/reflectbinarysize): reflect.Type/Value Method/MethodByName and text/html/template imports in UI packages
package mygoperf
