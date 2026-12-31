// Package mp2002 tests MP2002 (passes/virtualscroll).
package mp2002

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Entry struct{ ID int }

func entryKey(e Entry) int { return e.ID }

func view() {
	items := ui.NewSignalFunc([]Entry(nil), nil)
	cols := []ui.TableColumn{{Title: "ID"}}

	// Positive 1: List directly inside ScrollView.
	ui.ScrollView().Children(func() {
		ui.List(items, entryKey, func(e Entry, _ ui.ListRow) { ui.Box() }) // want `ui\.List inside a scrolling container.*\(MP2002\)$`
	})

	// Positive 2: Table nested in Column inside ScrollView with unbounded Height(s.Fill).
	ui.ScrollView().Children(func() {
		ui.Column().Children(func() {
			ui.Table(items, entryKey, cols, func(e Entry, _ int) { ui.Box() }).Style(s.Height(s.Fill)) // want `ui\.Table inside a scrolling container.*\(MP2002\)$`
		})
	})

	// Positive 3: GridView inside Box with s.Overflow(s.Scroll).
	ui.Box().Style(s.Overflow(s.Scroll)).Children(func() {
		ui.GridView(items, entryKey, func(e Entry, _ ui.ListRow) { ui.Box() }) // want `ui\.GridView inside a scrolling container.*\(MP2002\)$`
	})

	// Positive 4: ScrollView bound to local var.
	sv := ui.ScrollView()
	sv.Children(func() {
		ui.Tree(items, entryKey, func(Entry) []Entry { return nil }, func(e Entry, _ ui.TreeRow) { ui.Box() }) // want `ui\.Tree inside a scrolling container.*\(MP2002\)$`
	})

	// Negative 1: List with explicit concrete Height inside ScrollView.
	ui.ScrollView().Children(func() {
		ui.List(items, entryKey, func(e Entry, _ ui.ListRow) { ui.Box() }).Style(s.Height(300))
	})

	// Negative 2: List with MadeWhileShown inside ScrollView.
	ui.ScrollView().Children(func() {
		ui.List(items, entryKey, func(e Entry, _ ui.ListRow) { ui.Box() }).MadeWhileShown(func(Entry) bool { return true })
	})

	// Negative 3: List bound to var with explicit Height on next line.
	ui.ScrollView().Children(func() {
		l := ui.List(items, entryKey, func(e Entry, _ ui.ListRow) { ui.Box() })
		l.Style(s.MaxHeight(400))
	})

	// Negative 4: Intermediate height-bounded container inside ScrollView.
	ui.ScrollView().Children(func() {
		ui.Box().Style(s.Height(250)).Children(func() {
			ui.List(items, entryKey, func(e Entry, _ ui.ListRow) { ui.Box() })
		})
	})

	// Negative 5: List inside a normal Column (not a ScrollView).
	ui.Column().Style(s.Grow(1)).Children(func() {
		ui.List(items, entryKey, func(e Entry, _ ui.ListRow) { ui.Box() }).Style(s.Grow(1))
	})
}

func main() { ui.View(view) }
