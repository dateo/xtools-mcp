package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/dateo/xtools-mcp/internal/assetcar"
	"howett.net/plist"
)

func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func putPNG(t *testing.T, path string, w, h int, c color.NRGBA) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	put(t, path, b.String())
}

const accentJSON = `{"colors":[
 {"color":{"color-space":"srgb","components":{"alpha":"1.000","blue":"0xD1","green":"0x5F","red":"0x1F"}},"idiom":"universal"},
 {"appearances":[{"appearance":"luminosity","value":"dark"}],"color":{"color-space":"srgb","components":{"alpha":"1.000","blue":"0xF2","green":"0x95","red":"0x5C"}},"idiom":"universal"}]}`

// readCar reads a bundle's Assets.car and lists its renditions as
// "facet part scale appearance".
func readCar(t *testing.T, dir string) (*assetcar.Contents, []string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "Assets.car"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := assetcar.Read(data)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, r := range c.Renditions {
		keys = append(keys, strings.Join([]string{r.Facet, itoa(r.Attr(assetcar.AttrPart)), itoa(r.Attr(assetcar.AttrScale)), itoa(r.Attr(assetcar.AttrAppearance))}, " "))
	}
	return c, keys
}

func itoa(v uint16) string { return strconv.Itoa(int(v)) }

// TestCompileCatalogsInAFakeApp lays out a built app as xtool leaves it,
// with raw catalogs where xtool copies them: the app (xtool.yml
// resources), a SwiftPM resource bundle (.copy), an extension, and one
// too deep for CoreUI. Each bundle gets its Assets.car, the raw folders go,
// and the report names what was left out.
func TestCompileCatalogsInAFakeApp(t *testing.T) {
	app := filepath.Join(t.TempDir(), "Example.app")
	writePlist(t, filepath.Join(app, "Info.plist"), map[string]any{"CFBundleIdentifier": "com.example.app", "MinimumOSVersion": "17.0"}, plist.BinaryFormat)
	put(t, filepath.Join(app, "Assets.xcassets/Contents.json"), `{"info":{"version":1}}`)
	put(t, filepath.Join(app, "Assets.xcassets/AccentColor.colorset/Contents.json"), accentJSON)
	put(t, filepath.Join(app, "Assets.xcassets/AppIcon.appiconset/Contents.json"), `{"images":[]}`)
	put(t, filepath.Join(app, "Assets.xcassets/Logo.imageset/Contents.json"), `{"images":[
	 {"filename":"logo@2x.png","idiom":"universal","scale":"2x"},
	 {"filename":"logo@3x.png","idiom":"universal","scale":"3x"},
	 {"filename":"logo-dark@3x.png","idiom":"universal","scale":"3x","appearances":[{"appearance":"luminosity","value":"dark"}]}]}`)
	putPNG(t, filepath.Join(app, "Assets.xcassets/Logo.imageset/logo@2x.png"), 6, 4, color.NRGBA{255, 0, 0, 255})
	putPNG(t, filepath.Join(app, "Assets.xcassets/Logo.imageset/logo@3x.png"), 9, 6, color.NRGBA{0, 255, 0, 255})
	putPNG(t, filepath.Join(app, "Assets.xcassets/Logo.imageset/logo-dark@3x.png"), 9, 6, color.NRGBA{0, 0, 255, 128})

	res := filepath.Join(app, "Example_Example.bundle")
	put(t, filepath.Join(res, "Media.xcassets/Banner.imageset/Contents.json"), `{"images":[{"filename":"b.jpg","idiom":"universal"}]}`)
	putPNG(t, filepath.Join(res, "Media.xcassets/Banner.imageset/b.jpg"), 3, 3, color.NRGBA{1, 2, 3, 255}) // a PNG under a .jpg name decodes too
	put(t, filepath.Join(res, "Media.xcassets/Config.dataset/Contents.json"), `{"data":[]}`)
	put(t, filepath.Join(res, "Extra.xcassets/Tint.colorset/Contents.json"), `{"colors":[{"color":{"color-space":"display-p3","components":{"red":"1.000","green":"0.000","blue":"0.000","alpha":"1.000"}},"idiom":"universal"}]}`)
	put(t, filepath.Join(res, "Nested/Deep.xcassets/Contents.json"), `{}`)

	ext := filepath.Join(app, "PlugIns", "Widget.appex")
	writePlist(t, filepath.Join(ext, "Info.plist"), map[string]any{"CFBundleIdentifier": "com.example.app.widget"}, plist.XMLFormat)
	put(t, filepath.Join(ext, "Assets.xcassets/AccentColor.colorset/Contents.json"), accentJSON)

	report, err := compileCatalogs(app, nil)
	if err != nil {
		t.Fatal(err)
	}

	_, keys := readCar(t, app)
	if got := strings.Join(keys, "\n"); got != "AccentColor 217 1 0\nAccentColor 217 1 1\nLogo 181 2 0\nLogo 181 3 0\nLogo 181 3 1" {
		t.Errorf("app renditions:\n%s", got)
	}
	_, keys = readCar(t, res)
	if got := strings.Join(keys, "\n"); got != "Banner 181 0 0\nTint 217 1 0" {
		t.Errorf("resource bundle renditions:\n%s", got)
	}
	c, _ := readCar(t, ext)
	if len(c.Renditions) != 2 {
		t.Errorf("extension: %d renditions", len(c.Renditions))
	}
	for _, gone := range []string{"Assets.xcassets", "Example_Example.bundle/Media.xcassets", "Example_Example.bundle/Extra.xcassets", "PlugIns/Widget.appex/Assets.xcassets"} {
		if fileExists(filepath.Join(app, gone)) {
			t.Errorf("%s is still in the app", gone)
		}
	}
	if !fileExists(filepath.Join(res, "Nested/Deep.xcassets")) {
		t.Error("the catalog CoreUI cannot see was removed")
	}
	info, format, _ := readPlist(filepath.Join(app, "Info.plist"))
	if info["NSAccentColorName"] != "AccentColor" || format != plist.BinaryFormat {
		t.Errorf("app Info.plist: %v (format %d)", info, format)
	}
	if info, _, _ := readPlist(filepath.Join(ext, "Info.plist")); info["NSAccentColorName"] != nil {
		t.Error("NSAccentColorName set in the extension")
	}
	for _, want := range []string{
		"Compiled Assets.xcassets into Example.app/Assets.car: 1 image set(s) (3 image(s)), 1 color set(s) (2 color(s)).",
		"Compiled Extra.xcassets, Media.xcassets into Example.app/Example_Example.bundle/Assets.car: 1 image set(s) (1 image(s)), 1 color set(s) (1 color(s)).",
		"Compiled Assets.xcassets into Example.app/PlugIns/Widget.appex/Assets.car",
		"note: Assets.xcassets/AppIcon.appiconset: app icon sets are not compiled here",
		"warning: Media.xcassets/Config.dataset: data sets are not supported; left out",
		"warning: Example.app/Example_Example.bundle/Nested/Deep.xcassets: not at the top of a bundle",
		"Set NSAccentColorName to AccentColor in Info.plist.",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}

	// Again on the compiled app: nothing left to do.
	if report, err := compileCatalogs(app, nil); err != nil || !strings.Contains(report, "Deep.xcassets") || strings.Contains(report, "Compiled") {
		t.Errorf("second pass: %v\n%s", err, report)
	}
}

