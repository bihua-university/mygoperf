// Package mp5000 tests MP5000 (passes/hotresourcealloc).
package mp5000

import (
	"image"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	pkgLD     = s.LightDark(s.Hex("#fff"), s.Hex("#000"))
	pkgMixed  = pkgLD.Mix(s.Hex("#2563eb"), 0.2)
	pkgSVG    = ui.MustParseSVG([]byte("<svg/>"))
	pkgPath   = ui.MustParsePath("M0 0L10 10")
	pkgImg    = image.NewRGBA(image.Rect(0, 0, 4, 4))
	pkgBitmap = ui.NewBitmap(pkgImg)
	rawSVG    = []byte("<svg/>")

	landDotShaped struct {
		size   float32
		glyphs []ui.Glyph
	}
	landDotPtrShaped struct {
		size  float32
		glyph *ui.Glyph
	}
	slicedDotShaped struct {
		size   float32
		glyphs []ui.Glyph
	}
	unguardedGlyphPtr *ui.Glyph
	earlyDotShaped    struct {
		size   float32
		glyphs []ui.Glyph
	}
	wholeDotShaped dotEntry
	glyphMapCache  = map[float32][]ui.Glyph{}
	glyphSyncCache sync.Map
	glyphSlice     []dotEntry
	lazySVG        *ui.SVG
	ungardedGlyphs []ui.Glyph
)

type dotEntry struct {
	size   float32
	glyphs []ui.Glyph
}

type drawState struct {
	showLabel    bool
	lastGlyphs   []ui.Glyph
	cachedSize   float32
	cachedGlyphs []ui.Glyph
}

// Negatives: cross-function lazy caches called from Draw must NOT trigger MP5000.
func landDot(size float32) []ui.Glyph {
	font := float32(int(size*2+0.5)) / 2
	c := &landDotShaped
	if c.size != font {
		c.glyphs = ui.Shape(".", ui.Font{Size: font})
		c.size = font
	}
	return c.glyphs
}

func landDotPtr(size float32) *ui.Glyph {
	font := float32(int(size*2+0.5)) / 2
	if c := &landDotPtrShaped; c.size != font {
		c.size, c.glyph = font, nil
		if run := ui.Shape(".", ui.Font{Size: font}); len(run) == 1 && run[0].Advance > 0 {
			c.glyph = &run[0]
		}
	}
	return landDotPtrShaped.glyph
}

func slicedDot(size float32) []ui.Glyph {
	if c := &slicedDotShaped; c.size != size {
		run := ui.Shape(".", ui.Font{Size: size})
		if len(run) > 1 {
			run = run[:1]
		}
		c.glyphs = run
		c.size = size
	}
	return slicedDotShaped.glyphs
}

func earlyReturnDot(size float32) []ui.Glyph {
	c := &earlyDotShaped
	if c.size == size && len(c.glyphs) > 0 {
		return c.glyphs
	}
	c.glyphs = ui.Shape(".", ui.Font{Size: size})
	c.size = size
	return c.glyphs
}

func wholeStructDot(size float32) []ui.Glyph {
	if wholeDotShaped.size != size {
		wholeDotShaped = dotEntry{
			size:   size,
			glyphs: ui.Shape(".", ui.Font{Size: size}),
		}
	}
	return wholeDotShaped.glyphs
}

func mapCachedDot(size float32) []ui.Glyph {
	if g, ok := glyphMapCache[size]; ok {
		return g
	}
	g := ui.Shape(".", ui.Font{Size: size})
	glyphMapCache[size] = g
	return g
}

func syncMapCachedDot(size float32) []ui.Glyph {
	if v, ok := glyphSyncCache.Load(size); ok {
		return v.([]ui.Glyph)
	}
	g := ui.Shape(".", ui.Font{Size: size})
	glyphSyncCache.Store(size, g)
	return g
}

func linearScanDot(size float32) []ui.Glyph {
	for i := range glyphSlice {
		if glyphSlice[i].size == size {
			return glyphSlice[i].glyphs
		}
	}
	g := ui.Shape(".", ui.Font{Size: size})
	glyphSlice = append(glyphSlice, dotEntry{size: size, glyphs: g})
	return g
}

