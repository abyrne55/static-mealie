package main

import (
	"bytes"
	"compress/zlib"
	"embed"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"

	qr "github.com/piglig/go-qr/v2"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

//go:embed fonts/*.ttf
var fontFS embed.FS

const (
	pngWidth   = 1872
	pngHeight  = 1404
	pngMargin  = 28
	pngGutter  = 40
	pngHeaderH = 104
	pngIngW    = 470

	minBodySize = 20
	maxBodySize = 44
)

// Greys are multiples of 17, i.e. exact 4-bit levels.
const (
	greyBlack = 0
	greyMid   = 136
	greyWhite = 255
)

// FontSet holds the parsed regular and bold fonts and caches faces by size.
type FontSet struct {
	regular, bold *sfnt.Font
	mu            sync.Mutex
	faces         map[faceKey]font.Face
}

type faceKey struct {
	bold bool
	size float64
}

// LoadFonts parses the embedded Liberation Sans, replacing either face with
// the TTF/OTF file at the given path when non-empty.
func LoadFonts(regularPath, boldPath string) (*FontSet, error) {
	load := func(path, embedded string) (*sfnt.Font, error) {
		var data []byte
		var err error
		if path != "" {
			data, err = os.ReadFile(path)
		} else {
			data, err = fontFS.ReadFile(embedded)
		}
		if err != nil {
			return nil, fmt.Errorf("read font: %w", err)
		}
		f, err := opentype.Parse(data)
		if err != nil {
			if path != "" {
				return nil, fmt.Errorf("parse font %s (TTF/OTF only, not .ttc): %w", path, err)
			}
			return nil, fmt.Errorf("parse embedded font %s: %w", embedded, err)
		}
		return f, nil
	}
	reg, err := load(regularPath, "fonts/LiberationSans-Regular.ttf")
	if err != nil {
		return nil, err
	}
	bold, err := load(boldPath, "fonts/LiberationSans-Bold.ttf")
	if err != nil {
		return nil, err
	}
	return &FontSet{regular: reg, bold: bold, faces: map[faceKey]font.Face{}}, nil
}

func (fs *FontSet) face(bold bool, size float64) (font.Face, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	k := faceKey{bold, size}
	if f, ok := fs.faces[k]; ok {
		return f, nil
	}
	src := fs.regular
	if bold {
		src = fs.bold
	}
	f, err := opentype.NewFace(src, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, err
	}
	fs.faces[k] = f
	return f, nil
}

var glyphFallbacks = strings.NewReplacer(
	"⅓", "1/3", "⅔", "2/3", "⅕", "1/5", "⅖", "2/5", "⅗", "3/5", "⅘", "4/5",
	"⅙", "1/6", "⅚", "5/6", "⅛", "1/8", "⅜", "3/8", "⅝", "5/8", "⅞", "7/8",
	"¼", "1/4", "½", "1/2", "¾", "3/4",
	"–", "-", "—", "-", "‘", "'", "’", "'", "“", "\"", "”", "\"", "…", "...",
	"⁄", "/", "⁰", "0", "¹", "1", "²", "2", "³", "3", "⁴", "4", "⁵", "5", "⁶", "6", "⁷", "7", "⁸", "8", "⁹", "9",
	"₀", "0", "₁", "1", "₂", "2", "₃", "3", "₄", "4", "₅", "5", "₆", "6", "₇", "7", "₈", "8", "₉", "9",
	"•", "*", " ", " ", " ", " ", "°", " deg",
)

// sanitize replaces runes the font lacks with plain-text equivalents, else "?".
func sanitize(f *sfnt.Font, s string) string {
	var buf sfnt.Buffer
	has := func(r rune) bool {
		i, err := f.GlyphIndex(&buf, r)
		return err == nil && i != 0
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x80 || r == '\n' || r == '\t' || has(r) {
			b.WriteRune(r)
			continue
		}
		if rep := glyphFallbacks.Replace(string(r)); rep != string(r) {
			ok := true
			for _, rr := range rep {
				if rr >= 0x80 && !has(rr) {
					ok = false
				}
			}
			if ok {
				b.WriteString(rep)
				continue
			}
		}
		b.WriteByte('?')
	}
	return b.String()
}

var mdInline = regexp.MustCompile("(\\*\\*|__|\\*|`)")
var mdUnderscore = regexp.MustCompile(`(^|\W)_([^_]+)_`)
var mdLink = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)

