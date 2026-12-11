package install

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ast3rrr/vidego/internal/tools"
)

// Updater keeps the app's own yt-dlp current: a newer release goes into
// <Data>/yt-dlp/<version>/, in the same form (zipapp or onedir) as the one
// in use. It never touches a yt-dlp the app did not install.
type Updater struct {
	Installer
	// Current is the yt-dlp in use; called once per Run.
	Current  func() tools.YTDLP
	Now      func() time.Time
	Interval time.Duration // default 24 hours
}

func (u *Updater) stampPath() string { return filepath.Join(tools.UpdateDir(u.Data), tools.StampName) }

func (u *Updater) due() bool {
	b, err := os.ReadFile(u.stampPath())
	if err != nil {
		return true
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	if err != nil {
		return true
	}
	d := u.Now().Sub(t)
	return d >= u.Interval || d < -time.Hour // a clock set back
}

func (u *Updater) stamp() {
	os.MkdirAll(tools.UpdateDir(u.Data), 0o755)
	os.WriteFile(u.stampPath(), []byte(u.Now().UTC().Format(time.RFC3339)), 0o644)
}

// Run checks for a newer yt-dlp, at most once per Interval, and installs
// it. It returns the installed version, or "" when nothing was installed.
// A check that could not reach GitHub is not counted, so the next run tries
// again. Run takes a while and does network I/O: call it from a goroutine.
func (u *Updater) Run(ctx context.Context) (installed string, err error) {
	u.Installer.fill()
	if u.Data == "" {
		return "", errors.New("no data folder")
	}
	if u.Now == nil {
		u.Now = time.Now
	}
	if u.Interval == 0 {
		u.Interval = 24 * time.Hour
	}
	cur := u.Current()
	if !cur.Managed {
		return "", nil
	}
	if !u.due() {
		return "", nil
	}
	tag, err := LatestTag(ctx, u.Client, u.Base)
	if err != nil {
		return "", err
	}
	if tools.CompareVersions(tag, cur.Version) <= 0 {
		u.stamp()
		return "", nil
	}
	in := u.Installer
	in.Python = ""
	if cur.Zipapp() {
		in.Python = cur.Path
	}
	if err := in.ytdlpTag(ctx, tag); err != nil {
		return "", err
	}
	u.stamp()
	u.Logf("yt-dlp updated: %s -> %s", cur.Version, tag)
	return tag, nil
}
