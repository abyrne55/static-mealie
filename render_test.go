package main

import (
	"bytes"

	"fmt"
	"image/png"

	qr "github.com/piglig/go-qr/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testFonts(t *testing.T) *FontSet {
	t.Helper()
	f, err := LoadFonts("", "")
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func sampleView(steps int, stepLen int) RecipeView {
	rv := RecipeView{
		Name: "Test Cookies", Slug: "test-cookies", RecipeYield: "12", PrepTime: "10 min", TotalTime: "30 min",
		Ingredients: []RenderedIngredient{
			{AmountStr: "1⅓ cups", FoodStr: "flour", NoteStr: "sifted"},
			{IsHeading: true, Heading: "Glaze", AmountStr: "½ cup", FoodStr: "sugar"},
			{Display: "pinch of salt"},
		},
		Notes: []Note{{Title: "Tip", Text: "Use **fresh** butter."}},
	}
	for i := 0; i < steps; i++ {
		rv.Instructions = append(rv.Instructions, RecipeInstruction{Text: strings.Repeat("Stir the mixture gently until combined. ", stepLen)})
	}
	return rv
}

func TestPNGFormat(t *testing.T) {
	data, err := renderRecipePNG(sampleView(4, 2), testFonts(t), "https://example.com/test-cookies/")
	if err != nil {
		t.Fatal(err)
	}
	// IHDR: signature(8) + len(4) + "IHDR"(4) + w(4) h(4) depth(1) colour(1)
	if string(data[12:16]) != "IHDR" || data[24] != 4 || data[25] != 0 {
		t.Fatalf("bad IHDR: depth=%d colour=%d", data[24], data[25])
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 1872 || b.Dy() != 1404 {
		t.Fatalf("size %v", b)
	}
	for _, p := range [][2]int{{0, 0}, {40, 90}, {100, 130}, {900, 700}} {
		r, _, _, _ := img.At(p[0], p[1]).RGBA()
		if (r>>8)%17 != 0 {
			t.Fatalf("pixel %v not a multiple of 17: %d", p, r>>8)
		}
	}
}

func TestFit(t *testing.T) {
	f := testFonts(t)
	_, short, err := renderRecipe(sampleView(3, 1), f, "")
	if err != nil {
		t.Fatal(err)
	}
	_, long, err := renderRecipe(sampleView(12, 4), f, "")
	if err != nil {
		t.Fatal(err)
	}
	if short.Size <= long.Size {
		t.Fatalf("short size %d should exceed long size %d", short.Size, long.Size)
	}
	if short.Truncated || long.Truncated {
		t.Fatal("unexpected truncation")
	}
}

func TestOverflowTruncates(t *testing.T) {
	_, res, err := renderRecipe(sampleView(60, 8), testFonts(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || res.Size != minBodySize {
		t.Fatalf("want truncated at %d, got %+v", minBodySize, res.Size)
	}
}

func TestNoteDropped(t *testing.T) {
	rv := sampleView(60, 8)
	rv.Notes = []Note{{Title: "Huge", Text: strings.Repeat("word ", 2000)}}
	_, res, err := renderRecipe(rv, testFonts(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.DroppedNotes) != 1 || res.DroppedNotes[0] != "Huge" {
		t.Fatalf("dropped = %v", res.DroppedNotes)
	}
}

func TestSanitize(t *testing.T) {
	f := testFonts(t)
	// Liberation has these; a font-less rune becomes '?'.
	if got := sanitize(f.regular, "1⅓ cups 日"); !strings.HasSuffix(got, "?") {
		t.Fatalf("got %q", got)
	}
	if got := glyphFallbacks.Replace("⅓"); got != "1/3" {
		t.Fatalf("fallback %q", got)
	}
}

func TestSanitizeFallbackWhenMissing(t *testing.T) {
	// Roboto-less environments: simulate a font lacking ⅓ via a rune
	// Liberation lacks but the table maps. U+2153 exists in Liberation, so
	// just check the table path using a rune we know it lacks if any.
	f := testFonts(t)
	for _, r := range "⅕⅖⅗⅘⅙⅚⅜⅝⅞" {
		got := sanitize(f.regular, string(r))
		if got == "?" {
			t.Fatalf("%c became ?", r)
		}
	}
}

func TestLoadFontsOverride(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadFonts(filepath.Join(dir, "nope.ttf"), ""); err == nil {
		t.Fatal("expected error for missing font")
	}
	bad := filepath.Join(dir, "bad.ttf")
	os.WriteFile(bad, []byte("not a font"), 0o644)
	if _, err := LoadFonts("", bad); err == nil {
		t.Fatal("expected error for bad font")
	}
	data, _ := fontFS.ReadFile("fonts/LiberationSans-Bold.ttf")
	good := filepath.Join(dir, "good.ttf")
	os.WriteFile(good, data, 0o644)
	if _, err := LoadFonts(good, good); err != nil {
		t.Fatal(err)
	}
}

func TestBuildPNG(t *testing.T) {
	build := func(s *Site) string {
		s.OutDir = t.TempDir()
		if err := s.Build(testRecipes(), nil); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(s.OutDir, "test-pasta", "recipe.png")
	}
	if _, err := os.Stat(build(&Site{Title: "T", SiteURL: "https://x.test"})); err != nil {
		t.Fatalf("recipe.png missing: %v", err)
	}
	if _, err := os.Stat(build(&Site{Title: "T", SiteURL: "https://x.test", NoPNG: true})); err == nil {
		t.Fatal("recipe.png written despite NoPNG")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "test-pasta", "recipe.png")
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte("keep"), 0o644)
	s := &Site{Title: "T", SiteURL: "https://x.test", OutDir: dir, NoClobber: true}
	if err := s.Build(testRecipes(), nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "keep" {
		t.Fatal(fmt.Sprintf("no-clobber overwrote png: %q", b))
	}
}

func TestQRInHeader(t *testing.T) {
	f := testFonts(t)
	dark := func(url string) int {
		rv := sampleView(2, 1)
		rv.RecipeYield = "" // keep yield text out of the QR region
		img, _, err := renderRecipe(rv, f, url)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for y := 0; y < pngHeaderH-6; y++ {
			for x := pngWidth - pngMargin - 100; x < pngWidth-pngMargin; x++ {
				if img.GrayAt(x, y).Y == 0 {
					n++
				}
			}
		}
		return n
	}
	if with, without := dark("https://example.com/test-cookies/"), dark(""); without != 0 || with < 500 {
		t.Fatalf("QR region dark pixels: with=%d without=%d", with, without)
	}
}

func TestQRDecodes(t *testing.T) {
	const url = "https://example.com/static-mealie/test-cookies/"
	data, err := renderRecipePNG(sampleView(4, 2), testFonts(t), url)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	res, err := qr.Decode(img)
	if err != nil {
		t.Fatalf("QR did not decode: %v", err)
	}
	if res.Text != url {
		t.Fatalf("decoded %q, want %q", res.Text, url)
	}
}

// TestQRDecodesAtEachScale checks that codes decode and land in the intended
// size range for each layout: whole-pixel scale (v1, v4, v5) and the uneven
// module widths used for v2 and v3.
func TestQRDecodesAtEachScale(t *testing.T) {
	f := testFonts(t)
	pad := func(n int) string { // URL of exactly n bytes
		u := "https://x.test/"
		return u + strings.Repeat("a", n-len(u))
	}
	for _, tc := range []struct {
		name string
		url  string
		lo   int
		hi   int
	}{
		{"v1 63px", pad(15), 63, 63},
		{"v2 uneven 70px", pad(30), 70, 70},
		{"brownies v3 uneven 70px", "https://recipes.abyrne.me/vegan-brownies/", 70, 70},
		{"v3 uneven 70px", pad(53), 70, 70},
		{"cookies v4 66px", "https://recipes.abyrne.me/vegan-chocolate-chip-cookies/", 66, 66},
		{"v5 74px", pad(100), 74, 74},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rv := sampleView(4, 2)
			rv.RecipeYield = ""
			data, err := renderRecipePNG(rv, f, tc.url)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			res, err := qr.Decode(img)
			if err != nil {
				t.Fatalf("QR did not decode: %v", err)
			}
			if res.Text != tc.url {
				t.Fatalf("decoded %q, want %q", res.Text, tc.url)
			}
			// Measure the code's height in the right-hand header column.
			top, bot := -1, -1
			for y := 0; y < pngHeaderH-6; y++ {
				for x := pngWidth - pngMargin - 80; x < pngWidth-pngMargin; x++ {
					if r, _, _, _ := img.At(x, y).RGBA(); r == 0 {
						if top < 0 {
							top = y
						}
						bot = y
						break
					}
				}
			}
			if h := bot - top + 1; h < tc.lo || h > tc.hi {
				t.Fatalf("QR height %d, want %d..%d", h, tc.lo, tc.hi)
			}
		})
	}
}

func TestYieldText(t *testing.T) {
	r := &renderer{fonts: testFonts(t)}
	for in, want := range map[string]string{"4": "yields 4 servings", "30 cookies": "yields 30 cookies", "": ""} {
		if got := r.prepare(RecipeView{RecipeYield: in}).yields; got != want {
			t.Errorf("yield %q: got %q, want %q", in, got, want)
		}
	}
}
