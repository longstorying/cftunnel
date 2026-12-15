//go:build windows

package daemon

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// Preserve the console output handles but let the supervisor own Ctrl+C.
func prepareManagedConnector(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

// Request shutdown from the connector's console group. A detached supervisor
// can lack a console, so fall back to its owned process handle, never a
// separate taskkill process inheriting the manager's credentials.
func stopChildProcess(cmd *exec.Cmd) {
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(cmd.Process.Pid)); err != nil {
		_ = cmd.Process.Kill()
	}
}
