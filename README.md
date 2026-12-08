# VidButler-GO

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
