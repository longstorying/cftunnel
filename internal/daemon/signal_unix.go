//go:build !windows

package daemon

import (
	"os/exec"
	"syscall"
)

// Only the supervisor should receive terminal interrupts. Otherwise its
// child can exit first and make a normal Ctrl+C look like a startup failure.
func prepareManagedConnector(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// stopChildProcess 优雅终止子进程（Unix: SIGINT）
func stopChildProcess(cmd *exec.Cmd) {
	cmd.Process.Signal(syscall.SIGINT)
}
