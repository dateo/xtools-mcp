package assetcar

import (
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg" // JPEG files in image sets
	_ "image/png"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Note is something Load left out or changed, for the build report.
type Note struct {
	Path    string // the set or file, from the catalog folder on
	Text    string
	Warning bool // false for things that are expected, such as the app icon set
}

func (n Note) String() string {
	kind := "note"
	if n.Warning {
		kind = "warning"
	}
	return fmt.Sprintf("%s: %s: %s", kind, n.Path, n.Text)
}

// Load reads asset catalog folders (*.xcassets) into one Catalog, as
// actool merges the catalogs of a target: image sets (PNG and JPEG, 1x,
// 2x, 3x or single scale, any and dark appearance, universal, iPhone and
// iPad) and color sets (sRGB, Display P3, extended and gray spaces, any
// and dark). What it cannot compile it leaves out with a warning Note;
// app icon sets are left to the caller (iconPath) with a plain Note.
func Load(dirs ...string) (Catalog, []Note, error) {
	l := &loader{seen: map[string]string{}}
	for _, d := range dirs {
		if err := l.folder(d, filepath.Base(d), ""); err != nil {
			return Catalog{}, l.notes, err
		}
	}
	return l.cat, l.notes, nil
}

type loader struct {
	cat   Catalog
	notes []Note
	seen  map[string]string // set name -> path of the set that has it
}

func (l *loader) warn(path, format string, a ...any) {
	l.notes = append(l.notes, Note{Path: path, Text: fmt.Sprintf(format, a...), Warning: true})
}

// contents is the part of a Contents.json that Load reads.
type contents struct {
	Images []struct {
		Filename    string       `json:"filename"`
		Idiom       string       `json:"idiom"`
		Scale       string       `json:"scale"`
		Appearances []appearance `json:"appearances"`
		Gamut       string       `json:"display-gamut"`
		Locale      string       `json:"locale"`
		Direction   string       `json:"language-direction"`
		Subtype     string       `json:"subtype"`
		WidthClass  string       `json:"width-class"`
		HeightClass string       `json:"height-class"`
		Memory      string       `json:"memory"`
		Graphics    string       `json:"graphics-feature-set"`
		Resizing    any          `json:"resizing"`
	} `json:"images"`
	Colors []struct {
		Idiom       string       `json:"idiom"`
		Appearances []appearance `json:"appearances"`
		Gamut       string       `json:"display-gamut"`
		Subtype     string       `json:"subtype"`
		Color       *struct {
			Space      string         `json:"color-space"`
			Components map[string]any `json:"components"`
			Reference  string         `json:"reference"`
			Platform   string         `json:"platform"`
		} `json:"color"`
	} `json:"colors"`
	Properties struct {
		Namespace bool   `json:"provides-namespace"`
		Template  string `json:"template-rendering-intent"`
		Vector    bool   `json:"preserves-vector-representation"`
	} `json:"properties"`
}

type appearance struct {
	Appearance string `json:"appearance"`
	Value      string `json:"value"`
}

func readContents(dir string) (contents, error) {
	var c contents
	data, err := os.ReadFile(filepath.Join(dir, "Contents.json"))
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("%s: %w", filepath.Join(dir, "Contents.json"), err)
	}
	return c, nil
}

// unsupported names the asset types Load leaves out.
var unsupported = map[string]string{
	".dataset":          "data sets",
	".symbolset":        "symbol images (SF Symbols-style)",
	".launchimage":      "launch images",
	".imagestack":       "image stacks",
	".brandassets":      "tvOS brand assets",
	".textureset":       "texture sets",
	".cubetextureset":   "cube texture sets",
	".mipmapset":        "mipmap sets",
	".spriteatlas":      "sprite atlases",
	".arresourcegroup":  "AR resource groups",
	".arimageset":       "AR image sets",
	".arobject":         "AR objects",
	".stickerpack":      "sticker packs",
	".stickersequence":  "sticker sequences",
	".sticker":          "stickers",
	".iconset":          "icon sets",
	".complicationset":  "watch complications",
	".gcdashboardimage": "Game Center images",
	".gcleaderboard":    "Game Center leaderboards",
	".gcleaderboardset": "Game Center leaderboard sets",
	".solidimagestack":  "image stacks",
}

