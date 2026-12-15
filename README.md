# Tailwind

**Deploy signed iOS builds from your Mac to your iPhone over Tailscale — no TestFlight waits, no extra iOS app, no App Store Connect API keys.**

Tailwind is a single-binary macOS CLI and background daemon that takes a pre-built `.ipa` (or `.xcarchive`) and handles delivery: silent zero-tap install over local Wi-Fi when your iPhone is nearby, and 1-tap Safari over-the-air (`itms-services://`) install over Tailscale HTTPS from anywhere (5G, work Wi-Fi, travel).

Tailwind does **not** own git or Xcode builds. You, your CI, or your coding agent build whatever commit you want, then hand the `.ipa` to `tailwind push`.

## How It Works

```mermaid
flowchart LR
    Build["Any Build Tool / Agent<br/>(xcodebuild, Fastlane, CI)"] -->|"tailwind push App.ipa"| TW["Tailwind CLI + Daemon<br/>(127.0.0.1:8787)"]
    TW --> Store["Release Store<br/>~/.local/share/tailwind/releases"]
    TW -->|"On Home Wi-Fi / USB"| LAN["xcrun devicectl<br/>(0-tap silent install)"]
    TW -->|"Anywhere (5G / Work Wi-Fi)"| TS["tailscale serve HTTPS<br/>(Let's Encrypt TLS, tailnet-only)"]
    TS --> Safari["iPhone Safari<br/>1-tap itms-services:// Install + Rollback"]
```

1. **Inspect:** Reads `Info.plist` and `embedded.mobileprovision` directly from the `.ipa` and warns if the profile is App Store-only, expired, or missing your device UDID.
2. **Deliver locally when home:** Wakes the CoreDevice tunnel (`xcrun devicectl`) and installs silently when your paired iPhone is on LAN or USB.
3. **Publish remotely everywhere:** Serves `manifest.plist` (`application/xml`, `Cache-Control: no-store`), byte-range `.ipa` downloads, and a mobile-first Safari install/rollback page over Tailscale's private HTTPS certificate.

## Why Tailwind

| | Xcode Wireless (`devicectl`) | TestFlight | Tailwind |
|---|---|---|---|
| **Works off home Wi-Fi (5G / work)** | No (mDNS / link-local only) | Yes | Yes (Tailscale L3 HTTPS) |
| **Deploy time after `.ipa` exists** | Seconds | 5–15 min processing | Instant |
| **App Store Connect keys / auth** | None | Required (expires / 2FA) | None |
| **Extra iOS companion app** | None | TestFlight app | None (native Safari OTA) |
| **Rollback to previous builds** | Manual rebuild | Manual | 1 tap on Safari page |
| **Coding-agent friendly** | Fails off LAN | Slow & brittle | Single `--json` command or HTTP POST |

## Quickstart

