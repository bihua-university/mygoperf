// Package mp2000 tests MP2000 (passes/collectiontypes).
package mp2000

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
)

type ComparableItem struct {
	ID   int
	Name string
}

type SliceItem struct {
	ID   int
	Tags []string
}

type MapItem struct {
	ID   int
	Meta map[string]string
}

type FuncItem struct {
	ID int
	Fn func()
}

type IfaceItem struct {
	ID   int
	Data any
}

type EqItem struct {
	ID   int
	Tags []string
}

func (a EqItem) Equal(b EqItem) bool {
	return a.ID == b.ID && slices.Equal(a.Tags, b.Tags)
}

type PtrEqItem struct {
	ID   int
	Tags []string
}

func (a *PtrEqItem) Equal(b PtrEqItem) bool {
	return a.ID == b.ID && slices.Equal(a.Tags, b.Tags)
}

type PtrFieldItem struct {
	ID   int
	Next *int
}

type EqIface interface {
	ID() int
	Equal(EqIface) bool
}

type GenericFnItem[T any] struct {
	ID int
	Fn func(T)
}

type GenericIfaceItem[T any] struct {
	ID int
	V  interface{ Get() T }
}

type keyStringer struct{ s string }

func (k keyStringer) String() string { return k.s }

func genericHelper[T any, K comparable](items *ui.Signal[[]T], key func(T) K, row func(T)) {
	ui.For(items, key, row)
}

func genericFnHelper[T any](items *ui.Signal[[]GenericFnItem[T]], row func(GenericFnItem[T])) {
	ui.For(items, func(x GenericFnItem[T]) int { return x.ID }, row)
}

func genericIfaceHelper[T any](items *ui.Signal[[]GenericIfaceItem[T]], row func(GenericIfaceItem[T])) {
	ui.For(items, func(x GenericIfaceItem[T]) int { return x.ID }, row)
}

