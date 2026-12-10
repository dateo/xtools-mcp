---
type: Reference
title: "Tools"
description: "The MCP tools of xtools-mcp, their inputs, the commands they run and what they return."
status: stable
tags: [reference, tools, mcp]
sources:
  - id: tools
    resource: "https://github.com/dateo/xtools-mcp/blob/main/tools.go"
    title: "The MCP tools"
  - id: run
    resource: "https://github.com/dateo/xtools-mcp/blob/main/run.go"
    title: "Running commands and reading their output"
  - id: device
    resource: "https://github.com/dateo/xtools-mcp/blob/main/device.go"
    title: "Device control through go-ios"
  - id: insight
    resource: "https://github.com/dateo/xtools-mcp/blob/main/insight.go"
    title: "Crash reports, the app's files and its CPU and memory"
  - id: crash
    resource: "https://github.com/dateo/xtools-mcp/blob/main/crash.go"
    title: "Reading and symbolicating crash reports"
  - id: ocr
    resource: "https://github.com/dateo/xtools-mcp/blob/main/ocr.go"
    title: "Finding text on the screen"
  - id: lease
    resource: "https://github.com/dateo/xtools-mcp/blob/main/lease.go"
    title: "One session at a time acting on a device"
  - id: asc
    resource: "https://github.com/dateo/xtools-mcp/blob/main/asc_tools.go"
    title: "The App Store Connect tools"
  - id: assets
    resource: "https://developer.apple.com/documentation/appstoreconnectapi/uploading-assets-to-app-store-connect"
    title: "Uploading assets to App Store Connect"
  - id: catalogs
    resource: "https://github.com/dateo/xtools-mcp/blob/main/catalogs.go"
    title: "Compiling asset catalogs in a built app"
timestamp: "2026-12-10T14:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-10T14:00:00Z }
---

# Tools

Every tool takes `project`, a name from the configuration, never a
path.[^tools] Where a tool needs a device, `udid` is optional: the
default is the configured `udid`, else the only connected device.

| Tool | Runs | Changes something |
| --- | --- | --- |
| `status` | `xtool sdk status`, `xtool auth status`, `xtool devices --no-wait` | no |
| `build` | `xtool dev build --configuration …`, then compiles asset catalogs | the project's build folders |
| `run` | `xtool dev build --configuration …`, asset catalogs, `xtool install --udid … <app>`, then `xtool launch` | installs on the phone |
| `launch` | `xtool launch --udid … <installed bundle ID>` | starts the app |
| `logs` | `idevicesyslog -u … --no-colors -p <process> [-m <match>]` | no |
| `build_log` | reads the saved output | no |
| `uninstall` | `xtool uninstall --udid … <installed bundle ID>` | removes the app and its data |
| `screenshot` | go-ios, CoreDevice screen capture (device control only) | no |
| `kill` | go-ios, CoreDevice app service (device control only) | stops the app |
| `tap`, `swipe` | go-ios, CoreDevice digitizer (device control, iOS 27) | touches the screen |
| `press_button` | go-ios, CoreDevice buttons (device control, iOS 27) | presses a button |
| `set_pasteboard` | go-ios, pasteboard service (device control) | replaces the pasteboard |
| `find` | a screenshot through `tesseract` (device control) | no |
| `tap_text` | `find`, then a tap (device control, iOS 27) | touches the screen |
| `perf` | go-ios, instruments sysmontap (device control) | no |
| `release_device` | nothing on the phone (device control) | frees this session's devices |
| `crashes` | go-ios, crash report services over usbmuxd | moves the phone's pending reports into its report folder |
| `app_files` | go-ios, house_arrest over usbmuxd | no |
| `appstore_status` | App Store Connect API (`app_store_connect` only) | no |
| `testflight` | App Store Connect API | TestFlight groups and What to Test |
| `appstore_listing` | App Store Connect API | the listing of a version in preparation |
| `appstore_screenshots` | App Store Connect API | the screenshots of a version in preparation |
| `appstore_upload` | xtool, rcodesign, App Store Connect API | a new build from a release build |
| `export_compliance` | App Store Connect API | a build's export compliance answers |