**Prerequisites:** macOS with Xcode Command Line Tools, Go 1.24+, and [Tailscale](https://tailscale.com) with **MagicDNS** and **HTTPS Certificates** enabled in your tailnet admin settings.

```bash
# 1. Build and install the binary (~/.local/bin/tailwind)
git clone https://github.com/camggould/tailwind.git && cd tailwind
make install

# 2. Detect your Tailscale MagicDNS host, configure tailscale serve, and start the LaunchAgent
tailwind init
tailwind daemon install

# 3. Push any signed Ad-Hoc or Development .ipa
tailwind push ./build/MyApp.ipa --commit "$(git rev-parse --short HEAD)" --notes "Fix onboarding"
```

Open the printed Tailscale HTTPS URL on your iPhone in Safari and tap **Install**.

## Building a Signed `.ipa` and Pushing

Tailwind is artifact-first so it works with any project layout. A minimal 3-step `xcodebuild` recipe:

```bash
# 1. Archive for iOS
xcodebuild -project MyApp.xcodeproj -scheme MyApp -configuration Release \
  -destination 'generic/platform=iOS' -archivePath ./build/MyApp.xcarchive -allowProvisioningUpdates archive

# 2. Export a signed Ad-Hoc .ipa (requires ExportOptions.plist with method = release-testing)
xcodebuild -exportArchive -archivePath ./build/MyApp.xcarchive \
  -exportOptionsPlist ./ExportOptions.plist -exportPath ./build/export -allowProvisioningUpdates

# 3. Publish to your phone
tailwind push ./build/export/MyApp.ipa --app myapp --commit "$(git rev-parse --short HEAD)" --json
```

Minimal `ExportOptions.plist` for OTA installs (`release-testing` is Xcode's modern name for Ad-Hoc; `development` also works):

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

> You can also pass a `.xcarchive` directly (`tailwind push ./build/MyApp.xcarchive`), and Tailwind will export a temporary `release-testing` `.ipa` using the archive's embedded Team ID.

## Using with Coding Agents

Paste these two lines into your repo's `AGENTS.md` or `CLAUDE.md`:

```markdown
To deploy an iOS build to the user's iPhone, archive and export a signed `release-testing` `.ipa`, then run:
`tailwind push <path/to/App.ipa> --app <slug> --commit "$(git rev-parse --short HEAD)" --branch "$(git branch --show-current)" --notes "<short summary>" --json`
Share `page_url` from the JSON output with the user (or note `lan_installed: true` if installed silently over Wi-Fi).
```

Example `--json` output:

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
  "install_url": "itms-services://?action=download-manifest&url=https%3A%2F%2F...",
  "lan_installed": false,
  "lan_status": "device unavailable on LAN; ready via Tailscale OTA"
}
```

## CLI Reference

| Command | Description |
|---|---|
| `tailwind init [--https-port N] [--local-port N] [--device UDID] [--keep N] [--no-serve]` | Detect Tailscale MagicDNS host, pick a free HTTPS port, save config, and set up `tailscale serve`. |
| `tailwind push <App.ipa\|.xcarchive> [--app slug] [--name title] [--commit sha] [--branch name] [--notes text] [--device udid] [--ota-only] [--keep N] [--notify-cmd cmd] [--webhook-url url] [--json]` | Inspect, store, prune, optionally LAN-install, fire hooks, and publish a release. |
| `tailwind apps [--json]` | List published apps and latest release versions. |
| `tailwind releases <slug> [--json]` | List stored releases for an app (newest first). |
| `tailwind remove <slug> [--release <id>]` | Delete an app or a single release. |
| `tailwind status [--app slug] [--json]` | Show daemon health, Tailscale URL, and app install URLs. |
| `tailwind devices [--json]` | List paired physical iOS devices via `xcrun devicectl`. |
| `tailwind daemon <run\|install\|uninstall\|restart\|status\|logs>` | Run foreground server or manage `~/Library/LaunchAgents/io.tailwind.daemon.plist`. |
| `tailwind serve <setup\|status\|off>` | Configure, inspect, or disable Tailwind's single `tailscale serve` HTTPS port. |
| `tailwind doctor` | Check config, Tailscale status, `tailscale serve`, daemon health, and macOS tools. |

## HTTP API

The local daemon binds strictly to `127.0.0.1:<local_port>` (default `8787`) and is exposed privately to your tailnet via `tailscale serve`:

| Method & Path | Purpose |
|---|---|
| `GET /` | Mobile-first Safari dashboard listing all apps |
| `GET /apps/<slug>` | Safari install page with 1-tap `itms-services://` CTA, notes, warnings, and rollback history |
| `GET /apps/<slug>/manifest.plist` | Latest release Apple OTA manifest (`application/xml`, `Cache-Control: no-store`) |
| `GET /apps/<slug>/app.ipa` | Latest release `.ipa` (`Accept-Ranges: bytes`, `Range` / `206`, `Content-Length`) |
| `GET /apps/<slug>/releases/<id>/manifest.plist` | Pinned release manifest (used for rollback and cache-busting) |
| `GET /apps/<slug>/releases/<id>/app.ipa` | Pinned release `.ipa` |
| `GET /api/status` | Daemon, Tailscale URL, and app summary JSON |
| `GET /api/apps/<slug>/releases` | Release history JSON |
| `POST /api/apps/<slug>/releases` | Publish via `multipart/form-data` (`file`), raw `.ipa` body + query params, or JSON `{"path":"/abs/App.ipa"}` |
| `DELETE /api/apps/<slug>/releases/<id>` | Delete a release |
| `GET /healthz` | Health check (`{"ok":true}`) |

## Configuration & Hooks

User config lives at `~/.config/tailwind/config.json` and artifacts live at `~/.local/share/tailwind/releases/`:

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

### Post-Push Hooks

Pass `--notify-cmd` / `--webhook-url` (or set them in `config.json`) to trigger notifications (ntfy, Pushover, Slack, iMessage, etc.) after each push.

`notify_cmd` runs via `/bin/sh -c` with these environment variables:

`TAILWIND_APP`, `TAILWIND_RELEASE_ID`, `TAILWIND_BUNDLE_ID`, `TAILWIND_VERSION`, `TAILWIND_BUILD`, `TAILWIND_SHA`, `TAILWIND_BRANCH`, `TAILWIND_NOTES`, `TAILWIND_PAGE_URL`, `TAILWIND_MANIFEST_URL`, `TAILWIND_IPA_URL`, `TAILWIND_INSTALL_URL`, `TAILWIND_LAN_INSTALLED`.

## Troubleshooting

- **"Unable to install" on iPhone:** Check `tailwind push` warnings. Your `.ipa` must be signed with an **Ad-Hoc (`release-testing`)** or **Development** profile that includes your iPhone's UDID — App Store profiles cannot install over-the-air.
- **Safari says cannot connect to server:** Confirm Tailscale is connected on both Mac and iPhone, MagicDNS + HTTPS Certificates are enabled in Tailscale Admin, and run `tailwind doctor`.
- **iOS Developer Mode prompt:** On first sideloaded install, enable **Settings → Privacy & Security → Developer Mode** on your iPhone.
- **Port conflict with existing `tailscale serve` services:** `tailwind init` automatically skips ports already claimed by `tailscale serve` (such as `443` or `8443`), and `tailwind serve off` only removes Tailwind's configured port.

## License

MIT
