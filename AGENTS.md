# VidButler-GO maintainer guide

This repository contains the Wails 3 and Go implementation of VidButler.
Compare the sibling Electron implementation when working on migration parity.
User-facing installation and usage belong in [README.md](README.md).

Follow markdownlint MD001 (`heading-increment`) in all Markdown files.
Increase heading depth by at most one level at a time. For example, use
`##` for sections under a `#` title and `###` for their subsections.

## Repository map

| Path | Responsibility |
| --- | --- |
| `main.go` | Embeds the frontend and build configuration, selects the app profile and bundled tool directory, and starts Wails. |
| `frontend/src/` | Classic and AI interfaces, desktop bridge, and localization catalog. |
| `frontend/bindings/` | Generated Wails service bindings. Regenerate through the Wails tasks when a bound method changes. |
| `internal/desktop/` | Native windows, updates, file dialogs, and Wails services. See `tasks.go` for ownership and cancellation, `approvals.go` for confirmations, `chat.go` for AI chat, and `preferences.go` for settings and credentials. |
| `internal/backend/` | Coordinates preferences, the AI session, and media operations. |
| `internal/ai/` | Agent loop, provider adapters, argument normalization, and tool definitions. |
| `internal/media/` | yt-dlp and FFmpeg commands, downloads, and conversion. See `inspect.go` for metadata and formats and `classic_playlist.go` for playlist selection and the 100-entry preview limit shared by Classic and AI modes. |
| `internal/logging/` | Redacts secrets from diagnostic messages. |
| `internal/settings/` | Validates and persists preferences. Stores API keys through the operating system’s credential store. |
| `build/release/` | Tool version pins, package assembly and verification, Homebrew cask template, and Partner Center submission. |

Classic and AI modes share the native download-folder, browser-cookie, and
proxy settings. Media tools construct command arguments from validated inputs.
AI confirmations and progress events are associated with the requesting window.
Preferences and credentials live outside the app bundle, and dev and release
builds use the same per-user profile.

## Development and verification

Use the Go version in `go.mod`, Node.js 24, the pnpm version pinned in
`frontend/package.json`, and the Wails CLI version pinned in the
[packaging workflow](.github/workflows/release.yml). Linux native
builds use the GTK4 and WebKitGTK 6 development libraries. macOS native builds
use the Xcode command line tools.

Run these checks from the repository root. Build the frontend first because
`main.go` embeds `frontend/dist`. Put `yt-dlp`, `ffmpeg`, and `ffprobe` on
`PATH` for the media integration tests. Some tests skip when tools are missing.

```sh
pnpm --dir frontend install --frozen-lockfile
pnpm --dir frontend run build
go test ./...
node --test test/*.test.mjs
```

Pull requests and pushes to `main` select checks by changed path. Each
workflow also supports manual dispatch. Documentation-only changes skip all three.

- [Code checks](.github/workflows/ci.yml) builds the frontend and runs Go vet,
  Staticcheck, and Go tests with race detection on Ubuntu 24.04. It skips
  changes limited to workflow files, release-only scripts, Node.js tests,
  and repository metadata.
- [Release script tests](.github/workflows/release-tests.yml) runs the Node.js
  tests for release scripts, their inputs, and their tests. Tool pins and
  the media installer trigger both release tests and Code checks.
- [Workflow lint](.github/workflows/workflow-lint.yml) runs actionlint for
  changes to workflows and local actions.

`wails3 dev` compiles Go for the host platform. Its background frontend
server type-checks and bundles scripts in memory. Keep the script order
in `frontend/src/index.html` aligned with `frontend/bundles.mjs`. Run
`pnpm --dir frontend run build` to refresh the embedded production assets
before testing. Restart the dev session after changing the dev server,
dependencies, or watcher rules.

[Dependency security checks](.github/workflows/security.yml) runs every Monday
at 06:37 UTC and can also be started manually. It runs `pnpm audit` and
`govulncheck` in independent jobs. [Dependabot](.github/dependabot.yml) checks
Go and frontend dependencies weekly and opens pull requests for review.

