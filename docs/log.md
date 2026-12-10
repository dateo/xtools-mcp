# Change log of the documentation

## 2026-12-10

* **Update**: `run` stops the app before `xtool install`, since iOS
  finishes an update of a running app only when it quits;
  [Troubleshooting](troubleshooting.md) covers an install waiting at
  "Installing 100%" and missing catalog assets, and
  [Architecture](architecture.md) says where catalogs are compiled.
* **Update**: Asset catalogs: `build`, `run` and `appstore_upload` compile
  the `.xcassets` folders xtool copies into the app (image and color sets)
  into `Assets.car`, with a warning for each asset left out; `run` installs
  with `xtool install` after `xtool dev build`. New how-to [Use asset
  catalogs](how-to/asset-catalogs.md).
* **Update**: [Architecture](architecture.md) names go-ios, tesseract and
  the LLVM tools, the device lease and the read-only app container;
  [Troubleshooting](troubleshooting.md) covers a busy device, OCR, crash
  frames without lines, `perf` without samples and a launch without a
  process ID; the how-tos list tesseract and LLVM.
* **Update**: `crashes` (crash reports, symbolicated from the last build),
  `app_files` (the app's container, read only), `perf` (CPU and memory),
  `find` and `tap_text` (text on the screen through tesseract), and
  `release_device`: one session at a time acts on a device
  (`device_control.lease_seconds`, `ocr_languages`, `tesseract`).
* **Update**: `index.md` and `log.md` follow OKF v0.2 §8 and §9: the index
  lists every concept with its description and declares `okf_version`, the
  log groups its entries under dates. The overview moved to
  [What xtools-mcp is](overview.md).

## 2026-12-08

* **Update**: `testflight` creates groups (`new_group`, `testers`); internal
  groups it creates get every build, since Apple's API cannot add one build
  to an internal group. `appstore_status` lists group testers and users.
* **Update**: `export_compliance` records a build's export compliance
  answers, which the person gives each time.
* **Update**: `appstore_upload` builds, signs for the App Store and uploads
  a build; `app_store` and `pre_build` in a project's configuration.
* **Update**: App Store Connect: `appstore_status`, `testflight`,
  `appstore_listing` and `appstore_screenshots`, with `app_store_connect` in
  the configuration or `XTOOLS_MCP_ASC_*` in the environment.

## 2026-12-07

* **Update**: `tap`, `swipe` and `press_button` wait half a second before
  returning; device control needs the iOS disk image of the phone for input.
* **Update**: Input through go-ios: `tap`, `swipe`, `press_button` and
  `set_pasteboard`; `screenshot` returns the screen's size.
* **Update**: Device control through go-ios: `screenshot`, `kill`, and
  `launch` through CoreDevice, with `device_control` in the configuration.
* **Update**: Troubleshooting: `zip` missing while packaging (the image has
  zip and unzip from 0.1.2).
* **Update**: Troubleshooting: a sign-in or SDK lost in Docker (fixed in the
  image by `CFFIXED_USER_HOME=/data`).
* **Update**: The how-tos in detail: every step with a check, the Swift 6.4
  and Xcode 27.1 that xtool 1.24 needs, the App Manager role for API keys,
  systemd and firewall, compose files, updating, backing up and removing.
  Launching on a recent iOS and app extensions corrected.
* **Creation**: First bundle for v0.1.0 (overview, architecture, install,
  Docker, sign-in, tools, configuration, troubleshooting).
