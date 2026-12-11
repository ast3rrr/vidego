// Package tools finds the programs vidego runs. Nothing ships with the app:
// yt-dlp, ffmpeg and QuickJS are either the system's (PATH and the folders
// package managers use) or copies the app installed into its data folder.
// It also knows how to tell the user to install them (hints.go).
package tools

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Find returns the path of an executable. Apps opened from the Finder or
// a desktop launcher do not get the shell's PATH, so after PATH it looks
// where package managers install programs. extra are more folders to try
// last.
func Find(name string, extra ...string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	exe := name
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	home, _ := os.UserHomeDir()
	var dirs []string
	if runtime.GOOS != "windows" {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/snap/bin")
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"), filepath.Join(home, "bin"))
		if runtime.GOOS == "windows" {
			dirs = append(dirs, filepath.Join(home, "scoop", "shims"))
		}
	}
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			dirs = append(dirs, filepath.Join(d, "Microsoft", "WinGet", "Links"))
		}
		if d := os.Getenv("ProgramData"); d != "" {
			dirs = append(dirs, filepath.Join(d, "chocolatey", "bin"))
		}
	}
	dirs = append(dirs, extra...)
	for _, d := range dirs {
		p := filepath.Join(d, exe)
		if isExe(p) {
			return p, nil
		}
	}
	return "", errors.New(name + " not found")
}

func isExe(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && (runtime.GOOS == "windows" || st.Mode()&0o111 != 0)
}

// FFmpeg finds the user's ffmpeg.
func FFmpeg() (string, error) {
	var extra []string
	if runtime.GOOS == "windows" {
		home, _ := os.UserHomeDir()
		var globs []string
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			// winget: Gyan.FFmpeg and BtbN.FFmpeg unpack into versioned folders.
			globs = append(globs, filepath.Join(d, "Microsoft", "WinGet", "Packages", "*FFmpeg*", "*", "bin"),
				filepath.Join(d, "Microsoft", "WinGet", "Packages", "*FFmpeg*", "bin"))
		}
		if home != "" {
			globs = append(globs, filepath.Join(home, "scoop", "apps", "ffmpeg", "current", "bin"))
		}
		if d := os.Getenv("ProgramData"); d != "" {
			globs = append(globs, filepath.Join(d, "scoop", "apps", "ffmpeg", "current", "bin"),
				filepath.Join(d, "chocolatey", "lib", "ffmpeg", "tools", "ffmpeg", "bin"))
		}
		for _, g := range globs {
			m, _ := filepath.Glob(g)
			extra = append(extra, m...)
		}
	}
	return Find("ffmpeg", extra...)
}

// FFmpegInfo is the ffmpeg that is ready to run.
type FFmpegInfo struct {
	Path    string
	Managed bool // installed by the app into <data>/ffmpeg
}

// FFmpegDir is where installed ffmpeg builds live: <data>/ffmpeg/<build>.
func FFmpegDir(data string) string { return filepath.Join(data, "ffmpeg") }

// ManagedFFmpeg returns the newest ffmpeg the app installed. Folders are
// built aside under a dot name and renamed, so a visible one is complete.
func ManagedFFmpeg(data string) (string, bool) {
	if data == "" {
		return "", false
	}
	ents, _ := os.ReadDir(FFmpegDir(data))
	best, bestT := "", time.Time{}
	for _, e := range ents {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(FFmpegDir(data), e.Name(), "ffmpeg"+exeSuffix())
		st, err := os.Stat(p)
		if err == nil && isExe(p) && (best == "" || st.ModTime().After(bestT)) {
			best, bestT = p, st.ModTime()
		}
	}
	return best, best != ""
}

// FindFFmpeg resolves ffmpeg: the system's first, then the app's own.
func FindFFmpeg(data string) (FFmpegInfo, bool) {
	if p, err := FFmpeg(); err == nil {
		return FFmpegInfo{Path: p}, true
	}
	if p, ok := ManagedFFmpeg(data); ok {
		return FFmpegInfo{Path: p, Managed: true}, true
	}
	return FFmpegInfo{}, false
}
