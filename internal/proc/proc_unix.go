//go:build unix

package proc

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// prepare puts the child in its own process group and kills the whole group
// on cancel.
func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
