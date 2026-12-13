<p align="center">
  <img src="assets/logo/icon.svg" width="112" alt="Vidego logo">
</p>

<h1 align="center">Vidego</h1>

<p align="center">
  Download YouTube videos and audio on macOS, Windows, and Linux, from a desktop app or a terminal.
</p>

<p align="center">
  <img src="docs/screenshots/desktop-light.png" width="49%" alt="The Vidego desktop app in the light theme, with a downloaded video in the panel">
  <img src="docs/screenshots/desktop-dark.png" width="49%" alt="The Vidego desktop app in the dark theme">
</p>
<p align="center">
  <img src="docs/screenshots/tui.png" width="98%" alt="vidego-tui in a terminal, with the downloads drawer at the right">
</p>

## What it does

Paste a link, check the thumbnail and title, and pick what to save: video and audio in one file, as two files, or one stream alone, in the quality, container, and codec you choose. Vidego can also write tags, chapters, and cover art into the file.

- **Desktop app** (`vidego`) for macOS, Windows, and Linux.
- **Terminal program** (`vidego-tui`) with the same choices, for a terminal window or an SSH session. It shows the thumbnail in the terminal.

## Tech stack

| Part | Built with |
|---|---|
| Language | Go 1.27 |
| Desktop UI | [MyGo](https://github.com/egoist/mygo), a native UI drawn on the GPU, with no webview |
| Terminal UI | [Bubble Tea](https://github.com/charmbracelet/bubbletea), Lip Gloss, and Bubbles |
| Downloading | [yt-dlp](https://github.com/yt-dlp/yt-dlp), with [QuickJS](https://bellard.org/quickjs/) as its JavaScript runtime |
| Muxing, encoding, tags | [ffmpeg](https://ffmpeg.org), optional |
| Font | JetBrains Mono Nerd Font |
| Releases | GitHub Actions, with signed updates |

## Install

Download the file for your system from the [latest release](https://github.com/ast3rrr/vidego/releases/latest).

### Desktop app

| System | How |
|---|---|
| macOS | Open `vidego-<version>.dmg` and drag Vidego to Applications. The disk image holds the Apple silicon and Intel builds. |
| Windows | Run `vidego-setup-<version>-amd64.exe`, or `-arm64.exe` on an ARM PC. Or run `irm https://github.com/ast3rrr/vidego/releases/latest/download/install.ps1 \| iex` in PowerShell. |
| Debian, Ubuntu | Install `vidego_<version>_amd64.deb` or `_arm64.deb`. |
| Fedora, openSUSE | Install `vidego-<version>-1.x86_64.rpm` or `.aarch64.rpm`. |
| Any Linux | Run `curl -fsSL https://github.com/ast3rrr/vidego/releases/latest/download/install.sh \| sh` to install for your user. |

Apple has not notarized Vidego yet, so macOS blocks the first launch. To open the app anyway, open **System Settings**, go to **Privacy & Security**, and click **Open Anyway** next to the message about Vidego.

### Terminal program

| System | How |
|---|---|
| macOS, Linux | Run `curl -fsSL https://github.com/ast3rrr/vidego/releases/latest/download/install-tui.sh \| sh`. The script checks the download against `SHA256SUMS` and puts `vidego-tui` in `~/.local/bin`. |
| Windows | Download `vidego-tui-<version>-windows-amd64.zip`, or `-arm64.zip` on an ARM PC, and unpack it into a folder on your `PATH`. |

To install somewhere else, set `VIDEGO_BIN_DIR`. To install a given version, run `sh -s -- 1.1.0` instead of `sh`.

### yt-dlp and ffmpeg

Vidego needs [yt-dlp](https://github.com/yt-dlp/yt-dlp). [ffmpeg](https://ffmpeg.org) is optional. If yt-dlp is missing, both programs open a setup screen that offers to install it. See [yt-dlp and ffmpeg in detail](#yt-dlp-and-ffmpeg-in-detail).

## How to use

### Desktop app

1. Paste a YouTube link into the field and click **Fetch**, or press Cmd+Enter on macOS or Shift+Enter on Windows and Linux.
2. Under **Stream**, choose **Video + Audio**, **Separate files**, **Video only**, or **Audio only**.
3. Pick the video quality, the audio quality, and under **Output** the container and the codecs.
4. To write tags into the file, turn on **Write metadata**.
5. Check the file name and the folder at the bottom, then click **Download**.

Downloads appear in the panel at the right.

### Terminal program

Run `vidego-tui`, or pass a link to fetch it at once:

```sh
vidego-tui https://www.youtube.com/watch?v=jNQXAC9IVRw
```

Press Enter to fetch the link, move with the arrow keys or Tab, change a choice with Left and Right, and press Enter on **Download**. Press `?` for all keys. See [Terminal keys](#terminal-keys).

## Details

### Downloading

Vidego downloads the video and audio streams at the same time. Then ffmpeg joins them, or re-encodes them if you chose a codec. On macOS, H.264 and H.265 encode with VideoToolbox, the Mac's hardware encoder. If a stream is already in the form you asked for, Vidego moves it into place and skips ffmpeg. **Original (no re-encode)** keeps the stream as YouTube serves it.

Two downloads run at once, and later ones wait. While a download runs, **Download** is off for the same video with the same options. If you already downloaded it with those options since Vidego started, Vidego asks before downloading it again.

Press Esc to cancel a fetch. Press Cmd+L on macOS or Ctrl+L on Windows and Linux to select the link field. If you copied a link before you switched to Vidego, the field fills itself. The button at the right of the top bar switches between the light and the dark theme.

### yt-dlp and ffmpeg in detail

Neither tool ships inside the app.

If yt-dlp is missing, Vidego opens a setup screen with two ways to get it:

- Copy the install command that the screen shows for the package manager on your computer, and run the command in a terminal. Vidego knows Homebrew, MacPorts, apt, dnf, pacman, zypper, apk, xbps, nix, winget, Scoop, Chocolatey, pip, and pipx. When you come back to the window, Vidego looks for yt-dlp again.
- Click **Set up for me**. Vidego downloads yt-dlp into its own data folder, checks the download against the published checksums, and updates it once a day.

The desktop app and `vidego-tui` share one data folder, so a tool that one of them installs works in both.

Without ffmpeg, Vidego saves each stream in the form YouTube serves it. The options that combine or convert streams are greyed out, and their tooltips say that they need ffmpeg. The **ffmpeg** chip in the top bar shows the install command. On Windows and Linux, the chip can also install ffmpeg for you, from the GPL builds of [BtbN/FFmpeg-Builds](https://github.com/BtbN/FFmpeg-Builds). On macOS, run `brew install ffmpeg`.

### Tags, chapters, and cover art

Turn on **Write metadata** under **Output** to edit the tags before you download. Vidego fills them in from the video: the title, the channel as the artist, the upload year, the link as the comment, and the video's chapters. For a YouTube Music track, it uses the song's title, artist, album, and release year instead. Vidego remembers whether the switch is on.

The section shows only the fields that the chosen container can hold, and a note names what the container drops. Each container keeps the following:

| Container | Tags | Chapters | Cover art |
|---|---|---|---|
| MP4, MKV, M4A, MP3 | All | Yes | Yes |
| WebM | All | Yes | No |
| Opus, OGG | All | Yes, in whole seconds | No |
| MOV | All but album artist and track | Yes | No |
| FLAC | All | No | Yes |
| WAV | All but album artist | No | No |

"All" means title, artist, album, album artist, genre, year, track, and comment. The test `TestMetaRoundTrip` in `internal/engine` writes every field into each container with ffmpeg and reads it back with ffprobe, and this table follows its result.

Chapter starts take a time such as `1:05` or `1:02:03`. Year takes `2024` or `2024-05-17`, and track takes `3` or `3/12`. The cover is the video's thumbnail. If Vidego can't download the thumbnail, it saves the file without a cover.

Writing tags needs ffmpeg, which copies the streams into a new file without re-encoding them.

### Terminal keys

The screen has the same choices as the desktop app. Downloads appear in a drawer at the right: each one shows its picture, title, streams, progress, and speed, grouped as downloading, queued, and finished. In a terminal narrower than 110 columns, a line above the keys shows the download in progress, and `d` opens the drawer. If yt-dlp is missing, it shows the same setup screen.

| Key | Action |
|---|---|
| Tab, Shift+Tab | Move between sections |
| Left, Right (or h, l) | Change the choice in a row |
| Up, Down (or k, j) | Move to the next row or section |
| Enter | Fetch the link, or start the download |
| Esc | Cancel a fetch, or go back to the link field |
| d | Show the downloads, or go back from them |
| x | In the downloads: cancel the selected one, or remove it once finished |
| i | Install ffmpeg |
| ? | Show all keys |
| q, Ctrl+C | Quit. If downloads are running, `vidego-tui` asks first. |

The bottom-left corner lists the keys that work where you are. You can also click choices and scroll with the mouse wheel. Pasting a link anywhere outside a text field fetches it.

In the **Metadata** section, press Space to turn **Write metadata** or the cover art on or off, and type into a tag field to edit it. On a chapter row, press `a` to add a chapter, `x` to remove the row, `r` to restore the video's chapters, and Enter to edit the row's start and title. Press Esc to stop editing.

`vidego-tui` asks the terminal how it can draw pictures and shows the thumbnail in the best form it supports: kitty graphics in kitty, Ghostty, and Rex, iTerm2 images in iTerm2 and WezTerm, Sixel in terminals such as foot and Windows Terminal, and colored half blocks everywhere else. To choose the form yourself, set `VIDEGO_TUI_IMAGES` to `kitty`, `iterm2`, `sixel`, `halfblocks`, or `none`.

### Updates

Vidego checks the releases of this repository 10 seconds after it starts, then once a day. When a newer version exists, an update chip appears in the top bar. Click the chip to read the release notes and install the update. On macOS, you can also check from **Vidego > Check for Updates…**.

Each update is signed. Vidego installs an update only if its signature matches the public key in `mygo.json`. After the first update, Vidego downloads only the changes between versions when it can. If you installed Vidego from a `.deb` or `.rpm` package, your package manager updates it instead.

`vidego-tui` checks for a new release once a day and names it in its header. To update, run `vidego-tui update`. It downloads the archive for your system from the latest release, checks it against `SHA256SUMS`, and replaces itself.

## Build from source

You need Go 1.27.4 or later. MyGo comes in as a Go tool, so you install nothing else.

```sh
go tool mygo dev           # run the app, and rebuild it when a file changes
go tool mygo build         # package the app into build/
go run ./cmd/vidego-tui    # run the terminal program
go test ./...              # unit tests, and view tests that run without a window
```

The tests below use the network. They download real videos from YouTube and install the real tools into a temporary folder.

```sh
VIDEGO_NET=1 go test ./internal/e2e ./internal/source/ytdlp
VIDEGO_NET=1 VIDEGO_SNAP=/some/dir go test -run Snapshot .   # writes PNGs of the view
```

## Where the code lives

| Path | Contents |
|---|---|
| `internal/media` | The model, with no site in it: formats, codecs, containers, what each container can hold, and the plan that turns a request into files. |
| `internal/source` | The `Provider` interface and the `Registry`. To support another site, add a provider. |
| `internal/source/ytdlp` | The YouTube provider. It reads a video's info once with `yt-dlp -J`, and each stream download reuses that info through `--load-info-json`. |
| `internal/engine` | Download jobs: concurrent stream downloads, the ffmpeg mux or encode, tags, chapters, and cover art, progress reports at most 8 times a second, cancellation, temporary files, and name clashes., and `Row`, the state of a download for a list. |
| `internal/pick` | What choosing a download needs, without a window: what a video offers, what is chosen, which choices need ffmpeg, and the tags and chapters. Both programs show a `pick.Picker`. |
| `internal/core` | What both programs run downloads with. It finds the tools, installs them, and connects the yt-dlp provider to the engine. |
| `internal/tools` | Finds `yt-dlp`, `ffmpeg`, and a JavaScript runtime, and builds the install commands for this computer. |
| `internal/install` | Downloads yt-dlp, QuickJS, and ffmpeg into the data folder, checks each download, and updates yt-dlp daily. |
| `internal/proc` | Starts the helper programs. Cancel kills the whole process group, and Windows shows no console window. |
| `*.go` in the root | The desktop app. `view.go` is the page, `tags.go` is the metadata section, `setup.go` is the setup screen, and `theme.go`, `widgets.go`, `icons.go`, and `logo.go` draw the look. `state.go` holds the state and actions, and `prefs.go` saves the settings. |
| `cmd/vidego-tui` | The terminal program, on [Bubble Tea](https://github.com/charmbracelet/bubbletea). `model.go` and `keys.go` handle input, `view.go` draws the screen, and `selfupdate.go` checks for and installs updates. |
| `assets/logo` | `mark.svg`, the logo that the app draws, and `icon.svg`, the app icon. |
| `assets/fonts` | JetBrains Mono Nerd Font, cut down to its text characters and the icons in `icons.go`. |

After you change `assets/logo/icon.svg`, render the app icon again:

```sh
rsvg-convert -w 1024 assets/logo/icon.svg -o resources/icon.png
```

After you add an icon to `icons.go`, cut the font again. The script needs [fontTools](https://github.com/fonttools/fonttools).

```sh
python3 scripts/subset-fonts.py
```

## Release a version

When a pull request that changes the app merges into `main`, `.github/workflows/release.yml` builds and publishes a release. A pull request that changes only docs or tests releases nothing.

The version is `v<major>.<minor>.<patch>`. `.github/release-version` holds the first version of a series, such as `1.0.0`. Each later merge adds 1 to the patch number. To start a new series, change the file in a pull request. The merge that changes the file releases that exact version.

To release by hand, run the **release** workflow from the **Actions** tab. Give the number of a merged pull request, or leave the field empty to release `main` as it is.

The workflow builds the macOS app on a macOS runner, and the Linux and Windows apps on Ubuntu, where NSIS makes the Windows installers. Another Ubuntu job builds `vidego-tui` for macOS, Linux, and Windows on amd64 and arm64. Each build signs its update files with the key in the `MYGO_UPDATER_PRIVATE_KEY` repository secret. The last job uploads every file with one `SHA256SUMS` and publishes the release. It uploads the update manifests last, so an installed app never finds a manifest whose files are missing.

Keep a copy of the signing key outside the repository. Installed copies of Vidego accept only updates signed with that key. If you lose it, those copies can never update again.

## License

Vidego is released under the [MIT License](LICENSE). JetBrains Mono is under the [SIL Open Font License](resources/licenses/JetBrainsMono-OFL.txt).
