//go:build !windows

package cli

import (
	"os"
	"path/filepath"
	"syscall"
)

func reexecSelf() error {
	execPath, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
		execPath = resolved
	}
	return syscall.Exec(execPath, os.Args, os.Environ())
}