// plain strips the most common inline Markdown from Mealie text.
func plain(s string) string {
	s = mdLink.ReplaceAllString(s, "$1")
	s = mdUnderscore.ReplaceAllString(s, "$1$2")
	s = mdInline.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

// ------------------------------------------------------------------ text

type run struct {
	text string
	bold bool
	glue bool // no space before this run; it stays on the previous word's line
}

type word struct {
	x    int
	text string
	bold bool
}

type renderer struct {
	fonts *FontSet
	err   error
}

func (r *renderer) f(bold bool, size int) font.Face {
	face, err := r.fonts.face(bold, float64(size))
	if err != nil && r.err == nil {
		r.err = err
	}
	return face
}

func (r *renderer) width(face font.Face, s string) int {
	return font.MeasureString(face, s).Ceil()
}

// wrap word-wraps runs into lines of positioned words.
func (r *renderer) wrap(runs []run, size, width int) [][]word {
	var lines [][]word
	var line []word
	x := 0
	for _, ru := range runs {
		face := r.f(ru.bold, size)
		space := r.width(face, " ")
		for _, w := range strings.Fields(ru.text) {
			ww := r.width(face, w)
			gap := 0
			if len(line) > 0 && !ru.glue {
				gap = space
			}
			if len(line) > 0 && x+gap+ww > width {
				if !ru.glue {
					lines = append(lines, line)
					line, x, gap = nil, 0, 0
				} else if n := len(line) - 1; n > 0 {
					// Wrap the previous word too, so the two stay together.
					prev := line[n]
					lines = append(lines, line[:n])
					line = []word{{0, prev.text, prev.bold}}
					x = r.width(r.f(prev.bold, size), prev.text)
				}
			}
			line = append(line, word{x + gap, w, ru.bold})
			x += gap + ww
		}
	}
	if len(line) > 0 {
		lines = append(lines, line)
	}
	return lines
}

type canvas struct {
	img *image.Gray
	r   *renderer
}

func (c *canvas) rect(x0, y0, x1, y1 int, grey uint8) {
	draw.Draw(c.img, image.Rect(x0, y0, x1, y1).Intersect(c.img.Bounds()), image.NewUniform(color.Gray{grey}), image.Point{}, draw.Src)
}

func (c *canvas) outline(x0, y0, x1, y1, w int, grey uint8) {
	c.rect(x0, y0, x1, y0+w, grey)
	c.rect(x0, y1-w, x1, y1, grey)
	c.rect(x0, y0, x0+w, y1, grey)
	c.rect(x1-w, y0, x1, y1, grey)
}

func (c *canvas) text(s string, x, baseline int, bold bool, size int, grey uint8) {
	d := font.Drawer{
		Dst:  c.img,
		Src:  image.NewUniform(color.Gray{grey}),
		Face: c.r.f(bold, size),
		Dot:  fixed.P(x, baseline),
	}
	d.DrawString(s)
}

// textCentered draws s centred on (cx, cy) using the face's ascent to centre
// digits vertically.
func (c *canvas) textCentered(s string, cx, cy int, bold bool, size int, grey uint8) {
	face := c.r.f(bold, size)
	w := c.r.width(face, s)
	capH := int(float64(size) * 0.72)
	c.text(s, cx-w/2, cy+capH/2, bold, size, grey)
}

func (c *canvas) disc(cx, cy, rad int, grey uint8) {
	for y := -rad; y <= rad; y++ {
		for x := -rad; x <= rad; x++ {
			// 2x2 supersample for a soft edge.
			cov := 0
			for sy := 0; sy < 2; sy++ {
				for sx := 0; sx < 2; sx++ {
					fx := float64(x) + (float64(sx)+0.5)/2 - 0.5
					fy := float64(y) + (float64(sy)+0.5)/2 - 0.5
					if fx*fx+fy*fy <= float64(rad)*float64(rad) {
						cov++
					}
				}
			}
			if cov == 0 {
				continue
			}
			p := image.Pt(cx+x, cy+y)
			if !p.In(c.img.Bounds()) {
				continue
			}
			old := int(c.img.GrayAt(p.X, p.Y).Y)
			c.img.SetGray(p.X, p.Y, color.Gray{uint8((old*(4-cov) + int(grey)*cov) / 4)})
		}
	}
}

// QR code size targets, in pixels. Codes are kept small enough to leave room
// between them and the screen bezel, but large enough to scan on a dithered
// e-ink display.
const (
	qrMinPx    = 60 // preferred range for the drawn code's side length
	qrMaxPx    = 70
	qrMaxIntPx = 74 // largest side length tolerated for a whole-pixel scale
	qrMinPPM   = 2  // minimum average pixels per module
)

// qrLayout picks the drawn side length for a code of n modules per side. It prefers a whole-pixel scale landing in
// [qrMinPx, qrMaxPx]; failing that, it stretches the code to qrMaxPx with
// modules of uneven (floor/ceil) width, provided they average at least
// qrMinPPM pixels; failing that, it falls back to a whole-pixel scale of at
// most qrMaxIntPx. ok is false if none of these fit.
func qrLayout(n int) (size int, ok bool) {
	if s := qrMaxPx / n; s >= 1 && n*s >= qrMinPx {
		return n * s, true
	}
	if qrMaxPx >= qrMinPPM*n {
		return qrMaxPx, true
	}
	if s := qrMinPPM; n*s <= qrMaxIntPx {
		return n * s, true
	}
	return 0, false
}

// drawQR draws a QR code for text in the header's top-right corner, vertically
// centred above the header rule, and returns its width including a one-module
// quiet zone on its left.
func (c *canvas) drawQR(text string) (int, error) {
	code, err := qr.Encode(text, qr.WithECC(qr.ECCLow), qr.WithoutECCBoost())
	if err != nil {
		return 0, err
	}
	n := code.Size()
	size, ok := qrLayout(n)
	if !ok || size > pngHeaderH-6 {
		return 0, fmt.Errorf("URL too long for a scannable QR code (%d modules)", n)
	}
	x0 := pngWidth - pngMargin - size
	y0 := (pngHeaderH - 6 - size) / 2
	// Module i spans [i*size/n, (i+1)*size/n), rounded, so widths differ by
	// at most one pixel when size is not a multiple of n.
	edge := func(i int) int { return (i*size + n/2) / n }
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if code.Module(x, y) {
				c.rect(x0+edge(x), y0+edge(y), x0+edge(x+1), y0+edge(y+1), greyBlack)
			}
		}
	}
	return size + (size+n-1)/n, nil
}

