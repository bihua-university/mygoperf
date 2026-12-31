// Package mp1001 tests MP1001 (passes/reactivescopeleak).
package mp1001

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Model struct {
	Title string
	Count int
}

func view() {
	st := ui.NewStore(Model{})
	n := ui.NewSignal(0)
	titleField := st.Field(func(m *Model) *string { return &m.Title })
	countSel := st.Select(func(m *Model) int { return m.Count })
	sel := ui.NewSelector(n)
	_ = titleField
	_ = countSel
	_ = sel

	// Positives in roleHandler (OnClick): no owner -> OnCleanup is a no-op!
	ui.Button("Leak").OnClick(func() {
		_ = st.Field(func(m *Model) *string { return &m.Title })                                                                      // want `permanently leaking a child store.*\(MP1001\)$`
		_ = st.Select(func(m *Model) int { return m.Count })                                                                          // want `unowned memo.*\(MP1001\)$`
		ui.Effect(func() { _ = n.Get() })                                                                                             // want `ui\.Effect.*no reactive owner.*\(MP1001\)$`
		ui.Watch(n.Get, func(v, _ int) {})                                                                                            // want `ui\.Watch.*no reactive owner.*\(MP1001\)$`
		_ = ui.NewSelector(n)                                                                                                         // want `ui\.NewSelector.*no reactive owner.*\(MP1001\)$`
		ui.AfterFrame(func() {})                                                                                                      // want `ui\.AfterFrame.*no reactive owner.*\(MP1001\)$`
		_ = ui.Loop(time.Second, ui.Linear)                                                                                           // want `ui\.Loop.*no reactive owner.*\(MP1001\)$`
		_ = ui.Spring(func() float32 { return float32(n.Get()) })                                                                     // want `ui\.Spring.*no reactive owner.*\(MP1001\)$`
		_ = ui.Keyframes([]ui.Keyframe{{At: 0, Value: 0}, {At: time.Second, Value: 1}}, ui.KeyframeOptions{Repeat: ui.RepeatForever}) // want `RepeatForever.*no reactive owner.*\(MP1001\)$`
		ui.OnFrame(func(ui.Frame) bool { return true })                                                                               // want `discards the returned \*ui\.FrameLoop.*\(MP1001\)$`

		// Negatives in roleHandler: plain data signals/stores, finite keyframes, stored FrameLoop.
		_ = ui.NewSignal(1)
		_ = ui.NewStore(Model{})
		_ = ui.Keyframes([]ui.Keyframe{{At: 0, Value: 0}, {At: time.Second, Value: 1}})
		loop := ui.OnFrame(func(ui.Frame) bool { return false })
		loop.Stop()
	})

	// Positives in roleTracked (binding): allocates new store/memo/effect on every run.
	ui.Text(func() string {
		f := st.Field(func(m *Model) *string { return &m.Title }) // want `st\.Field.*in a binding.*\(MP1001\)$`
		_ = st.Select(func(m *Model) int { return m.Count })      // want `st\.Select.*in a binding.*\(MP1001\)$`
		_ = ui.NewSelector(n)                                     // want `ui\.NewSelector in a binding.*\(MP1001\)$`
		return f.Get()
	})

	// Positives in roleDraw: no owner.
	ui.Box().Draw(func(p *ui.Painter, r ui.Rect) {
		_ = st.Field(func(m *Model) *string { return &m.Title }) // want `permanently leaking a child store.*\(MP1001\)$`
		ui.AfterFrame(func() {})                                 // want `ui\.AfterFrame.*no reactive owner.*\(MP1001\)$`
	})

	// Negative in roleDynamic: Dynamic creates a fresh owned scope per run.
	ui.Dynamic(func() {
		if n.Get() > 0 {
			m := st.Select(func(m *Model) int { return m.Count })
			ui.Textf("%d", m)
		}
	})

	_ = s.Padding(4)
}

func main() { ui.View(view) }
