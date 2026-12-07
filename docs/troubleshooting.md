---
type: Runbook
title: "Troubleshooting"
description: "Symptoms of a failing build, install, launch or log read, their likely causes and what to do."
status: stable
tags: [runbook, troubleshooting]
timestamp: "2026-12-07T07:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-07T07:00:00Z }
---

# Troubleshooting

| Symptom | Likely cause | What to do |
| --- | --- | --- |
| `status` shows no device | The phone is locked, not trusted, or usbmuxd does not run | Unlock it, tap **Trust**, check `systemctl status usbmuxd`; in Docker, mount `/var/run/usbmuxd` |
| "several devices, pass udid" | More than one phone, or one by USB and by network | Pass `udid`, or set `udid` in the config |
| Hint: the iOS SDK is missing | No Darwin SDK | `xtool sdk install <Xcode.xip>` (in Docker, see [Run in Docker](how-to/docker.md#one-time-setup)) |
| Hint: sign in | xtool has no account | [Sign in to Apple](how-to/sign-in.md) |
| Hint: a certificate must be revoked | The team has too many development certificates | Run `xtool dev run` once in a terminal and answer the question |
| Installed, but not launched | Developer Mode is off, or the bundle ID was not found | Turn on Developer Mode; install `ideviceinstaller` or set `installed_bundle_id` |
| `logs` returns no lines | Wrong process name, or the app logs nothing in that time | Check `process`; use `launch: true` to catch the start; try `all_processes` with a `match` |
| "busy: build … since …" | Another build or run is going on | Wait; the call that started it gets the result |
| The client gives up during a build | Its tool timeout is shorter than the build | Raise it (Claude Code: `MCP_TOOL_TIMEOUT`) |
| HTTP answers 401 | Missing or wrong token | Send `Authorization: Bearer <token>` |
| The server does not start: "needs a token" | `--listen` on a non-loopback address without a token | Set `XTOOLS_MCP_TOKEN` or `--token-file` |
| Build files owned by root | The container runs as root | Set `user:` to the owner of the repositories |

The full output of the last build or run of a project is in
`~/.local/state/xtools-mcp/<project>.log` (`/data/.local/state/xtools-mcp`
in the container), and the `build_log` tool reads it.