func (l *loader) folder(dir, rel, prefix string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path, relPath := filepath.Join(dir, e.Name()), rel+"/"+e.Name()
		ext := filepath.Ext(e.Name())
		name := prefix + strings.TrimSuffix(e.Name(), ext)
		switch ext {
		case ".imageset":
			if l.claim(name, relPath) {
				if err := l.imageSet(path, relPath, name); err != nil {
					return err
				}
			}
		case ".colorset":
			if l.claim(name, relPath) {
				if err := l.colorSet(path, relPath, name); err != nil {
					return err
				}
			}
		case ".appiconset":
			l.notes = append(l.notes, Note{Path: relPath, Text: "app icon sets are not compiled here: the icon comes from iconPath in xtool.yml (appstore_upload adds it to Assets.car)"})
		case "":
			c, err := readContents(path)
			if err != nil {
				return err
			}
			p := prefix
			if c.Properties.Namespace {
				p += e.Name() + "/"
			}
			if err := l.folder(path, relPath, p); err != nil {
				return err
			}
		default:
			kind := unsupported[ext]
			if kind == "" {
				kind = ext + " folders"
			}
			l.warn(relPath, "%s are not supported; left out", kind)
		}
	}
	return nil
}

// claim reserves a set name; a second set of the same name is left out.
func (l *loader) claim(name, rel string) bool {
	if first, ok := l.seen[name]; ok {
		l.warn(rel, "the name %q is taken by %s; left out", name, first)
		return false
	}
	l.seen[name] = rel
	return true
}

func idiom(s string) (uint16, bool) {
	switch s {
	case "universal", "":
		return IdiomUniversal, true
	case "iphone":
		return IdiomPhone, true
	case "ipad":
		return IdiomPad, true
	}
	return 0, false // mac, watch, tv, car, vision: not for an iPhone app
}

// appearanceOf maps an entry's appearances; for the ones CoreUI keys
// differently (light, high contrast) it returns the reason to leave it out.
func appearanceOf(as []appearance) (Appearance, string) {
	a := AppearanceAny
	for _, x := range as {
		switch {
		case x.Appearance == "luminosity" && x.Value == "dark":
			a = AppearanceDark
		case x.Appearance == "luminosity" && x.Value == "light":
			return 0, "the light appearance is not supported (the any appearance is used in light mode)"
		default:
			return 0, fmt.Sprintf("the %s %s appearance is not supported", x.Value, x.Appearance)
		}
	}
	return a, ""
}

func (l *loader) imageSet(dir, rel, name string) error {
	c, err := readContents(dir)
	if err != nil {
		return err
	}
	if c.Properties.Template == "template" {
		l.warn(rel, "template rendering is not recorded: the image renders as original; use .renderingMode(.template) or withRenderingMode(.alwaysTemplate) in code")
	}
	before := len(l.cat.Images)
	for _, im := range c.Images {
		if im.Filename == "" {
			continue
		}
		file := rel + "/" + im.Filename
		id, ok := idiom(im.Idiom)
		if !ok {
			continue
		}
		app, why := appearanceOf(im.Appearances)
		switch {
		case why != "":
		case im.Gamut != "" && !strings.EqualFold(im.Gamut, "sRGB"):
			why = "display-gamut variants are not supported"
		case im.Locale != "" || im.Direction != "":
			why = "localized images are not supported"
		case im.Subtype != "" || im.WidthClass != "" || im.HeightClass != "" || im.Memory != "" || im.Graphics != "":
			why = "device subtype, size class, memory and graphics variants are not supported"
		case im.Resizing != nil:
			why = "resizable (sliced) images are not supported"
		}
		if why != "" {
			l.warn(file, "%s; left out", why)
			continue
		}
		scale := 0
		switch im.Scale {
		case "", "1x":
			if im.Scale == "1x" {
				scale = 1
			}
		case "2x":
			scale = 2
		case "3x":
			scale = 3
		default:
			l.warn(file, "scale %q is not supported; left out", im.Scale)
			continue
		}
		switch strings.ToLower(filepath.Ext(im.Filename)) {
		case ".png", ".jpg", ".jpeg":
		default:
			l.warn(file, "only PNG and JPEG images are supported (no PDF, SVG or HEIC); left out")
			continue
		}
		f, err := os.Open(filepath.Join(dir, im.Filename))
		if err != nil {
			l.warn(file, "%v; left out", err)
			continue
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			l.warn(file, "cannot decode it: %v; left out", err)
			continue
		}
		l.cat.Images = append(l.cat.Images, Image{Name: name, FileName: im.Filename, Idiom: id, Scale: scale, Appearance: app, Image: img})
	}
	if len(l.cat.Images) == before {
		l.warn(rel, "no image to compile; the set is left out")
	}
	return nil
}

