package tools

import (
	"path/filepath"
	"strings"
)

// Hint is one way to install yt-dlp (and ffmpeg) by hand.
type Hint struct {
	Manager string // as the user knows it: "Homebrew", "apt", "winget"…
	Command string // one line to paste in a terminal
	Note    string // a short caveat, "" for none
}

const (
	pipCommand = `-m pip install --user -U "yt-dlp[default]"`
	pipNote    = `If pip says "externally-managed-environment", use pipx instead. pip installs yt-dlp only; ffmpeg is a separate install.`
	pipxNote   = "pipx installs yt-dlp only; ffmpeg is a separate install."
	lagNote    = "Stable Debian and Ubuntu releases carry an old yt-dlp that can lag behind YouTube: pipx or \"Set up for me\" stay current."
	brewNote   = "Homebrew is not installed. Install it first from https://brew.sh, then run this."
)

// Hints lists the ways to install yt-dlp (and ffmpeg when withFFmpeg) with
// what the machine in e has, best first. It reads nothing but e.
func Hints(e Env, withFFmpeg bool) []Hint {
	has := func(name string, abs ...string) bool {
		if _, err := e.LookPath(name); err == nil {
			return true
		}
		for _, p := range abs {
			if e.Exists(p) {
				return true
			}
		}
		return false
	}
	var out []Hint
	add := func(manager, cmd, note string) { out = append(out, Hint{manager, cmd, note}) }
	pkgs := func(yt, ff string) string { // "yt-dlp ffmpeg" or "yt-dlp"
		if withFFmpeg && ff != "" {
			return yt + " " + ff
		}
		return yt
	}
	hasBrew := has("brew", "/opt/homebrew/bin/brew", "/usr/local/bin/brew", "/home/linuxbrew/.linuxbrew/bin/brew")
	hasPipx := has("pipx", "/opt/homebrew/bin/pipx", "/usr/local/bin/pipx")
	python := func() {
		if hasPipx {
			add("pipx", "pipx install yt-dlp", ifFF(withFFmpeg, pipxNote))
		}
		if e.Python != "" {
			cmd := e.PythonCmd
			if cmd == "" {
				cmd = "python3"
			}
			add("pip", cmd+" "+pipCommand, ifFF(withFFmpeg, pipNote))
		}
	}
	brew := func(note string) {
		add("Homebrew", "brew install "+pkgs("yt-dlp", "ffmpeg"), note)
	}

	switch e.GOOS {
	case "darwin":
		if hasBrew {
			brew("")
		}
		if has("port", "/opt/local/bin/port") {
			add("MacPorts", "sudo port install "+pkgs("yt-dlp", "ffmpeg"), "")
		}
		python()
		if !hasBrew {
			brew(brewNote)
		}
	case "windows":
		wingetCmd := "winget install yt-dlp.yt-dlp"
		if withFFmpeg {
			wingetCmd += "; winget install Gyan.FFmpeg"
		}
		hasWinget := has("winget")
		if hasWinget {
			add("winget", wingetCmd, "")
		}
		if has("scoop") {
			add("Scoop", "scoop install "+pkgs("yt-dlp", "ffmpeg"), "")
		}
		if has("choco") {
			add("Chocolatey", "choco install "+pkgs("yt-dlp", "ffmpeg"), "Run it in a terminal started as administrator.")
		}
		python()
		if !hasWinget {
			add("winget", wingetCmd, "winget comes with Windows 10 (1809 and later) and 11 as App Installer; it was not found on this PC.")
		}
	default: // Linux and the other Unixes
		if h, ok := distroHint(e, has, pkgs, withFFmpeg); ok {
			out = append(out, h)
		}
		if has("nix") {
			add("Nix", "nix profile install nixpkgs#yt-dlp"+ifFF(withFFmpeg, " nixpkgs#ffmpeg"), "")
		}
		if hasBrew {
			brew("")
		}
		python()
	}
	return out
}

func ifFF(with bool, s string) string {
	if with {
		return s
	}
	return ""
}

// osRelease reads the KEY=value lines of /etc/os-release.
func osRelease(s string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && !strings.HasPrefix(k, "#") {
			m[k] = strings.Trim(v, `"'`)
		}
	}
	return m
}

// distroFamily maps os-release's ID and ID_LIKE to the package manager that
// family uses: "apt", "dnf", "pacman", "zypper", "apk" or "xbps"; "" when
// the distribution is not one we know. Fedora itself is "fedora", its
// enterprise relatives "rhel".
func distroFamily(release string) string {
	m := osRelease(release)
	ids := append([]string{m["ID"]}, strings.Fields(m["ID_LIKE"])...)
	for _, id := range ids {
		switch strings.ToLower(id) {
		case "debian", "ubuntu", "linuxmint", "pop", "raspbian", "elementary", "zorin", "kali", "neon":
			return "apt"
		case "fedora", "nobara":
			return "fedora"
		case "rhel", "centos", "rocky", "almalinux", "ol", "amzn":
			return "rhel"
		case "arch", "manjaro", "endeavouros", "garuda", "cachyos", "artix":
			return "pacman"
		case "suse", "opensuse", "opensuse-leap", "opensuse-tumbleweed", "sles":
			return "zypper"
		case "alpine":
			return "apk"
		case "void":
			return "xbps"
		}
	}
	return ""
}

