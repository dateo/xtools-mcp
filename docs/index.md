---
okf_version: "0.2"
---

# Start here

* [What xtools-mcp is](overview.md) - What xtools-mcp is, who it is for, and what stays on the machine the iPhone is attached to.
* [Architecture](architecture.md) - How an agent's tool call becomes an xtool or libimobiledevice command on the host, and which boundaries keep the Apple account and the phone there.

# How-to guides

* [Install on a host](how-to/install.md) - Set up a Linux machine with Swift, xtool, usbmuxd and an attached iPhone, install xtools-mcp, configure a project, connect an agent and check every step on the way.
* [Run in Docker](how-to/docker.md) - Run xtools-mcp from its container image next to the host's usbmuxd, add it to a compose stack, do the one-time setup of the iOS SDK and the Apple sign-in, and check every step.
* [Sign in to Apple](how-to/sign-in.md) - Choose between an App Store Connect API key and an Apple ID, create and store the key, sign xtool in, check it, and rotate or revoke the access later.
* [Use asset catalogs](how-to/asset-catalogs.md) - How to ship image and color sets from an .xcassets folder in an xtool app, which xtools-mcp compiles into Assets.car on Linux.

# Reference

* [Tools](reference/tools.md) - The MCP tools of xtools-mcp, their inputs, the commands they run and what they return.
* [Configuration](reference/configuration.md) - The config file of xtools-mcp, its command-line flags and its environment variables.

# Runbooks

* [Troubleshooting](troubleshooting.md) - Symptoms of a failing build, install, launch or log read, their likely causes and what to do.

# History

* [Change log](log.md) - The changes to this documentation bundle, newest first.
