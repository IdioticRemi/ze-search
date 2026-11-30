package main

import (
	"fmt"
	"os"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

// killChildrenOnExit puts this process in a job object that kills every
// process in it when the last handle closes, i.e. when we exit for any
// reason, including being killed. Children and grandchildren inherit the job.
func killChildrenOnExit() error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("create job object: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return fmt.Errorf("configure job object: %w", err)
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		return fmt.Errorf("assign job object: %w", err)
	}
	return nil // the handle stays open until the process exits
}

func start(cmd *exec.Cmd) error { return cmd.Start() }

// parentGone closes when the process that started us exits. The handle is
// opened up front, so a reused PID can't be mistaken for the parent.
func parentGone() <-chan struct{} {
	ch := make(chan struct{})
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(os.Getppid()))
	if err != nil {
		return ch // can't watch it; the job object still covers our own death
	}
	go func() {
		_, _ = windows.WaitForSingleObject(h, windows.INFINITE)
		close(ch)
	}()
	return ch
}

func alive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return err == windows.ERROR_ACCESS_DENIED
	}
	defer windows.CloseHandle(h)
	var code uint32
	return windows.GetExitCodeProcess(h, &code) == nil && code == 259 // STILL_ACTIVE
}

// interrupt is a no-op: Windows can't deliver Ctrl-C to one child, and a
// console Ctrl-C already reached it. kill and the job object do the rest.
func interrupt(*exec.Cmd) {}

func kill(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
