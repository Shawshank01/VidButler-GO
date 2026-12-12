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
| macOS | Xcode command line tools and `brew install cmake meson ninja pkgconf nasm` | `wails3 task darwin:release` | DMG in `bin/release` |
| Windows | Windows SDK | `wails3 task windows:package` | Partner Center MSIX in `bin/store` |
| Linux | GTK4 and WebKitGTK 6 development libraries, `patchelf`, `file`, `desktop-file-utils`, and `unzip` | `wails3 task linux:package` | AppImage in `bin/release` |

`wails3 task build` builds the app alone. The packaged app looks for media
executables in `Contents/Resources/tools` on macOS and `tools/` beside the app
executable on Windows and Linux, then searches system paths.

The **Check bundled tools** workflow runs daily at 03:17 UTC and can also be
started manually. It proposes pin and checksum updates in a pull request.
Enable **Allow GitHub Actions to create and approve pull requests** in the
repository’s Actions settings for the workflow to open the PR. The same
check can run locally with Node.js.

```sh
node build/release/update-tool-versions.mjs --check
```

## Publish a GitHub release

1. Run **Actions → 01 Prepare VidButler Release** on `main`. Enter `patch`,
   `minor`, `major`, or an exact version such as `6.1.0`. Review and merge
   the version pull request. This workflow uses the same repository setting
   for Action-created pull requests as **Check bundled tools**.
2. The version bump on `main` automatically starts **Package VidButler**.
   It checks release availability before building x64 and ARM64 packages on
   native runners. Copy the successful workflow’s run ID from the URL.
3. Run **02 Distribute VidButler** on `main` with that run ID and choose
   **github-draft**. The workflow signs the macOS update metadata and creates
   a draft with both macOS DMGs, both Linux AppImages, and generated notes.
4. Review the draft, keep its `vidbutler-macos-update` HTML comment if you edit
   the notes, then click **Publish release**. Homebrew sync starts on publication.

[Version workflow](.github/workflows/prepare-release.yml)
[Build workflow](.github/workflows/release.yml)
[Distribution workflow](.github/workflows/distribute.yml)

```sh
gh workflow run prepare-release.yml --ref main -f version=patch
gh workflow run distribute.yml --ref main -f build_run_id=RUN_ID -f destination=github-draft
```

**01 Prepare VidButler Release** uses `build/release/package.mjs bump-version`
to update the version files. **Package VidButler** also supports manual runs
for testing, including a rebuild option for an existing version.

### Homebrew

The macOS app inside the DMG is ad hoc–signed. The Go cask clears the
quarantine attribute on its installed app and uses its own `vidbutler-go`
entry in the shared tap. It installs as `VidButler Go.app` so the Electron
cask can continue to manage `VidButler.app`.
Configure `HOMEBREW_TAP_TOKEN` with contents write access to
`Shawshank01/homebrew-tap` before publishing the first Go release. The
workflow writes the cask to the tap after the GitHub release is published and
pins the SHA-256 checksums of both public DMGs.
[Homebrew workflow](.github/workflows/homebrew.yml)

### Microsoft Store

Windows MSIX artifacts use the existing VidButler Store identity. To submit
them through Entra, run **02 Distribute VidButler** on `main` with the same build
run ID and choose **microsoft-store**. You can also download the two
`store-windows-*` artifacts and upload them through Partner Center.
Partner Center accepts unsigned MSIX uploads and
Microsoft signs the packages for distribution. Packaging derives the four-part
MSIX version from `info.version` in `build/config.yml` by appending `.0`.
The result must be higher than the published package it replaces.
[Microsoft Store signing](https://learn.microsoft.com/en-us/windows/msix/package/sign-msix-package-guide#production-microsoft-store-distribution)

For submission from Actions, configure the `microsoft-store` GitHub
environment with `MSSTORE_TENANT_ID`, `MSSTORE_CLIENT_ID`, and
`MSSTORE_CLIENT_SECRET` from the Microsoft Entra application associated with
Partner Center.

## In-app updater

The app compares its bundled version with the latest stable GitHub release.
On macOS, the GitHub draft workflow signs the SHA-256 digest of each DMG
using an Ed25519 key. It embeds the signatures in a comment in the release
notes. The app verifies the selected DMG, mounts it read-only, and stages the
ad hoc–signed bundle for replacement on restart. The Homebrew cask consumes
the same DMGs. Neither update path requires an Apple Developer membership.
Without a compatible signed update, the app offers the GitHub release page.

Configure signing once before building the first release with in-app updates.
Generate the key in a private directory outside the repository. Copy the
public key output into `updates.publicKey` in `build/config.yml` and keep a
secure backup of the private key. The last command sends the PKCS#8 private
key to the GitHub Actions secret used to sign updates.

```sh
umask 077
openssl genpkey -algorithm ED25519 -out vidbutler-update-key.pem
openssl pkey -in vidbutler-update-key.pem -pubout -outform DER | tail -c 32 | openssl base64 -A
openssl pkcs8 -topk8 -nocrypt -in vidbutler-update-key.pem -outform DER |
  openssl base64 -A | gh secret set VIDBUTLER_UPDATE_PRIVATE_KEY --repo Shawshank01/VidButler-GO
```

Existing packages built without the pinned key need a one-time update through
Homebrew or a manual DMG install. Keep using the same key for later releases.

On Linux, Wails can install a signed AppImage when the GitHub release includes
an endpoint manifest named `vidbutler-update.json`. Set the artifact’s
`digestAlgo` to `sha256` and its `signatureAlgo` to `ed25519`, with the raw
digest and signature encoded as base64. Windows Store builds receive updates
through the Microsoft Store.
[Wails updater guide](https://docs-preview.wails.io/guides/updater/)

## Future improvements

### Playlist video selection

Classic mode currently defaults mixed `watch?v=...&list=...` links to the single
video and prompts on multi-entry playlists (`Download All` vs. `First Video Only`
vs. `Cancel`), aligning with AI mode's binary single-vs-playlist model. Extending
this later so users can choose specific individual videos inside a playlist
would involve:

- Fast flat-playlist entry inspection (`yt-dlp --flat-playlist`) in `internal/media`
  to return entry indices, titles, and durations without downloading media, plus
  item-list filtering (`--playlist-items`) in download options.
- A Classic playlist picker modal (similar to **Select Subtitle Language**) or
  item selector letting users check specific videos, click **Select All**, or choose
  **First Video Only**, with pagination or an entry cap for large playlists and
  endless Mixes.
- Exposing the same playlist listing and item filter to AI mode so users can
  request specific tracks or subsets in natural language.
