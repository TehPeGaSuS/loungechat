//go:build !unix

package core

import (
	"os"
	"os/exec"
)

func setProcGroup(cmd *exec.Cmd) {}

func signalGroup(p *os.Process, kill bool) { p.Kill() }