func (c *canvas) lines(lines [][]word, x, y, size, lineH int, grey uint8) {
	baseline := y + int(float64(size)*0.96+0.5)
	for _, line := range lines {
		for _, w := range line {
			c.text(w.text, x+w.x, baseline, w.bold, size, grey)
		}
		baseline += lineH
	}
}

// ------------------------------------------------------------------ layout

// block is a measured, paintable piece of content.
type block struct {
	h     int
	paint func(c *canvas, x, y int)
	// trunc reshapes the block to fit in maxH, ending with an ellipsis.
	// Nil for blocks that cannot be truncated.
	trunc func(maxH int) block
}

type item struct {
	bar   string // non-empty: a section bar that must stay with the next item
	build func(r *renderer, width, size int) block
}

type placed struct {
	paint func(c *canvas, x, y int)
	x, y  int
}

// LayoutResult describes the outcome of laying out a recipe.
type LayoutResult struct {
	Size         int
	Truncated    bool
	DroppedNotes []string
	ops          []placed
}

func lineHeight(size int) int { return int(float64(size)*1.16 + 0.5) }

func (r *renderer) barBlock(text string, width, size int) block {
	h := int(float64(size)*1.35 + 0.5)
	return block{h: h, paint: func(c *canvas, x, y int) {
		c.rect(x, y, x+width, y+h, greyBlack)
		face := c.r.f(true, size)
		_ = face
		c.text(strings.ToUpper(text), x+12, y+h/2+int(float64(size)*0.72)/2, true, size, greyWhite)
	}}
}

