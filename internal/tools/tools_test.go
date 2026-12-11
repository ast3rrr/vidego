package tools

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestCompareVersions(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"2026.12.06", "2026.12.06", 0},
		{"2026.12.06", "2026.12.07", -1},
		{"2027.01.01", "2026.12.31", 1},
		{"2026.12.06.232103", "2026.12.06", 1},
		{"", "2026.12.06", -1},
		{"junk", "2026.12.06", -1},
		{"2026.12.06", "../x", 1},
		{"", "junk", 0},
	} {
		got := CompareVersions(tc.a, tc.b)
		if got < 0 && tc.want >= 0 || got > 0 && tc.want <= 0 || got == 0 && tc.want != 0 {
			t.Errorf("CompareVersions(%q, %q) = %d, want sign %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestValidVersion(t *testing.T) {
	for s, want := range map[string]bool{"2026.12.06": true, "2026.12.06.232103": true, "": false, "../../x": false, "2026.12": false, "v2026.12.06": false} {
		if ValidVersion(s) != want {
			t.Errorf("ValidVersion(%q)", s)
		}
	}
}

// fakeScript writes an executable that prints out.
func fakeScript(t *testing.T, dir, name, out string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts")
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho '"+out+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// installed puts a fake managed yt-dlp of version v into data.
func installed(t *testing.T, data, v string) string {
	t.Helper()
	a, err := YTDLPAsset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip(err)
	}
	dir := filepath.Join(UpdateDir(data), v)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return fakeScript(t, dir, a.Exe, v)
}

func TestManagedBeatsSystem(t *testing.T) {
	bin := t.TempDir()
	fakeScript(t, bin, "yt-dlp", "2020.01.01")
	t.Setenv("PATH", bin)
	data := t.TempDir()

	y, err := FindYTDLP(data)
	if err != nil || y.Managed || y.Version != "2020.01.01" {
		t.Fatalf("system only: %+v %v", y, err)
	}
	// The system's yt-dlp may be newer: the app's own still comes first.
	want := installed(t, data, "2019.01.01")
	y, err = FindYTDLP(data)
	if err != nil || !y.Managed || y.Path != want || y.Version != "2019.01.01" || y.Zipapp() {
		t.Fatalf("with managed: %+v %v", y, err)
	}
	// Several managed copies: the newest.
	want = installed(t, data, "2026.12.06")
	installed(t, data, "2025.01.01")
	if y, _ := FindYTDLP(data); y.Path != want {
		t.Fatalf("newest: %+v", y)
	}
	// Half-installed folders (not a plain version) are ignored.
	os.MkdirAll(filepath.Join(UpdateDir(data), "9999.01.01.tmp-x"), 0o755)
	os.MkdirAll(filepath.Join(UpdateDir(data), ".install-1"), 0o755)
	if y, _ := FindYTDLP(data); y.Version != "2026.12.06" {
		t.Fatalf("temp folder won: %+v", y)
	}
}

func TestNoYTDLP(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	if runtime.GOOS != "windows" {
		for _, d := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/snap/bin"} {
			if isExe(filepath.Join(d, "yt-dlp")) {
				t.Skip("a system yt-dlp in " + d)
			}
		}
	}
	if y, err := FindYTDLP(t.TempDir()); err == nil {
		t.Fatalf("found %+v", y)
	}
}

func TestBrokenSystemYTDLPIsNotUsed(t *testing.T) {
	bin := t.TempDir()
	fakeScript(t, bin, "yt-dlp", "not a version")
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())
	if y, err := FindYTDLP(t.TempDir()); err == nil && y.Path == filepath.Join(bin, "yt-dlp") {
		t.Fatalf("used a yt-dlp that prints garbage: %+v", y)
	}
}

func TestVersionRunsOncePerFile(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	p := filepath.Join(dir, "yt-dlp")
	script := "#!/bin/sh\necho x >> '" + count + "'\necho 2026.12.06\n"
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts")
	}
	os.WriteFile(p, []byte(script), 0o755)
	for i := 0; i < 5; i++ {
		if v := Version(p); v != "2026.12.06" {
			t.Fatalf("Version = %q", v)
		}
	}
	if b, _ := os.ReadFile(count); len(b) != 2 {
		t.Fatalf("started %d times", len(b)/2)
	}
	// A changed file is asked again.
	os.WriteFile(p, []byte(script+"# changed\n"), 0o755)
	os.Chtimes(p, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
	Version(p)
	if b, _ := os.ReadFile(count); len(b) != 4 {
		t.Fatalf("not asked again after a change: %d", len(b)/2)
	}
}

