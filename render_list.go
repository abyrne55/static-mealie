package main

import (
	"fmt"
	"image"
	"log/slog"
)

type listFlow struct {
	ops     []placed
	dropped int
}

// listContent is the sanitised form of a shopping list.
type listContent struct {
	title   string
	groups  []ItemGroup
	recipes []string
}

func (r *renderer) prepareList(v ShoppingListView) listContent {
	clean := func(s string) string { return sanitize(r.fonts.regular, plain(s)) }
	lc := listContent{title: sanitize(r.fonts.bold, plain(v.Name))}
	for _, g := range v.Groups {
		ng := ItemGroup{Label: sanitize(r.fonts.bold, plain(g.Label))}
		for _, it := range g.Items {
			ng.Items = append(ng.Items, clean(it))
		}
		lc.groups = append(lc.groups, ng)
	}
	for _, rc := range v.Recipes {
		s := clean(rc.Name)
		if rc.Qty > 1 {
			s += " x" + formatQuantity(rc.Qty)
		}
		lc.recipes = append(lc.recipes, s)
	}
	return lc
}

// listColumns returns the recipe column (nil when there are no recipes) and
// the columns items flow through.
func listColumns(hasRecipes bool) (rec *column, items []column) {
	cols := columns()
	if hasRecipes {
		return &cols[0], []column{cols[1], cols[2]}
	}
	w := (pngWidth - 2*pngMargin - 2*pngGutter) / 3
	for i := 0; i < 3; i++ {
		items = append(items, column{pngMargin + i*(w+pngGutter), w})
	}
	return nil, items
}

func (r *renderer) layoutList(lc listContent, size int, truncate bool) (listFlow, bool) {
	var f listFlow
	gap := int(float64(size)*0.34 + 0.5)
	top := pngHeaderH + 18
	bottom := pngHeight - pngMargin
	if truncate {
		bottom -= lineHeight(size) + gap // room for the "+N more" marker
	}
	rec, cols := listColumns(len(lc.recipes) > 0)
	indent := int(float64(size)*1.35 + 0.5)

	if rec != nil {
		y := top
		b := r.barBlock("Recipes", rec.w, size)
		f.ops = append(f.ops, placed{b.paint, rec.x, y})
		y += b.h + gap
		for _, name := range lc.recipes {
			b := r.paragraph([]run{{text: name}}, rec.w, size, 0, 0, nil)
			if y+b.h > bottom {
				if !truncate {
					return f, false
				}
				break
			}
			f.ops = append(f.ops, placed{b.paint, rec.x, y})
			y += b.h + gap
		}
	}

	col, y := 0, top
	total := 0
	for _, g := range lc.groups {
		total += len(g.Items)
	}
	placedN := 0
	label := func(g ItemGroup) string {
		if g.Label != "" {
			return g.Label
		}
		if len(lc.groups) > 1 {
			return "Items"
		}
		return ""
	}
	for _, g := range lc.groups {
		pending := label(g)
		for _, it := range g.Items {
			for {
				w := cols[col].w
				b := r.paragraph([]run{{text: it}}, w, size, indent, 0, checkboxDecor(size))
				extra := 0
				var bar block
				if pending != "" {
					bar = r.barBlock(pending, w, size)
					extra = bar.h + gap
				}
				if y+extra+b.h <= bottom {
					if pending != "" {
						f.ops = append(f.ops, placed{bar.paint, cols[col].x, y})
						y += extra
						pending = ""
					}
					f.ops = append(f.ops, placed{b.paint, cols[col].x, y})
					y += b.h + gap
					placedN++
					break
				}
				if col < len(cols)-1 {
					col++
					y = top
					continue
				}
				if !truncate {
					return f, false
				}
				f.dropped = total - placedN
				return f.withMore(r, cols[col], size, pngHeight-pngMargin, f.dropped), true
			}
		}
	}
	return f, true
}

// withMore appends a "+N more" marker at the bottom of column c.
func (f listFlow) withMore(r *renderer, c column, size, bottom, n int) listFlow {
	b := r.paragraph([]run{{text: fmt.Sprintf("+%d more", n), bold: true}}, c.w, size, 0, 0, nil)
	f.ops = append(f.ops, placed{b.paint, c.x, bottom - b.h})
	return f
}

func renderShoppingList(v ShoppingListView, fonts *FontSet, listURL string) (*image.Gray, bool, error) {
	r := &renderer{fonts: fonts}
	lc := r.prepareList(v)

	var flow listFlow
	truncated := false
	found := false
	for size := maxBodySize; size >= minBodySize; size-- {
		fl, ok := r.layoutList(lc, size, false)
		if r.err != nil {
			return nil, false, r.err
		}
		if ok {
			flow, found = fl, true
			break
		}
	}
	if !found {
		flow, _ = r.layoutList(lc, minBodySize, true)
		truncated = true
	}

	img := image.NewGray(image.Rect(0, 0, pngWidth, pngHeight))
	cv := &canvas{img: img, r: r}
	cv.rect(0, 0, pngWidth, pngHeight, greyWhite)

	right := pngWidth - pngMargin
	if listURL != "" {
		qrW, err := cv.drawQR(listURL)
		if err != nil {
			slog.Warn("could not draw QR code", "error", err)
		} else {
			right -= qrW + pngGutter/2
		}
	}
	avail := right - pngMargin
	titleSize := 62
	for titleSize > 24 && r.width(r.f(true, titleSize), lc.title) > avail {
		titleSize -= 2
	}
	cv.text(lc.title, pngMargin, 52+int(float64(titleSize)*0.36), true, titleSize, greyBlack)
	cv.rect(pngMargin, pngHeaderH-6, pngWidth-pngMargin, pngHeaderH, greyBlack)

	if len(lc.groups) == 0 {
		const msg = "Nothing to buy"
		cv.text(msg, pngMargin, pngHeaderH+18+42, false, 44, greyMid)
	}
	for _, op := range flow.ops {
		op.paint(cv, op.x, op.y)
	}
	if r.err != nil {
		return nil, false, r.err
	}
	return img, truncated, nil
}

// renderShoppingListPNG renders the list as a 1872x1404 4-bit greyscale PNG.
func renderShoppingListPNG(v ShoppingListView, fonts *FontSet, listURL string) ([]byte, error) {
	img, truncated, err := renderShoppingList(v, fonts, listURL)
	if err != nil {
		return nil, err
	}
	if truncated {
		slog.Warn("shopping list too long for PNG; truncated")
	}
	return encodeGray4(img)
}