// textBlock builds a wrapped paragraph block with an indent, supporting
// truncation with an ellipsis.
func (r *renderer) paragraph(runs []run, width, size, indent, minH int, decorate func(c *canvas, x, y int)) block {
	lineH := lineHeight(size)
	lines := r.wrap(runs, size, width-indent)
	mk := func(lines [][]word) block {
		h := len(lines) * lineH
		if h < minH {
			h = minH
		}
		return block{h: h, paint: func(c *canvas, x, y int) {
			if decorate != nil {
				decorate(c, x, y)
			}
			c.lines(lines, x+indent, y, size, lineH, greyBlack)
		}}
	}
	b := mk(lines)
	b.trunc = func(maxH int) block {
		n := maxH / lineH
		if n < 1 {
			n = 1
		}
		if n >= len(lines) {
			return mk(lines)
		}
		kept := append([][]word(nil), lines[:n]...)
		last := append([]word(nil), kept[n-1]...)
		face := r.f(last[len(last)-1].bold, size)
		limit := width - indent - r.width(face, "…")
		for len(last) > 1 {
			w := last[len(last)-1]
			if w.x+r.width(r.f(w.bold, size), w.text) <= limit {
				break
			}
			last = last[:len(last)-1]
		}
		lw := last[len(last)-1]
		last[len(last)-1] = word{lw.x, lw.text + "…", lw.bold}
		kept[n-1] = last
		return mk(kept)
	}
	return b
}

func checkboxDecor(size int) func(c *canvas, x, y int) {
	return func(c *canvas, x, y int) {
		box := int(float64(size)*0.72 + 0.5)
		top := y + int(float64(size)*0.28+0.5)
		c.outline(x+2, top, x+2+box+1, top+box+1, 3, greyBlack)
	}
}

func stepDecor(r *renderer, number string, size int) func(c *canvas, x, y int) {
	return func(c *canvas, x, y int) {
		rad := int(float64(size)*0.65 + 0.5)
		cx, cy := x+rad, y+int(float64(size)*0.65+0.5)
		c.disc(cx, cy, rad, greyBlack)
		c.textCentered(number, cx, cy, true, int(float64(size)*0.78+0.5), greyWhite)
	}
}

func (r *renderer) noteBlock(title, body string, width, size int) block {
	lineH := lineHeight(size)
	const pad = 12
	head := r.wrap([]run{{text: title, bold: true}}, size, width-2*pad)
	text := r.wrap([]run{{text: body}}, size, width-2*pad)
	h := (len(head)+len(text))*lineH + 2*pad
	return block{h: h, paint: func(c *canvas, x, y int) {
		c.outline(x, y, x+width, y+h, 3, greyMid)
		c.lines(head, x+pad, y+pad, size, lineH, greyBlack)
		c.lines(text, x+pad, y+pad+len(head)*lineH, size, lineH, greyBlack)
	}}
}

type noteItem struct{ title, body string }

// content is the sanitised, structured form of a recipe.
type content struct {
	title, yields string
	ingredients   []item
	steps         []item
	notes         []noteItem
}

