# xtools-mcp

[![ci](https://github.com/dateo/xtools-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/dateo/xtools-mcp/actions/workflows/ci.yml)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

An [MCP](https://modelcontextprotocol.io) server that lets an AI agent build,
install, launch and read the logs of [xtool](https://github.com/xtool-org/xtool)
(SwiftPM) iOS apps on an iPhone attached to a Linux machine.

The agent gets a few fixed tools for the projects you configure, and only
those. Your Apple account, the signing certificates and the USB connection
stay on your machine.

## Features

- **Build** with `xtool dev build` and get the compiler errors with their
  code lines, not a wall of output.
- **Run** on the phone: build, sign, install and launch in one call.
- **Read the device log** of the app's own process for up to two minutes,
  optionally from its launch.
- **Safe by construction:** tools take a project name, never a path or a
  command; commands run without a shell or a terminal; one build at a time;
  HTTP needs a bearer token beyond loopback.
- **Runs anywhere:** a single static binary, or a container image with
  xtool, Swift 6.4 and libimobiledevice that uses the host's usbmuxd.

## Quick start

On a Linux machine with xtool set up and an iPhone attached:

```sh
go install github.com/dateo/xtools-mcp@latest
mkdir -p ~/.config/xtools-mcp
echo '{"projects":{"my-app":{"path":"/home/me/src/my-app"}}}' > ~/.config/xtools-mcp/config.json
claude mcp add xtools -- xtools-mcp
```

Then ask the agent to call `status`, and to `run` `my-app`.

With Docker, see [Run in Docker](docs/how-to/docker.md); the image is
`ghcr.io/dateo/xtools-mcp`.

## Tools

| Tool | What it does |
| --- | --- |
| `status` | Projects, connected devices, whether xtool has its SDK and is signed in |
| `build` | Compile; returns errors, warnings count and the end of the output |
| `run` | Build, sign, install and launch on the phone |
| `launch` | Start the installed app |
| `logs` | The app's device log for 1 to 120 seconds |
| `build_log` | Lines of the last build's full output |
| `uninstall` | Remove the app and its data (needs confirmation) |
| `crashes` | The app's newest crash reports, its own frames named from the last build |
| `app_files` | Read the app's container: folders, files, `UserDefaults` plists |
| `screenshot`, `tap`, `swipe`, `press_button`, `set_pasteboard`, `kill` | With device control: see and work the phone's screen |
| `find`, `tap_text` | With device control: read the text on the screen, tap it by its text |
| `perf` | With device control: the app's CPU and memory for some seconds |
| `release_device` | With device control: let another agent's session act on the phone |
| `appstore_status`, `testflight`, `appstore_listing`, `appstore_screenshots` | With an App Store Connect key: TestFlight groups and notes, the store listing and screenshots; submitting for review stays manual |

Details in [Tools](docs/reference/tools.md).

## Documentation

- [Overview](docs/overview.md), [index](docs/index.md) and [architecture](docs/architecture.md)
- [Install on a host](docs/how-to/install.md) · [Run in Docker](docs/how-to/docker.md) · [Sign in to Apple](docs/how-to/sign-in.md) · [Use asset catalogs](docs/how-to/asset-catalogs.md)
- [Tools](docs/reference/tools.md) · [Configuration](docs/reference/configuration.md) · [Troubleshooting](docs/troubleshooting.md)

App extensions and entitlements are declared in the project's `xtool.yml`
(`extensions`, `entitlementsPath`); see xtool's documentation.

## Contributing and security

Bugs and ideas go to the [issues](https://github.com/dateo/xtools-mcp/issues);
how to contribute is in [CONTRIBUTING.md](CONTRIBUTING.md). Report
vulnerabilities privately, as described in [SECURITY.md](SECURITY.md).

This repository is the whole project; it has no other codebases.

## License

[Apache-2.0](LICENSE). xtool, Swift and libimobiledevice, which the
container image includes, keep their own licenses.
