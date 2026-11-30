//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

func killChildrenOnExit() error { return nil }

// start puts each child in its own process group so signals reach the
// whole subtree (vp → node) and the terminal's Ctrl-C reaches only us.
func start(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd.Start()
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// parentGone closes when we are re-parented, i.e. our parent died.
func parentGone() <-chan struct{} {
	ch := make(chan struct{})
	ppid := os.Getppid()
	go func() {
		for os.Getppid() == ppid {
			time.Sleep(time.Second)
		}
		close(ch)
	}()
	return ch
}

func interrupt(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGINT) }

func kill(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
