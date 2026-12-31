//go:build !windows

package main

import (
	"errors"
	"syscall"
)

// isConnReset reports a connection reset by its peer.
func isConnReset(err error) bool { return errors.Is(err, syscall.ECONNRESET) }
