# mygoperf

Static performance linter (`MP1000`–`MP5001`) for [MyGo](https://github.com/egoist/mygo) native UI applications, built with [`golang.org/x/tools/go/analysis`](https://pkg.go.dev/golang.org/x/tools/go/analysis) and check IDs modeled after [Staticcheck](https://staticcheck.dev/docs/checks/).

## Installation

```sh
go install github.com/bihua-university/mygoperf/cmd/mygoperf@latest
```

## Usage

Run directly across a module or package pattern:

```sh
mygoperf ./...
```

Or integrate with `go vet` via `-vettool` (`multichecker` automatically dispatches to `unitchecker`):

```sh
go vet -vettool=$(which mygoperf) ./...
```

Enable/disable individual checks by check ID or emit JSON:

```sh
mygoperf -json ./...
mygoperf -MP4001=false ./...
```

Or embed `mygoperf.Suite`, a category slice (`mygoperf.MP1`..`mygoperf.MP5`), or any individual analyzer (`mygoperf.MP1000` or `passes/forstoreupdate.Analyzer`) in your own `go/analysis` driver.

## Architecture

- Shared prerequisite passes (`inspect.Analyzer`, `typeindex.Analyzer`, `facts.RolesAnalyzer`, `facts.MutatedAnalyzer`, `facts.StoreOriginsAnalyzer`, `facts.ScopesAnalyzer`, `facts.LightDarkAnalyzer`) are declared via `Analyzer.Requires` and executed once per package in DAG order.
- Each check lives in a descriptive `passes/<name>` package exporting `Analyzer` (`*analysis.Analyzer`, with `Name` set to its check ID such as `MP1000`) and `Code`.
- Root package `mygoperf` exports `Suite`, category slices (`MP1`–`MP5`), `ByCode`, and check variables (`MP1000`–`MP5001`).

## Checks

### MP1 — Store and reactive state

| Check | Package | Summary |
| --- | --- | --- |
| <a id="MP1000"></a>`MP1000` | `passes/forstoreupdate` | O(N) outer `Store.Update`/`Set` inside store-backed `ui.ForStore` row handlers |
| <a id="MP1001"></a>`MP1001` | `passes/reactivescopeleak` | Unowned or per-run reactive subscriptions, frame loops, and derived stores |
| <a id="MP1002"></a>`MP1002` | `passes/loopstoreupdate` | Invariant `Store.Update`/`Set` and `ui.Flush` calls directly inside loops |
| <a id="MP1003"></a>`MP1003` | `passes/coarsestoreread` | Flat-field reads via `Store.Get()` on non-flat stores and store-derived `ui.ForStore` closures |

### MP2 — Collections and virtualization

| Check | Package | Summary |
| --- | --- | --- |
| <a id="MP2000"></a>`MP2000` | `passes/collectiontypes` | Non-flat/non-comparable collection item types without `Equal(T) bool` and interface/float keys |
| <a id="MP2001"></a>`MP2001` | `passes/rowfanout` | O(N) selection and membership comparisons inside collection row bindings |
| <a id="MP2002"></a>`MP2002` | `passes/virtualscroll` | Virtualized collections nested inside unbounded scrolling containers |

### MP3 — Dynamic subtrees and text

| Check | Package | Summary |
| --- | --- | --- |
| <a id="MP3000"></a>`MP3000` | `passes/textfmtclosure` | `ui.Text` closures wrapping `fmt.Sprintf`/`fmt.Sprint` over reactive values |
| <a id="MP3001"></a>`MP3001` | `passes/dynamicloop` | Element-creating loops inside `ui.Dynamic` |
| <a id="MP3002"></a>`MP3002` | `passes/dynamicleafread` | Leaf-only reactive `.Get()` calls directly inside `ui.Dynamic` |

### MP4 — Style and animation fast paths

| Check | Package | Summary |
| --- | --- | --- |
| <a id="MP4000"></a>`MP4000` | `passes/dynamicstaticstyle` | Constant `style.Of` bundles or static attributes rebuilt inside `style.Dynamic` |
| <a id="MP4001"></a>`MP4001` | `passes/hotstylealloc` | Pointer-identity style objects, pure style helpers, and constant state/`Of` bundles in hot scopes |
| <a id="MP4002"></a>`MP4002` | `passes/stylefastpath` | Style bindings bypassing `LivePose`, `LiveOpacity`, single-unit bindings, or `style.When` |

### MP5 — Resources, painting, and binary size

| Check | Package | Summary |
| --- | --- | --- |
| <a id="MP5000"></a>`MP5000` | `passes/hotresourcealloc` | `style.LightDark` pool allocations, uncached `ui.Shape`, and media decoders in hot scopes |
| <a id="MP5001"></a>`MP5001` | `passes/reflectbinarysize` | `reflect.Type`/`Value` `Method`/`MethodByName` and `text/html/template` imports in UI packages |
