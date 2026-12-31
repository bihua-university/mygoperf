// Package mp2001 tests MP2001 (passes/rowfanout).
package mp2001

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Row struct {
	ID   int
	Name string
}

var selBg = s.Background(s.Palette.Selection)

func view() {
	items := ui.NewSignalFunc([]Row(nil), nil)
	storeItems := ui.NewStore([]Row(nil))
	selected := ui.NewSignal(0)
	isDark := ui.NewSignal(false)
	filter := ui.NewSignal("")
	pickedSlice := ui.NewSignalFunc([]int(nil), nil)
	pickedMap := ui.NewSignalFunc(map[int]bool{}, nil)
	pickedSet := ui.NewSet[int]()
	sel := ui.NewSelector(selected)

	// Positive 1: direct selected.Get() == row.ID inside For row binding.
	ui.For(items, func(r Row) int { return r.ID }, func(r Row) {
		id := r.ID
		ui.Box().Selected(func() bool {
			return selected.Get() == id // want `ui\.NewSelector\(selected\).*sel\.Is\(id\).*\(MP2001\)$`
		})
		ui.Box().Style(s.When(func() bool {
			return r.ID == selected.Get() // want `ui\.NewSelector\(selected\).*\(MP2001\)$`
		}, selBg))
		// Positive 2: slices.Contains over outer slice signal / Set.Keys() inside row binding.
		ui.Box().Checked(func() bool {
			return slices.Contains(pickedSlice.Get(), id) // want `\*ui\.Set.*set\.Has\(id\).*\(MP2001\)$`
		})
		ui.Box().Checked(func() bool {
			return slices.Contains(pickedSet.Keys(), id) // want `\*ui\.Set.*set\.Has\(id\).*\(MP2001\)$`
		})
		// Positive 3: map lookup over outer map signal inside row binding.
		ui.Box().Checked(func() bool {
			return pickedMap.Get()[id] // want `\*ui\.Set.*set\.Has\(id\).*\(MP2001\)$`
		})
		// Negative 1: using NewSelector / Set.Has.
		ui.Box().Selected(func() bool { return sel.Is(id) })
		ui.Box().Checked(func() bool { return pickedSet.Has(id) })
		// Negative 2: comparing outer signal against a constant (not row-dependent).
		ui.Box().Hidden(func() bool { return filter.Get() == "none" })
		// Negative 3: comparing bool signal or row-local signal.
		localSig := ui.NewSignal(0)
		ui.Box().Hidden(func() bool { return isDark.Get() == (r.ID == 0) })
		ui.Box().Selected(func() bool { return localSig.Get() == id })
		// Negative 4: comparing inside OnClick handler (runs once on click, not O(N) fan-out).
		ui.Button("Pick").OnClick(func() {
			if selected.Peek() == id {
				selected.Set(0)
			}
		})
	})

	// Positive 4: ui.List row recommends .Select(selected) + lr.Selected().
	ui.List(items, func(r Row) int { return r.ID }, func(r Row, lr ui.ListRow) {
		ui.Box().Selected(func() bool {
			return selected.Get() == r.ID // want `\.Select\(selected\).*lr\.Selected\(\).*\(MP2001\)$`
		})
		// Negative 5: using lr.Selected().
		ui.Box().Selected(lr.Selected)
	}).Select(selected)

	// Positive 5: ui.ForStore row binding comparing outer signal against row key.
	ui.ForStore(storeItems, func(r Row) int { return r.ID }, func(row *ui.Store[Row]) {
		id := row.Peek().ID
		ui.Box().Selected(func() bool {
			return selected.Get() != id // want `ui\.NewSelector\(selected\).*\(MP2001\)$`
		})
	})
}

func main() { ui.View(view) }