func (r *renderer) prepare(rv RecipeView) content {
	clean := func(s string) string { return sanitize(r.fonts.regular, s) }
	cleanB := func(s string) string { return sanitize(r.fonts.bold, s) }
	var c content
	c.title = cleanB(plain(rv.Name))
	if y := strings.TrimSpace(plain(rv.RecipeYield)); y != "" {
		// A bare number ("4") reads better as "4 servings".
		if strings.Trim(y, "0123456789.-–/ ") == "" {
			y += " servings"
		}
		c.yields = clean("yields " + y)
	}
	for _, ing := range rv.Ingredients {
		ing := ing
		if ing.IsHeading {
			h := cleanB(strings.ToUpper(plain(ing.Heading)))
			c.ingredients = append(c.ingredients, item{build: func(r *renderer, w, size int) block {
				lines := r.wrap([]run{{text: h, bold: true}}, size, w)
				lineH := lineHeight(size)
				pad := int(float64(size) * 0.3)
				height := pad + len(lines)*lineH + 4
				return block{h: height, paint: func(cv *canvas, x, y int) {
					y += pad
					cv.lines(lines, x, y, size, lineH, greyBlack)
					ly := y + len(lines)*lineH
					cv.rect(x, ly, x+w, ly+2, greyMid)
				}}
			}})
		}
		var runs []run
		if ing.Display != "" && ing.AmountStr == "" && ing.FoodStr == "" {
			runs = []run{{text: clean(plain(ingredientText(ing)))}}
		} else {
			if ing.AmountStr != "" {
				runs = append(runs, run{text: clean(plain(ing.AmountStr))})
			}
			food, note := plain(ing.FoodStr), plain(ing.NoteStr)
			if food != "" {
				runs = append(runs, run{text: cleanB(food), bold: true})
				if note != "" {
					runs = append(runs, run{text: ",", glue: true})
				}
			}
			if note != "" {
				runs = append(runs, run{text: clean(note)})
			}
		}
		if len(runs) == 0 {
			continue
		}
		c.ingredients = append(c.ingredients, item{build: func(r *renderer, w, size int) block {
			return r.paragraph(runs, w, size, int(float64(size)*1.35+0.5), 0, checkboxDecor(size))
		}})
	}

	n := 0
	started := false
	for _, in := range rv.Instructions {
		if in.Title != "" || !started {
			title := in.Title
			if title == "" {
				title = "Instructions"
			}
			title = cleanB(plain(title))
			c.steps = append(c.steps, item{bar: title})
			started = true
		}
		text := in.Text
		if in.Summary != "" {
			text = in.Summary + ": " + text
		}
		text = clean(plain(text))
		if text == "" {
			continue
		}
		n++
		num := fmt.Sprint(n)
		c.steps = append(c.steps, item{build: func(r *renderer, w, size int) block {
			return r.paragraph([]run{{text: text}}, w, size, int(float64(size)*1.8+0.5), int(float64(size)*1.3+0.5), stepDecor(r, num, size))
		}})
	}
	for _, nt := range rv.Notes {
		body := clean(plain(nt.Text))
		title := cleanB(plain(nt.Title))
		if body == "" && title == "" {
			continue
		}
		c.notes = append(c.notes, noteItem{title, body})
	}
	return c
}

type column struct{ x, w int }

func columns() [3]column {
	stepW := (pngWidth - 2*pngMargin - pngIngW - 2*pngGutter) / 2
	return [3]column{
		{pngMargin, pngIngW},
		{pngMargin + pngIngW + pngGutter, stepW},
		{pngMargin + pngIngW + 2*pngGutter + stepW, stepW},
	}
}

