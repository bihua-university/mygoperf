// Package mp4001 tests MP4001 (passes/hotstylealloc).
package mp4001

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Item struct {
	ID     int
	Color  s.Color
	Active bool
}

type palette struct {
	Card  s.Color
	Hover s.Color
	Muted s.Color
}

var (
	sharedGrad  = ui.LinearGradient{From: s.Hex("#fff"), To: s.Hex("#000")}
	sharedTrans = &ui.Transition{Animation: ui.Snappy}
	sharedRow   = s.Of(s.Padding(8), s.Radius(6), s.Hover(s.Background(s.Palette.SurfaceHover)))
)

// Pure allocating style helper called with row-invariant palette.
func roundButton(p palette) s.Attr {
	return s.Of(s.Radius(999), s.Background(p.Card), s.Hover(s.Background(p.Hover)))
}

// Style helper called with row-varying bool: constant branches inside its body are still flagged.
func tileBranchStyle(active bool) s.Attr {
	if active {
		return s.Of(s.Padding(8), s.Radius(6)) // want `constant style\.Of.*row helper.*\(MP4001\)$`
	}
	return sharedRow
}

// Transitive row helpers.
func proxyNodeTile(it Item, p palette) {
	base := s.Of(s.Padding(8), s.Radius(6))  // want `constant style\.Of.*row helper.*\(MP4001\)$`
	card := s.Of(base, s.Background(p.Card)) // want `constant style\.Of.*row helper.*\(MP4001\)$`
	ui.Box().Style(
		card,
		s.Hover(s.Background(p.Hover)), // want `style\.Hover.*row helper.*\(MP4001\)$`
		s.Background(it.Color),
	).Children(func() {
		ui.Box().Style(tileBranchStyle(it.Active))
	})
}

func proxyGroupAccordionCard(it Item, p palette) {
	ui.Column().Style(
		s.Hover(s.Background(p.Hover)), // want `style\.Hover.*row helper.*\(MP4001\)$`
	).Children(func() {
		ui.Button("Run").Style(roundButton(p)) // want `style helper roundButton.*row helper.*\(MP4001\)$`
		// Multi-value color helper: bg varies across calls so bg-dependent s.Of is not falsely flagged.
		colorChip(s.Hex("#111"), "a")
		colorChip(s.Hex("#222"), "b")
	})
}

func colorChip(bg s.Color, label string) {
	ui.Box().Style(
		s.Of(s.Padding(2, 6), s.Background(bg)),
		s.Hover(s.Opacity(0.8)), // want `style\.Hover.*row helper.*\(MP4001\)$`
	).Children(func() {
		ui.Text(label)
	})
}

func exitMapRow(it Item) {
	mono := s.Of(s.FontSize(12), s.Padding(4)) // want `constant style\.Of.*row helper.*\(MP4001\)$`
	ui.Row().Style(
		s.Hover(s.Background(s.Palette.SurfaceHover)), // want `style\.Hover.*row helper.*\(MP4001\)$`
	).Children(func() {
		ui.Text("host").Style(mono)
	})
}

// Non-row helper called only outside loops/Dynamic must NOT be flagged.
func staticHeaderCard(p palette) {
	ui.Box().Style(
		s.Of(s.Padding(12), s.Radius(8)),
		s.Hover(s.Background(p.Hover)),
		roundButton(p),
	)
}

func onRowClickHelper() s.Attr {
	return s.Of(s.Padding(4), s.Radius(2))
}

func view() {
	items := ui.NewSignalFunc([]Item(nil), nil)
	on := ui.NewSignal(false)
	w := ui.NewSignal(s.Px(100))
	pal := palette{Card: s.Hex("#111"), Hover: s.Hex("#222"), Muted: s.Hex("#888")}

	staticHeaderCard(pal)

	// Positives via transitive row helpers.
	ui.For(items, func(it Item) int { return it.ID }, func(it Item) {
		proxyNodeTile(it, pal)
		proxyGroupAccordionCard(it, pal)
		exitMapRow(it)
		// Handler helper called inside OnClick must NOT propagate as a row helper.
		ui.Button("x").OnClick(func() {
			_ = onRowClickHelper()
		})
	})

	// Positives in For row callback: inline pointer-identity styles, constant s.Of, constant s.Hover.
	ui.For(items, func(it Item) int { return it.ID }, func(it Item) {
		ui.Box().Style(ui.GradientFill(ui.LinearGradient{From: s.Hex("#fff"), To: s.Hex("#000")})) // want `GradientFill.*pointer-compared.*\(MP4001\)$`
		localGrad := ui.LinearGradient{From: s.Hex("#aaa"), To: s.Hex("#bbb")}
		ui.Box().Style(ui.GradientFill(localGrad))                                                                                   // want `GradientFill.*pointer-compared.*\(MP4001\)$`
		ui.Box().Style(ui.Animate(&ui.Transition{Animation: ui.Snappy}))                                                             // want `ui\.Animate.*pointer-compared.*\(MP4001\)$`
		ui.Box().Style(s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.Hex("#000")}, s.BoxShadow{Y: 4, Blur: 8, Color: s.Hex("#000")})) // want `multi-shadow style\.Shadow.*\(MP4001\)$`
		ui.Box().Style(ui.Transforms([]s.Transform{{X: 4}, {Rotate: 10}}))                                                           // want `ui\.Transforms.*\(MP4001\)$`
		ui.Box().Style(s.Of(s.Padding(8), s.Radius(4)))                                                                              // want `constant style\.Of.*package var.*\(MP4001\)$`
		ui.Box().Style(s.Padding(4), s.Hover(s.Background(s.Palette.SurfaceHover)))                                                  // want `style\.Hover.*allocates.*\(MP4001\)$`

		// Outermost constant s.Of containing s.Hover reports ONCE (no duplicate on inner s.Hover).
		ui.Box().Style(s.Of(s.Padding(6), s.Hover(s.Opacity(0.8)))) // want `constant style\.Of.*\(MP4001\)$`

		// Negatives in For row: package vars, single shadow, row-dependent gradient/Match/Of.
		ui.Box().Style(sharedRow)
		ui.Box().Style(ui.GradientFill(sharedGrad))
		ui.Box().Style(ui.Animate(sharedTrans))
		ui.Box().Style(ui.Animate(&ui.Transition{Animation: ui.Snappy, Match: it.ID}))
		ui.Box().Style(ui.GradientFill(ui.LinearGradient{From: it.Color, To: s.Hex("#000")}))
		ui.Box().Style(s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.Hex("#000")}))
		ui.Box().Style(s.Of(s.Background(it.Color), s.Padding(4)))
	})

	// Positives inside conditional style.Dynamic (where MP4000 skips partial hoisting).
	ui.Box().Style(s.Dynamic(func() s.Attr {
		if on.Get() {
			return s.Of(
				s.Width(w.Get()),
				ui.GradientFill(ui.LinearGradient{From: s.Hex("#fff"), To: s.Hex("#000")}), // want `GradientFill.*style\.Dynamic.*\(MP4001\)$`
				s.Hover(s.Opacity(0.7)), // want `style\.Hover.*style\.Dynamic.*\(MP4001\)$`
			)
		}
		return sharedRow
	}))
}

func main() { ui.View(view) }
