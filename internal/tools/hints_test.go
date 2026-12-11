package tools

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// machine builds an Env with the given programs: names are found on PATH,
// anything starting with "/" exists at that absolute path.
func machine(goos, release, python string, have ...string) Env {
	set := map[string]bool{}
	for _, h := range have {
		set[h] = true
	}
	e := Env{GOOS: goos, Home: "/home/u", OSRelease: release, Python: python, PythonCmd: "python3"}
	e.LookPath = func(n string) (string, error) {
		if set[n] {
			return "/somewhere/" + n, nil
		}
		return "", errors.New("not found")
	}
	e.Exists = func(p string) bool { return set[p] }
	return e
}

const (
	ubuntu = "NAME=\"Ubuntu\"\nID=ubuntu\nID_LIKE=debian\n"
	mint   = "ID=linuxmint\nID_LIKE=\"ubuntu debian\"\n"
	fedora = "ID=fedora\n"
	rocky  = "ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\n"
	arch   = "ID=arch\n"
	manj   = "ID=manjaro\nID_LIKE=arch\n"
	suse   = "ID=\"opensuse-tumbleweed\"\nID_LIKE=\"opensuse suse\"\n"
	alpine = "ID=alpine\n"
	void   = "ID=void\n"
	nixos  = "ID=nixos\n"
)

func cmds(hs []Hint) []string {
	var c []string
	for _, h := range hs {
		c = append(c, h.Manager+": "+h.Command)
	}
	return c
}