With `device_control` in the [configuration](configuration.md#device-control),
`launch` (also the one at the end of `run`) goes through go-ios instead of
`xtool launch`, and the tools below that need device control are
there.[^device]

## status

The projects with their bundle ID and process, whether a job is running,
the SDK status, whether xtool is signed in (only yes or no), whether
`idevicesyslog` and `ideviceinstaller` are installed, and the connected
devices.

## build

| Input | |
| --- | --- |
| `project` | required |
| `configuration` | `debug` (default) or `release` |

Compiles without signing and without a device. The result says whether it
succeeded and how long it took, and lists:[^run]

- the compiler errors (up to 60), each with the lines that show the code;
- the number of warnings;
- a hint for known setup problems (no SDK, not signed in, a certificate to
  revoke);
- the last 60 lines of the output, then what happened to the asset
  catalogs.

After a successful build, the raw asset catalogs (`*.xcassets`) that xtool
copied into the app become an `Assets.car` in each bundle that holds them;
every asset left out is a `warning:` line. See
[Use asset catalogs](../how-to/asset-catalogs.md).[^catalogs]

A failed build is an error result. The whole output is saved for
`build_log`.

## run

| Input | |
| --- | --- |
| `project` | required |
| `configuration` | `debug` (default) or `release` |
| `udid` | optional |
| `no_launch` | install only |

Builds like `build` (asset catalogs included), signs and installs the
app with `xtool install`, then launches it, and reports like `build`.
`xtool dev run` would install the app before its catalogs are compiled; it
is `xtool dev build` followed by the installer that `xtool install` runs,
so `run` calls those two.[^catalogs] If the launch fails, the result says so; the app stays installed.

iOS finishes an update of a running app only after the app quits. Until
then `xtool install` (and `xtool dev run`) waits at "[Installing] 100%".
With device control on, `run` stops the app before it installs. Without
device control, close the app on the phone first. If the install times
out at that point, the result says so.

## launch

| Input | |
| --- | --- |
| `project` | required |
| `udid` | optional |

Starts the installed app. The installed bundle ID is `installed_bundle_id`
from the configuration if set, else the one `ideviceinstaller` lists for
the project (xtool installs as `XTL-<id>.<bundle ID>`), else the plain
bundle ID. Launching needs Developer Mode on the phone.

With device control, `launch` takes `project` or `bundle_id`, one of the
other apps `device_control.bundle_ids` allows. It restarts an app that
runs already and returns the process ID.

## screenshot

| Input | |
| --- | --- |
| `udid` | optional |

Only with device control. Returns a PNG of the screen as MCP image
content, and its size in pixels. `tap` and `swipe` take coordinates in
these pixels.

## tap

| Input | |
| --- | --- |
| `x`, `y` | pixels of the screenshot, from the top left, portrait |
| `hold_ms` | 0 to 5000; default a tap, longer for a long press |
| `udid` | optional |

Only with device control, on iOS 27 or newer. Without a screenshot of the
device since the server started, `tap` takes one first to learn the
screen's size. A point off the screen is refused.

`tap`, `swipe` and `press_button` return half a second after acting, so
a `screenshot` right after shows the result rather than the animation.

## swipe

| Input | |
| --- | --- |
| `from_x`, `from_y`, `to_x`, `to_y` | pixels of the screenshot |
| `duration_ms` | 50 to 5000, default 300 |
| `edge` | `top`, `bottom`, `left` or `right` |
| `udid` | optional |

Only with device control, on iOS 27 or newer. Moves one finger in a
straight line. iOS starts a system gesture only from a swipe that comes
over an edge: set `edge` to `bottom` to go home, `top` for the
notifications, `left` to go back.

## press_button

| Input | |
| --- | --- |
| `button` | `home`, `lock`, `volumeup`, `volumedown`, `action` or `cameracontrol` |
| `udid` | optional |

Only with device control, on iOS 27 or newer. A phone without the button
ignores it.

## set_pasteboard

| Input | |
| --- | --- |
| `text` | 1 to 4096 characters |
| `udid` | optional |

Only with device control. go-ios cannot type, so this is how to enter
text: put it on the pasteboard, long-press the field with `tap` and
`hold_ms`, then tap **Paste**. The server does not read the pasteboard.

## find

| Input | |
| --- | --- |
| `text` | optional: only lines that contain it, case and spacing ignored |
| `udid` | optional |

Only with device control, and with `tesseract` on the host.[^ocr] Takes a
screenshot, reads its text and returns each line with its center and box
in screenshot pixels, which `tap` takes. The languages are
`device_control.ocr_languages`, else English and German where tesseract
has them. The phone's accessibility service is no help here: on a real
device it reports no element frames.

## tap_text

| Input | |
| --- | --- |
| `text` | required: the text to tap, as the screen shows it |
| `index` | which match, from 1, when several lines match |
| `hold_ms` | 0 to 5000; default a tap |
| `udid` | optional |

Only with device control, on iOS 27 or newer. Reads a fresh screenshot
like `find` and taps the center of the matching line. A line that is the
text exactly wins over lines that only contain it; otherwise several
matches need `index`. With no match the call fails and lists what the
screen shows.

## perf

| Input | |
| --- | --- |
| `project` | required |
| `seconds` | 2 to 60, default 10 |
| `udid` | optional |

Only with device control. Samples the running app's process once a
second through instruments and returns its CPU (100% is one core), its
memory footprint at the start, the end and the peak, and a row per
sample.[^insight] The app must run: `launch` it first.

## release_device

No input. Only with device control.[^lease] A session that acts on a
device (`run`, `launch`, `kill`, `tap`, `swipe`, `press_button`,
`set_pasteboard`, `tap_text`, `uninstall`) holds it; another session that
tries to act on it gets an error naming the holder and when it is free.
The hold ends `device_control.lease_seconds` (default 300) after the
holder's last action, when the holder disconnects, or with this tool.
Reading tools (`screenshot`, `find`, `logs`, `crashes`, `app_files`,
`perf`) need no hold. `status` lists the holds.

## crashes

| Input | |
| --- | --- |
| `project` | required |
| `count` | the newest 1 to 5 reports, default 1 |
| `udid` | optional |

Reads the crash reports whose name starts with the project's `process`.
Needs only usbmuxd, not device control.[^crash] For each report it returns
the exception, the termination reason, the runtime's messages (a Swift
`fatalError` or a failed `precondition` with its file and line) and the
crashed thread. Frames in the app's own binaries are named from the
unstripped binary in the project's `.build` folder whose UUID matches the
crash: with `dsymutil` and `llvm-symbolizer` on the host with function,
file and line, else with the function from the symbol table. Swift names
are demangled with `swift-demangle` where it is there. When no binary
matches (the crash is from an older build), the names iOS wrote into the
report stay, without file and line. Reports that are
not iOS 15 JSON come back as text, cut at 16 KiB.

