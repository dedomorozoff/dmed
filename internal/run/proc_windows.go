//go:build windows

package run

import (
	"os/exec"
	"strconv"
	"syscall"
)

// shellCommand runs the task through cmd, the same way the model's RUN tool
// does: tasks are written as shell lines, not as argv arrays.
func shellCommand(command string) *exec.Cmd {
	return exec.Command("cmd", "/c", command)
}

// configureProcess hides the console window a GUI build would otherwise flash
// for every task.
func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// killProcessTree uses taskkill /T because Windows has no process groups to
// signal: /T walks the parent-child tree and /F makes sure a console child that
// ignores CTRL_C_EVENT still dies.
func killProcessTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	pid := strconv.Itoa(cmd.Process.Pid)
	if err := exec.Command("taskkill", "/T", "/F", "/PID", pid).Run(); err != nil {
		_ = cmd.Process.Kill()
	}
}
