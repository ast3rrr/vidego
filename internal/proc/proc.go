// Package proc starts the helper programs vidego runs (yt-dlp, QuickJS,
// ffmpeg) the way a GUI app should: no console window on Windows, and on
// Unix a process group that is killed whole when the command is canceled,
// so the helpers a helper starts die with it.
package proc

import (
	"context"
	"os/exec"
	"time"
)

// WaitDelay is how long Wait lets the pipes drain after the process exits
// or is killed.
const WaitDelay = 3 * time.Second

// Command is exec.CommandContext with the platform's settings. Canceling
// ctx kills the process and its children.
func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	prepare(cmd)
	cmd.WaitDelay = WaitDelay
	return cmd
}