## app_files

| Input | |
| --- | --- |
| `project` | required |
| `path` | a folder or file in the app's container; default `/` |
| `offset` | the first byte to read of a file |
| `udid` | optional |

Reads the installed app's container: the whole of it for an app xtool
installed (development signed), else only `Documents`. Needs only
usbmuxd. A folder is listed; of a file up to 64 KiB are returned, as text
when they are text, binary plists (such as
`/Library/Preferences/<bundle ID>.plist`, the app's `UserDefaults`) as
XML, other files as a hex preview. `..` cannot leave the container. It
never writes.

## kill

| Input | |
| --- | --- |
| `project` | required |
| `udid` | optional |

Only with device control. Stops the processes whose executable is the
project's `process` inside an `.app`; its extensions keep running.

## logs

| Input | |
| --- | --- |
| `project` | required |
| `udid` | optional |
| `seconds` | 1 to 120, default 15 |
| `match` | only lines containing this text |
| `launch` | launch the app after the log is open, to catch its start |
| `all_processes` | every process instead of the app's; needs `match` |

Returns the log lines, up to 64 KiB. Without `all_processes` only the
project's process (`process` in the configuration, else `product` in
`xtool.yml`) is read.

## build_log

| Input | |
| --- | --- |
| `project` | required |
| `match` | only lines containing this text |
| `from` | first line, 1-based; default: the last lines |
| `lines` | up to 500, default 200 |

