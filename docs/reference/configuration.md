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
timestamp: "2026-12-07T07:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-07T07:00:00Z }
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
| `udid` | the only connected device | The device to use when a call names none |
| `xtool` | `xtool` | The xtool binary |
| `idevicesyslog` | `idevicesyslog` | For `logs` |
| `ideviceinstaller` | `ideviceinstaller` | To find the installed bundle ID |
| `state_dir` | `~/.local/state/xtools-mcp` | Where the output of the last build of each project is kept |

## Device control

`device_control` turns on `screenshot` and `kill`, and makes `launch` use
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