// Check runs on every window focus: with the version cached it must be fast.
func TestResolveIsFastWhenCached(t *testing.T) {
	bin := t.TempDir()
	fakeScript(t, bin, "yt-dlp", "2026.12.06")
	fakeScript(t, bin, "ffmpeg", "ffmpeg version x")
	t.Setenv("PATH", bin)
	data := t.TempDir()
	FindYTDLP(data) // the first call starts yt-dlp
	start := time.Now()
	const n = 50
	for i := 0; i < n; i++ {
		FindYTDLP(data)
		FindFFmpeg(data)
		FindJS()
		QuickJS(data)
	}
	if per := time.Since(start) / n; per > 5*time.Millisecond {
		t.Errorf("a cached lookup takes %v, want < 5ms", per)
	}
}

func TestFFmpegSystemFirst(t *testing.T) {
	data := t.TempDir()
	exe := "ffmpeg" + exeSuffix()
	dir := filepath.Join(FFmpegDir(data), "9.1-abcdef12")
	os.MkdirAll(dir, 0o755)
	own := fakeScript(t, dir, exe, "x")
	os.MkdirAll(filepath.Join(FFmpegDir(data), ".partial"), 0o755)
	fakeScript(t, filepath.Join(FFmpegDir(data), ".partial"), exe, "x")

	sys := t.TempDir()
	want := fakeScript(t, sys, exe, "y")
	t.Setenv("PATH", sys)
	if f, ok := FindFFmpeg(data); !ok || f.Managed || f.Path != want {
		t.Fatalf("system first: %+v %v", f, ok)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	if isExe("/opt/homebrew/bin/ffmpeg") || isExe("/usr/local/bin/ffmpeg") || isExe("/usr/bin/ffmpeg") {
		t.Skip("a system ffmpeg is installed")
	}
	if f, ok := FindFFmpeg(data); !ok || !f.Managed || f.Path != own {
		t.Fatalf("managed only: %+v %v", f, ok)
	}
}

func TestQuickJSLookup(t *testing.T) {
	data := t.TempDir()
	if QuickJS(data) != "" || QuickJS("") != "" {
		t.Fatal("found QuickJS in an empty folder")
	}
	os.MkdirAll(filepath.Join(data, "bin"), 0o755)
	p := fakeScript(t, filepath.Join(data, "bin"), "qjs"+exeSuffix(), "x")
	if QuickJS(data) != p {
		t.Fatalf("QuickJS = %q, want %q", QuickJS(data), p)
	}
}

func TestPruneKeepsNewest(t *testing.T) {
	data := t.TempDir()
	installed(t, data, "2025.01.01")
	installed(t, data, "2026.12.06")
	os.MkdirAll(filepath.Join(UpdateDir(data), "2026.12.07.tmp-1"), 0o755)
	os.WriteFile(filepath.Join(UpdateDir(data), StampName), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(data, TempPrefix+"123"), 0o755)
	PruneUpdates(data)
	ents, _ := os.ReadDir(UpdateDir(data))
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if len(names) != 2 || names[0] != StampName && names[1] != StampName {
		t.Fatalf("left %v", names)
	}
	if _, err := os.Stat(filepath.Join(UpdateDir(data), "2026.12.06")); err != nil {
		t.Fatal("pruned the newest")
	}
	if _, err := os.Stat(filepath.Join(data, TempPrefix+"123")); err == nil {
		t.Fatal("scratch folder stayed")
	}
}

func TestZipappNeedsPython(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	data := t.TempDir()
	dir := filepath.Join(UpdateDir(data), "2026.12.06")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, ZipappName), []byte("zip"), 0o755)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	pyMu.Lock()
	pyFound = Python{}
	pyMu.Unlock()
	if _, ok := Managed(data); ok && !isExe("/opt/homebrew/bin/python3") && !isExe("/usr/local/bin/python3") && !isExe("/usr/bin/python3") {
		t.Fatal("a zipapp without Python counted")
	}
}

func TestNodeVer(t *testing.T) {
	if nodeVer("/h/.nvm/versions/node/v24.18.1/bin") <= nodeVer("/h/.nvm/versions/node/v22.9.0/bin") {
		t.Error("24 < 22")
	}
	if nodeVer("/h/.nvm/versions/node/v20.10.0/bin") <= nodeVer("/h/.nvm/versions/node/v20.9.9/bin") {
		t.Error("20.10 < 20.9")
	}
}
