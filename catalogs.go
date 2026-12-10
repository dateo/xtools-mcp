/*
 * Copyright (c) 2026 Noah Zeumer
 *
 * Project: xtools-mcp
 * Created: 2026-12-10
 * Updated: 2026-12-10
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
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dateo/xtools-mcp/internal/assetcar"
)

// Asset catalogs on Linux. xtool has no actool: a catalog in a SwiftPM
// target's resources (.process) fails the build, but one that xtool copies
// as it is (xtool.yml resources, or .copy in Package.swift) lands as a raw
// *.xcassets folder in the built app. compileCatalogs turns those folders
// into the Assets.car that UIImage(named:) and UIColor(named:) read.

// builtApp is the .app that `xtool dev build` leaves in the project's
// xtool folder: the product xtool.yml names, else the only .app there.
func builtApp(dir string) (string, error) {
	if yml, err := os.ReadFile(filepath.Join(dir, "xtool.yml")); err == nil {
		if product := ymlValue(yml, "product"); product != "" {
			app := filepath.Join(dir, "xtool", product+".app")
			if fi, err := os.Stat(app); err == nil && fi.IsDir() {
				return app, nil
			}
		}
	}
	apps, _ := filepath.Glob(filepath.Join(dir, "xtool", "*.app"))
	if len(apps) != 1 {
		return "", fmt.Errorf("cannot tell which app xtool built: %d .app folders in xtool/", len(apps))
	}
	return apps[0], nil
}

// bundleExts are the folders CoreUI looks into for an Assets.car.
var bundleExts = map[string]bool{".app": true, ".appex": true, ".bundle": true, ".framework": true}

// compileCatalogs compiles the raw asset catalogs in a built app into an
// Assets.car in the bundle that holds them (the app, an extension, a
// resource bundle), merging the catalogs of one bundle as actool does,
// and removes the raw folders. icon, when given, goes into the app's own
// Assets.car (appstore_upload). An AccentColor color set in the app's own
// catalog becomes NSAccentColorName, as Xcode's template sets it. It
// returns the lines for the build report: what it compiled and a warning
// for each asset it left out.
func compileCatalogs(app string, icon *assetcar.Icon) (string, error) {
	byBundle := map[string][]string{}
	err := filepath.WalkDir(app, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && strings.HasSuffix(d.Name(), ".xcassets") {
			byBundle[filepath.Dir(path)] = append(byBundle[filepath.Dir(path)], path)
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if icon != nil && byBundle[app] == nil {
		byBundle[app] = nil // the icon alone
	}
	dirs := make([]string, 0, len(byBundle))
	for d := range byBundle {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)

	var out strings.Builder
	rel := func(p string) string {
		r, err := filepath.Rel(filepath.Dir(app), p)
		if err != nil {
			return p
		}
		return filepath.ToSlash(r)
	}
	for _, dir := range dirs {
		cats := byBundle[dir]
		if dir != app && !bundleExts[filepath.Ext(dir)] {
			for _, c := range cats {
				fmt.Fprintf(&out, "warning: %s: not at the top of a bundle, where CoreUI looks for Assets.car; left as it is\n", rel(c))
			}
			continue
		}
		cat, notes, err := assetcar.Load(cats...)
		if err != nil {
			return out.String(), err
		}
		for _, n := range notes {
			out.WriteString(n.String() + "\n")
		}
		carPath := filepath.Join(dir, "Assets.car")
		if fileExists(carPath) {
			if len(cats) == 0 {
				return out.String(), fmt.Errorf("the app already has an Assets.car")
			}
			fmt.Fprintf(&out, "warning: %s: replaced by the one compiled from %s\n", rel(carPath), names(cats))
		}
		info, format, infoErr := readPlist(filepath.Join(dir, "Info.plist"))
		if dir == app {
			cat.Icon = icon
		}
		if cat.Icon == nil && len(cat.Images) == 0 && len(cat.Colors) == 0 {
			fmt.Fprintf(&out, "warning: %s: nothing to compile; removed from the app\n", names(cats))
		} else {
			cat.Platform = "ios"
			if infoErr == nil {
				cat.DeploymentTarget, _ = info["MinimumOSVersion"].(string)
			}
			car, err := assetcar.WriteCatalog(cat)
			if err != nil {
				return out.String(), fmt.Errorf("%s: %w", names(cats), err)
			}
			if err := os.WriteFile(carPath, car, 0o644); err != nil {
				return out.String(), err
			}
			if len(cats) > 0 {
				fmt.Fprintf(&out, "Compiled %s into %s: %s.\n", names(cats), rel(carPath), summary(cat))
			}
		}
		for _, c := range cats {
			if err := os.RemoveAll(c); err != nil {
				return out.String(), err
			}
		}
		if dir == app && infoErr == nil && info["NSAccentColorName"] == nil && hasColor(cat, "AccentColor") {
			info["NSAccentColorName"] = "AccentColor"
			if err := (&bundle{Dir: dir, Info: info, fmt: format}).save(); err != nil {
				return out.String(), err
			}
			out.WriteString("Set NSAccentColorName to AccentColor in Info.plist.\n")
		}
	}
	return out.String(), nil
}

func names(paths []string) string {
	var n []string
	for _, p := range paths {
		n = append(n, filepath.Base(p))
	}
	return strings.Join(n, ", ")
}

func hasColor(c assetcar.Catalog, name string) bool {
	for _, co := range c.Colors {
		if co.Name == name {
			return true
		}
	}
	return false
}

// summary counts the sets and renditions of a catalog.
func summary(c assetcar.Catalog) string {
	imageSets, colorSets := map[string]bool{}, map[string]bool{}
	for _, im := range c.Images {
		imageSets[im.Name] = true
	}
	for _, co := range c.Colors {
		colorSets[co.Name] = true
	}
	parts := []string{
		fmt.Sprintf("%d image set(s) (%d image(s))", len(imageSets), len(c.Images)),
		fmt.Sprintf("%d color set(s) (%d color(s))", len(colorSets), len(c.Colors)),
	}
	if c.Icon != nil {
		parts = append(parts, "the app icon")
	}
	return strings.Join(parts, ", ")
}
