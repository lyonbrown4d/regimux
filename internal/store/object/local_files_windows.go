package object

import (
	"os"
	"strings"
	"syscall"
)

func openLocalObject(path string) (*os.File, error) {
	handle, err := openLocalObjectHandle(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

func openLocalObjectHandle(path string) (syscall.Handle, error) {
	fullPath, err := syscall.FullPath(path)
	if err != nil {
		return syscall.InvalidHandle, err
	}
	name, err := syscall.UTF16PtrFromString(extendLocalWindowsPath(fullPath))
	if err != nil {
		return syscall.InvalidHandle, err
	}
	// Keep existing readers usable while allowing the canonical name to be deleted.
	return syscall.CreateFile(name, syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
}

func extendLocalWindowsPath(path string) string {
	const maxUnprefixedDirectoryPath = syscall.MAX_PATH - 12
	if len(path) < maxUnprefixedDirectoryPath || strings.HasPrefix(path, `\\?\`) ||
		strings.HasPrefix(path, `\\.\`) || strings.HasPrefix(path, `\??\`) {
		return path
	}
	if uncPath, ok := strings.CutPrefix(path, `\\`); ok {
		return `\\?\UNC\` + uncPath
	}
	return `\\?\` + path
}
