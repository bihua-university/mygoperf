// Package mp3002 tests MP3002 (passes/dynamicleafread).
package mp3002

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func view() {
	mode := ui.NewSignal(0)
	title := ui.NewSignal("hello")
	busy := ui.NewSignal(false)
	bg := ui.NewSignal(s.Palette.Accent)
	count := ui.NewSignal(1)
	filter := ui.NewSignal("")
	pulse := ui.NewAnimated(1, ui.Snappy)

	// Positives: leaf-only reactive .Get() inside ui.Dynamic tears down the whole subtree.
	ui.Dynamic(func() {
		if mode.Get() == 0 {
			ui.Text(title.Get())                      // want `pass title directly to ui\.Text.*\(MP3002\)$`
			ui.Button("Save").Disabled(busy.Get())    // want `pass busy directly.*\(MP3002\)$`
			ui.Box().Style(s.Background(bg.Get()))    // want `pass bg directly to s\.Background.*\(MP3002\)$`
			ui.Text(fmt.Sprintf("n=%d", count.Get())) // want `ui\.Textf\("n=%d", count\).*\(MP3002\)$`
			ui.Box().Style(s.Scale(pulse.Get()))      // want `ui\.LivePose\(ui\.AnimatedPose\{Scale: pulse\}\).*\(MP3002\)$`
		}
	})

	// Negative 1: signal also read structurally in the same ui.Dynamic (rebuilds anyway).
	ui.Dynamic(func() {
		if filter.Get() != "" {
			ui.Text(filter.Get())
		}
	})

	// Negative 2: already passed as reactive signal / Textf / binding closure.
	ui.Dynamic(func() {
		if mode.Get() == 1 {
			ui.Text(title)
			ui.Button("Go").Disabled(busy)
			ui.Textf("n=%d", count)
			ui.Box().Style(s.Background(bg))
			ui.Text(func() string { return title.Get() })
		}
	})

	// Negative 3: inside s.Hover (constant-only wrapper cannot accept reactive args) or ui.Untrack.
	ui.Dynamic(func() {
		if mode.Get() == 2 {
			ui.Box().Style(s.Hover(s.Background(bg.Get())))
			ui.Untrack(func() struct{} {
				ui.Text(title.Get())
				return struct{}{}
			})
		}
	})
}

func main() { ui.View(view) }
