//go:build !windows

package run

import (
	"os/exec"
	"syscall"
)

// shellCommand runs the task through the user's shell, the same way the model's
// RUN tool does: tasks are written as shell lines ("go test ./... 2>&1"), not as
// argv arrays.
func shellCommand(command string) *exec.Cmd {
	return exec.Command("sh", "-c", command)
}

// configureProcess puts the child in its own process group, so stopping a task
// stops the compiler it spawned instead of leaving orphans behind.
func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killProcessTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if pgid, err := syscall.Getpgid(cmd.Process.Pid); err == nil {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		return
	}
	_ = cmd.Process.Kill()
}