func lazyCachedSVG() *ui.SVG {
	if lazySVG != nil {
		return lazySVG
	}
	sv, err := ui.ParseSVG(rawSVG)
	if err != nil {
		return nil
	}
	lazySVG = sv
	return lazySVG
}

func (st *drawState) cachedLabel(size float32) []ui.Glyph {
	if st.cachedSize != size {
		st.cachedGlyphs = ui.Shape("ok", ui.Font{Size: size})
		st.cachedSize = size
	}
	return st.cachedGlyphs
}

// Positives: uncached helpers & pseudo-guards called from Draw MUST still trigger MP5000.
func uncachedHelperDot(size float32) []ui.Glyph {
	return ui.Shape(".", ui.Font{Size: size}) // want `ui\.Shape inside a Draw.*\(MP5000\)$`
}

func unguardedGlobalDot(size float32) []ui.Glyph {
	ungardedGlyphs = ui.Shape(".", ui.Font{Size: size}) // want `ui\.Shape inside a Draw.*\(MP5000\)$`
	return ungardedGlyphs
}

func unguardedPtrDot(size float32) *ui.Glyph {
	if run := ui.Shape(".", ui.Font{Size: size}); len(run) == 1 { // want `ui\.Shape inside a Draw.*\(MP5000\)$`
		unguardedGlyphPtr = &run[0]
	}
	return unguardedGlyphPtr
}

func (st *drawState) unrelatedFieldGuard(size float32) []ui.Glyph {
	if st.showLabel {
		st.lastGlyphs = ui.Shape("label", ui.Font{Size: size}) // want `ui\.Shape inside a Draw.*\(MP5000\)$`
	}
	return st.lastGlyphs
}

func (st drawState) valueReceiverNotPersistent(size float32) []ui.Glyph {
	if st.cachedSize != size {
		st.cachedGlyphs = ui.Shape("copy", ui.Font{Size: size}) // want `ui\.Shape inside a Draw.*\(MP5000\)$`
		st.cachedSize = size
	}
	return st.cachedGlyphs
}

type RowItem struct {
	ID   int
	Data []byte
}

