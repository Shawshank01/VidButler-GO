# VidButler-GO maintainer guide

This repository contains the Wails 3 and Go implementation of VidButler.
Compare the sibling Electron implementation when working on migration parity.
User-facing installation and usage belong in [README.md](README.md).

## Repository map

| Path | Responsibility |
| --- | --- |
| `main.go` | Embeds the frontend and build configuration, selects the app profile and bundled tool directory, and starts Wails. |
| `frontend/src/` | Classic and AI interfaces, desktop bridge, and localization catalog. |
| `frontend/bindings/` | Generated Wails service bindings. Regenerate through the Wails tasks when a bound method changes. |
| `internal/desktop/` | Native window and update lifecycle, file dialogs, and service methods exposed to the renderer. |
| `internal/backend/` | Coordinates preferences, the AI session, and media operations. |
| `internal/ai/` | Agent loop, provider adapters, argument normalization, and tool definitions. |
| `internal/media/` | yt-dlp and FFmpeg commands, media inspection, downloads, and conversion. |
| `internal/settings/` | Validates and persists preferences. Stores API keys through the operating system’s credential store. |
| `build/release/` | Tool version pins, package assembly and verification, Homebrew cask template, and Partner Center submission. |

Classic and AI modes share the native download-folder, browser-cookie, and
proxy settings. Media tools construct command arguments from validated inputs.
AI confirmations and progress events are associated with the requesting window.
Preferences and credentials live outside the app bundle, and dev and release
builds use the same per-user profile.

## Development and verification

Use the Go version in `go.mod`, Node.js 24, the pnpm version pinned in
`frontend/package.json`, and the Wails CLI version used by CI. Linux native
builds use the GTK4 and WebKitGTK 6 development libraries. macOS native builds
use the Xcode command line tools.

Run these checks from the repository root.

```sh
pnpm --dir frontend install --frozen-lockfile
pnpm --dir frontend run build
go test ./...
node --test test/microsoft-store-submission.test.mjs
```

The native smoke test opens a real Wails window with a temporary profile. Run
it in a graphical session after building the frontend, with the media tools on
`PATH`.

```sh
VIDBUTLER_NATIVE_SMOKE=1 go test -count=1 -v .
```

## Local packaging

Run the task for your host platform. The first release build downloads and
verifies media tools using the version and checksum pins.
[Tool pins](build/release/tool-versions.json)

| Platform | Extra dependencies | Command | Output |
| --- | --- | --- | --- |
| macOS | Xcode command line tools and `brew install cmake meson ninja pkgconf nasm` | `wails3 task darwin:release` | DMG and ZIP in `bin/release` |
| Windows | Windows SDK | `wails3 task windows:package` | Partner Center MSIX in `bin/store` |
| Linux | GTK4 and WebKitGTK 6 development libraries, `patchelf`, `file`, `desktop-file-utils`, and `unzip` | `wails3 task linux:package` | AppImage in `bin/release` |

`wails3 task build` builds the app alone. The packaged app looks for media
executables in `Contents/Resources/tools` on macOS and `tools/` beside the app
executable on Windows and Linux, then searches system paths.

## Publish a GitHub release

1. Update `info.version` in `build/config.yml` and merge the change to `main`.
2. Open **Actions → Package VidButler → Run workflow** on `main` and enable
   **Build all platforms and publish a GitHub Release from the default branch**.

The workflow checks the version and builds x64 and ARM64 packages on native
runners. After all required builds pass, it tags the commit it built and
publishes macOS DMGs and ZIPs and Linux AppImages with GitHub-generated release
notes. The Windows builds produce Partner Center upload packages in the
`store-windows-*` workflow artifacts.
[Release workflow](.github/workflows/release.yml)

```sh
gh workflow run release.yml --ref main -f publish_release=true
```

Pushing a `vX.Y.Z` tag that matches the version in `build/config.yml` also
triggers publication. Leave publishing disabled to build workflow artifacts
for testing.

### Homebrew

The macOS app inside the DMG is ad hoc–signed. The Go cask clears the
quarantine attribute on its installed app and uses its own `vidbutler-go`
entry in the shared tap.
Configure `HOMEBREW_TAP_TOKEN` with contents write access to
`Shawshank01/homebrew-tap` before publishing the first Go release. The
workflow writes the cask to the tap after publishing both macOS DMGs and pins
their SHA-256 checksums.

### Microsoft Store

Windows MSIX artifacts use the existing VidButler Store identity. Upload both
packages to the existing Partner Center listing, or run
**Package VidButler** on `main` with **Submit the Windows packages for Microsoft
certification** enabled. Partner Center accepts unsigned MSIX uploads and
Microsoft signs the packages for distribution. The version must be higher
than the published Store version.
[Microsoft Store signing](https://learn.microsoft.com/en-us/windows/msix/package/sign-msix-package-guide#production-microsoft-store-distribution)

For submission from Actions, configure the `microsoft-store` GitHub
environment with `MSSTORE_TENANT_ID`, `MSSTORE_CLIENT_ID`, and
`MSSTORE_CLIENT_SECRET` from the Microsoft Entra application associated with
Partner Center.

## In-app updater

The app compares its bundled version with the latest stable GitHub release.
Without a compatible signed update, it offers the GitHub release page. Store
builds use the Store’s update channel.

To enable in-app installation, set `updates.publicKey` in `build/config.yml`
to the base64 encoding of the raw 32-byte Ed25519 public key before building.
Attach an endpoint manifest named `vidbutler-update.json` to the GitHub
release. Match its version to the release tag. Each artifact entry identifies
the target OS and architecture and uses a versioned GitHub asset URL. Set
`digestAlgo: "sha256"` and `signatureAlgo: "ed25519"`. Encode the SHA-256
digest as base64 in `digest` and the signature over the raw digest as base64 in
`signature`. Keep the private signing key outside the repository and app.
[Wails updater guide](https://docs-preview.wails.io/guides/updater/)

Use a ZIP containing one signed `VidButler.app` on macOS or an AppImage on
Linux. Deliver Windows app and bundled tool updates through the Store.
