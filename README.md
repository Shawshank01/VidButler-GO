# VidButler-GO

## Release packages

The [Package VidButler workflow](.github/workflows/release.yml) builds x64 and
ARM64 packages on native runners. A `vX.Y.Z` tag must match the version in
`build/config.yml`. Tag builds publish macOS DMGs and ZIPs and Linux AppImages
to GitHub Releases. Windows MSIX packages are available from the workflow run
for Partner Center. All release packages include yt-dlp, FFmpeg, ffprobe, and
Deno.

On macOS, the release uses ad hoc signing without a Developer ID certificate
or notarization. The Homebrew cask clears the quarantine attribute on the
installed app. Set `HOMEBREW_TAP_TOKEN` to a token with contents write access to
`Shawshank01/homebrew-tap` to update the Go cask after each release. The cask is
`vidbutler-go` so the Electron tap entry can still serve Electron releases.

```sh
brew install --cask Shawshank01/tap/vidbutler-go
```

Uninstall the Electron cask before installing the Go cask if it already
manages `VidButler.app`.

For Windows, upload both unsigned MSIX packages to the existing VidButler
listing in Partner Center. Microsoft signs the packages during submission.
To submit from Actions, run **Package VidButler** on `main` with
**Submit the Windows packages for Microsoft certification** enabled. Configure
the `microsoft-store` GitHub environment with `MSSTORE_TENANT_ID`,
`MSSTORE_CLIENT_ID`, and `MSSTORE_CLIENT_SECRET` for the Microsoft Entra
application associated with Partner Center. The version must be higher than
the published Store version.
[Microsoft Store signing](https://learn.microsoft.com/en-us/windows/msix/package/sign-msix-package-guide#production-microsoft-store-distribution)

### Package locally

Install Go, Node.js 24, pnpm, and the Wails CLI. Run the task for your host.
The first package build downloads checksum-pinned tool sources and binaries
listed in [tool-versions.json](build/release/tool-versions.json).

| Platform | Command | Output |
| --- | --- | --- |
| macOS with Xcode command line tools and `brew install cmake meson ninja pkgconf nasm` | `wails3 task darwin:release` | DMG and ZIP in `bin/release` |
| Windows with the Windows SDK | `wails3 task windows:package` | Unsigned MSIX in `bin/store` |
| Linux with the GTK4 and WebKitGTK 6 development libraries, `patchelf`, `file`, `desktop-file-utils`, and `unzip` | `wails3 task linux:package` | AppImage in `bin/release` |

Use `wails3 task build` to build the app alone. To exercise media operations
in that build, install the tools locally and make them available on `PATH`.

## App updates

**Check for Updates** compares the running version from `build/config.yml` with
the latest public stable GitHub release. When in-app installation is unavailable,
the dialog opens the matching release page.

To enable in-app installation, set `updates.publicKey` in `build/config.yml` to
the base64 encoding of the raw 32-byte Ed25519 public key before building. Attach
a Wails endpoint manifest named `vidbutler-update.json` to the GitHub release.
Its version must match the release tag. Each artifact entry should identify the
target OS and architecture and include `digestAlgo: "sha256"` and
`signatureAlgo: "ed25519"`. Encode the SHA-256 digest as base64 in `digest` and
the signature over the raw digest as base64 in `signature`. Use the versioned
GitHub asset URL for each artifact. Keep the signing key outside the repository
and application.

Use a ZIP containing a single signed `VidButler.app` on macOS, an AppImage for
Linux AppImage installations, or a replacement `VidButler.exe` on Windows. Ship
changes to the Windows installer and files beside the executable through the
installer. MSIX installations use their own update channel. See the
[Wails updater guide](https://docs-preview.wails.io/guides/updater/) for the manifest schema.
