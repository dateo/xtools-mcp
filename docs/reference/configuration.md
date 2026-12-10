---
type: Reference
title: "Configuration"
description: "The config file of xtools-mcp, its command-line flags and its environment variables."
status: stable
tags: [reference, configuration]
sources:
  - id: config
    resource: "https://github.com/dateo/xtools-mcp/blob/main/config.go"
    title: "The config file"
  - id: main
    resource: "https://github.com/dateo/xtools-mcp/blob/main/main.go"
    title: "Flags and environment"
timestamp: "2026-12-10T12:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-10T12:00:00Z }
---

# Configuration

## The config file

JSON, by default `~/.config/xtools-mcp/config.json`. Unknown keys are
refused.[^config]

```json
{
  "udid": "",
  "projects": {
    "my-app": { "path": "/home/me/src/my-app" }
  }
}
```

| Key | Default | Meaning |
| --- | --- | --- |
| `projects` | required | Projects by name. A name has letters, digits, `-`, `_` and `.` |
| `projects.*.path` | required | Absolute path of the folder with `xtool.yml` |
| `projects.*.bundle_id` | `bundleID` of `xtool.yml` | The app's bundle ID |
| `projects.*.installed_bundle_id` | looked up | The bundle ID on the device, if the lookup with `ideviceinstaller` does not find it |
| `projects.*.process` | `product` of `xtool.yml` | The app's process name, for `logs` |
| `projects.*.pre_build` | none | A command (program and arguments, no shell) run in the project folder before each xtool build. `{sdkroot}`, `{toolset}` and `{clang}` in it become xtool's iPhoneOS SDK, its `toolset/bin` and clang; it also gets `SDKROOT`, `CC` and Go on the `PATH` |
| `projects.*.app_store.entitlements` | none | For `appstore_upload`: each bundle ID of the app and its extensions, mapped to its entitlements file in the project (Xcode's). `$(AppIdentifierPrefix)`, `$(TeamIdentifierPrefix)` and `$(PRODUCT_BUNDLE_IDENTIFIER)` are expanded |
| `projects.*.app_store.variables` | none | Other `$(NAME)`s in those files, as `{"NAME": "value"}` |
| `udid` | the only connected device | The device to use when a call names none |
| `xtool` | `xtool` | The xtool binary |
| `idevicesyslog` | `idevicesyslog` | For `logs` |
| `ideviceinstaller` | `ideviceinstaller` | To find the installed bundle ID |
| `tesseract` | `tesseract` | For `find` and `tap_text` |
| `state_dir` | `~/.local/state/xtools-mcp` | Where the output of the last build of each project is kept |

## Device control

`device_control` turns on `screenshot`, `kill`, `tap`, `swipe`,
`press_button`, `set_pasteboard`, `find`, `tap_text`, `perf` and
`release_device`, and makes `launch` use
the phone's CoreDevice services through
[go-ios](https://github.com/danielpaulus/go-ios) instead of `xtool launch`.
Without the key these tools are not offered.[^config]

```json
{
  "device_control": { "bundle_ids": ["com.apple.Preferences"] },
  "projects": { "my-app": { "path": "/home/me/src/my-app" } }
}
```

| Key | Default | Meaning |
| --- | --- | --- |
| `device_control.bundle_ids` | none | Other apps `launch` may start, besides the projects' apps |
| `device_control.ddi_dir` | `<state_dir>/ddi` | The developer disk image. A personalized image here (a `Restore` folder with `BuildManifest.plist`, up to two levels down) is mounted in place of any other; else an image already mounted is kept, else go-ios downloads one |
| `device_control.state_dir` | `<state_dir>/go-ios` | go-ios' host identity |
| `device_control.tunnel_port` | `60105` | First local port of the tunnels, one per device, on localhost |
| `device_control.lease_seconds` | `300` | How long a session that acted on a device keeps it against other sessions after its last action, 10 to 3600 |
| `device_control.ocr_languages` | `eng` and `deu` where installed | tesseract's languages for `find` and `tap_text`, such as `eng+deu` |

`screenshot`, `launch` and `kill` work with the image go-ios downloads
(from Xcode 15.4). `tap`, `swipe` and `press_button` need the image of
the phone's iOS: it is `Library/Developer/CoreDevice/CandidateDDIs/iOS_DDI.dmg`
in `Xcode.app/Contents/Resources/Packages/XcodeSystemResources.pkg` of the
matching Xcode. Copy the `Restore` folder from that HFS+ image into
`ddi_dir`.

It needs iOS 17.4 or newer, Developer Mode on, and the phone unlocked and
trusting the computer. The server opens a CoreDevice tunnel to the phone in
user space, over usbmuxd, with the first device call: no TUN device and no
root. If no developer disk image is mounted, it mounts one.

The server reads the file once at start and refuses to start if a project
has no `xtool.yml` or no bundle ID.

## App Store Connect

`app_store_connect` turns on `appstore_status`, `testflight`,
`appstore_listing` and `appstore_screenshots`. It names a team API key
(Users and Access, Integrations, Team Keys) with the App Manager role or
higher.[^config]

```json
{
  "app_store_connect": {
    "key_id": "2X9R4HXF34",
    "issuer_id": "57246542-96fe-1a63-e053-0824d011072a",
    "key_path": "/home/me/.config/xtools-mcp/AuthKey_2X9R4HXF34.p8"
  }
}
```

| Key | Default | Meaning |
| --- | --- | --- |
| `app_store_connect.key_id` | required | The key's ID |
| `app_store_connect.issuer_id` | required | The team's issuer ID, shown above the keys |
| `app_store_connect.key_path` | required | The `.p8` file, an absolute path; make it readable only by the server's user (`chmod 600`) |
| `app_store_connect.base_url` | `https://api.appstoreconnect.apple.com` | For tests |

`XTOOLS_MCP_ASC_KEY_ID`, `XTOOLS_MCP_ASC_ISSUER_ID` and
`XTOOLS_MCP_ASC_KEY_PATH` set these three keys from the environment, over
the file, for example from a compose `.env`. Any of them turns the tools on.

The server signs a token with the key for each 15 minutes; the key never
leaves the host. Anyone who can call the tools can change the projects'
apps in TestFlight and their listings, but not submit them for review.

## Flags and environment

| Flag | Environment | Meaning |
| --- | --- | --- |
| `--config` | `XTOOLS_MCP_CONFIG` | The config file |
| `--listen` | `XTOOLS_MCP_LISTEN` | Serve MCP over HTTP at this address (path `/mcp`, health at `/healthz`) instead of stdio |
| `--token-file` | `XTOOLS_MCP_TOKEN` (the token itself) | The bearer token HTTP clients must send |
| `--version` | | Print the version |

Without `--listen` the server speaks MCP on stdin and stdout. With
`--listen` on an address other than loopback it refuses to start without
a token.[^main] The container image sets `XTOOLS_MCP_CONFIG=/etc/xtools-mcp/config.json`
and `XTOOLS_MCP_LISTEN=0.0.0.0:8766`.

# Citations

- `config`: [The config file](https://github.com/dateo/xtools-mcp/blob/main/config.go)
- `main`: [Flags and environment](https://github.com/dateo/xtools-mcp/blob/main/main.go)

[^config]: The config file
[^main]: Flags and environment
