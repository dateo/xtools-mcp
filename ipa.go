/*
 * Copyright (c) 2026 Noah Zeumer
 *
 * Project: xtools-mcp
 * Created: 2026-12-08
 * Updated: 2026-12-08
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 *
 * SPDX-License-Identifier: Apache-2.0
 */

package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/dateo/xtools-mcp/internal/assetcar"
	"howett.net/plist"
)

// Turning xtool's build into what App Store Connect accepts: the pieces
// Xcode adds that xtool does not (the icon in Assets.car, the build number,
// Xcode's version keys), distribution entitlements, and the .ipa.

// bundle is one signable bundle of the app: the app itself (Rel "") or an
// extension (Rel "PlugIns/X.appex").
type bundle struct {
	Rel  string
	Dir  string
	ID   string
	Info map[string]any
	fmt  int
}

// appBundles reads the app and its extensions.
func appBundles(app string) ([]*bundle, error) {
	dirs := []string{""}
	plugins, _ := filepath.Glob(filepath.Join(app, "PlugIns", "*.appex"))
	sort.Strings(plugins)
	for _, p := range plugins {
		dirs = append(dirs, filepath.Join("PlugIns", filepath.Base(p)))
	}
	var out []*bundle
	for _, rel := range dirs {
		dir := filepath.Join(app, rel)
		info, format, err := readPlist(filepath.Join(dir, "Info.plist"))
		if err != nil {
			return nil, err
		}
		id, _ := info["CFBundleIdentifier"].(string)
		if id == "" {
			return nil, fmt.Errorf("%s: Info.plist has no CFBundleIdentifier", filepath.Join(rel, "Info.plist"))
		}
		out = append(out, &bundle{Rel: rel, Dir: dir, ID: id, Info: info, fmt: format})
	}
	return out, nil
}

func (b *bundle) save() error {
	data, err := plist.Marshal(b.Info, b.fmt)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(b.Dir, "Info.plist"), data, 0o644)
}

func readPlist(path string) (map[string]any, int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	var m map[string]any
	format, err := plist.Unmarshal(data, &m)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", path, err)
	}
	return m, format, nil
}

// xcodeVersion holds the keys of the Xcode an SDK came from, which App
// Store Connect checks; xtool writes placeholders for them.
type xcodeVersion struct {
	Xcode, XcodeBuild string
}

// xcodeOf finds the Xcode.app/Contents above an SDK (xtool's Darwin SDK keeps
// Xcode's Info.plist and version.plist) and reads its version keys.
func xcodeOf(sdk string) (xcodeVersion, error) {
	for dir := filepath.Dir(sdk); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if filepath.Base(dir) != "Contents" {
			continue
		}
		info, _, err := readPlist(filepath.Join(dir, "Info.plist"))
		if err != nil {
			continue
		}
		v := xcodeVersion{}
		v.Xcode, _ = info["DTXcode"].(string)
		v.XcodeBuild, _ = info["DTXcodeBuild"].(string)
		if v.XcodeBuild == "" {
			if vp, _, err := readPlist(filepath.Join(dir, "version.plist")); err == nil {
				v.XcodeBuild, _ = vp["ProductBuildVersion"].(string)
			}
		}
		if v.Xcode == "" || v.XcodeBuild == "" {
			return v, fmt.Errorf("%s: no DTXcode or DTXcodeBuild in Xcode's Info.plist or version.plist", dir)
		}
		return v, nil
	}
	return xcodeVersion{}, fmt.Errorf("no Xcode.app/Contents above the SDK %s", sdk)
}

// MARK: Icon

const iconName = "AppIcon"

