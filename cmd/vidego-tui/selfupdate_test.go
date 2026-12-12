package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsNewer(t *testing.T) {
	cases := []struct {
		latest, cur string
		want        bool
	}{
		{"v1.0.1", "1.0.0", true},
		{"v1.0.0", "1.0.0", false},
		{"v1.0.0", "v1.0.1", false},
		{"v1.10.0", "1.9.9", true}, // numbers, not text
		{"v2.0.0", "1.99.99", true},
		{"v1.2.3", "dev", false},
		{"garbage", "1.0.0", false},
		{"v1.0", "1.0.0", false},
	}
	for _, c := range cases {
		if got := isNewer(c.latest, c.cur); got != c.want {
			t.Errorf("isNewer(%q, %q) = %v, want %v", c.latest, c.cur, got, c.want)
		}
	}
}

func TestArchiveName(t *testing.T) {
	cases := []struct{ ver, os, arch, want string }{
		{"v1.2.3", "linux", "amd64", "vidego-tui-1.2.3-linux-amd64.tar.gz"},
		{"1.2.3", "darwin", "arm64", "vidego-tui-1.2.3-darwin-arm64.tar.gz"},
		{"v1.2.3", "windows", "arm64", "vidego-tui-1.2.3-windows-arm64.zip"},
	}
	for _, c := range cases {
		got, err := archiveName(c.ver, c.os, c.arch)
		if err != nil || got != c.want {
			t.Errorf("archiveName(%q, %q, %q) = %q, %v; want %q", c.ver, c.os, c.arch, got, err, c.want)
		}
	}
	for _, c := range [][3]string{{"v1.2.3", "freebsd", "amd64"}, {"v1.2.3", "linux", "386"}, {"dev", "linux", "amd64"}} {
		if got, err := archiveName(c[0], c[1], c[2]); err == nil {
			t.Errorf("archiveName(%v) = %q, want an error", c, got)
		}
	}
}

func TestParseSums(t *testing.T) {
	h1 := strings.Repeat("a", 64)
	h2 := strings.Repeat("B", 64)
	got := parseSums(h1 + "  vidego-tui-1.0.0-linux-amd64.tar.gz\n" +
		h2 + " *vidego-tui-1.0.0-windows-amd64.zip\r\n" +
		"short  nope\n\nnot a line\n")
	if len(got) != 2 || got["vidego-tui-1.0.0-linux-amd64.tar.gz"] != h1 ||
		got["vidego-tui-1.0.0-windows-amd64.zip"] != strings.ToLower(h2) {
		t.Errorf("got %v", got)
	}
}

func makeTarGz(t *testing.T, files map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func makeZip(t *testing.T, files map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	return buf.Bytes()
}

func TestExtractBinary(t *testing.T) {
	files := map[string]string{"vidego-tui": "BIN", "LICENSE": "x", "README.md": "y"}
	if b, err := extractBinary(makeTarGz(t, files), "linux"); err != nil || string(b) != "BIN" {
		t.Errorf("tar.gz: %q, %v", b, err)
	}
	win := map[string]string{"vidego-tui.exe": "EXE", "LICENSE": "x"}
	if b, err := extractBinary(makeZip(t, win), "windows"); err != nil || string(b) != "EXE" {
		t.Errorf("zip: %q, %v", b, err)
	}
	if _, err := extractBinary(makeTarGz(t, map[string]string{"LICENSE": "x"}), "linux"); err == nil {
		t.Error("an archive without the program should fail")
	}
}

// releaseServer serves a fake release v1.2.0 of the platform's archive.
func releaseServer(t *testing.T, goos string, archive []byte, hash string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var apiCalls atomic.Int32
	name, _ := archiveName("v1.2.0", goos, "arm64")
	mux := http.NewServeMux()
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		apiCalls.Add(1)
		fmt.Fprint(w, `{"tag_name":"v1.2.0"}`)
	})
	mux.HandleFunc("/dl/v1.2.0/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s  %s\n%s  other.txt\n", hash, name, strings.Repeat("0", 64))
	})
	mux.HandleFunc("/dl/v1.2.0/"+name, func(w http.ResponseWriter, r *http.Request) { w.Write(archive) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &apiCalls
}

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestUpdateReplacesExecutable(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			var archive []byte
			if goos == "windows" {
				archive = makeZip(t, map[string]string{"vidego-tui.exe": "NEW", "LICENSE": "x"})
			} else {
				archive = makeTarGz(t, map[string]string{"vidego-tui": "NEW", "LICENSE": "x"})
			}
			srv, _ := releaseServer(t, goos, archive, sha(archive))
			exe := filepath.Join(t.TempDir(), "vidego-tui")
			os.WriteFile(exe, []byte("OLD"), 0o755)
			var out bytes.Buffer
			u := &updater{client: srv.Client(), api: srv.URL + "/api", files: srv.URL + "/dl",
				goos: goos, goarch: "arm64", exe: exe, out: &out}
			if err := u.run(context.Background(), "1.0.0"); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(exe); string(b) != "NEW" {
				t.Errorf("executable holds %q", b)
			}
			if !strings.Contains(out.String(), "Updated to vidego-tui v1.2.0") {
				t.Errorf("output: %q", out.String())
			}
			old, err := os.ReadFile(exe + ".old")
			if goos == "windows" {
				if err != nil || string(old) != "OLD" {
					t.Errorf("the old file should be moved aside: %q, %v", old, err)
				}
				removeOld(exe)
				if _, err := os.Stat(exe + ".old"); err == nil {
					t.Error("removeOld left the old file")
				}
			} else if err == nil {
				t.Error("no .old file expected off Windows")
			}
			if left, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), ".vidego-tui-*")); len(left) > 0 {
				t.Errorf("temporary files left: %v", left)
			}
		})
	}
}

