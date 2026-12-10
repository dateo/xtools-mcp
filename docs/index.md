---
type: Overview
title: "xtools-mcp documentation"
description: "What xtools-mcp is, who it is for, and where each part of its documentation lives."
status: stable
tags: [overview, index]
timestamp: "2026-12-10T12:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-10T12:00:00Z }
---

# xtools-mcp documentation

xtools-mcp is an MCP server that lets an AI agent build, install, launch
and read the logs of [xtool](https://github.com/xtool-org/xtool) (SwiftPM)
iOS apps on an iPhone attached to a Linux machine. It offers a few fixed
tools for the projects you name in its configuration. The Apple account,
the signing certificates and the USB connection stay on that machine.

The documentation is a bundle of concepts in the
[Open Knowledge Format v0.2](https://github.com/GoogleCloudPlatform/knowledge-catalog/blob/main/okf/SPEC.md):
one Markdown file each, with YAML frontmatter.

| Concept | Type | What it covers |
| --- | --- | --- |
| [Architecture](architecture.md) | Architecture | The components, the trust boundaries and what goes where |
| [Install on a host](how-to/install.md) | How-to | The binary, the configuration, connecting an agent over stdio or HTTP |
| [Run in Docker](how-to/docker.md) | How-to | The container image, a compose service and the one-time setup |
| [Sign in to Apple](how-to/sign-in.md) | How-to | An App Store Connect API key or an Apple ID for signing |
| [Use asset catalogs](how-to/asset-catalogs.md) | How-to | Image and color sets from `.xcassets`, compiled into `Assets.car` |
| [Tools](reference/tools.md) | Reference | Every MCP tool: its inputs, what it runs and what it returns |
| [Configuration](reference/configuration.md) | Reference | The config file, the flags and the environment variables |
| [Troubleshooting](troubleshooting.md) | Runbook | Symptoms, causes and fixes |
| [Change log](log.md) | Reference | Changes to this bundle |

Contributing, reporting bugs and reporting vulnerabilities are described in
[CONTRIBUTING.md](../CONTRIBUTING.md) and [SECURITY.md](../SECURITY.md).