// TestCompileCatalogsMergesTheIcon puts the App Store icon into the app's
// catalog next to its own sets.
func TestCompileCatalogsMergesTheIcon(t *testing.T) {
	app := filepath.Join(t.TempDir(), "Example.app")
	writePlist(t, filepath.Join(app, "Info.plist"), map[string]any{"CFBundleIdentifier": "com.example.app", "NSAccentColorName": "Brand"}, plist.XMLFormat)
	put(t, filepath.Join(app, "Assets.xcassets/AccentColor.colorset/Contents.json"), accentJSON)
	icon := image.NewNRGBA(image.Rect(0, 0, 1024, 1024))
	report, err := compileCatalogs(app, &assetcar.Icon{Name: "AppIcon", FileName: "AppIcon.png", Image: icon, Idioms: []uint16{assetcar.IdiomPhone}})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := readCar(t, app)
	if c.Facets["AppIcon"] == nil || c.Facets["AccentColor"] == nil || len(c.Renditions) != 4 {
		t.Errorf("facets %v, %d renditions", c.Facets, len(c.Renditions))
	}
	if !strings.Contains(report, "the app icon") || strings.Contains(report, "NSAccentColorName") {
		t.Errorf("report:\n%s", report)
	}
	if info, _, _ := readPlist(filepath.Join(app, "Info.plist")); info["NSAccentColorName"] != "Brand" {
		t.Error("the app's own NSAccentColorName was replaced")
	}
}

func TestBuiltApp(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "xtool.yml"), "product: Example\n")
	os.MkdirAll(filepath.Join(dir, "xtool", "Example.app"), 0o755)
	os.MkdirAll(filepath.Join(dir, "xtool", "Other.app"), 0o755)
	if app, err := builtApp(dir); err != nil || app != filepath.Join(dir, "xtool", "Example.app") {
		t.Errorf("%s %v", app, err)
	}
	put(t, filepath.Join(dir, "xtool.yml"), "version: 1\n")
	if _, err := builtApp(dir); err == nil {
		t.Error("two apps and no product: no error")
	}
}

// TestBuildAndRunCompileCatalogs drives the build and run tools with a
// fake xtool whose build leaves a raw catalog in the app: the report shows
// the compile, and the app xtool install gets has no raw catalog left.
func TestBuildAndRunCompileCatalogs(t *testing.T) {
	cat := filepath.Join(t.TempDir(), "Assets.xcassets")
	put(t, filepath.Join(cat, "AccentColor.colorset/Contents.json"), accentJSON)
	put(t, filepath.Join(cat, "Data.dataset/Contents.json"), `{}`)
	t.Setenv("FAKE_OK", "1")
	t.Setenv("FAKE_CATALOG", cat)
	cfg, log := fakeTools(t, fakeXtool)
	cs := connect(t, cfg)
	app := filepath.Join(cfg.Projects["app"].Path, "xtool", "Example.app")

	out, isErr := call(t, cs, "build", map[string]any{"project": "app"})
	if isErr || !strings.Contains(out, "Compiled Assets.xcassets into Example.app/Assets.car") || !strings.Contains(out, "2 warning(s)") {
		t.Errorf("build:\n%s", out)
	}
	if !fileExists(filepath.Join(app, "Assets.car")) || fileExists(filepath.Join(app, "Assets.xcassets")) {
		t.Error("build left no Assets.car or the raw catalog")
	}
	out, _ = call(t, cs, "build_log", map[string]any{"project": "app", "match": "Data.dataset"})
	if !strings.Contains(out, "warning: Assets.xcassets/Data.dataset: data sets are not supported") {
		t.Errorf("build_log:\n%s", out)
	}

	out, isErr = call(t, cs, "run", map[string]any{"project": "app"})
	if isErr || !strings.Contains(out, "Successfully installed!") || !strings.Contains(out, "Compiled Assets.xcassets") {
		t.Errorf("run:\n%s", out)
	}
	if c := calls(t, log); strings.Contains(c, "dev run") || !strings.Contains(c, "xtool install --udid") {
		t.Errorf("calls:\n%s", c)
	}
}