func view() {
	on := ui.NewSignal(false)
	items := ui.NewSignalFunc([]*RowItem(nil), nil)
	font := ui.Font{Size: 14}
	cachedGlyphs := ui.Shape("ok", font)
	var closureCached []ui.Glyph
	var closureFont float32
	st := &drawState{showLabel: true}

	// Positives in Draw: LightDark, Mix on LightDark, ui.Shape, NewBitmap, DecodeBitmap, ParseSVG, ParsePath.
	ui.Box().Draw(func(p *ui.Painter, r ui.Rect) {
		c := s.LightDark(s.Hex("#eee"), s.Hex("#111")) // want `224-entry process-wide.*\(MP5000\)$`
		m := pkgLD.Mix(s.Hex("#ff0000"), 0.5)          // want `Color\.Mix.*LightDark.*\(MP5000\)$`
		o := s.RGBA(0, 0, 0, 0.1).Over(pkgLD)          // want `Color\.Over.*LightDark.*\(MP5000\)$`
		g := ui.Shape("hello", font)                   // want `ui\.Shape inside a Draw.*\(MP5000\)$`
		bm := ui.NewBitmap(pkgImg)                     // want `ui\.NewBitmap inside a Draw.*\(MP5000\)$`
		_, _ = ui.DecodeBitmap(rawSVG)                 // want `ui\.DecodeBitmap inside a Draw.*\(MP5000\)$`
		sv := ui.MustParseSVG(rawSVG)                  // want `ui\.MustParseSVG inside a Draw.*\(MP5000\)$`
		pt := ui.MustParsePath("M0 0L5 5")             // want `ui\.MustParsePath inside a Draw.*\(MP5000\)$`
		var localTmp []ui.Glyph
		if localTmp == nil {
			localTmp = ui.Shape("ephemeral", font) // want `ui\.Shape inside a Draw.*\(MP5000\)$`
		}
		p.Fill(r, c, 0)
		p.Fill(r, m, 0)
		p.Fill(r, o, 0)
		p.Glyphs(g, 0, 10, s.Palette.Text)
		p.Glyphs(localTmp, 0, 10, s.Palette.Text)
		p.Glyphs(uncachedHelperDot(12), 0, 10, s.Palette.Text)
		p.Glyphs(unguardedGlobalDot(12), 0, 10, s.Palette.Text)
		_ = unguardedPtrDot(12)
		p.Glyphs(st.unrelatedFieldGuard(12), 0, 10, s.Palette.Text)
		p.Glyphs((*st).valueReceiverNotPersistent(12), 0, 10, s.Palette.Text)
		p.Image(bm, r, ui.Contain)
		p.Icon(sv, r, s.Palette.Text)
		p.StrokePath(pt, 1, s.Palette.Text)

		// Negatives in Draw: reusing cached resources, closure-captured lazy cache,
		// cross-function guarded caches, plain RGB Mix, Alpha on LightDark.
		if closureFont != r.W {
			closureCached = ui.Shape("dyn", ui.Font{Size: r.W})
			closureFont = r.W
		}
		p.Fill(r, pkgLD.Alpha(0.5), 0)
		p.Fill(r, pkgMixed, 0)
		p.Fill(r, s.Hex("#fff").Mix(s.Hex("#000"), 0.5), 0)
		p.Glyphs(cachedGlyphs, 0, 10, s.Palette.Text)
		p.Glyphs(closureCached, 0, 10, s.Palette.Text)
		p.Glyphs(landDot(r.W), 0, 10, s.Palette.Text)
		_ = landDotPtr(r.W)
		p.Glyphs(slicedDot(r.W), 0, 10, s.Palette.Text)
		p.Glyphs(earlyReturnDot(r.W), 0, 10, s.Palette.Text)
		p.Glyphs(wholeStructDot(r.W), 0, 10, s.Palette.Text)
		p.Glyphs(mapCachedDot(r.W), 0, 10, s.Palette.Text)
		p.Glyphs(syncMapCachedDot(r.W), 0, 10, s.Palette.Text)
		p.Glyphs(linearScanDot(r.W), 0, 10, s.Palette.Text)
		p.Glyphs(st.cachedLabel(r.W), 0, 10, s.Palette.Text)
		p.Image(pkgBitmap, r, ui.Contain)
		p.Icon(pkgSVG, r, s.Palette.Text)
		if lsv := lazyCachedSVG(); lsv != nil {
			p.Icon(lsv, r, s.Palette.Text)
		}
		p.StrokePath(pkgPath, 1, s.Palette.Text)
	})

	// Positives in reactive binding (roleTracked) and ui.Dynamic.
	ui.Box().Style(s.Background(func() s.Color {
		if on.Get() {
			return s.LightDark(s.Hex("#fff"), s.Hex("#222")) // want `224-entry process-wide.*\(MP5000\)$`
		}
		return pkgLD.MixOklab(s.Hex("#000"), 0.2) // want `Color\.MixOklab.*LightDark.*\(MP5000\)$`
	}))
	ui.Dynamic(func() {
		if on.Get() {
			ui.Icon(ui.MustParseSVG(rawSVG)) // want `ui\.MustParseSVG inside ui\.Dynamic.*\(MP5000\)$`
		}
	})

	// Positives & negatives in For row callback.
	ui.For(items, func(it *RowItem) int { return it.ID }, func(it *RowItem) {
		ui.Box().Style(s.Background(s.LightDark(s.Hex("#abc"), s.Hex("#123")))) // want `224-entry process-wide.*\(MP5000\)$`
		ui.Icon(ui.MustParseSVG(rawSVG))                                        // want `hoist ui\.MustParseSVG.*\(MP5000\)$`
		// Negative: per-item dynamic data in row callback is not flagged.
		if sv, err := ui.ParseSVG(it.Data); err == nil {
			ui.Icon(sv)
		}
	})
}

func main() { ui.View(view) }