func TestHints(t *testing.T) {
	pip := `pip: python3 -m pip install --user -U "yt-dlp[default]"`
	for _, tc := range []struct {
		name   string
		env    Env
		ffmpeg bool
		want   []string
	}{
		{"mac brew arm", machine("darwin", "", "", "/opt/homebrew/bin/brew"), true,
			[]string{"Homebrew: brew install yt-dlp ffmpeg"}},
		{"mac brew intel, no ffmpeg", machine("darwin", "", "", "/usr/local/bin/brew"), false,
			[]string{"Homebrew: brew install yt-dlp"}},
		{"mac brew on PATH", machine("darwin", "", "", "brew"), true,
			[]string{"Homebrew: brew install yt-dlp ffmpeg"}},
		{"mac brew first, then ports, pipx, pip", machine("darwin", "", "3.13", "brew", "/opt/local/bin/port", "pipx"), true,
			[]string{"Homebrew: brew install yt-dlp ffmpeg", "MacPorts: sudo port install yt-dlp ffmpeg", "pipx: pipx install yt-dlp", pip}},
		{"mac ports only", machine("darwin", "", "", "/opt/local/bin/port"), true,
			[]string{"MacPorts: sudo port install yt-dlp ffmpeg", "Homebrew: brew install yt-dlp ffmpeg"}},
		{"mac nothing at all", machine("darwin", "", ""), true,
			[]string{"Homebrew: brew install yt-dlp ffmpeg"}},
		{"mac python only: pip before the brew to install", machine("darwin", "", "3.12"), true,
			[]string{pip, "Homebrew: brew install yt-dlp ffmpeg"}},
		{"mac stub python is no python", machine("darwin", "", ""), false,
			[]string{"Homebrew: brew install yt-dlp"}},
		{"ubuntu", machine("linux", ubuntu, "", "apt"), true, []string{"apt: sudo apt install yt-dlp ffmpeg"}},
		{"mint via ID_LIKE, pipx too", machine("linux", mint, "3.12", "apt", "pipx"), true,
			[]string{"apt: sudo apt install yt-dlp ffmpeg", "pipx: pipx install yt-dlp", pip}},
		{"ubuntu without apt binary is not apt", machine("linux", ubuntu, ""), true, nil},
		{"fedora", machine("linux", fedora, "", "dnf"), true, []string{"dnf: sudo dnf install yt-dlp ffmpeg-free"}},
		{"fedora, yt-dlp only", machine("linux", fedora, "", "dnf"), false, []string{"dnf: sudo dnf install yt-dlp"}},
		{"rocky: no ffmpeg claim", machine("linux", rocky, "", "dnf"), true, []string{"dnf: sudo dnf install yt-dlp"}},
		{"arch", machine("linux", arch, "", "pacman"), true, []string{"pacman: sudo pacman -S yt-dlp ffmpeg"}},
		{"manjaro", machine("linux", manj, "", "pacman"), false, []string{"pacman: sudo pacman -S yt-dlp"}},
		{"opensuse", machine("linux", suse, "", "zypper"), true, []string{"zypper: sudo zypper install yt-dlp ffmpeg"}},
		{"alpine", machine("linux", alpine, "", "apk"), true, []string{"apk: sudo apk add yt-dlp ffmpeg"}},
		{"void", machine("linux", void, "", "xbps-install"), true, []string{"xbps: sudo xbps-install yt-dlp ffmpeg"}},
		{"nixos", machine("linux", nixos, "", "nix"), true, []string{"Nix: nix profile install nixpkgs#yt-dlp nixpkgs#ffmpeg"}},
		{"linuxbrew after distro", machine("linux", ubuntu, "", "apt", "/home/linuxbrew/.linuxbrew/bin/brew"), true,
			[]string{"apt: sudo apt install yt-dlp ffmpeg", "Homebrew: brew install yt-dlp ffmpeg"}},
		{"no os-release: whichever manager exists", machine("linux", "", "", "pacman"), true, []string{"pacman: sudo pacman -S yt-dlp ffmpeg"}},
		{"unknown distro, python only", machine("linux", "ID=weird\n", "3.11"), false, []string{`pip: python3 -m pip install --user -U "yt-dlp[default]"`}},
		{"win winget", machine("windows", "", "", "winget"), true, []string{"winget: winget install yt-dlp.yt-dlp; winget install Gyan.FFmpeg"}},
		{"win winget, yt-dlp only", machine("windows", "", "", "winget"), false, []string{"winget: winget install yt-dlp.yt-dlp"}},
		{"win scoop+choco", machine("windows", "", "", "winget", "scoop", "choco"), true,
			[]string{"winget: winget install yt-dlp.yt-dlp; winget install Gyan.FFmpeg", "Scoop: scoop install yt-dlp ffmpeg", "Chocolatey: choco install yt-dlp ffmpeg"}},
		{"win nothing: winget last anyway", machine("windows", "", ""), true,
			[]string{"winget: winget install yt-dlp.yt-dlp; winget install Gyan.FFmpeg"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := cmds(Hints(tc.env, tc.ffmpeg))
			if len(tc.want) == 0 && len(got) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestHintNotes(t *testing.T) {
	// Debian's package lags: the note says so and points at pipx.
	h := Hints(machine("linux", ubuntu, "", "apt"), true)[0]
	if !strings.Contains(h.Note, "pipx") || !strings.Contains(h.Note, "lag") {
		t.Errorf("apt note: %q", h.Note)
	}
	// Without Homebrew the entry says to install it first.
	h = Hints(machine("darwin", "", ""), true)[0]
	if !strings.Contains(h.Note, "https://brew.sh") {
		t.Errorf("brew note: %q", h.Note)
	}
	// pipx carries yt-dlp only.
	for _, h := range Hints(machine("darwin", "", "", "pipx"), true) {
		if h.Manager == "pipx" && (strings.Contains(h.Command, "ffmpeg") || !strings.Contains(h.Note, "ffmpeg")) {
			t.Errorf("pipx: %+v", h)
		}
	}
	// A stub-free Windows without winget explains winget.
	hs := Hints(machine("windows", "", ""), false)
	if !strings.Contains(hs[len(hs)-1].Note, "1809") {
		t.Errorf("winget note: %q", hs[len(hs)-1].Note)
	}
	// choco wants an administrator.
	for _, h := range Hints(machine("windows", "", "", "choco"), false) {
		if h.Manager == "Chocolatey" && !strings.Contains(h.Note, "administrator") {
			t.Errorf("choco note: %q", h.Note)
		}
	}
	// Python on Windows is the py launcher.
	e := machine("windows", "", "3.12")
	e.PythonCmd = "py"
	found := false
	for _, h := range Hints(e, false) {
		found = found || h.Command == `py -m pip install --user -U "yt-dlp[default]"`
	}
	if !found {
		t.Error("no py -m pip entry")
	}
}

func TestPythonCandidatesNeverListTheMacStub(t *testing.T) {
	// No developer tools: /usr/bin/python3 is the stub that opens a dialog.
	e := machine("darwin", "", "", "python3", "/usr/bin/python3", "/opt/homebrew/bin/python3")
	e.LookPath = func(string) (string, error) { return "/usr/bin/python3", nil }
	got := pythonCandidates(e)
	if !reflect.DeepEqual(got, []string{"/opt/homebrew/bin/python3"}) {
		t.Errorf("without CLT: %q", got)
	}
	// With the Command Line Tools it is real.
	e = machine("darwin", "", "", "/usr/bin/python3", cltPython)
	got = pythonCandidates(e)
	if !reflect.DeepEqual(got, []string{"/usr/bin/python3"}) {
		t.Errorf("with CLT: %q", got)
	}
	// Linux has no stub.
	e = machine("linux", "", "", "/usr/bin/python3")
	if got := pythonCandidates(e); !reflect.DeepEqual(got, []string{"/usr/bin/python3"}) {
		t.Errorf("linux: %q", got)
	}
	// Windows is the py launcher's business.
	if got := pythonCandidates(machine("windows", "", "", "python3")); got != nil {
		t.Errorf("windows: %q", got)
	}
}

func TestPythonOK(t *testing.T) {
	for v, want := range map[string]bool{"3.9": false, "3.10": true, "3.12": true, "3.15": true, "2.7": false, "4.0": true, "": false, "x": false} {
		if pythonOK(v) != want {
			t.Errorf("pythonOK(%q) = %v", v, !want)
		}
	}
}

func TestUpgradeHint(t *testing.T) {
	linux := func(rel string, have ...string) Env { return machine("linux", rel, "3.12", have...) }
	for _, tc := range []struct {
		env  Env
		path string
		want string
	}{
		{machine("darwin", "", ""), "/opt/homebrew/bin/yt-dlp", "brew upgrade yt-dlp"},
		{machine("darwin", "", "", "/usr/local/bin/brew"), "/usr/local/bin/yt-dlp", "brew upgrade yt-dlp"},
		{linux(""), "/home/linuxbrew/.linuxbrew/bin/yt-dlp", "brew upgrade yt-dlp"},
		{linux("", "/home/u/.local/bin/pipx"), "/home/u/.local/bin/yt-dlp", "pipx upgrade yt-dlp"},
		{linux(""), "/home/u/.local/pipx/venvs/yt-dlp/bin/yt-dlp", "pipx upgrade yt-dlp"},
		{linux(""), "/home/u/.local/bin/yt-dlp", `python3 -m pip install --user -U "yt-dlp[default]"`},
		{linux(ubuntu), "/usr/bin/yt-dlp", "sudo apt update && sudo apt install --only-upgrade yt-dlp"},
		{linux(fedora), "/usr/bin/yt-dlp", "sudo dnf upgrade yt-dlp"},
		{linux(arch), "/usr/bin/yt-dlp", "sudo pacman -Syu"},
		{linux(""), "/snap/bin/yt-dlp", "sudo snap refresh yt-dlp"},
		{machine("windows", "", ""), `C:\Users\u\scoop\shims\yt-dlp.exe`, "scoop update yt-dlp"},
		{machine("windows", "", ""), `C:\Users\u\AppData\Local\Microsoft\WinGet\Links\yt-dlp.exe`, "winget upgrade yt-dlp.yt-dlp"},
		{machine("windows", "", ""), `C:\ProgramData\chocolatey\bin\yt-dlp.exe`, "choco upgrade yt-dlp"},
		{linux(""), "/usr/local/bin/yt-dlp", "yt-dlp -U, or reinstall it"},
	} {
		if got := UpgradeHint(tc.env, tc.path); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestLooksOutdated(t *testing.T) {
	for msg, want := range map[string]bool{
		"Sign in to confirm you’re not a bot":              true,
		"Requested format is not available. Use --list":    true,
		"unable to download video data: HTTP Error 403":    true,
		"nsig extraction failed: Some formats may be gone": true,
		"Video unavailable":                                false,
		"Private video":                                    false,
		"yt-dlp could not be started.":                     false,
	} {
		if LooksOutdated(msg) != want {
			t.Errorf("LooksOutdated(%q) = %v", msg, !want)
		}
	}
}
