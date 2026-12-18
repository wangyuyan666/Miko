//go:build windows

package cli

import "errors"

func reexecSelf() error {
	return errors.New("in-place restart not supported on Windows")
}
