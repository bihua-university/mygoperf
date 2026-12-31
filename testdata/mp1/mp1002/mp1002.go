// Package mp1002 tests MP1002 (passes/loopstoreupdate).
package mp1002

import (
	"github.com/egoist/mygo/ui"
)

type Model struct {
	Items []int
}

func view() {
	st := ui.NewStore(Model{})
	other := ui.NewStore(0)
	stores := []*ui.Store[int]{other}
	n := ui.NewSignal(0)

	ui.Button("Batch").OnClick(func() {
		// Positive 1: repeated Store.Update on invariant store inside loop.
		for i := range 10 {
			st.Update(func(m *Model) { // want `st\.Update.*inside a loop.*\(MP1002\)$`
				m.Items = append(m.Items, i)
			})
		}

		// Positive 2: Store.Set inside loop.
		for i := range 5 {
			other.Set(i) // want `other\.Set.*inside a loop.*\(MP1002\)$`
		}

		// Positive 3: ui.Flush() inside loop.
		for i := range 5 {
			n.Set(i)
			ui.Flush() // want `ui\.Flush\(\) inside a loop.*\(MP1002\)$`
		}

		// Positive 4: continue before return still loops -> must still fire.
		for i := range 5 {
			other.Set(i) // want `other\.Set.*inside a loop.*\(MP1002\)$`
			if i < 4 {
				continue
			}
			return
		}

		// Negative 1: loop INSIDE single Store.Update (fast O(K+N)).
		st.Update(func(m *Model) {
			for i := range 10 {
				m.Items = append(m.Items, i)
			}
		})

		// Negative 2: updating distinct per-iteration store.
		for _, s := range stores {
			s.Update(func(v *int) { *v++ })
		}
		for i := range stores {
			stores[i].Set(i)
		}

		// Negative 3: single-shot update followed immediately by break or return.
		for i := range 10 {
			if i == 3 {
				other.Set(i)
				break
			}
		}
		for i := range 10 {
			if i == 4 {
				other.Set(i)
				return
			}
		}

		// Negative 4: Flush after loop.
		for i := range 5 {
			n.Set(i)
		}
		ui.Flush()
	})

	// Negative 5: closure registered inside a view-body loop (does not execute per iteration).
	for i := range 3 {
		v := i
		ui.Button("Item").OnClick(func() {
			other.Set(v)
		})
	}
}

func main() { ui.View(view) }