func TestUpdateRejectsBadChecksum(t *testing.T) {
	archive := makeTarGz(t, map[string]string{"vidego-tui": "NEW"})
	srv, _ := releaseServer(t, "linux", archive, strings.Repeat("f", 64))
	exe := filepath.Join(t.TempDir(), "vidego-tui")
	os.WriteFile(exe, []byte("OLD"), 0o755)
	u := &updater{client: srv.Client(), api: srv.URL + "/api", files: srv.URL + "/dl",
		goos: "linux", goarch: "arm64", exe: exe, out: &bytes.Buffer{}}
	err := u.run(context.Background(), "1.0.0")
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("got %v", err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "OLD" {
		t.Errorf("the executable was changed: %q", b)
	}
}

func TestUpdateWhenCurrent(t *testing.T) {
	srv, _ := releaseServer(t, "linux", nil, "")
	var out bytes.Buffer
	u := &updater{client: srv.Client(), api: srv.URL + "/api", files: srv.URL + "/dl",
		goos: "linux", goarch: "arm64", exe: "/nonexistent", out: &out}
	if err := u.run(context.Background(), "1.2.0"); err != nil || !strings.Contains(out.String(), "up to date") {
		t.Errorf("got %v, %q", err, out.String())
	}
}

func TestCheckForUpdateCachesForADay(t *testing.T) {
	srv, calls := releaseServer(t, "linux", nil, "")
	cache := filepath.Join(t.TempDir(), "sub", "tui-update.json")
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	check := func(cur string, at time.Time) string {
		return checkForUpdate(context.Background(), srv.Client(), srv.URL+"/api", cache, cur, at)
	}
	if got := check("1.0.0", now); got != "v1.2.0" || calls.Load() != 1 {
		t.Fatalf("first check: %q, %d calls", got, calls.Load())
	}
	if got := check("1.0.0", now.Add(23*time.Hour)); got != "v1.2.0" || calls.Load() != 1 {
		t.Errorf("within a day: %q, %d calls", got, calls.Load())
	}
	if got := check("1.2.0", now.Add(23*time.Hour)); got != "" {
		t.Errorf("current version: %q", got)
	}
	if got := check("1.0.0", now.Add(25*time.Hour)); got != "v1.2.0" || calls.Load() != 2 {
		t.Errorf("after a day: %q, %d calls", got, calls.Load())
	}
	if got := check("dev", now.Add(72*time.Hour)); got != "" || calls.Load() != 2 {
		t.Errorf("dev: %q, %d calls", got, calls.Load())
	}
}

func TestCheckForUpdateOffline(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	got := checkForUpdate(context.Background(), srv.Client(), srv.URL, filepath.Join(t.TempDir(), "c.json"), "1.0.0", time.Now())
	if got != "" {
		t.Errorf("got %q", got)
	}
}
