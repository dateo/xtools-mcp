---
type: How-to
title: "Use asset catalogs"
description: "How to ship image and color sets from an .xcassets folder in an xtool app, which xtools-mcp compiles into Assets.car on Linux."
status: draft
tags: [how-to, assets, xcassets, build]
sources:
  - id: catalogs
    resource: "https://github.com/dateo/xtools-mcp/blob/main/catalogs.go"
    title: "Compiling the catalogs in a built app"
  - id: xcassets
    resource: "https://github.com/dateo/xtools-mcp/blob/main/internal/assetcar/xcassets.go"
    title: "Reading an .xcassets folder"
  - id: assetcar
    resource: "https://github.com/dateo/xtools-mcp/blob/main/internal/assetcar/assetcar.go"
    title: "Writing Assets.car"
  - id: references
    resource: "https://github.com/xtool-org/xtool/blob/2.0.0-beta.2/Sources/XPIF/References.swift"
    title: "xtool: .xcassets is the folder.assetcatalog file type"
  - id: rootresources
    resource: "https://github.com/xtool-org/xtool/blob/2.0.0-beta.2/Sources/XToolSupport/SwiftPMBuildDescriber+XcodeProject.swift"
    title: "xtool: root resources are copied as folders"
  - id: assetkit
    resource: "https://github.com/xtool-org/AssetKit/pull/5"
    title: "AssetKit: color renditions checked against actool 27.0"
timestamp: "2026-12-10T12:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-10T12:00:00Z }
---

# Use asset catalogs

xtool builds on Linux, where there is no `actool`. A catalog in a SwiftPM
target's resources (`.process`, the default for `.xcassets`) is given to
Swift Build as an asset catalog, which it hands to `actool`; with none in
xtool's toolset the build fails.[^references] xtools-mcp compiles the
catalogs that xtool copies into the app as they are, after the build: the
`build`, `run` and `appstore_upload` tools write an `Assets.car` in their
place.[^catalogs]

## Put the catalog where xtool copies it as it is

Pick one, by how the code loads the assets:

- **From the main bundle** (`UIImage(named:)`, `Image("name")`,
  `UIColor(named:)`, `Color("name")`, the accent color): list the catalog
  under `resources` in `xtool.yml`. xtool copies it into the top of the
  app.[^rootresources] Take it out of the SwiftPM target (`exclude`).

      resources:
        - App/Assets.xcassets

- **From the package's resource bundle** (`Bundle.module`): declare it with
  `.copy` in `Package.swift`, not `.process`:

      resources: [.copy("Assets.xcassets")]

  Load the assets with `bundle: .module` (`Image("name", bundle: .module)`,
  `UIImage(named: "name", in: .module, compatibleWith: nil)`).

After a build, each bundle that held a catalog (the app, a resource bundle,
an extension) has one `Assets.car` with all its catalogs, and the raw
folders are gone. A catalog deeper inside a bundle stays as it is, with a
warning: iOS only looks for `Assets.car` at the top of a bundle.[^catalogs]

## What is compiled

- **Image sets**: PNG and JPEG files; 1x, 2x, 3x, or a single scale;
  universal, iPhone and iPad; any and dark appearance; namespaced
  folders (`Icons/Star`).[^xcassets]
- **Color sets**: sRGB, Display P3, extended sRGB, extended linear sRGB,
  gray and extended gray, as floats, 0 to 255 or hex; any and dark
  appearance. A color set named `AccentColor` in the app's own catalog
  sets `NSAccentColorName` in `Info.plist`, unless the app sets it.[^catalogs]
- **The app icon** is not taken from an `.appiconset`: it comes from
  `iconPath` in `xtool.yml`, and `appstore_upload` puts it into the app's
  `Assets.car` next to the catalog.

The renditions follow a catalog that Xcode's `actool` wrote for an app
icon, and the parts and color records that AssetKit checked against
`actool` 27.0.[^assetcar][^assetkit]

## What is left out, with a warning

The build report lists each of these as a `warning:` line, and
`build_log` has them all:[^xcassets]

- data sets, symbol sets, and the other set types (sprite atlases,
  textures, stickers, launch images, image stacks, AR resources);
- PDF, SVG and HEIC images, also with "Preserve Vector Data";
- system color references (`systemBlueColor`);
- light and high-contrast appearances, Display P3 gamut variants,
  localized images, size classes, device subtypes, memory and graphics
  classes, and resizing (slicing);
- template rendering: such images render as original, so set
  `.renderingMode(.template)` or `withRenderingMode(.alwaysTemplate)` in
  code.

Sets for other platforms (Mac, Apple Watch, TV, car) are skipped without a
warning.

# Citations

- `catalogs`: [Compiling the catalogs in a built app](https://github.com/dateo/xtools-mcp/blob/main/catalogs.go)
- `xcassets`: [Reading an .xcassets folder](https://github.com/dateo/xtools-mcp/blob/main/internal/assetcar/xcassets.go)
- `assetcar`: [Writing Assets.car](https://github.com/dateo/xtools-mcp/blob/main/internal/assetcar/assetcar.go)
- `references`: [xtool: .xcassets is the folder.assetcatalog file type](https://github.com/xtool-org/xtool/blob/2.0.0-beta.2/Sources/XPIF/References.swift)
- `rootresources`: [xtool: root resources are copied as folders](https://github.com/xtool-org/xtool/blob/2.0.0-beta.2/Sources/XToolSupport/SwiftPMBuildDescriber+XcodeProject.swift)
- `assetkit`: [AssetKit: color renditions checked against actool 27.0](https://github.com/xtool-org/AssetKit/pull/5)

[^catalogs]: Compiling the catalogs in a built app
[^xcassets]: Reading an .xcassets folder
[^assetcar]: Writing Assets.car
[^references]: xtool: .xcassets is the folder.assetcatalog file type
[^rootresources]: xtool: root resources are copied as folders
[^assetkit]: AssetKit: color renditions checked against actool 27.0
