package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func testShoppingList() *ShoppingList {
	produce := &ShoppingLabel{ID: "p", Name: "Produce"}
	dairy := &ShoppingLabel{ID: "d", Name: "Dairy"}
	other := &ShoppingLabel{ID: "z", Name: "Aardvark"}
	return &ShoppingList{
		Name: "Weekly",
		ListItems: []ShoppingListItem{
			{Display: "cucumber", Label: produce, Position: 1},
			{Display: "done", Checked: true},
			{Display: "", Note: "note only", Position: 0},
			{Display: "milk", Label: dairy},
			{Display: "pet food", Label: other},
		},
		LabelSettings: []LabelSetting{{LabelID: "d", Position: 0}, {LabelID: "p", Position: 1}},
		RecipeReferences: []ShoppingListRecipeRef{
			{Recipe: &ShoppingRecipeInfo{Name: "Salad", Slug: "salad"}, RecipeQuantity: 2},
			{Recipe: &ShoppingRecipeInfo{Name: "Gone", Slug: "gone"}, RecipeQuantity: 1},
		},
	}
}

func TestShoppingListToView(t *testing.T) {
	v := shoppingListToView(testShoppingList(), map[string]bool{"salad": true})
	var labels []string
	for _, g := range v.Groups {
		labels = append(labels, g.Label)
	}
	if want := []string{"", "Dairy", "Produce", "Aardvark"}; !reflect.DeepEqual(labels, want) {
		t.Errorf("groups = %v, want %v", labels, want)
	}
	if v.ItemCount() != 4 {
		t.Errorf("items = %d, want 4 (checked dropped)", v.ItemCount())
	}
	if v.Groups[0].Items[0] != "note only" {
		t.Errorf("note fallback missing: %v", v.Groups[0].Items)
	}
	if !v.Recipes[0].Linked || v.Recipes[1].Linked {
		t.Errorf("recipe links = %+v", v.Recipes)
	}
}

func TestShoppingListToViewNil(t *testing.T) {
	v := shoppingListToView(nil, nil)
	if v.Name == "" || len(v.Groups) != 0 || len(v.Recipes) != 0 {
		t.Errorf("unexpected view %+v", v)
	}
}

func TestBuildShoppingList(t *testing.T) {
	out := t.TempDir()
	site := &Site{Title: "T", SiteURL: "https://example.com/", OutDir: out, ShoppingList: testShoppingList()}
	buildWith(t, site)
	page, err := os.ReadFile(filepath.Join(out, "shopping-list", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Shopping List", "milk", "Dairy"} {
		if !strings.Contains(string(page), want) {
			t.Errorf("page missing %q", want)
		}
	}
	if strings.Contains(string(page), "Weekly") || strings.Contains(string(page), "disabled") || strings.Contains(string(page), "list.png") {
		t.Error("unexpected title, disabled checkbox or PNG link")
	}
	if strings.Contains(string(page), "done") {
		t.Error("checked item shown")
	}
	if _, err := os.Stat(filepath.Join(out, "shopping-list", "list.png")); err != nil {
		t.Error(err)
	}
	sm, _ := os.ReadFile(filepath.Join(out, "sitemap.xml"))
	if strings.Contains(string(sm), "shopping-list") {
		t.Error("shopping list in sitemap")
	}
}

func TestBuildShoppingListOptions(t *testing.T) {
	out := t.TempDir()
	buildWith(t, &Site{Title: "T", SiteURL: "/", OutDir: out, NoPNG: true})
	page, err := os.ReadFile(filepath.Join(out, "shopping-list", "index.html"))
	if err != nil || !strings.Contains(string(page), "Nothing to buy") {
		t.Errorf("empty page: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "shopping-list", "list.png")); err == nil {
		t.Error("list.png written with NoPNG")
	}

	out = t.TempDir()
	buildWith(t, &Site{Title: "T", SiteURL: "/", OutDir: out, NoShoppingList: true})
	if _, err := os.Stat(filepath.Join(out, "shopping-list")); err == nil {
		t.Error("shopping-list written with NoShoppingList")
	}
}

func TestRenderShoppingListPNG(t *testing.T) {
	v := shoppingListToView(testShoppingList(), map[string]bool{"salad": true})
	v.Groups[0].Items = append(v.Groups[0].Items, "3 ¹/₂ litres")
	data, err := renderShoppingListPNG(v, testFonts(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 8 || string(data[1:4]) != "PNG" {
		t.Fatal("not a PNG")
	}

	// Overflowing lists truncate rather than fail.
	var many ItemGroup
	for i := 0; i < 500; i++ {
		many.Items = append(many.Items, "item number that is long enough to wrap onto a second line maybe")
	}
	if _, err := renderShoppingListPNG(ShoppingListView{Name: "Big", Groups: []ItemGroup{many}}, testFonts(t), ""); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeFractions(t *testing.T) {
	for in, want := range map[string]string{
		"3 ¹/₂ litres": "3 ½ litres",
		"¹/₂ pack":     "½ pack",
		"³/₄ cup":      "¾ cup",
		"³/₁₆ inch":    "3/16 inch",
		"¹⁄₃ cup":      "⅓ cup",
		"1/2 plain":    "1/2 plain",
	} {
		if got := normalizeFractions(in); got != want {
			t.Errorf("normalizeFractions(%q) = %q, want %q", in, got, want)
		}
	}
}
