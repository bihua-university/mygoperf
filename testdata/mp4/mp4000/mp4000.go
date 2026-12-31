// Package mp4000 tests MP4000 (passes/dynamicstaticstyle).
package mp4000

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	baseCard    = s.Of(s.Padding(12), s.Radius(8))
	activeStyle = s.Of(s.Background(s.Palette.Accent))
	idleStyle   = s.Of(s.Background(s.Palette.Surface))
)

func dynBundle(on bool) s.Attr {
	if on {
		return activeStyle
	}
	return idleStyle
}

func view() {
	on := ui.NewSignal(false)
	w := ui.NewSignal(s.Px(100))
	op := ui.NewSignal[float32](1)
	bg := ui.NewSignal(s.Palette.Accent)
	attrSig := ui.NewSignal(baseCard)

	// Positive 1: style.Of with only constant attributes.
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(s.Padding(12), s.Radius(8)) // want `only constant attributes.*package var.*\(MP4000\)$`
	}))

	// Positive 2: all-constant style.Of inside a conditional branch.
	ui.Box().Style(s.Dynamic(func() s.Attr {
		if on.Get() {
			return s.Of(s.Padding(12), s.Background(s.Palette.Accent)) // want `only constant attributes.*package var.*\(MP4000\)$`
		}
		return idleStyle
	}))

	// Positive 2b: nested all-constant style.Of after dynamic bundle suggests hoisting to a package var (not .Style).
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(dynBundle(on.Get()), s.Of(s.Radius(8), s.Padding(4))) // want `hoist this style\.Of\(\.\.\.\) bundle to a package var \(MP4000\)$`
	}))

	// Positive 3: unconditional style.Of with hoistable static bundle before dynamic attr.
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(baseCard, s.Opacity(op.Get())) // want `rebuilds constant style attribute.*baseCard.*\(MP4000\)$`
	}))

	// Positive 4: unconditional style.Of with distinct static single-prop attr after dynamic single-prop attr.
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(s.Width(w.Get()), s.Padding(8)) // want `rebuilds constant style attribute.*s\.Padding\(8\).*\(MP4000\)$`
	}))

	// Positive 5: style.Dynamic returning a single constant attribute with no reactive reads.
	ui.Box().Style(s.Dynamic(func() s.Attr { // want `constant style attribute with no reactive reads.*\(MP4000\)$`
		return s.Padding(12)
	}))

	// Negative 1: switching pre-built package vars.
	ui.Box().Style(s.Dynamic(func() s.Attr {
		if on.Get() {
			return activeStyle
		}
		return idleStyle
	}))

	// Negative 2: all style.Of arguments are dynamic.
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(s.Width(w.Get()), s.Background(bg.Get()))
	}))

	// Negative 3 for MP4000 (single dynamic attribute; handled by MP4002).
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.TextColor(bg.Get())
	}))

	// Negative 3b: multi-arg reactive style attribute cannot bypass style.Dynamic.
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Padding(op.Get(), 8)
	}))

	// Negative 4: mixed style.Of inside conditional branch (cannot hoist static attr to .Style).
	ui.Box().Style(s.Dynamic(func() s.Attr {
		if on.Get() {
			return s.Of(s.Padding(12), s.Background(bg.Get()))
		}
		return s.Padding(4)
	}))

	// Negative 5: static attr after opaque dynamic bundle (including nested style.Of).
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(dynBundle(on.Get()), s.Padding(8))
	}))
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(dynBundle(on.Get()), s.Of(s.Radius(8), s.Opacity(op.Get())))
	}))

	// Negative 6: overlapping style shorthands must NOT suggest hoisting later static override.
	padVal := ui.NewSignal[float32](12)
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(s.Padding(padVal.Get()), s.PaddingTop(8))
	}))
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(s.Size(w.Get(), 10), s.Width(20))
	}))
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(s.Translate(padVal.Get(), 0), s.X(5))
	}))

	// Negative 7: pointer deref, address-taken var, or slice indexing/slicing is not provably static.
	var pval float32 = 8
	ptr := &pval
	widths := []float32{10}
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(s.Width(*ptr), s.Opacity(op.Get()))
	}))
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(s.Width(pval), s.Opacity(op.Get()))
	}))
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(s.Width(widths[0]), s.Opacity(op.Get()))
	}))

	// Negative 8: passing a signal directly to style.Dynamic.
	ui.Box().Style(s.Dynamic(attrSig))
}

func main() { ui.View(view) }
