//go:build unix

package extproc

import "syscall"

// nonBlock lets the open of a named pipe return at once instead of waiting
// for a writer.
const nonBlock = syscall.O_NONBLOCK
