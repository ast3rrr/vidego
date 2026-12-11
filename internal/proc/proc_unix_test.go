//go:build unix

package proc

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Canceling kills the helpers a command started, not only the command.
func TestCancelKillsGroup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := Command(ctx, "sh", "-c", "sleep 31337 & wait")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	cancel()
	t0 := time.Now()
	cmd.Wait()
	if time.Since(t0) > 2*time.Second {
		t.Error("Wait took long")
	}
	time.Sleep(100 * time.Millisecond)
	if out, _ := exec.Command("pgrep", "-f", "sleep 31337").Output(); strings.TrimSpace(string(out)) != "" {
		t.Errorf("child still running: %s", out)
	}
}