Numbered lines of the last `build` or `run` of the project.

## uninstall

| Input | |
| --- | --- |
| `project` | required |
| `udid` | optional |
| `confirm` | the project name again |

Removes the app with all its data. Without `confirm` equal to the project
name it refuses and changes nothing.

## App Store Connect

With `app_store_connect` in the [configuration](configuration.md#app-store-connect)
four more tools prepare a release in App Store Connect.[^asc] They find
the app by the project's bundle ID; its record must exist (Apple's API
cannot create one). None of them submits anything for review: a person
does that in App Store Connect.

### appstore_status

The app's eight newest builds with their processing state, export
compliance and internal TestFlight state; its TestFlight groups (internal or
external) with their testers; the App Store Connect users, who are the
possible testers of internal groups (listed only when the key may read
users); and its App Store versions with their state and languages.

### testflight

| Input | |
| --- | --- |
| `project` | required |
| `build` | the build number; default the newest processed build |
| `groups` | TestFlight group names; ask the person which ones |
| `new_group` | `internal` or `external`: create the named groups that do not exist yet, as this kind; internal ones get every build |
| `testers` | emails of testers for the groups this call creates; for an internal group, App Store Connect users |
| `whats_new` | What to Test, up to 4000 characters |
| `locale` | the language of `whats_new`, default `en-US` |

Needs `groups`, `whats_new` or both, and a build in state `VALID`. A group
that does not exist is an error naming the app's groups, unless
`new_group` says to create it; create one only when the person said so.
The tool adds the build to each external group; their testers get it after
Apple's beta review, which the tool does not request. Apple's API cannot add
a build to an internal group (it answers 422 from either side): an internal
group with access to all builds has every build already, for the others a
person adds it in App Store Connect. So an internal group this tool creates
gets every build. The result names each group it could not add the build
to, then the build's internal TestFlight state.

### appstore_listing

| Input | |
| --- | --- |
| `project`, `version` | required; `version` such as `1.2` |
| `locale` | default `en-US` |
| `description`, `keywords`, `promotional_text`, `whats_new`, `support_url`, `marketing_url` | the listing in that language |
| `copyright` | for the version |
| `build` | a processed build to attach |

Creates the version when the app has none with that number. Only the
fields given change. Apple refuses `whats_new` on an app's first version.

### appstore_screenshots

| Input | |
| --- | --- |
| `project`, `version` | required |
| `display_type` | Apple's name, such as `APP_IPHONE_67` or `APP_IPAD_PRO_3GEN_129` |
| `files` | 1 to 10 PNG or JPEG files, relative to the project folder |
| `locale` | default `en-US` |
| `replace` | remove the set's current screenshots first |

Each file is reserved, sent in the parts Apple names, and committed with
its MD5, as Apple describes.[^assets] Files must stay inside the project
folder, also through symlinks, and be at most 20 MB. Apple then checks
the pixel size against the display type.

### appstore_upload

| Input | |
| --- | --- |
| `project` | required; the project needs `app_store` in the configuration |
| `dry_run` | build, sign and pack the `.ipa`, but do not upload it |

The tool builds for release and works on a copy in
`xtool/AppStore/<build>/` in the project:

