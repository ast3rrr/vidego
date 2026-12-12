package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// appName is the desktop app's name (mygo.json), which MyGo names its data
// folder after.
const appName = "Vidego"

// dataDir is the folder the desktop app keeps its data in, where managed
// copies of yt-dlp and ffmpeg live: the user's config folder joined with the
// app's name, as MyGo's PathUserData is (macOS: ~/Library/Application
// Support/Vidego, Linux: ~/.config/Vidego, Windows: %AppData%\Vidego). Both
// programs share it, so what one installs the other uses. "" when the
// system has no config folder.
func dataDir() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, appName)
}

// downloadsDir is where files go until the user picks a folder: the
// system's Downloads folder, as MyGo's PathDownloads names it.
func downloadsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	if runtime.GOOS == "linux" {
		if config, err := os.UserConfigDir(); err == nil {
			if d := xdgDownloads(filepath.Join(config, "user-dirs.dirs"), home); d != "" {
				return d
			}
		}
	}
	return filepath.Join(home, "Downloads")
}

// xdgDownloads reads XDG_DOWNLOAD_DIR from a user-dirs.dirs file.
func xdgDownloads(path, home string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(s.Text()), "=")
		if ok && k == "XDG_DOWNLOAD_DIR" {
			return strings.Replace(strings.Trim(v, `"`), "$HOME", home, 1)
		}
	}
	return ""
}

// prefs are the choices remembered between runs. They live in a file of the
// terminal app's own: the desktop app rewrites its settings.json whole.
type prefs struct {
	Set        bool   `json:"set"`
	Dir        string `json:"dir"`
	Mode       int    `json:"mode"`
	VContainer string `json:"videoContainer"`
	AContainer string `json:"audioContainer"`
	VCodec     string `json:"videoCodec"`
	ACodec     string `json:"audioCodec"`
	Meta       bool   `json:"meta,omitempty"` // write tags, chapters and cover art
}

func prefsPath(data string) string {
	if data == "" {
		return ""
	}
	return filepath.Join(data, "tui-settings.json")
}

func loadPrefs(path string) (p prefs) {
	if path == "" {
		return p
	}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &p)
	}
	return p
}

func writePrefs(path string, p prefs) {
	if path == "" {
		return
	}
	b, err := json.Marshal(p)
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, path)
	}
}
