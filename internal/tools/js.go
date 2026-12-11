package tools

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
)

// JS is a JavaScript runtime yt-dlp can use to solve YouTube's challenges.
type JS struct {
	Name string // "deno", "node" or "bun"
	Path string
}

// FindJS looks for the user's own runtime: deno, then node, then bun. The
// zero JS means there is none.
func FindJS() JS {
	home, _ := os.UserHomeDir()
	extra := func(sub ...string) []string {
		if home == "" {
			return nil
		}
		return []string{filepath.Join(append([]string{home}, sub...)...)}
	}
	if p, err := Find("deno", extra(".deno", "bin")...); err == nil {
		return JS{"deno", p}
	}
	nodeDirs := extra(".volta", "bin")
	nodeDirs = append(nodeDirs, nvmBins(home)...)
	if runtime.GOOS == "windows" {
		for _, e := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			if d := os.Getenv(e); d != "" {
				nodeDirs = append(nodeDirs, filepath.Join(d, "nodejs"))
			}
		}
	}
	if p, err := Find("node", nodeDirs...); err == nil {
		return JS{"node", p}
	}
	if p, err := Find("bun", extra(".bun", "bin")...); err == nil {
		return JS{"bun", p}
	}
	return JS{}
}

// nvmBins lists the bin folders of nvm's installed node versions, newest
// first. It looks at the file system only.
func nvmBins(home string) []string {
	if home == "" || runtime.GOOS == "windows" {
		return nil
	}
	m, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "v*", "bin"))
	sort.Slice(m, func(i, j int) bool { return nodeVer(m[i]) > nodeVer(m[j]) })
	return m
}

// nodeVer turns ".../v24.18.1/bin" into a sortable number.
func nodeVer(binDir string) int {
	s := filepath.Base(filepath.Dir(binDir))
	n, part, v := 0, 0, 0
	for _, c := range s[1:] {
		switch {
		case c >= '0' && c <= '9':
			part = part*10 + int(c-'0')
		default:
			v = v*1000 + part
			part = 0
			n++
		}
	}
	v = v*1000 + part
	for ; n < 2; n++ {
		v *= 1000
	}
	return v
}

// QuickJS is the QuickJS the app installed into <data>/bin, "" when there is
// none. It is yt-dlp's JavaScript fallback when the system has no runtime.
func QuickJS(data string) string {
	if data == "" {
		return ""
	}
	p := filepath.Join(data, "bin", "qjs"+exeSuffix())
	if isExe(p) {
		return p
	}
	return ""
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}
