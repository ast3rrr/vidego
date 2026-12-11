package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ast3rrr/vidego/internal/proc"
)

// MinPythonMajor.MinPythonMinor is the oldest Python the yt-dlp zipapp runs on.
const MinPythonMajor, MinPythonMinor = 3, 10

// Python is a real Python 3 interpreter.
type Python struct {
	Path    string
	Version string // "3.12"
}

// Env is what the lookups below need from the machine, so tests can supply
// any machine.
type Env struct {
	GOOS     string
	Home     string
	LookPath func(name string) (string, error) // on PATH
	Exists   func(path string) bool            // an executable file
	// OSRelease is the contents of /etc/os-release ("" when there is none).
	OSRelease string
	// Python is the version ("3.12") of a real Python >= 3.10, "" when
	// there is none. PythonCmd is how a user types it: "python3" or "py".
	Python    string
	PythonCmd string
}

// cltPython is where Apple's Command Line Tools keep their python3, and
// xcodePython the same inside Xcode. /usr/bin/python3 on macOS is a stub
// that pops up an "install the developer tools" dialog unless one of them
// is installed.
const (
	cltPython   = "/Library/Developer/CommandLineTools/usr/bin/python3"
	xcodePython = "/Applications/Xcode.app/Contents/Developer/usr/bin/python3"
)

// pythonCandidates lists the python3 programs worth asking for a version,
// best first. It never lists the macOS stub unless the tools it stands for
// are installed, so nothing the caller runs can open that dialog.
func pythonCandidates(e Env) []string {
	var c []string
	add := func(p string) {
		if p == "" {
			return
		}
		if e.GOOS == "darwin" && p == "/usr/bin/python3" && !e.Exists(cltPython) && !e.Exists(xcodePython) {
			return
		}
		for _, q := range c {
			if q == p {
				return
			}
		}
		c = append(c, p)
	}
	if e.GOOS == "windows" {
		return nil // Windows uses the py launcher, see FindPython
	}
	if p, err := e.LookPath("python3"); err == nil {
		add(p)
	}
	dirs := []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin"}
	if e.GOOS == "darwin" {
		dirs = append(dirs, "/Library/Frameworks/Python.framework/Versions/Current/bin")
	}
	if e.Home != "" {
		dirs = append(dirs, filepath.Join(e.Home, ".local", "bin"))
	}
	for _, d := range dirs {
		if p := filepath.Join(d, "python3"); e.Exists(p) {
			add(p)
		}
	}
	return c
}

// OSEnv is the real machine, without Python (see FindPython).
func OSEnv() Env {
	home, _ := os.UserHomeDir()
	rel, err := os.ReadFile("/etc/os-release")
	if err != nil {
		rel, _ = os.ReadFile("/usr/lib/os-release")
	}
	e := Env{GOOS: runtime.GOOS, Home: home, LookPath: exec.LookPath, Exists: isExe, OSRelease: string(rel)}
	e.LookPath = func(name string) (string, error) {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
		return Find(name) // package manager folders a GUI app's PATH lacks
	}
	return e
}

var (
	pyMu    sync.Mutex
	pyFound Python
	pyCmd   string // how a user types it
)

// FindPython finds a real Python >= 3.10. The first search starts the
// candidates to read their versions; later calls only check that the one
// found is still there.
func FindPython() (Python, bool) {
	py, _, ok := findPython()
	return py, ok
}

func findPython() (Python, string, bool) {
	pyMu.Lock()
	defer pyMu.Unlock()
	if pyFound.Path != "" && isExe(pyFound.Path) {
		return pyFound, pyCmd, true
	}
	e := OSEnv()
	if runtime.GOOS == "windows" {
		// Only the py launcher is trusted: python.exe may be the Store's stub.
		if p, err := exec.LookPath("py"); err == nil {
			if v := pythonVersion(p, "-3"); pythonOK(v) {
				pyFound, pyCmd = Python{p, v}, "py"
				return pyFound, pyCmd, true
			}
		}
		return Python{}, "", false
	}
	for _, p := range pythonCandidates(e) {
		if v := pythonVersion(p); pythonOK(v) {
			pyFound, pyCmd = Python{p, v}, "python3"
			return pyFound, pyCmd, true
		}
	}
	return Python{}, "", false
}

// pythonOK reports whether "3.12" is at least MinPython.
func pythonOK(v string) bool {
	var maj, min int
	if _, err := fmt.Sscanf(v, "%d.%d", &maj, &min); err != nil {
		return false
	}
	return maj > MinPythonMajor || maj == MinPythonMajor && min >= MinPythonMinor
}

// pythonVersion asks a python for "major.minor", once per file.
func pythonVersion(bin string, args ...string) string {
	key := "py\x00" + bin
	if st, err := os.Stat(bin); err == nil {
		key += fmt.Sprintf("\x00%d\x00%d", st.Size(), st.ModTime().UnixNano())
	}
	versionsMu.Lock()
	v, ok := versions[key]
	versionsMu.Unlock()
	if ok {
		return v
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := proc.Command(ctx, bin, append(args, "-I", "-c", "import sys;print('%d.%d' % sys.version_info[:2])")...).Output()
	v = strings.TrimSpace(string(out))
	if err != nil || !pythonOK(v) && !strings.Contains(v, ".") {
		v = ""
	}
	versionsMu.Lock()
	versions[key] = v
	versionsMu.Unlock()
	return v
}

// HintEnv is OSEnv with the real Python filled in.
func HintEnv() Env {
	e := OSEnv()
	if py, cmd, ok := findPython(); ok {
		e.Python, e.PythonCmd = py.Version, cmd
	}
	return e
}