var colorSpaces = map[string]ColorSpace{
	"": SRGB, "srgb": SRGB, "display-p3": DisplayP3, "extended-srgb": ExtendedSRGB,
	"extended-linear-srgb": ExtendedLinearSRGB, "gray-gamma-22": GrayGamma22, "extended-gray": ExtendedGray,
}

func (l *loader) colorSet(dir, rel, name string) error {
	c, err := readContents(dir)
	if err != nil {
		return err
	}
	before := len(l.cat.Colors)
	for i, co := range c.Colors {
		at := fmt.Sprintf("%s (color %d)", rel, i+1)
		id, ok := idiom(co.Idiom)
		if !ok || co.Color == nil {
			continue
		}
		app, why := appearanceOf(co.Appearances)
		switch {
		case why != "":
		case co.Gamut != "" && !strings.EqualFold(co.Gamut, "sRGB"):
			why = "display-gamut variants are not supported"
		case co.Subtype != "":
			why = "device subtype variants are not supported"
		case co.Color.Reference != "" || co.Color.Platform != "":
			why = "system color references are not supported"
		}
		space, known := colorSpaces[co.Color.Space]
		if why == "" && !known {
			why = fmt.Sprintf("color space %q is not supported", co.Color.Space)
		}
		if why != "" {
			l.warn(at, "%s; left out", why)
			continue
		}
		names := []string{"red", "green", "blue", "alpha"}
		if space.Gray() {
			names = []string{"white", "alpha"}
		}
		var comps []float64
		for _, n := range names {
			v, err := component(co.Color.Components[n], n == "alpha")
			if err != nil {
				why = fmt.Sprintf("component %s: %v", n, err)
				break
			}
			comps = append(comps, v)
		}
		if why != "" {
			l.warn(at, "%s; left out", why)
			continue
		}
		l.cat.Colors = append(l.cat.Colors, Color{Name: name, Idiom: id, Appearance: app, Space: space, Components: comps})
	}
	if len(l.cat.Colors) == before {
		l.warn(rel, "no color to compile; the set is left out")
	}
	return nil
}

// component parses a color component as Xcode writes it: "0.820" (0 to
// 1, or beyond in extended spaces), "209" (0 to 255) or "0xD1". Alpha is
// always 0 to 1.
func component(v any, alpha bool) (float64, error) {
	var s string
	switch x := v.(type) {
	case nil:
		if alpha {
			return 1, nil
		}
		return 0, fmt.Errorf("missing")
	case float64:
		return x, nil
	case string:
		s = strings.TrimSpace(x)
	default:
		return 0, fmt.Errorf("%v is not a number", v)
	}
	if h, ok := strings.CutPrefix(strings.ToLower(s), "0x"); ok {
		n, err := strconv.ParseUint(h, 16, 8)
		if err != nil {
			return 0, err
		}
		return float64(n) / 255, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, err
	}
	if !alpha && !strings.ContainsAny(s, ".eE") {
		return f / 255, nil
	}
	return f, nil
}