// distroHint is the native package manager's entry, when the distribution
// is known and its manager is installed. Without os-release, whichever
// manager is installed is used.
func distroHint(e Env, has func(string, ...string) bool, pkgs func(string, string) string, withFFmpeg bool) (Hint, bool) {
	fam := distroFamily(e.OSRelease)
	order := []string{"apt", "fedora", "pacman", "zypper", "apk", "xbps"}
	if fam != "" {
		order = []string{fam}
	}
	for _, f := range order {
		switch f {
		case "apt":
			if has("apt") {
				return Hint{"apt", "sudo apt install " + pkgs("yt-dlp", "ffmpeg"), lagNote}, true
			}
		case "fedora", "rhel":
			if !has("dnf") {
				continue
			}
			if f == "fedora" {
				note := ""
				if withFFmpeg {
					note = "ffmpeg-free is a trimmed build; the full ffmpeg is in RPM Fusion."
				}
				return Hint{"dnf", "sudo dnf install " + pkgs("yt-dlp", "ffmpeg-free"), note}, true
			}
			// Not sure of the ffmpeg package on RHEL and its clones.
			return Hint{"dnf", "sudo dnf install yt-dlp", "yt-dlp is in EPEL (sudo dnf install epel-release first)." + ifFF(withFFmpeg, " The ffmpeg package name varies here (RPM Fusion has it), so it is not included.")}, true
		case "pacman":
			if has("pacman") {
				return Hint{"pacman", "sudo pacman -S " + pkgs("yt-dlp", "ffmpeg"), ""}, true
			}
		case "zypper":
			if has("zypper") {
				return Hint{"zypper", "sudo zypper install " + pkgs("yt-dlp", "ffmpeg"), ifFF(withFFmpeg, "If zypper cannot find ffmpeg, add the Packman repository.")}, true
			}
		case "apk":
			if has("apk") {
				return Hint{"apk", "sudo apk add " + pkgs("yt-dlp", "ffmpeg"), ""}, true
			}
		case "xbps":
			if has("xbps-install") {
				return Hint{"xbps", "sudo xbps-install " + pkgs("yt-dlp", "ffmpeg"), ""}, true
			}
		}
	}
	return Hint{}, false
}

// UpgradeHint says how to update the yt-dlp at path, judging by where it
// is. It is a short command or sentence for an error message.
func UpgradeHint(e Env, path string) string {
	p := strings.ReplaceAll(path, "\\", "/")
	lp := strings.ToLower(p)
	switch {
	case strings.HasPrefix(p, "/opt/homebrew/") || strings.Contains(p, "/Cellar/") || strings.Contains(p, "/.linuxbrew/") || strings.HasPrefix(p, "/usr/local/bin/") && e.GOOS == "darwin" && e.Exists("/usr/local/bin/brew"):
		return "brew upgrade yt-dlp"
	case strings.Contains(p, "/pipx/") || e.Home != "" && strings.HasPrefix(p, filepath.ToSlash(e.Home)+"/.local/bin/") && e.Exists(filepath.Join(e.Home, ".local", "bin", "pipx")):
		return "pipx upgrade yt-dlp"
	case strings.HasPrefix(p, "/snap/"):
		return "sudo snap refresh yt-dlp"
	case strings.Contains(lp, "/scoop/"):
		return "scoop update yt-dlp"
	case strings.Contains(lp, "/chocolatey/"):
		return "choco upgrade yt-dlp"
	case strings.Contains(lp, "/winget/"):
		return "winget upgrade yt-dlp.yt-dlp"
	case strings.HasPrefix(p, "/opt/local/"):
		return "sudo port upgrade yt-dlp"
	case e.Home != "" && strings.HasPrefix(p, filepath.ToSlash(e.Home)+"/"):
		if e.Python != "" || e.GOOS != "windows" {
			return `python3 -m pip install --user -U "yt-dlp[default]"`
		}
	case strings.HasPrefix(p, "/usr/bin/") && e.GOOS == "linux":
		switch distroFamily(e.OSRelease) {
		case "apt":
			return "sudo apt update && sudo apt install --only-upgrade yt-dlp"
		case "fedora", "rhel":
			return "sudo dnf upgrade yt-dlp"
		case "pacman":
			return "sudo pacman -Syu"
		case "zypper":
			return "sudo zypper update yt-dlp"
		case "apk":
			return "sudo apk upgrade yt-dlp"
		case "xbps":
			return "sudo xbps-install -u yt-dlp"
		}
	}
	return "yt-dlp -U, or reinstall it"
}

// LooksOutdated reports whether a yt-dlp error message is the kind an old
// yt-dlp produces when YouTube changed.
func LooksOutdated(msg string) bool {
	m := strings.ToLower(msg)
	for _, s := range []string{
		"sign in to confirm", "requested format is not available", "http error 403",
		"http error 400", "nsig extraction failed", "unable to extract", "signature extraction",
		"precondition check failed", "player response", "only images are available",
		"unable to download video data", "po token",
	} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}