// addIcon replaces xtool's loose icon (CFBundleIconFile) with what Xcode
// makes from a single-size AppIcon set: Assets.car, the 120 and 152 pixel
// PNGs, and CFBundleIcons with CFBundleIconName.
func addIcon(app *bundle) error {
	file, _ := app.Info["CFBundleIconFile"].(string)
	if file == "" {
		return fmt.Errorf("Info.plist has no CFBundleIconFile: set iconPath in xtool.yml")
	}
	if filepath.Ext(file) == "" {
		file += ".png"
	}
	src := filepath.Join(app.Dir, filepath.Base(file))
	if _, err := os.Stat(filepath.Join(app.Dir, "Assets.car")); err == nil {
		return fmt.Errorf("the app already has an Assets.car")
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	img, err := png.Decode(f)
	f.Close()
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	if b := img.Bounds(); b.Dx() != 1024 || b.Dy() != 1024 {
		return fmt.Errorf("%s is %dx%d; the App Store needs 1024x1024", file, b.Dx(), b.Dy())
	}

	phone, pad := false, false
	families, _ := app.Info["UIDeviceFamily"].([]any)
	for _, f := range families {
		switch fmt.Sprint(f) {
		case "1":
			phone = true
		case "2":
			pad = true
		}
	}
	if !phone && !pad {
		phone = true
	}
	var idioms []uint16
	if phone {
		idioms = append(idioms, assetcar.IdiomPhone)
	}
	if pad {
		idioms = append(idioms, assetcar.IdiomPad)
	}
	minOS, _ := app.Info["MinimumOSVersion"].(string)
	car, err := assetcar.Write(assetcar.Icon{Name: iconName, FileName: iconName + ".png", Image: img, Idioms: idioms, DeploymentTarget: minOS, Platform: "ios"})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(app.Dir, "Assets.car"), car, 0o644); err != nil {
		return err
	}

	// Xcode also writes the sizes the home screen used before iOS 11, and
	// names them in CFBundleIconFiles.
	loose := []struct {
		name string
		px   int
	}{{"AppIcon60x60@2x.png", 120}}
	files := []any{"AppIcon60x60"}
	if pad {
		loose = append(loose, struct {
			name string
			px   int
		}{"AppIcon76x76@2x~ipad.png", 152})
	}
	for _, l := range loose {
		var buf bytes.Buffer
		if err := png.Encode(&buf, scale(img, l.px)); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(app.Dir, l.name), buf.Bytes(), 0o644); err != nil {
			return err
		}
	}
	if phone {
		app.Info["CFBundleIcons"] = map[string]any{"CFBundlePrimaryIcon": map[string]any{"CFBundleIconFiles": files, "CFBundleIconName": iconName}}
	}
	if pad {
		app.Info["CFBundleIcons~ipad"] = map[string]any{"CFBundlePrimaryIcon": map[string]any{"CFBundleIconFiles": []any{"AppIcon60x60", "AppIcon76x76"}, "CFBundleIconName": iconName}}
	}
	delete(app.Info, "CFBundleIconFile")
	return os.Remove(src)
}

// scale shrinks a square image to n x n by averaging the source pixels each
// target pixel covers, in premultiplied color.
func scale(src image.Image, n int) *image.RGBA {
	b := src.Bounds()
	weights := func(size int) [][]struct {
		j int
		w float64
	} {
		f := float64(size) / float64(n)
		out := make([][]struct {
			j int
			w float64
		}, n)
		for i := range n {
			lo, hi := float64(i)*f, float64(i+1)*f
			for j := int(lo); j < size && float64(j) < hi; j++ {
				w := min(hi, float64(j+1)) - max(lo, float64(j))
				if w > 0 {
					out[i] = append(out[i], struct {
						j int
						w float64
					}{j, w / f})
				}
			}
		}
		return out
	}
	wx, wy := weights(b.Dx()), weights(b.Dy())
	// One pass over the columns, then the rows.
	type px [4]float64
	tmp := make([]px, n*b.Dy())
	for y := 0; y < b.Dy(); y++ {
		for x := range n {
			var acc px
			for _, c := range wx[x] {
				r, g, bl, a := src.At(b.Min.X+c.j, b.Min.Y+y).RGBA()
				acc[0] += float64(r) * c.w
				acc[1] += float64(g) * c.w
				acc[2] += float64(bl) * c.w
				acc[3] += float64(a) * c.w
			}
			tmp[y*n+x] = acc
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			var acc px
			for _, c := range wy[y] {
				p := tmp[c.j*n+x]
				for k := range acc {
					acc[k] += p[k] * c.w
				}
			}
			dst.SetRGBA64(x, y, color.RGBA64{R: u16(acc[0]), G: u16(acc[1]), B: u16(acc[2]), A: u16(acc[3])})
		}
	}
	return dst
}

func u16(v float64) uint16 {
	return uint16(min(max(v+0.5, 0), 65535))
}

// MARK: Entitlements

// profileInfo is the plist inside a provisioning profile's CMS envelope.
func profileInfo(der []byte) (map[string]any, error) {
	start := bytes.Index(der, []byte("<?xml"))
	end := bytes.Index(der, []byte("</plist>"))
	if start < 0 || end < start {
		return nil, fmt.Errorf("no plist in the provisioning profile")
	}
	var m map[string]any
	if _, err := plist.Unmarshal(der[start:end+len("</plist>")], &m); err != nil {
		return nil, fmt.Errorf("provisioning profile: %w", err)
	}
	return m, nil
}