1. Every bundle gets the build number, the current UTC minute
   (`YYYYMMDDHHMM`), and the `DTXcode` and `DTXcodeBuild` of the Xcode that
   xtool's SDK came from.
2. The app gets an `Assets.car` with its 1024 pixel icon, the 120 and 152
   pixel icons and `CFBundleIcons`, as Xcode makes them. The asset
   catalogs xtool copied into the app are compiled as in `build`; the
   app's own catalog goes into the same `Assets.car` as the icon.
3. The bundles are signed with `rcodesign`, with an Apple Distribution
   certificate and an App Store profile per bundle ID. The tool makes both
   through the API and keeps the certificate's key in the state folder. It
   never revokes a certificate, and it only replaces profiles named
   `xtools-mcp <bundle ID>`.
4. The entitlements come from the files `app_store.entitlements` names,
   with `$(...)` expanded and each one checked against the profile;
   `aps-environment` takes the profile's value.
5. The `.ipa` goes up with the Build Uploads API. The tool waits up to 10
   minutes for Apple to take it.

The build goes to no TestFlight group, and the tool does not answer export
compliance.

### export_compliance

| Input | |
| --- | --- |
| `project`, `build` | required |
| `non_exempt_encryption` | required: the app uses encryption that is not exempt |
| `third_party_cryptography`, `proprietary_cryptography` | which algorithms; with `non_exempt_encryption`, one or both |
| `french_store` | the app is sold in France; refused, because that needs documents |
| `description` | what the encryption is for, when a new declaration is needed |

The answers are the app owner's legal statement. The calling agent asks the
person for each of them every time; the tool never fills one in. Apple
takes an encryption declaration only where documents are due: for
proprietary algorithms the tool reuses the app's open declaration with the
same answers or makes one, and links the build to it. Standard algorithms
outside France need none; then only the build's answer is set. The tool
reports the build's TestFlight state afterwards, and `appstore_status`
shows each build's answer and TestFlight state.

## Limits

- One `build` or `run` at a time; another is refused with what is
  running.
- Builds and runs stop after 45 minutes or when the client cancels; device
  commands after 2 minutes.
- Commands never get a terminal. Where xtool would ask a question, the call
  fails with a hint.

# Citations

- `tools`: [The MCP tools](https://github.com/dateo/xtools-mcp/blob/main/tools.go)
- `run`: [Running commands and reading their output](https://github.com/dateo/xtools-mcp/blob/main/run.go)
- `device`: [Device control through go-ios](https://github.com/dateo/xtools-mcp/blob/main/device.go)
- `insight`: [Crash reports, the app's files and its CPU and memory](https://github.com/dateo/xtools-mcp/blob/main/insight.go)
- `crash`: [Reading and symbolicating crash reports](https://github.com/dateo/xtools-mcp/blob/main/crash.go)
- `ocr`: [Finding text on the screen](https://github.com/dateo/xtools-mcp/blob/main/ocr.go)
- `lease`: [One session at a time acting on a device](https://github.com/dateo/xtools-mcp/blob/main/lease.go)
- `asc`: [The App Store Connect tools](https://github.com/dateo/xtools-mcp/blob/main/asc_tools.go)
- `assets`: [Uploading assets to App Store Connect](https://developer.apple.com/documentation/appstoreconnectapi/uploading-assets-to-app-store-connect)
- `catalogs`: [Compiling asset catalogs in a built app](https://github.com/dateo/xtools-mcp/blob/main/catalogs.go)

[^tools]: The MCP tools
[^run]: Running commands and reading their output
[^device]: Device control through go-ios
[^insight]: Crash reports, the app's files and its CPU and memory
[^crash]: Reading and symbolicating crash reports
[^ocr]: Finding text on the screen
[^lease]: One session at a time acting on a device
[^asc]: The App Store Connect tools
[^assets]: Uploading assets to App Store Connect
[^catalogs]: Compiling asset catalogs in a built app
