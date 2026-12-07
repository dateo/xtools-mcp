---
type: How-to
title: "Sign in to Apple"
description: "Give xtool an Apple Developer account to sign with, preferably an App Store Connect API key, and know what that account is used for."
status: stable
tags: [how-to, signing, apple]
timestamp: "2026-12-07T07:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-07T07:00:00Z }
---

# Sign in to Apple

xtool signs apps with an Apple Developer account. xtools-mcp never sees
that account; it only asks xtool whether it is signed in.

## With an App Store Connect API key (recommended)

Needs a paid Apple Developer Program membership. There is no password and
no two-factor prompt, and the key can be revoked on its own.

1. In [App Store Connect](https://appstoreconnect.apple.com), open
   **Users and Access › Integrations › Team Keys** and create a key.
   - Role **Developer** is enough to sign with existing certificates and
     profiles.
   - Role **Admin** is needed if xtool must register the phone or create
     certificates.
2. Note the **Key ID** and the **Issuer ID**, and download the `.p8` file.
   Apple offers the download only once.
3. Sign in:

       xtool auth login --mode key

   xtool asks for the Key ID, the Issuer ID and the path to the `.p8`
   file, and keeps the key in `~/.config/xtool`.

## With an Apple ID

    xtool auth login --mode password

Works with a free account. It uses Apple's private sign-in APIs and asks
for a two-factor code.

## What the account is used for

xtool uses Apple Developer Services: certificates, App IDs, provisioning
profiles and devices. It does not upload builds to App Store Connect or
TestFlight. Apps it installs carry a bundle ID of the form
`XTL-<id>.<bundle ID>`.

To sign out: `xtool auth logout`. Revoke a key you no longer use in App
Store Connect.
