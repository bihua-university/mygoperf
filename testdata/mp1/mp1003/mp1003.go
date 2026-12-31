// Package mp1003 tests MP1003 (passes/coarsestoreread).
package mp1003

import (
	"github.com/egoist/mygo/ui"
)

type Todo struct {
	ID    int
	Title string
	Done  bool
}

type Model struct {
	Title string
	Count int
	Todos []Todo
}

func todoID(t Todo) int { return t.ID }

func view() {
	root := ui.NewStore(Model{})
	todos := root.Field(func(m *Model) *[]Todo { return &m.Todos })
	flatSt := ui.NewStore(Todo{})

	// Positive 1: reading flat field via root.Get().Title on cmpDeep store in a binding.
	ui.Text(func() string {
		return root.Get().Title // want `root\.Field.*Title.*\(MP1003\)$`
	})
	ui.Show(func() bool {
		return root.Get().Count > 0 // want `root\.Field.*Count.*\(MP1003\)$`
	}, func() { ui.Box() })

	// Negative 1: reading non-flat slice field via root.Get().Todos (Memo over slice is fine).
	_ = ui.NewMemo(func() int { return len(root.Get().Todos) })

	// Negative 2: flat store (Todo) already compares with ==.
	ui.Text(func() string { return flatSt.Get().Title })

	// Negative 3: using Field / Select properly.
	titleField := root.Field(func(m *Model) *string { return &m.Title })
	ui.Text(titleField.Get)
	ui.Text(root.Select(func(m *Model) string { return m.Title }))

	// Positive 2: ForStore given a filtering closure reading todos.Get() instead of ui.Pick.
	ui.ForStore(func() []Todo { // want `derived from todos.*ui\.Pick.*\(MP1003\)$`
		var out []Todo
		for _, t := range todos.Get() {
			if !t.Done {
				out = append(out, t)
			}
		}
		return out
	}, todoID, func(row *ui.Store[Todo]) {
		ui.Box()
	})

	// Positive 3: ForStore given a closure reading root.Get().Todos.
	ui.ForStore(func() []Todo { // want `derived from root.*ui\.Pick.*\(MP1003\)$`
		return root.Get().Todos
	}, todoID, func(row *ui.Store[Todo]) {
		ui.Box()
	})

	// Positive 4: ForStore given a memo derived from todos.SelectFunc.
	filtered := todos.SelectFunc(func(ts *[]Todo) []Todo { return *ts }, nil)
	ui.ForStore(filtered, todoID, func(row *ui.Store[Todo]) { // want `derived from todos.*ui\.Pick.*\(MP1003\)$`
		ui.Box()
	})

	// Negative 4: store-backed ForStore using *Store[[]Todo] or ui.Pick.
	ui.ForStore(todos, todoID, func(row *ui.Store[Todo]) {
		ui.Box()
	})
	picked := ui.Pick(todos, func(list []Todo) []int {
		var ix []int
		for i, t := range list {
			if !t.Done {
				ix = append(ix, i)
			}
		}
		return ix
	})
	ui.ForStore(picked, todoID, func(row *ui.Store[Todo]) {
		ui.Box()
	})

	// Negative 5: ForStore over plain signal (not a store).
	sigTodos := ui.NewSignalFunc([]Todo(nil), nil)
	ui.ForStore(func() []Todo { return sigTodos.Get() }, todoID, func(row *ui.Store[Todo]) {
		ui.Box()
	})
}

func main() { ui.View(view) }
