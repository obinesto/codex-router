package winsetup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	advapi      = syscall.NewLazyDLL("advapi32.dll")
	setValue    = advapi.NewProc("RegSetValueExW")
	deleteValue = advapi.NewProc("RegDeleteValueW")
	broadcast   = syscall.NewLazyDLL("user32.dll").NewProc("SendMessageTimeoutW")
)

type userPath struct {
	text   string
	kind   uint32
	exists bool
}

func withEnvironmentKey(access uint32, fn func(syscall.Handle, *uint16) error) error {
	var key syscall.Handle
	subkey, _ := syscall.UTF16PtrFromString("Environment")
	name, _ := syscall.UTF16PtrFromString("Path")
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, subkey, 0, access, &key); err != nil {
		return err
	}
	defer syscall.RegCloseKey(key)
	return fn(key, name)
}

func readUserPath() (userPath, error) {
	result := userPath{kind: syscall.REG_EXPAND_SZ}
	err := withEnvironmentKey(syscall.KEY_QUERY_VALUE, func(key syscall.Handle, name *uint16) error {
		var size, kind uint32
		if err := syscall.RegQueryValueEx(key, name, nil, &kind, nil, &size); err != nil {
			if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
				return nil
			}
			return err
		}
		if kind != syscall.REG_SZ && kind != syscall.REG_EXPAND_SZ {
			return errors.New("Windows user PATH is not a string")
		}
		buffer := make([]uint16, (size+1)/2+1)
		if err := syscall.RegQueryValueEx(key, name, nil, &kind, (*byte)(unsafe.Pointer(&buffer[0])), &size); err != nil {
			return err
		}
		result = userPath{syscall.UTF16ToString(buffer), kind, true}
		return nil
	})
	return result, err
}

func writeUserPath(path userPath) error {
	err := withEnvironmentKey(syscall.KEY_SET_VALUE, func(key syscall.Handle, name *uint16) error {
		if !path.exists {
			code, _, _ := deleteValue.Call(uintptr(key), uintptr(unsafe.Pointer(name)))
			if code != 0 && code != uintptr(syscall.ERROR_FILE_NOT_FOUND) {
				return syscall.Errno(code)
			}
			return nil
		}
		text, err := syscall.UTF16FromString(path.text)
		if err != nil {
			return err
		}
		code, _, _ := setValue.Call(uintptr(key), uintptr(unsafe.Pointer(name)), 0,
			uintptr(path.kind), uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)*2))
		if code != 0 {
			return syscall.Errno(code)
		}
		return nil
	})
	if err == nil {
		environment, _ := syscall.UTF16PtrFromString("Environment")
		// Notify Explorer so terminals launched after setup get the new PATH.
		_, _, _ = broadcast.Call(0xffff, 0x001a, 0, uintptr(unsafe.Pointer(environment)), 2, 2000, 0)
	}
	return err
}

func samePath(left, right string) bool {
	left = strings.Trim(strings.TrimSpace(left), "\"")
	// Expand %NAME% expressions used by REG_EXPAND_SZ values without changing
	// the stored PATH text.
	for start := strings.IndexByte(left, '%'); start >= 0; {
		end := strings.IndexByte(left[start+1:], '%')
		if end < 0 {
			break
		}
		end += start + 1
		value, ok := os.LookupEnv(left[start+1 : end])
		if !ok {
			break
		}
		left = left[:start] + value + left[end+1:]
		next := strings.IndexByte(left[start+len(value):], '%')
		if next < 0 {
			break
		}
		start += len(value) + next
	}
	return strings.EqualFold(filepath.Clean(left), filepath.Clean(right))
}
