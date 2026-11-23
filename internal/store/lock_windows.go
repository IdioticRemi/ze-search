//go:build windows

package store

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	modKernel32      = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = modKernel32.NewProc("LockFileEx")
	procUnlockFileEx = modKernel32.NewProc("UnlockFileEx")
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002
	errLockViolation        = syscall.Errno(33)
)

// acquireDataLock acquires a non-blocking Windows LockFileEx advisory lock on
// ze-search.data.lock. The OS kernel automatically releases the lock if the
// process exits or crashes, allowing interrupted cutovers to resume cleanly.
func acquireDataLock(dataDir string, exclusive bool) (func(), error) {
	lockPath := filepath.Join(dataDir, dataLockFilename)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open data lock: %w", err)
	}
	var flags uintptr = lockfileFailImmediately
	if exclusive {
		flags |= lockfileExclusiveLock
	}
	var ol syscall.Overlapped
	r1, _, e1 := procLockFileEx.Call(
		f.Fd(),
		flags,
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ol)),
	)
	if r1 == 0 {
		_ = f.Close()
		if e1 == errLockViolation || e1 == syscall.ERROR_IO_PENDING {
			return nil, ErrUpgradeInProgress
		}
		return nil, fmt.Errorf("lock data directory: %w", e1)
	}
	return func() {
		var uol syscall.Overlapped
		_, _, _ = procUnlockFileEx.Call(f.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&uol)))
		_ = f.Close()
	}, nil
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	err = f.Sync()
	cerr := f.Close()
	if err != nil {
		return err
	}
	return cerr
}

// syncDir is a no-op on Windows because directory handles cannot be flushed
// via standard Sync().
func syncDir(string) error { return nil }