// layoutBody flows ingredients and steps at the given size. With truncate,
// content that overflows is cut with an ellipsis instead of failing.
func (r *renderer) layoutBody(c content, size int, truncate bool) (ops []placed, colY [3]int, truncated, ok bool) {
	cols := columns()
	gap := int(float64(size)*0.34 + 0.5)
	top := pngHeaderH + 18
	bottom := pngHeight - pngMargin

	push := func(b block, col, y int) {
		ops = append(ops, placed{b.paint, cols[col].x, y})
	}
	bar := func(text string, w int) block { return r.barBlock(text, w, size) }

	// Ingredients column.
	y := top
	colY[0] = top
	b := bar("Ingredients", cols[0].w)
	push(b, 0, y)
	y += b.h + gap
	for _, it := range c.ingredients {
		b := it.build(r, cols[0].w, size)
		if y+b.h > bottom {
			if !truncate {
				return nil, colY, false, false
			}
			if b.trunc != nil && bottom-y >= lineHeight(size) {
				b = b.trunc(bottom - y)
				push(b, 0, y)
				y += b.h + gap
			}
			truncated = true
			break
		}
		push(b, 0, y)
		y += b.h + gap
	}
	colY[0] = y

	// Instruction columns.
	col, y := 1, top
	colY[1], colY[2] = top, top
	var pending string
	for _, it := range c.steps {
		if it.bar != "" {
			pending = it.bar
			continue
		}
		for {
			w := cols[col].w
			b := it.build(r, w, size)
			extra := 0
			if pending != "" {
				extra = bar(pending, w).h + gap
			}
			if y+extra+b.h <= bottom {
				if pending != "" {
					push(bar(pending, w), col, y)
					y += extra
					pending = ""
				}
				push(b, col, y)
				y += b.h + gap
				colY[col] = y
				break
			}
			// Doesn't fit here: move to the next column if there is one.
			if col < 2 {
				col++
				y = top
				colY[col] = top
				continue
			}
			if !truncate {
				return nil, colY, false, false
			}
			truncated = true
			avail := bottom - y - extra
			if b.trunc != nil && avail >= lineHeight(size) {
				if pending != "" {
					push(bar(pending, w), col, y)
					y += extra
					pending = ""
				}
				b = b.trunc(avail)
				push(b, col, y)
				y += b.h + gap
				colY[col] = y
			}
			return ops, colY, truncated, true
		}
	}
	return ops, colY, truncated, true
}

// placeNotes puts whole notes, in order, into free space below the last step
// (column 3) then below the ingredients (column 1). Notes that fit nowhere
// are returned as dropped.
func (r *renderer) placeNotes(c content, size int, colY [3]int, ops []placed) ([]placed, []string) {
	cols := columns()
	noteSize := size - 2
	gap := int(float64(size)*0.34 + 0.5)
	bottom := pngHeight - pngMargin
	var dropped []string
	var assigned [3][]block
	used := colY // y just below the content (and any notes assigned so far)
	for _, n := range c.notes {
		done := false
		for _, col := range []int{2, 0} {
			b := r.noteBlock(n.title, n.body, cols[col].w, noteSize)
			if used[col]+b.h <= bottom {
				assigned[col] = append(assigned[col], b)
				used[col] += b.h + gap
				done = true
				break
			}
		}
		if !done {
			dropped = append(dropped, n.title)
		}
	}
	// Anchor each column's notes to the bottom margin, in reading order.
	for col, bs := range assigned {
		total := 0
		for _, b := range bs {
			total += b.h
		}
		if len(bs) > 1 {
			total += gap * (len(bs) - 1)
		}
		y := bottom - total
		for _, b := range bs {
			ops = append(ops, placed{b.paint, cols[col].x, y})
			y += b.h + gap
		}
	}
	return ops, dropped
}

func (r *renderer) layout(c content) (LayoutResult, error) {
	for size := maxBodySize; size >= minBodySize; size-- {
		ops, colY, _, ok := r.layoutBody(c, size, false)
		if r.err != nil {
			return LayoutResult{}, r.err
		}
		if !ok {
			continue
		}
		ops, dropped := r.placeNotes(c, size, colY, ops)
		return LayoutResult{Size: size, DroppedNotes: dropped, ops: ops}, r.err
	}
	// Nothing fits: truncate at the minimum size.
	ops, colY, truncated, _ := r.layoutBody(c, minBodySize, true)
	ops, dropped := r.placeNotes(c, minBodySize, colY, ops)
	return LayoutResult{Size: minBodySize, Truncated: truncated, DroppedNotes: dropped, ops: ops}, r.err
}

// ------------------------------------------------------------------ render

