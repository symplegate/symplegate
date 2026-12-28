//go:build !unix

package extproc

// nonBlock is no flag where the system has no named pipes of unix.
const nonBlock = 0
