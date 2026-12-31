// Package mp4002 tests MP4002 (passes/stylefastpath).
package mp4002

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	badgeActive = s.Of(s.Background(s.Palette.Accent))
	cardBase    = s.Of(s.Width(40), s.Height(40))
)

func view() {
	x := ui.NewAnimated(0, ui.Snappy)
	fade := ui.NewAnimated(1, ui.Animation{Duration: 150 * time.Millisecond})
	turn := ui.Loop(time.Second, ui.Linear)
	on := ui.NewSignal(false)
	w := ui.NewSignal(s.Px(100))
	bg := ui.NewSignal(s.Palette.Accent)
	pad := ui.NewSignal[float32](8)

	// Positives 1: direct s.X/s.Opacity/s.Rotate with *ui.Animated.
	ui.Box().Style(s.X(x.Get))                                           // want `ui\.LivePose\(ui\.AnimatedPose\{X: x\}\).*\(MP4002\)$`
	ui.Box().Style(s.Opacity(fade.Get))                                  // want `ui\.LiveOpacity\(fade\).*\(MP4002\)$`
	ui.Box().Style(s.Rotate(func() float32 { return turn.Get() * 360 })) // want `ui\.LivePose\(func\(\) s\.Transform.*\(MP4002\)$`

	// Positives 2: style.Dynamic over *ui.Animated pose/opacity.
	ui.Box().Style(s.Dynamic(func() s.Attr { // want `ui\.LivePose\(ui\.AnimatedPose\{Scale: x\}\).*\(MP4002\)$`
		return s.Scale(x.Get())
	}))
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(
			s.Width(w.Get()),
			s.Rotate(turn.Get()*360), // want `ui\.LivePose\(func\(\) s\.Transform.*\(MP4002\)$`
		)
	}))

	// Positives 3: style.Dynamic wrapping single reactive property -> BindEval single-unit fast path.
	ui.Box().Style(s.Dynamic(func() s.Attr { // want `use s\.Background\(bg\) directly.*\(MP4002\)$`
		return s.Background(bg.Get())
	}))
	ui.Box().Style(s.Dynamic(func() s.Attr { // want `pass a function directly to s\.Width.*\(MP4002\)$`
		return s.Width(w.Get() + 10)
	}))

	// Positives 4: pure boolean toggle with empty s.Attr{} -> s.When.
	ui.Box().Style(s.Dynamic(func() s.Attr { // want `use s\.When\(on, badgeActive\).*\(MP4002\)$`
		if on.Get() {
			return badgeActive
		}
		return s.Attr{}
	}))
	ui.Box().Style(s.Dynamic(func() s.Attr { // want `use s\.When\(.*\(MP4002\)$`
		if !on.Get() {
			return s.Attr{}
		}
		return s.Of(s.Padding(8), s.Radius(4))
	}))

	// Negatives: already LivePose/LiveOpacity, direct reactive prop, s.When, 2-arg Padding, two non-empty branches.
	ui.Box().Style(cardBase, ui.LivePose(ui.AnimatedPose{X: x}), ui.LiveOpacity(fade))
	ui.Box().Style(s.Background(bg), s.Width(w))
	ui.Box().Style(s.When(on, badgeActive))
	ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Padding(pad.Get(), 8)
	}))
	ui.Box().Style(s.Dynamic(func() s.Attr {
		if on.Get() {
			return badgeActive
		}
		return cardBase
	}))
}

func main() { ui.View(view) }
