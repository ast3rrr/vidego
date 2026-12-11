# Vidego

A small desktop downloader for YouTube videos, for macOS, Windows and Linux. It's drawn with MyGo's native UI, on the GPU, with no webview. It has a light and a dark theme.

Paste a link to see the thumbnail and title. Then choose:

- **Stream:** video and audio in one file, separate files, video only, or audio only.
- **Quality:** of each stream.
- **Container:** MP4, MKV, WebM or MOV for video; M4A, MP3, Opus, OGG, FLAC or WAV for audio.
- **Codec:** keep the original stream, or re-encode it. H.264 and H.265 use VideoToolbox on macOS.
- **File name and folder.**

The video and audio streams download at the same time. ffmpeg then muxes them, or re-encodes when you ask it to. When a stream is already in the right form, it is moved instead.

## Requirements

Nothing ships inside the app: an 11 MB `.dmg` (Apple silicon and Intel in one), 7 MB Linux packages.

- **[yt-dlp](https://github.com/yt-dlp/yt-dlp): required.** If it's missing, the app opens a setup screen. The screen shows the install command for the package manager this machine has (Homebrew, apt, dnf, pacman, winget, Scoop and others). It also offers "Set up for me", which downloads yt-dlp into the app's data folder, verifies it, and keeps it updated.
- **[ffmpeg](https://ffmpeg.org): optional.** Without it, files are saved in the form YouTube serves them. Options that combine or convert are greyed out, and a tooltip explains why. "Set up for me" can install ffmpeg on Windows and Linux (BtbN's GPL build, with x264 and x265). On macOS, use `brew install ffmpeg`.
- **Go 1.27.4 or later, to build.**

## Install

Download the latest release from [Releases](https://github.com/ast3rrr/vidego/releases/latest): the `.dmg` for macOS, the setup `.exe` for Windows, or the `.deb` or `.rpm` for Linux. On Linux you can also run:

```sh
curl -fsSL https://github.com/ast3rrr/vidego/releases/latest/download/install.sh | sh
```

The app isn't notarized yet. On macOS, the first launch is blocked: open **System Settings → Privacy & Security** and click **Open Anyway**.

Installed copies check for a new release 10 seconds after launch, then daily. A new version shows as a chip in the top bar, and on macOS under **Vidego → Check for Updates…**. Updates are signed: the app installs only releases signed with the project's key. Copies installed by a Linux package manager are updated by the package manager.

## Run and build

```sh
go tool mygo dev      # live reload
go tool mygo build    # package the app into build/
go test ./...         # unit tests, and view tests without a window
VIDEGO_NET=1 go test ./internal/e2e ./internal/source/ytdlp   # real downloads from YouTube
VIDEGO_NET=1 VIDEGO_SNAP=/some/dir go test -run Snapshot .     # PNGs of the view
```

## Layout

| Path | What it is |
|---|---|
| `internal/media` | The model, independent of any site: formats, codecs, containers, what each container holds, and the plan from a request to files. |
| `internal/source` | The `Provider` interface and `Registry`. Add a site by adding a provider. |
| `internal/source/ytdlp` | The YouTube provider. It reads the info once with `yt-dlp -J`, and each stream download reuses it through `--load-info-json`. |
| `internal/engine` | Jobs: concurrent stream fetches, the ffmpeg mux or encode, progress at most 8 times a second, cancellation, temp files, and name clashes. |
| `internal/tools` | Finds `yt-dlp`, `ffmpeg` and a JavaScript runtime: the app's own copies first for yt-dlp, the system's first for ffmpeg, PATH and the package managers' folders. Also the install hints for this machine. |
| `internal/install` | Verified downloads into the data folder: yt-dlp (the Python version when Python 3.10 or newer is present, otherwise the platform build), QuickJS, ffmpeg on Windows and Linux, and the daily yt-dlp update. |
| `internal/proc` | Child processes: the whole process group is killed on cancel, and no console windows appear on Windows. |
| `*.go` in the root | The native UI. `view.go` is the page, `setup.go` the setup screen, and `theme.go`, `widgets.go` and `icons.go` the look. `state.go` holds state and actions, `backend.go` connects the UI to the packages above, and `prefs.go` stores settings. |
| `assets/logo` | The mark (`mark.svg`, drawn in the app) and the app icon (`icon.svg`). `resources/icon.png` is `icon.svg` rendered at 1024 px: `rsvg-convert -w 1024 assets/logo/icon.svg -o resources/icon.png`. |
| `assets/fonts` | JetBrains Mono Nerd Font, cut down to its text and the icons in `icons.go` (780 KB). After adding an icon, run `python3 scripts/subset-fonts.py` (needs fontTools). |

## Releasing

Merging a pull request into `main` that changes the app releases it, through `.github/workflows/release.yml`.

- **Version:** `v<series>.<n>`. `.github/release-version` holds the series, such as `0.1.0`. The patch number grows with each merge since that file last changed. Edit the file to start a new minor or major series.
- **By hand:** run the workflow from the Actions tab. Give a merged pull request's number, or leave it empty to release `main` as it is.
- **Build:** macOS builds the universal app and its disk image. Ubuntu builds Linux, and Windows with NSIS. Each build signs its update archive and manifest with the `MYGO_UPDATER_PRIVATE_KEY` repository secret, and writes delta updates from the published versions.
- **Publish:** the last job uploads the installers, the update files, `install.sh`, `install.ps1` and one `SHA256SUMS`, then publishes the release. The manifests go last, so installed apps never see an update whose files are missing.

The signing key's public half is `updates.publicKey` in `mygo.json`. Keep the secret half safe, outside the repository. Installed apps accept only updates signed with it, so losing it strands them.
