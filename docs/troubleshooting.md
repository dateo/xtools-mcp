---
type: Runbook
title: "Troubleshooting"
description: "Symptoms of a failing build, install, launch or log read, their likely causes and what to do."
status: stable
tags: [runbook, troubleshooting]
timestamp: "2026-12-10T14:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-10T14:00:00Z }
---

# Troubleshooting

| Symptom | Likely cause | What to do |
| --- | --- | --- |
| `status` shows no device | The phone is locked, not trusted, or usbmuxd does not run | Unlock it, tap **Trust**, check `systemctl status usbmuxd`; in Docker, mount `/var/run/usbmuxd` |
| "several devices, pass udid" | More than one phone, or one by USB and by network | Pass `udid`, or set `udid` in the config |
| Hint: the iOS SDK is missing | No Darwin SDK | `xtool sdk install <Xcode.xip>` (in Docker, see [Run in Docker](how-to/docker.md#one-time-setup)) |
| Hint: sign in | xtool has no account | [Sign in to Apple](how-to/sign-in.md) |
| Hint: a certificate must be revoked | The team has too many development certificates | Run `xtool dev run` once in a terminal and answer the question |
| Installed, but not launched | Developer Mode is off, the bundle ID was not found, or the iOS version needs the developer disk image, which xtool does not mount | Turn on Developer Mode (Settings › Privacy & Security, then restart); install `ideviceinstaller` or set `installed_bundle_id`; otherwise start the app on the phone and use `logs` |
| "error: no such SDK" or the build cannot find `darwin` | The SDK is missing or was built for another Swift | `swift sdk list` must show `darwin`; install the SDK again from the Xcode version your xtool expects |
| The service cannot find `swift` or `xtool` | systemd does not read your shell profile | Set `Environment=PATH=…` in the unit, see [Install on a host](how-to/install.md#step-7-run-the-server-as-a-service) |
| The app expires after 7 days | Signed with a free Apple ID | Run it again, or use a paid membership and an API key |
| `logs` returns no lines | Wrong process name, or the app logs nothing in that time | Check `process`; use `launch: true` to catch the start; try `all_processes` with a `match` |
| "busy: build … since …" | Another build or run is going on | Wait; the call that started it gets the result |
| The client gives up during a build | Its tool timeout is shorter than the build | Raise it (Claude Code: `MCP_TOOL_TIMEOUT`) |
| HTTP answers 401 | Missing or wrong token | Send `Authorization: Bearer <token>` |
| The server does not start: "needs a token" | `--listen` on a non-loopback address without a token | Set `XTOOLS_MCP_TOKEN` or `--token-file` |
| In Docker, `auth status` says "Logged out" after a successful login, or the SDK is gone | An image before 0.1.1: Swift took the home folder of the uid from `/etc/passwd` (`/home/ubuntu` for 1000) instead of `/data`, so the files stayed in the throwaway container | Use 0.1.1 or later (it sets `CFFIXED_USER_HOME=/data`) and sign in and install the SDK again |
| `Executable "zip" is not found` while packaging | An image before 0.1.2 had no `zip` and `unzip`, which xtool runs to package the app | Use 0.1.2 or later; on a host, `apt install zip unzip` |
| "no tunnel to … after 30s" | Device control could not open a CoreDevice tunnel | Unlock the phone, check Developer Mode, and that iOS is 17.4 or newer; in Docker, mount `/var/run/usbmuxd` |
| "developer disk image: … the download failed" | No image in `ddi_dir` and no internet | Allow the download, or put a personalized image (the `Restore` folder from Xcode's iOS DDI) into `ddi_dir` |
| `screenshot` fails with "not available in RSD" | The mounted developer disk image is too old for this iOS | Put a newer personalized image into `ddi_dir`, restart the phone to unmount the old one, and try again |
| "failed to get signature from Apple … certificate signed by unknown authority" | An image without Apple Root CA, which signs gs.apple.com; Linux CA bundles leave it out | Use an image with this fix; on a host, add Apple Root CA to the system's CA certificates |
| `tap` fails: "'com.apple.coredevice.hid.indigo' is not available in RSD" | The mounted developer disk image is older than the phone's iOS | Put the `Restore` folder of the matching Xcode's `iOS_DDI.dmg` into `ddi_dir`, see [Device control](reference/configuration.md#device-control) |
| "the device is in use by another session (…)" | Another MCP session ran, launched or tapped within `lease_seconds` | Wait until the time the message names, or let that session call `release_device`; read-only tools work meanwhile |
| `find` or `tap_text`: "tesseract not found" | tesseract is not installed | `apt install tesseract-ocr tesseract-ocr-eng`; `status` shows whether it is there |
| `tap_text` taps the wrong place or finds nothing | OCR misread small or stylized text, such as icon labels | Call `find` and pass `index`, or use `tap` with the coordinates it lists |
| `crashes` names frames without file and line | `dsymutil` or `llvm-symbolizer` is missing, or the crash is from an older build whose UUID no longer matches `.build` | `apt install llvm-18`; for an old crash, reproduce it with the current build |
| `perf`: "no sample of process … in N message(s): …" | The app quit during the sampling, or this iOS sends samples in a form xtools-mcp does not read | Check the app runs (`screenshot`); otherwise report the message, which says what the phone sent |
| `launch`: "could not get pid from response" | go-ios could not read the process ID from the phone's answer; the app often starts anyway | Take a `screenshot`; if the app is open, carry on |
| `run` or `xtool install` waits at "[Installing] 100%" until it times out | iOS finishes an update of a running app only when the app quits | Turn on device control, so `run` stops the app first; without it, close the app on the phone before `run` |
| The app shows no images or colors from `Assets.xcassets` | The catalog is not in the app as a folder, or a set uses something xtools-mcp leaves out | Check the warnings in the `build` result; see [Use asset catalogs](how-to/asset-catalogs.md) |
| Build files owned by root | The container runs as root | Set `user:` to the owner of the repositories |

The full output of the last build or run of a project is in
`~/.local/state/xtools-mcp/<project>.log` (`/data/.local/state/xtools-mcp`
in the container), and the `build_log` tool reads it.