var buildSetting = regexp.MustCompile(`\$[({]([A-Za-z0-9_]+)[)}]`)

// entitlementsFor makes a bundle's distribution entitlements: the file's
// (an Xcode entitlements file) with its build settings expanded, each
// checked against what the profile grants, plus the identifiers Xcode adds
// when it exports for the App Store.
func entitlementsFor(file []byte, bundleID, team string, vars map[string]string, profile map[string]any) ([]byte, error) {
	var want map[string]any
	if _, err := plist.Unmarshal(file, &want); err != nil {
		return nil, err
	}
	if want == nil {
		want = map[string]any{}
	}
	settings := map[string]string{
		"AppIdentifierPrefix":       team + ".",
		"TeamIdentifierPrefix":      team + ".",
		"PRODUCT_BUNDLE_IDENTIFIER": bundleID,
	}
	for k, v := range vars {
		settings[k] = v
	}
	var missing []string
	var expand func(v any) any
	expand = func(v any) any {
		switch v := v.(type) {
		case string:
			return buildSetting.ReplaceAllStringFunc(v, func(m string) string {
				name := buildSetting.FindStringSubmatch(m)[1]
				s, ok := settings[name]
				if !ok {
					missing = append(missing, name)
				}
				return s
			})
		case []any:
			out := make([]any, len(v))
			for i, x := range v {
				out[i] = expand(x)
			}
			return out
		case map[string]any:
			out := map[string]any{}
			for k, x := range v {
				out[k] = expand(x)
			}
			return out
		}
		return v
	}
	want = expand(want).(map[string]any)
	if len(missing) > 0 {
		return nil, fmt.Errorf("unknown build settings %s: add them to app_store.variables", strings.Join(missing, ", "))
	}

	granted, _ := profile["Entitlements"].(map[string]any)
	for k, v := range want {
		g, ok := granted[k]
		if !ok {
			return nil, fmt.Errorf("%s: the profile does not grant %s; enable the capability for %s in the developer account", bundleID, k, bundleID)
		}
		switch {
		case k == "aps-environment":
			want[k] = g // Xcode signs App Store builds with the profile's (production)
		case !allowed(v, g):
			return nil, fmt.Errorf("%s: %s = %v is not within what the profile grants (%v)", bundleID, k, v, g)
		}
	}
	appID, _ := granted["application-identifier"].(string)
	if appID != team+"."+bundleID {
		return nil, fmt.Errorf("%s: the profile is for %q", bundleID, appID)
	}
	want["application-identifier"] = appID
	want["com.apple.developer.team-identifier"] = team
	want["get-task-allow"] = false
	if b, _ := granted["beta-reports-active"].(bool); b {
		want["beta-reports-active"] = true
	}
	return plist.MarshalIndent(want, plist.XMLFormat, "\t")
}

// allowed reports whether a wanted entitlement value is covered by the
// profile's: equal, or matched by its wildcards ("*", "TEAM.*").
func allowed(want, granted any) bool {
	match := func(w string) bool {
		switch g := granted.(type) {
		case string:
			return glob(g, w)
		case []any:
			for _, x := range g {
				if s, ok := x.(string); ok && glob(s, w) {
					return true
				}
			}
		}
		return false
	}
	switch w := want.(type) {
	case string:
		return match(w)
	case []any:
		for _, x := range w {
			s, ok := x.(string)
			if !ok || !match(s) {
				return false
			}
		}
		return true
	case bool:
		g, ok := granted.(bool)
		return !w || (ok && g)
	}
	return false
}

func glob(pattern, s string) bool {
	if p, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(s, p)
	}
	return pattern == s
}

// MARK: Files

// copyTree copies a folder, keeping modes and symlinks.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		to := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(to, info.Mode().Perm()|0o700)
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
}

// zipIPA packs Payload (holding the .app) into an .ipa.
func zipIPA(payload, out string) error {
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	root := filepath.Dir(payload)
	err = filepath.WalkDir(payload, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		h, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		h.Name = filepath.ToSlash(rel)
		if d.IsDir() {
			h.Name += "/"
			_, err := zw.CreateHeader(h)
			return err
		}
		h.Method = zip.Deflate
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			_, err = io.WriteString(w, target)
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(w, in)
		return err
	})
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
