package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDataDirIsTheDesktopApps(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("AppData", filepath.Join(home, "AppData", "Roaming"))
	var want string
	switch runtime.GOOS {
	case "darwin":
		want = filepath.Join(home, "Library", "Application Support", "Vidego")
	case "windows":
		want = filepath.Join(home, "AppData", "Roaming", "Vidego")
	default:
		want = filepath.Join(home, ".config", "Vidego")
	}
	if got := dataDir(); got != want {
		t.Errorf("dataDir() = %q, want %q", got, want)
	}
	if prefsPath(want) != filepath.Join(want, "tui-settings.json") || prefsPath("") != "" {
		t.Errorf("prefsPath is wrong: %q", prefsPath(want))
	}
}

func TestXDGDownloads(t *testing.T) {
	f := filepath.Join(t.TempDir(), "user-dirs.dirs")
	os.WriteFile(f, []byte("# comment\nXDG_MUSIC_DIR=\"$HOME/Music\"\nXDG_DOWNLOAD_DIR=\"$HOME/Telechargements\"\n"), 0o644)
	if got := xdgDownloads(f, "/home/u"); got != "/home/u/Telechargements" {
		t.Errorf("got %q", got)
	}
	if got := xdgDownloads(filepath.Join(t.TempDir(), "none"), "/home/u"); got != "" {
		t.Errorf("missing file: got %q", got)
	}
}

func TestPrefsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "tui-settings.json")
	if p := loadPrefs(path); p.Set {
		t.Errorf("missing file gave %+v", p)
	}
	want := prefs{Set: true, Dir: "/x", Mode: 3, VContainer: "mkv", ACodec: "opus"}
	writePrefs(path, want)
	if got := loadPrefs(path); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	writePrefs("", want) // no data folder: a no-op, not a panic
}
