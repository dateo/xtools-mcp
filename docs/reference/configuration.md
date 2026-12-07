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
