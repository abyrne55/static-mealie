package main

import (
	"fmt"
	"html/template"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type ItemGroup struct {
	Label string // "" = unlabeled
	Items []string
}

type ShoppingRecipe struct {
	Name   string
	Slug   string
	Qty    float64
	Linked bool
}

type ShoppingListView struct {
	Name    string
	Groups  []ItemGroup
	Recipes []ShoppingRecipe
}

var (
	reScriptFraction = regexp.MustCompile(`([⁰¹²³⁴⁵⁶⁷⁸⁹]+)[/⁄]([₀₁₂₃₄₅₆₇₈₉]+)`)
	scriptDigits     = strings.NewReplacer(
		"⁰", "0", "¹", "1", "²", "2", "³", "3", "⁴", "4", "⁵", "5", "⁶", "6", "⁷", "7", "⁸", "8", "⁹", "9",
		"₀", "0", "₁", "1", "₂", "2", "₃", "3", "₄", "4", "₅", "5", "₆", "6", "₇", "7", "₈", "8", "₉", "9",
	)
	unicodeFractions = map[string]string{
		"1/2": "½", "1/3": "⅓", "2/3": "⅔", "1/4": "¼", "3/4": "¾",
		"1/5": "⅕", "2/5": "⅖", "3/5": "⅗", "4/5": "⅘", "1/6": "⅙", "5/6": "⅚",
		"1/7": "⅐", "1/8": "⅛", "3/8": "⅜", "5/8": "⅝", "7/8": "⅞", "1/9": "⅑", "1/10": "⅒",
	}
)

// normalizeFractions rewrites Mealie's superscript/subscript fractions such as
// "¹/₂" as single-character fractions ("½"), or plain "3/16" when Unicode has
// no single character for them.
func normalizeFractions(s string) string {
	return reScriptFraction.ReplaceAllStringFunc(s, func(m string) string {
		plain := scriptDigits.Replace(strings.ReplaceAll(m, "⁄", "/"))
		if f, ok := unicodeFractions[plain]; ok {
			return f
		}
		return plain
	})
}

// ItemCount is the total number of unchecked items.
func (v ShoppingListView) ItemCount() int {
	n := 0
	for _, g := range v.Groups {
		n += len(g.Items)
	}
	return n
}

// shoppingListToView keeps unchecked items, grouped like Mealie's UI:
// unlabeled first, then labels in labelSettings order, then unknown labels by
// name. built is the set of recipe slugs present in the output.
func shoppingListToView(sl *ShoppingList, built map[string]bool) ShoppingListView {
	v := ShoppingListView{Name: "Shopping List"}
	if sl == nil {
		return v
	}

	items := make([]ShoppingListItem, 0, len(sl.ListItems))
	for _, it := range sl.ListItems {
		if !it.Checked {
			items = append(items, it)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Position != items[j].Position {
			return items[i].Position < items[j].Position
		}
		return items[i].CreatedAt < items[j].CreatedAt
	})

	pos := map[string]int{}
	for _, ls := range sl.LabelSettings {
		pos[ls.LabelID] = ls.Position
	}
	byKey := map[string]*ItemGroup{}
	var keys []string
	for _, it := range items {
		text := strings.TrimSpace(it.Display)
		if text == "" {
			text = strings.TrimSpace(it.Note)
		}
		text = normalizeFractions(text)
		if text == "" {
			continue
		}
		key, label := "", ""
		if it.Label != nil && strings.TrimSpace(it.Label.Name) != "" {
			key, label = it.Label.ID, strings.TrimSpace(it.Label.Name)
			if key == "" {
				key = "name:" + label
			}
		}
		g := byKey[key]
		if g == nil {
			g = &ItemGroup{Label: label}
			byKey[key] = g
			keys = append(keys, key)
		}
		g.Items = append(g.Items, text)
	}
	rank := func(k string) int {
		if k == "" {
			return -1
		}
		if p, ok := pos[k]; ok {
			return p
		}
		return 1 << 30
	}
	sort.SliceStable(keys, func(i, j int) bool {
		ri, rj := rank(keys[i]), rank(keys[j])
		if ri != rj {
			return ri < rj
		}
		return byKey[keys[i]].Label < byKey[keys[j]].Label
	})
	for _, k := range keys {
		v.Groups = append(v.Groups, *byKey[k])
	}

	for _, ref := range sl.RecipeReferences {
		if ref.Recipe == nil || strings.TrimSpace(ref.Recipe.Name) == "" {
			continue
		}
		v.Recipes = append(v.Recipes, ShoppingRecipe{
			Name:   ref.Recipe.Name,
			Slug:   ref.Recipe.Slug,
			Qty:    ref.RecipeQuantity,
			Linked: safeSlug(ref.Recipe.Slug) && built[ref.Recipe.Slug],
		})
	}
	return v
}

type ShoppingListData struct {
	SiteTitle string
	BasePath  string
	List      ShoppingListView
}

// buildShoppingList writes shopping-list/index.html and list.png.
func (s *Site) buildShoppingList(t *template.Template, built map[string]bool, bp string) error {
	if s.NoShoppingList {
		return nil
	}
	if built["shopping-list"] {
		slog.Warn("a recipe has the slug shopping-list; not building the shopping list page")
		return nil
	}
	dir := filepath.Join(s.OutDir, "shopping-list")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create shopping-list dir: %w", err)
	}
	view := shoppingListToView(s.ShoppingList, built)

	pngPath := filepath.Join(dir, "list.png")
	pngWanted := !s.NoPNG && !s.skipIfExists(pngPath)

	htmlPath := filepath.Join(dir, "index.html")
	if !s.skipIfExists(htmlPath) {
		f, err := os.Create(htmlPath)
		if err != nil {
			return fmt.Errorf("create shopping list html: %w", err)
		}
		data := ShoppingListData{SiteTitle: s.Title, BasePath: bp, List: view}
		if err := t.ExecuteTemplate(f, "base.html.tmpl", data); err != nil {
			_ = f.Close()
			return fmt.Errorf("execute shopping list template: %w", err)
		}
		if err := f.Close(); err != nil {
			return fmt.Errorf("close shopping list html: %w", err)
		}
	}

	if pngWanted {
		fonts := s.Fonts
		if fonts == nil {
			var err error
			if fonts, err = LoadFonts("", ""); err != nil {
				return fmt.Errorf("load fonts: %w", err)
			}
			s.Fonts = fonts
		}
		listURL := ""
		if base := strings.TrimRight(s.SiteURL, "/"); strings.HasPrefix(base, "http://") || strings.HasPrefix(base, "https://") {
			listURL = base + "/shopping-list/"
		}
		data, err := renderShoppingListPNG(view, fonts, listURL)
		if err != nil {
			slog.Error("failed to render shopping list PNG", "error", err)
		} else if err := os.WriteFile(pngPath, data, 0o644); err != nil {
			return fmt.Errorf("write shopping list png: %w", err)
		}
	}
	return nil
}
