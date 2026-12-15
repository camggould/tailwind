<div align="center">

<img src="assets/icon.svg" alt="Tailwind" width="76" height="76" />

# tailwind

**Deploy signed iOS builds from your Mac to your iPhone over Tailscale — no TestFlight waits, no companion app, no App Store Connect keys.**

[![CI](https://github.com/camggould/tailwind/actions/workflows/ci.yml/badge.svg)](https://github.com/camggould/tailwind/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![macOS](https://img.shields.io/badge/macOS-LaunchAgent-111114?logo=apple&logoColor=white)](#quickstart)
[![Zero Dependencies](https://img.shields.io/badge/dependencies-0-16A34A)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-0A84FF.svg)](LICENSE)

[Quickstart](#quickstart) · [How It Works](#how-it-works) · [Build Recipe](#building-a-signed-ipa) · [Coding Agents](#using-with-coding-agents) · [CLI & HTTP API](#cli-reference) · [Troubleshooting](#troubleshooting)

</div>

---

```console
$ tailwind push ./build/MyApp.ipa --commit "$(git rev-parse --short HEAD)" --notes "Fix onboarding"
Published MyApp v1.4.0 (42) [20261215-140211-a1b2c3d-9f4e]
Bundle ID:   com.example.myapp (ad-hoc)
LAN install: device unavailable on LAN; ready via Tailscale OTA
Safari page: https://my-mac.tail1234.ts.net:8787/apps/myapp
```

Tailwind is a single-binary macOS CLI and background daemon that takes any pre-built `.ipa` (or `.xcarchive`) and handles delivery: silent install via `devicectl` when your iPhone is on local Wi-Fi, and 1-tap Safari over-the-air (`itms-services://`) install over Tailscale HTTPS from anywhere on 5G or work Wi-Fi.

## How It Works

```mermaid
flowchart LR
    Build["Any Build Tool / Agent<br/>xcodebuild · Fastlane · CI"] -->|"tailwind push App.ipa"| TW["Tailwind Daemon<br/>127.0.0.1:8787"]
    TW --> Store["Release Store<br/>~/.local/share/tailwind"]
    TW -->|"Home Wi-Fi / USB"| LAN["xcrun devicectl<br/>0-tap install"]
    TW -->|"5G / Work Wi-Fi / Travel"| TS["tailscale serve HTTPS<br/>Let's Encrypt TLS · tailnet-only"]
    TS --> Safari["iPhone Safari<br/>1-tap Install + Rollback"]
```

1. **Inspect:** Reads `Info.plist` and `embedded.mobileprovision` directly from the `.ipa` and warns if the profile is App Store-only, expired, or missing your device UDID.
2. **Install locally when nearby:** Wakes the CoreDevice wireless tunnel (`xcrun devicectl`) and installs silently when your paired iPhone is reachable on LAN or USB.
3. **Publish remotely everywhere:** Serves Apple's `manifest.plist`, byte-range `.ipa` downloads, and a dark/light mobile Safari page with 1-tap install and release rollback over Tailscale's private HTTPS certificate.

## Why Tailwind

| | Xcode Wireless (`devicectl`) | TestFlight | Tailwind |
|---|---|---|---|
| **Works off home Wi-Fi (5G / work)** | No (mDNS / link-local only) | Yes | **Yes** (Tailscale L3 HTTPS) |
| **Time from `.ipa` to phone** | Seconds | 5–15 min processing | **Instant** |
| **App Store Connect keys / 2FA** | None | Required | **None** |
| **Extra iOS app to maintain** | None | TestFlight | **None** (native Safari OTA) |
| **Rollback to older builds** | Manual rebuild | Manual | **1 tap** on Safari page |
| **Coding-agent friendly** | Fails off LAN | Slow & brittle | **Single `--json` call or HTTP POST** |

## Quickstart

**Requirements:** macOS, Xcode Command Line Tools, Go 1.24+, and [Tailscale](https://tailscale.com) with **MagicDNS** and **HTTPS Certificates** enabled in your tailnet admin console.

```bash
# 1. Install
go install github.com/camggould/tailwind/cmd/tailwind@latest

# 2. Detect MagicDNS, configure tailscale serve, and install the LaunchAgent
tailwind init
tailwind daemon install

# 3. Push any signed Ad-Hoc or Development .ipa
tailwind push ./build/MyApp.ipa
```

<details>
<summary>Or build from source (~/.local/bin/tailwind)</summary>

```bash
git clone https://github.com/camggould/tailwind.git && cd tailwind
make install
```

</details>

Open the printed Tailscale HTTPS URL in Safari on your iPhone and tap **Install**.

## Building a Signed `.ipa`

Tailwind stays out of git and Xcode so it works with any repo, branch, or build tool. Minimal 3-step `xcodebuild` recipe:

```bash
# 1. Archive
xcodebuild -project MyApp.xcodeproj -scheme MyApp -configuration Release \
  -destination 'generic/platform=iOS' -archivePath ./build/MyApp.xcarchive -allowProvisioningUpdates archive

# 2. Export signed Ad-Hoc .ipa (method = release-testing)
xcodebuild -exportArchive -archivePath ./build/MyApp.xcarchive \
  -exportOptionsPlist ./ExportOptions.plist -exportPath ./build/export -allowProvisioningUpdates

# 3. Deploy
tailwind push ./build/export/MyApp.ipa --app myapp --commit "$(git rev-parse --short HEAD)" --json
```

> **Tip:** Passing a `.xcarchive` directly (`tailwind push ./build/MyApp.xcarchive`) automatically exports a temporary `release-testing` `.ipa` using the archive's embedded Team ID.

<details>
<summary>Minimal <code>ExportOptions.plist</code> for OTA installs</summary>

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>method</key><string>release-testing</string>
  <key>signingStyle</key><string>automatic</string>
  <key>teamID</key><string>YOUR_APPLE_TEAM_ID</string>
  <key>compileBitcode</key><false/>
  <key>thinning</key><string>&lt;none&gt;</string>
</dict>
</plist>
```

</details>

## Using with Coding Agents

Drop these two lines into your repo's `AGENTS.md` or `CLAUDE.md`:

```markdown
To deploy an iOS build to the user's iPhone, export a signed `release-testing` `.ipa` and run:
`tailwind push <path/to/App.ipa> --app <slug> --commit "$(git rev-parse --short HEAD)" --branch "$(git branch --show-current)" --notes "<short summary>" --json`
Share `page_url` from the JSON output with the user (or note `lan_installed: true` if installed over Wi-Fi).
```

<details>
<summary>Sample <code>--json</code> output</summary>

```json
{
  "app": "myapp",
  "release": {
    "id": "20261215-140211-a1b2c3d-9f4e",
    "bundle_id": "com.example.myapp",
    "short_version": "1.4.0",
    "build_version": "42",
    "profile_type": "ad-hoc",
    "size_bytes": 14829104
  },
  "page_url": "https://my-mac.tail1234.ts.net:8787/apps/myapp",
  "manifest_url": "https://my-mac.tail1234.ts.net:8787/apps/myapp/releases/20261215-140211-a1b2c3d-9f4e/manifest.plist",
  "ipa_url": "https://my-mac.tail1234.ts.net:8787/apps/myapp/releases/20261215-140211-a1b2c3d-9f4e/app.ipa",
  "install_url": "itms-services://?action=download-manifest&url=https%3A%2F%2Fmy-mac.tail1234.ts.net%3A8787%2Fapps%2Fmyapp%2Freleases%2F20261215-140211-a1b2c3d-9f4e%2Fmanifest.plist",
  "lan_installed": false,
  "lan_status": "device unavailable on LAN; ready via Tailscale OTA"
}
```

</details>

## CLI Reference

| Command | Purpose |
|---|---|
| `tailwind init [--https-port N] [--local-port N] [--device UDID] [--keep N] [--no-serve]` | Detect Tailscale MagicDNS, pick free local/HTTPS ports, write config, configure `tailscale serve` |
| `tailwind push <App.ipa\|.xcarchive> [--app slug] [--name title] [--commit sha] [--branch name] [--notes text] [--device udid] [--ota-only] [--keep N] [--notify-cmd cmd] [--webhook-url url] [--json]` | Inspect, store, prune, optionally LAN-install, fire hooks, and publish OTA |
| `tailwind apps [--json]` | List published apps and latest versions |
| `tailwind releases <slug> [--json]` | List release history for an app (newest first) |
| `tailwind remove <slug> [--release id]` | Delete an app or a single release |
| `tailwind status [--app slug] [--json]` | Show daemon health, Tailscale URL, and app links |
| `tailwind devices [--json]` | List paired physical iOS devices via `xcrun devicectl` |
| `tailwind daemon <run\|install\|uninstall\|restart\|status\|logs>` | Run foreground server or manage `~/Library/LaunchAgents/io.tailwind.daemon.plist` |
| `tailwind serve <setup\|status\|off>` | Manage only Tailwind's `tailscale serve` HTTPS port |
| `tailwind doctor` | Verify config, Tailscale, `tailscale serve`, daemon, and macOS tools |

## HTTP API

The daemon binds strictly to `127.0.0.1:<local_port>` and is exposed only to your tailnet via `tailscale serve`:

| Endpoint | Purpose |
|---|---|
| `GET /` · `GET /apps/<slug>` | Mobile-first dark/light Safari dashboard & 1-tap install/rollback page |
| `GET /apps/<slug>/manifest.plist` | Latest Apple OTA manifest (`application/xml`, `Cache-Control: no-store`) |
| `GET /apps/<slug>/app.ipa` | Latest `.ipa` with `Content-Length`, `Accept-Ranges: bytes`, and `206` range support |
| `GET /apps/<slug>/releases/<id>/{manifest.plist,app.ipa}` | Pinned release manifest & binary for rollback and cache-busting |
| `GET /api/status` · `GET /api/apps/<slug>/releases` | Daemon status and release history JSON |
| `POST /api/apps/<slug>/releases` | Publish via `multipart/form-data` (`file`), raw `.ipa` body, or JSON `{"path":"/abs/App.ipa"}` |
| `DELETE /api/apps/<slug>/releases/<id>` | Delete a stored release |
| `GET /healthz` | Health probe (`{"ok":true,"service":"tailwind"}`) |

<details>
<summary>Configuration (<code>~/.config/tailwind/config.json</code>) & Post-Push Hooks</summary>

User config lives in `~/.config/tailwind/config.json` and release artifacts live in `~/.local/share/tailwind/releases/`:

```json
{
  "tailscale_host": "my-mac.tail1234.ts.net",
  "https_port": 8787,
  "local_port": 8787,
  "default_device": "00008110-0011223344556677",
  "keep_releases": 10,
  "notify_cmd": "",
  "webhook_url": "",
  "apps": {
    "myapp": {
      "name": "My App",
      "keep_releases": 15
    }
  }
}
```

Pass `--notify-cmd` (e.g. `curl -d "$TAILWIND_PAGE_URL" ntfy.sh/my-topic`) or `--webhook-url` to send push notifications after each release. `notify_cmd` runs via `/bin/sh -c` with:

`TAILWIND_APP`, `TAILWIND_RELEASE_ID`, `TAILWIND_BUNDLE_ID`, `TAILWIND_VERSION`, `TAILWIND_BUILD`, `TAILWIND_SHA`, `TAILWIND_BRANCH`, `TAILWIND_NOTES`, `TAILWIND_PAGE_URL`, `TAILWIND_MANIFEST_URL`, `TAILWIND_IPA_URL`, `TAILWIND_INSTALL_URL`, `TAILWIND_LAN_INSTALLED`.

</details>

## Security & Privacy

| Surface | Behavior |
|---|---|
| **Network exposure** | Daemon binds only to `127.0.0.1`; `tailscale serve` exposes HTTPS strictly inside your private tailnet (never Tailscale Funnel). |
| **TLS certificates** | Apple-trusted Let's Encrypt certificate provisioned automatically by Tailscale for your MagicDNS host. |
| **Credentials & cloud** | Zero external services, zero analytics, zero App Store Connect keys; all state stays in `~/.config/tailwind` and `~/.local/share/tailwind`. |

## Troubleshooting

| Symptom | Fix |
|---|---|
| **"Unable to install" on iPhone** | Export with `release-testing` (Ad-Hoc) or `development` — never App Store — and confirm your iPhone UDID is in the profile (`tailwind push` warns automatically). |
| **Safari can't connect** | Verify Tailscale is connected on both Mac and iPhone, MagicDNS + HTTPS Certificates are enabled, and run `tailwind doctor`. |
| **Developer Mode required** | Enable **Settings → Privacy & Security → Developer Mode** on your iPhone on first sideloaded install. |
| **Port already in use** | `tailwind init` skips occupied local and `tailscale serve` ports automatically; `tailwind serve off` removes only Tailwind's port. |

## License

[MIT](LICENSE) © 2026 Cameron Gould