func view() {
	comp := ui.NewSignalFunc([]ComparableItem(nil), nil)
	sliceItems := ui.NewSignalFunc([]SliceItem(nil), nil)
	mapItems := ui.NewStore([]MapItem(nil))
	funcItems := ui.NewSignalFunc([]FuncItem(nil), nil)
	ifaceItems := ui.NewSignalFunc([]IfaceItem(nil), nil)
	eqIfaceItems := ui.NewSignalFunc([]EqIface(nil), nil)
	ptrSliceStore := ui.NewStore([]*SliceItem(nil))
	ptrFieldStore := ui.NewStore([]PtrFieldItem(nil))
	ptrFlatStore := ui.NewStore([]*ComparableItem(nil))
	eqItems := ui.NewSignalFunc([]EqItem(nil), nil)
	ptrEqItems := ui.NewStore([]PtrEqItem(nil))
	ptrItems := ui.NewSignalFunc([]*SliceItem(nil), nil)
	genFnItems := ui.NewSignalFunc([]GenericFnItem[int](nil), nil)
	genIfaceItems := ui.NewSignalFunc([]GenericIfaceItem[int](nil), nil)

	// Positives: non-comparable / interface item types without Equal.
	ui.For(sliceItems, func(x SliceItem) int { return x.ID }, func(x SliceItem) { // want `SliceItem is not comparable.*Equal.*\(MP2000\)$`
		ui.Text(fmt.Sprint(x.ID))
	})
	ui.ForStore(mapItems, func(x MapItem) int { return x.ID }, func(x *ui.Store[MapItem]) { // want `store-backed ui\.ForStore.*MapItem is not comparable.*cmpDeep.*\(MP2000\)$`
		ui.Box()
	})
	ui.List(funcItems, func(x FuncItem) int { return x.ID }, func(x FuncItem, _ ui.ListRow) { // want `FuncItem is not comparable.*Equal.*\(MP2000\)$`
		ui.Box()
	})
	ui.For(ifaceItems, func(x IfaceItem) int { return x.ID }, func(x IfaceItem) { // want `IfaceItem contains an interface.*Equal.*\(MP2000\)$`
		ui.Box()
	})
	// Interface item declaring Equal(T) bool still fails (*T)(nil) assertion at runtime.
	ui.For(eqIfaceItems, func(x EqIface) int { return x.ID() }, func(x EqIface) { // want `EqIface contains an interface.*\(MP2000\)$`
		ui.Box()
	})
	// Store-backed ForStore with *SliceItem or pointer-field struct forces cmpDeep.
	ui.ForStore(ptrSliceStore, func(x *SliceItem) int { return x.ID }, func(x *ui.Store[*SliceItem]) { // want `\*SliceItem points to a non-flat type.*cmpDeep.*\(MP2000\)$`
		ui.Box()
	})
	ui.ForStore(ptrFieldStore, func(x PtrFieldItem) int { return x.ID }, func(x *ui.Store[PtrFieldItem]) { // want `PtrFieldItem is not flat.*cmpDeep.*\(MP2000\)$`
		ui.Box()
	})

	// Positives: interface key types.
	ui.For(comp, func(x ComparableItem) any { return x.ID }, func(x ComparableItem) { // want `key type any is an interface.*\(MP2000\)$`
		ui.Text(x.Name)
	})
	ui.List(comp, func(x ComparableItem) fmt.Stringer { return keyStringer{x.Name} }, func(x ComparableItem, _ ui.ListRow) { // want `key type fmt\.Stringer is an interface.*\(MP2000\)$`
		ui.Text(x.Name)
	})

	// Positive: both non-comparable item AND interface key on the same call.
	ui.ForStore(mapItems, func(x MapItem) any { return x.ID }, func(x *ui.Store[MapItem]) { // want `MapItem is not comparable.*\(MP2000\)$` `key type any is an interface.*\(MP2000\)$`
		ui.Box()
	})

	// Positives: other virtualized collections, DynamicOn interface keys, and float keys.
	cols := []ui.TableColumn{{Title: "ID"}}
	ui.Table(sliceItems, func(x SliceItem) int { return x.ID }, cols, func(x SliceItem, _ int) { // want `ui\.Table item type SliceItem is not comparable.*\(MP2000\)$`
		ui.Box()
	})
	ui.Tree(sliceItems, func(x SliceItem) int { return x.ID }, func(x SliceItem) []SliceItem { return nil }, func(x SliceItem, _ ui.TreeRow) { // want `ui\.Tree item type SliceItem is not comparable.*\(MP2000\)$`
		ui.Box()
	})
	ui.TreeBase(sliceItems, func(x SliceItem) int { return x.ID }, func(x SliceItem) []SliceItem { return nil }, func(x SliceItem, _ ui.TreeRow) { // want `ui\.TreeBase item type SliceItem is not comparable.*\(MP2000\)$`
		ui.Box()
	})
	ui.OutlineTable(sliceItems, func(x SliceItem) int { return x.ID }, func(x SliceItem) []SliceItem { return nil }, cols, func(x SliceItem, _ int) { // want `ui\.OutlineTable item type SliceItem is not comparable.*\(MP2000\)$`
		ui.Box()
	})
	ui.GridView(sliceItems, func(x SliceItem) any { return x.ID }, func(x SliceItem, _ ui.ListRow) { // want `ui\.GridView item type SliceItem is not comparable.*\(MP2000\)$` `ui\.GridView key type any is an interface.*\(MP2000\)$`
		ui.Box()
	})
	anyKey := ui.NewSignal[any](1)
	ui.DynamicOn(anyKey.Get, func(k any) { // want `ui\.DynamicOn key type any is an interface.*\(MP2000\)$`
		ui.Box()
	})
	compStore := ui.NewStore([]ComparableItem(nil))
	ui.ForStore(compStore, func(x ComparableItem) float64 { return float64(x.ID) }, func(x *ui.Store[ComparableItem]) { // want `key type float64 can be NaN.*\(MP2000\)$`
		ui.Box()
	})

	// Negatives: comparable structs, types with Equal(T) bool, pointer items, generic helpers.
	ui.For(comp, func(x ComparableItem) int { return x.ID }, func(x ComparableItem) {
		ui.Text(x.Name)
	})
	ui.For(eqItems, func(x EqItem) int { return x.ID }, func(x EqItem) {
		ui.Box()
	})
	ui.ForStore(ptrEqItems, func(x PtrEqItem) int { return x.ID }, func(x *ui.Store[PtrEqItem]) {
		ui.Box()
	})
	ui.ForStore(ptrFlatStore, func(x *ComparableItem) int { return x.ID }, func(x *ui.Store[*ComparableItem]) {
		ui.Box()
	})
	ui.List(ptrItems, func(x *SliceItem) int { return x.ID }, func(x *SliceItem, _ ui.ListRow) {
		ui.Box()
	})
	genericHelper(comp, func(x ComparableItem) int { return x.ID }, func(x ComparableItem) {
		ui.Text(x.Name)
	})
	genericFnHelper(genFnItems, func(x GenericFnItem[int]) { ui.Box() })
	genericIfaceHelper(genIfaceItems, func(x GenericIfaceItem[int]) { ui.Box() })
}

func main() { ui.View(view) }
