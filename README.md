# VidButler-GO

VidButler is a desktop app for downloading and processing video, audio, and
subtitles. This repository contains the Go and Wails 3 version of VidButler.
[Original Electron app](https://github.com/Shawshank01/VidButler)

- **Classic mode** lets you choose a format, download subtitles, extract audio,
  or convert video without configuring an AI provider.
- **AI mode** accepts requests in plain language. Ask it to download a clip,
  burn subtitles into a video, or summarize available captions. Configure your
  provider and model in **AI Settings**.

## Install

The x64 and ARM64 packages bundle yt-dlp, FFmpeg, ffprobe, and Deno.

### Windows

Install or update VidButler from the Microsoft Store. The Store selects the
package for your PC automatically.

<a href="https://apps.microsoft.com/detail/9n9b5b4kjxk6">
  <img src="https://get.microsoft.com/images/en-us%20dark.svg" alt="Download VidButler from the Microsoft Store" width="200" />
</a>

### macOS

Install with Homebrew.

```sh
brew install --cask Shawshank01/tap/vidbutler-go
```

Homebrew installs `VidButler Go.app` alongside `VidButler.app` if you keep the
Electron version. For a manual install, download the `.dmg` for your Mac from
[GitHub Releases](https://github.com/Shawshank01/VidButler-GO/releases).
Choose ARM64 for Apple silicon or x64 for Intel, then open the DMG and copy
the app to Applications. If you already have `VidButler.app` there, copy the
Go app to a separate folder.

If macOS asks you to approve the app from the DMG, follow Apple’s instructions
for [opening the app from Privacy & Security](https://support.apple.com/en-us/102445).

### Linux

Download the `.AppImage` for your architecture from
[GitHub Releases](https://github.com/Shawshank01/VidButler-GO/releases), mark it
as executable in your file manager, and open it.

## Get started

1. Choose a download folder when VidButler opens.
2. In **Classic**, enter a video URL, select an action, and click **Run**.
3. For **AI**, open **AI Settings**, choose a provider and model, and save an API
   key if your provider requires one. Then try “Download this video at 1080p”
   followed by the URL. You can also connect to a local Ollama server.

## Updates and local data

Use **About VidButler → Check for Updates** to look for a newer GitHub release.
On macOS, VidButler can install signed updates from the same DMG used for
manual and Homebrew installs. In-app installation requires write access to
the app’s installation folder. The original macOS 6.0.0 build needs a one-time
update through Homebrew or a manual DMG install to switch to the Go bundle ID.
By default, `brew upgrade` skips VidButler because it updates itself. To upgrade
through Homebrew, run `brew upgrade --cask Shawshank01/tap/vidbutler-go`.
Microsoft Store installations receive updates through the Store.

VidButler stores preferences such as window size and AI provider in a
per-user `user-settings.json` file. On macOS, it lives in
`~/Library/Application Support/VidButler-Go`. Saved API keys use the operating
system’s credential store. Replacing the app preserves your preferences.

To clear your VidButler data before uninstalling, select **About VidButler →
Delete Local Data**. It clears preferences, saved API keys, and app-managed
caches, then quits. Your downloads stay in the folder you chose.

## Run from source

Install Go 1.26 or later, Node.js 24, pnpm, and the Wails CLI. Put `yt-dlp`,
`ffmpeg`, `ffprobe`, and `deno` on your `PATH` to exercise media features in
source builds. Local media operations need FFmpeg and ffprobe with `fd:`
support. Subtitle burning uses FFmpeg’s `subtitles` filter.

From the repository root, install the matching Wails CLI, make sure Go’s
binary directory is on your `PATH`, and start the dev app.

```sh
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
wails3 dev
```

See the [maintainer guide](AGENTS.md) for platform dependencies, tests, local
packages, and publishing releases.

## License

[GNU General Public License, version 2](LICENSE)
