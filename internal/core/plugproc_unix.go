//go:build unix

package core

import (
	"os"
	"os/exec"
	"syscall"
)

// A plugin runs in its own process group, so stopping it also stops
// anything it started.
func setProcGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func signalGroup(p *os.Process, kill bool) {
	sig := syscall.SIGTERM
	if kill {
		sig = syscall.SIGKILL
	}
	if syscall.Kill(-p.Pid, sig) != nil && kill {
		p.Kill()
	}
}
