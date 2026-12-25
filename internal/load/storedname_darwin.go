package load

import (
	"syscall"
	"unsafe"
)

// storedName returns the name of the last element of path as the file
// system stores it, without listing its directory: on a volume that ignores
// letter case, a name written in another case finds the entry, so its
// spelling is read with getattrlist, which needs only search permission.
// It does not follow a link at the end of path.
func storedName(path string) (string, bool) {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return "", false
	}
	// struct attrlist with ATTR_BIT_MAP_COUNT and ATTR_CMN_NAME.
	list := struct {
		bitmapCount uint16
		_           uint16
		common      uint32
		volume      uint32
		dir         uint32
		file        uint32
		fork        uint32
	}{bitmapCount: 5, common: 0x1}
	// The length of the result, then an attrreference_t, then the name.
	var buf [4 + 8 + 1024*3 + 1]byte
	const nofollow = 0x1
	if _, _, e := syscall.Syscall6(syscall.SYS_GETATTRLIST, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), nofollow, 0); e != 0 {
		return "", false
	}
	off := int(*(*int32)(unsafe.Pointer(&buf[4])))
	n := int(*(*uint32)(unsafe.Pointer(&buf[8])))
	start := 4 + off
	if off < 0 || n < 1 || start+n > len(buf) {
		return "", false
	}
	return string(buf[start : start+n-1]), true // without the final NUL
}