To reproduce the Go checks on headless Linux x64, install the native build
and FFmpeg dependencies listed in the Code checks workflow, then
run these commands after building the frontend.

```sh
go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
node build/release/media-tools.mjs prepare linux-amd64
PATH="$PWD/build-tools/linux-amd64:$PATH" xvfb-run -a go test -race ./...
```

The native smoke test opens a real Wails window with a temporary profile. Run
it in a graphical session after building the frontend, with the media tools on
`PATH`.

```sh
VIDBUTLER_NATIVE_SMOKE=1 go test -count=1 -v .
```

### Linux checks with Docker on macOS

Prefer OrbStack for Docker on macOS. If it is unavailable, use another
available Docker runtime. Do not install or switch runtimes without user
approval. The test script respects the active Docker context. Check
`docker context show` before running it and use a local daemon.

Keep running native macOS tests for macOS-specific behavior. Use the
[Linux test runner](build/linux/test.sh) to check Linux compatibility,
native dependencies, or platform-specific changes against Ubuntu 24.04.
From the repository root, choose the host architecture for faster feedback
or request x64 to match the Code checks runner.

```sh
build/linux/test.sh
build/linux/test.sh linux/amd64
```

The script uses local Go and Node.js to read the host architecture and
project version pins. It copies current sources, including uncommitted
edits, into a disposable container. It builds the frontend, runs Go vet
and Staticcheck, prepares the pinned media tools, and runs Go tests with
race detection under Xvfb. The first run downloads dependencies and
compiles FFmpeg. Reuse Docker's image layers and the per-architecture
`vidbutler-checks-amd64` or `vidbutler-checks-arm64` volume between runs.
The container leaves the host's frontend dependencies and build outputs
untouched. Keep [the Dockerfile](build/linux/test.Dockerfile) and
[container checks](build/linux/checks.sh) aligned with the Code checks workflow.

## Local packaging

Run the task for your host platform. The first release build downloads and
verifies media tools using the version and checksum pins. All targets compile
FFmpeg and ffprobe from the same official release archive. Build each tool
bundle on a matching native host. Linux and Windows bundle the codec libraries
from Ubuntu and MSYS2 respectively. Their versions depend on the build host.
[Tool pins](build/release/tool-versions.json)

| Platform | Extra dependencies | Command | Output |
| --- | --- | --- | --- |
| macOS | Xcode command line tools and `brew install cmake meson ninja pkgconf nasm` | `wails3 task darwin:release` | DMG in `bin/release` |
| Windows | Windows SDK and an MSYS2 CLANG64 or CLANGARM64 shell with the packages in [the packaging workflow](.github/workflows/release.yml) | `wails3 task windows:package` | Partner Center MSIX in `bin/store` |
| Linux | GTK4, WebKitGTK 6 and FFmpeg build dependencies from [Code checks](.github/workflows/ci.yml), `patchelf`, `file`, `desktop-file-utils`, and `unzip` | `wails3 task linux:package` | AppImage in `bin/release` |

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

1. Run **Actions → 01 Package VidButler** on `main`. Enter `patch`, `minor`,
   `major`, or an exact version such as `6.1.0` (or `none` to build the
   current version without bumping). It bumps and commits the version files on
   `main`, checks release availability, and builds x64 and ARM64 packages on
   native runners. Copy the successful workflow’s run ID from the URL.
2. Run **02 Distribute VidButler** on `main` with that run ID and choose
   **github-draft**. The workflow signs the macOS update metadata and creates
   a draft with both macOS DMGs, both Linux AppImages, and generated notes.
3. Review the draft, keep its `vidbutler-macos-update` HTML comment if you edit
   the notes, then click **Publish release**. Homebrew sync starts on publication.

[Build workflow](.github/workflows/release.yml)
[Distribution workflow](.github/workflows/distribute.yml)

```sh
gh workflow run release.yml --ref main -f version=patch
gh workflow run distribute.yml --ref main -f build_run_id=RUN_ID -f destination=github-draft
```

**01 Package VidButler** uses `build/release/package.mjs bump-version` when a
version bump is requested, also runs on direct pushes to `build/config.yml` on
`main`, and includes a `rebuild_existing_version` option for testing.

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
