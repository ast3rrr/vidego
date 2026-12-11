//go:build !unix && !windows

package proc

import "os/exec"

func prepare(*exec.Cmd) {}
