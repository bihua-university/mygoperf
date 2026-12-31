// Package mp3001 tests MP3001 (passes/dynamicloop).
package mp3001

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func makeRow(label string) {
	ui.Text(label)
}

var dynItems = ui.NewSignalFunc([]string{"a", "b"}, nil)

func renderDynList() {
	for _, x := range dynItems.Get() { // want `range loop creating UI elements inside ui\.Dynamic.*\(MP3001\)$`
		ui.Text(x)
	}
}

func view() {
	items := ui.NewSignalFunc([]string{"a", "b"}, nil)
	nums := ui.NewSignalFunc([]int{1, 2, 3}, nil)
	count := ui.NewSignal(3)
	on := ui.NewSignal(true)

	// Positive 1: range loop creating elements directly in ui.Dynamic.
	ui.Dynamic(func() {
		for _, x := range items.Get() { // want `range loop creating UI elements inside ui\.Dynamic.*ui\.For.*\(MP3001\)$`
			ui.Text(x)
		}
	})

	// Positive 2: for loop creating elements in ui.Dynamic.
	ui.Dynamic(func() {
		for i := 0; i < count.Get(); i++ { // want `loop creating UI elements inside ui\.Dynamic.*ui\.For.*\(MP3001\)$`
			ui.Box()
		}
	})

	// Positive 3: loop inside .Children calling a helper that creates elements.
	ui.Dynamic(func() {
		list := items.Get()
		ui.Column().Children(func() {
			for _, x := range list { // want `range loop creating UI elements inside ui\.Dynamic.*\(MP3001\)$`
				makeRow(x)
			}
		})
	})

	// Positive 4: named function passed to ui.Dynamic.
	ui.Dynamic(renderDynList)

	// Negative 1: conditional branching with no loop.
	ui.Dynamic(func() {
		if on.Get() {
			ui.Text("yes")
		} else {
			ui.Text("no")
		}
	})

	// Negative 2: loop computing data (no UI elements created in loop).
	ui.Dynamic(func() {
		sum := 0
		for _, n := range nums.Get() {
			sum += n
		}
		ui.Textf("%d", sum)
	})

	// Negative 3: loop inside Draw callback (painting, not creating elements).
	ui.Dynamic(func() {
		n := count.Get()
		ui.Box().Draw(func(p *ui.Painter, r ui.Rect) {
			for i := range n {
				p.Line(0, float32(i), 10, float32(i), 1, s.RGB(0, 0, 0))
			}
		})
	})

	// Negative 4: loop inside OnClick event handler.
	ui.Dynamic(func() {
		n := count.Get()
		ui.Button("Go").OnClick(func() {
			for i := range n {
				_ = i
			}
		})
	})

	// Negative 5: ui.DynamicOn explicitly keys full rebuilds.
	ui.DynamicOn(count.Get, func(n int) {
		for range n {
			ui.Box()
		}
	})

	// Negative 6: ui.For is the right primitive, and loops inside a keyed row
	// callback inside ui.Dynamic are not flagged by MP3001.
	ui.For(items, func(v string) string { return v }, func(v string) {
		ui.Text(v)
	})
	ui.Dynamic(func() {
		if on.Get() {
			ui.For(items, func(v string) string { return v }, func(v string) {
				for range 2 {
					ui.Text(v)
				}
			})
			ui.For(items, func(v string) string { return v }, (func(v string) {
				for range 2 {
					ui.Text(v)
				}
			}))
			ui.Table(items, func(v string) string { return v }, []ui.TableColumn{{Title: "A"}}, func(v string, _ int) {
				for range 2 {
					ui.Text(v)
				}
			})
			ui.Tree(items, func(v string) string { return v }, func(string) []string { return nil }, func(v string, _ ui.TreeRow) {
				for range 2 {
					ui.Text(v)
				}
			})
			ui.GridView(items, func(v string) string { return v }, func(v string, _ ui.ListRow) {
				for range 2 {
					ui.Text(v)
				}
			})
		}
	})
}

func main() { ui.View(view) }
