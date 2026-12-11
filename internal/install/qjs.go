package install

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// QuickJSVersion is the QuickJS-ng release the app installs as yt-dlp's
// JavaScript fallback.
const QuickJSVersion = "v0.18.0"

// qjsSums are the SHA-256s of the release files (the project publishes no
// checksum list: they were computed from the downloads of that release and
// match GitHub's own digests). Only these are ever installed.
var qjsSums = map[string]string{
	"qjs-darwin-arm64":       "91fe89916d3b0a6c01c4dc8382a99c3c1fd91ecfc214aa81ca051902bcce590d",
	"qjs-darwin-x86_64":      "fa2c5dc78095daff566b32fab995ced12927875253b84216b91b834af2ef2b74",
	"qjs-linux-x86_64":       "85ded23b9fabe8c1644fc40a8d2bbdd71157affcbd807359c618cc717ee24d7d",
	"qjs-linux-aarch64":      "2c005c7171424a598d31c53c8dc4a0ae2e4958eb6fbb37908c885a307c78187c",
	"qjs-windows-x86_64.exe": "ff03398d74ea6e6bd3a8e58058f7003225abcac229d7d57775b7aaae812a49c7",
}

// QuickJSAsset is the release file for goos/goarch. There is no Windows
// ARM64 build: the x86-64 one runs emulated.
func QuickJSAsset(goos, goarch string) (string, error) {
	switch goos + "/" + goarch {
	case "darwin/arm64":
		return "qjs-darwin-arm64", nil
	case "darwin/amd64":
		return "qjs-darwin-x86_64", nil
	case "linux/amd64":
		return "qjs-linux-x86_64", nil
	case "linux/arm64":
		return "qjs-linux-aarch64", nil
	case "windows/amd64", "windows/arm64":
		return "qjs-windows-x86_64.exe", nil
	}
	return "", fmt.Errorf("no QuickJS build for %s/%s", goos, goarch)
}

// QuickJS installs QuickJS into <Data>/bin/qjs[.exe] unless it is there.
func (i *Installer) QuickJS(ctx context.Context) error {
	i.fill()
	name, err := QuickJSAsset(i.GOOS, i.GOARCH)
	if err != nil {
		return err
	}
	want := i.QJSSums[name]
	exe := "qjs"
	if i.GOOS == "windows" {
		exe += ".exe"
	}
	final := filepath.Join(i.Data, "bin", exe)
	if st, err := os.Stat(final); err == nil && st.Mode().IsRegular() {
		return nil
	}
	tmp, err := i.scratch()
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	f := filepath.Join(tmp, exe)
	u := i.Base + "/quickjs-ng/quickjs/releases/download/" + QuickJSVersion + "/" + name
	if err := download(ctx, i.Client, u, f, want, 50<<20, i.step("Downloading QuickJS")); err != nil {
		return err
	}
	if err := os.Chmod(f, 0o755); err != nil {
		return err
	}
	i.Progress(Progress{Step: "Verifying QuickJS"})
	if err := i.Verify(ctx, "quickjs", []string{f}, ""); err != nil {
		return fmt.Errorf("the downloaded QuickJS does not work: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return err
	}
	return os.Rename(f, final)
}