func renderRecipe(rv RecipeView, fonts *FontSet, recipeURL string) (*image.Gray, LayoutResult, error) {
	r := &renderer{fonts: fonts}
	c := r.prepare(rv)
	res, err := r.layout(c)
	if err != nil {
		return nil, res, err
	}

	img := image.NewGray(image.Rect(0, 0, pngWidth, pngHeight))
	cv := &canvas{img: img, r: r}
	cv.rect(0, 0, pngWidth, pngHeight, greyWhite)

	// Header: optional QR code in the top-right corner, with the yield
	// right-aligned to its left; the title shrinks to avoid both.
	right := pngWidth - pngMargin
	if recipeURL != "" {
		qrW, err := cv.drawQR(recipeURL)
		if err != nil {
			slog.Warn("could not draw QR code", "slug", rv.Slug, "error", err)
		} else {
			right -= qrW + pngGutter/2
		}
	}
	avail := right - pngMargin
	if c.yields != "" {
		const yieldSize = 27
		w := r.width(r.f(false, yieldSize), c.yields)
		cv.text(c.yields, right-w, 74, false, yieldSize, greyBlack)
		avail -= w + pngGutter
	}
	titleSize := 62
	for titleSize > 24 && r.width(r.f(true, titleSize), c.title) > avail {
		titleSize -= 2
	}
	cv.text(c.title, pngMargin, 52+int(float64(titleSize)*0.36), true, titleSize, greyBlack)
	cv.rect(pngMargin, pngHeaderH-6, pngWidth-pngMargin, pngHeaderH, greyBlack)

	for _, op := range res.ops {
		op.paint(cv, op.x, op.y)
	}
	if r.err != nil {
		return nil, res, r.err
	}
	return img, res, nil
}

// renderRecipePNG renders a recipe as a 1872x1404 4-bit greyscale PNG. A QR
// code for recipeURL is drawn in the header corner when it is non-empty.
func renderRecipePNG(rv RecipeView, fonts *FontSet, recipeURL string) ([]byte, error) {
	data, _, err := renderRecipePNGInfo(rv, fonts, recipeURL)
	return data, err
}

func renderRecipePNGInfo(rv RecipeView, fonts *FontSet, recipeURL string) ([]byte, LayoutResult, error) {
	img, res, err := renderRecipe(rv, fonts, recipeURL)
	if err != nil {
		return nil, res, err
	}
	if res.Truncated {
		slog.Warn("recipe too long for PNG; truncated", "slug", rv.Slug)
	}
	for _, t := range res.DroppedNotes {
		slog.Warn("note does not fit on PNG; skipped", "slug", rv.Slug, "note", t)
	}
	data, err := encodeGray4(img)
	return data, res, err
}

// encodeGray4 writes a true 4-bit greyscale PNG (colour type 0, bit depth 4).
func encodeGray4(img *image.Gray) ([]byte, error) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	stride := (w + 1) / 2
	raw := make([]byte, 0, (stride+1)*h)
	for y := 0; y < h; y++ {
		raw = append(raw, 0) // filter: none
		row := img.Pix[y*img.Stride : y*img.Stride+w]
		for x := 0; x < w; x += 2 {
			hi := (int(row[x]) + 8) / 17
			lo := 0
			if x+1 < w {
				lo = (int(row[x+1]) + 8) / 17
			}
			raw = append(raw, byte(hi<<4|lo))
		}
	}

	var z bytes.Buffer
	zw, err := zlib.NewWriterLevel(&z, zlib.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}

	var out bytes.Buffer
	out.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(tag string, data []byte) {
		_ = binary.Write(&out, binary.BigEndian, uint32(len(data)))
		out.WriteString(tag)
		out.Write(data)
		crc := crc32.NewIEEE()
		crc.Write([]byte(tag))
		crc.Write(data)
		_ = binary.Write(&out, binary.BigEndian, crc.Sum32())
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(h))
	ihdr[8] = 4 // bit depth
	ihdr[9] = 0 // colour type: greyscale
	chunk("IHDR", ihdr)
	chunk("IDAT", z.Bytes())
	chunk("IEND", nil)
	return out.Bytes(), nil
}
