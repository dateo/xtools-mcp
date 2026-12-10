---
type: Reference
title: "Change log of the documentation"
description: "The changes to this documentation bundle, newest first."
status: stable
tags: [reference, history]
timestamp: "2026-12-10T12:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-10T12:00:00Z }
---

# Change log of the documentation

- 2026-12-10: `crashes` (crash reports, symbolicated from the last build),
  `app_files` (the app's container, read only), `perf` (CPU and memory),
  `find` and `tap_text` (text on the screen through tesseract), and
  `release_device`: one session at a time acts on a device
  (`device_control.lease_seconds`, `ocr_languages`, `tesseract`).
- 2026-12-08: `testflight` creates groups (`new_group`, `testers`); internal
  groups it creates get every build, since Apple's API cannot add one build
  to an internal group. `appstore_status` lists group testers and users.
- 2026-12-08: `export_compliance` records a build's export compliance
  answers, which the person gives each time.
- 2026-12-08: `appstore_upload` builds, signs for the App Store and
  uploads a build; `app_store` and `pre_build` in a project's configuration.
- 2026-12-08: App Store Connect: `appstore_status`, `testflight`,
  `appstore_listing` and `appstore_screenshots`, with `app_store_connect` in
  the configuration or `XTOOLS_MCP_ASC_*` in the environment.
- 2026-12-07: `tap`, `swipe` and `press_button` wait half a second before
  returning; device control needs the iOS disk image of the phone for input.
- 2026-12-07: Input through go-ios: `tap`, `swipe`, `press_button` and
  `set_pasteboard`; `screenshot` returns the screen's size.
- 2026-12-07: Device control through go-ios: `screenshot`, `kill`, and
  `launch` through CoreDevice, with `device_control` in the configuration.
- 2026-12-07: Troubleshooting: `zip` missing while packaging (the image
  has zip and unzip from 0.1.2).
- 2026-12-07: Troubleshooting: a sign-in or SDK lost in Docker (fixed in
  the image by `CFFIXED_USER_HOME=/data`).
- 2026-12-07: The how-tos in detail: every step with a check, the
  Swift 6.4 and Xcode 27.1 that xtool 1.24 needs, the App Manager role for
  API keys, systemd and firewall, compose files, updating, backing up and
  removing. Launching on a recent iOS and app extensions corrected.
- 2026-12-07: First bundle for v0.1.0 (overview, architecture, install,
  Docker, sign-in, tools, configuration, troubleshooting).
