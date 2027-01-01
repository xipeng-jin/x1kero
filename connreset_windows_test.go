//go:build windows

package main

import (
	"errors"
	"syscall"
)

// isConnReset reports a connection reset by its peer. Winsock reports it as
// WSAECONNRESET, which syscall.ECONNRESET (an invented errno on Windows)
// does not match.
func isConnReset(err error) bool {
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.WSAECONNRESET)
}
