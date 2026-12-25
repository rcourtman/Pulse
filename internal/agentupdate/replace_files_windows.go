package agentupdate

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/windows"
)

// renameExecutable replaces a service image in one filesystem operation. The
// running image must still have another name (the backup or failed link).
// Without POSIX semantics Windows refuses to replace an open executable.
// Never move the service aside first, even on filesystems without this API.
func renameExecutable(from, to string) error {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	target, err := filepath.Abs(to)
	if err != nil {
		return err
	}
	name, err := windows.UTF16FromString(target)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(source, windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return &os.PathError{Op: "open for rename", Path: from, Err: err}
	}
	defer windows.CloseHandle(handle)

	// FILE_RENAME_INFO starts with flags padded to pointer alignment, then a
	// null RootDirectory handle, a byte count and the variable UTF-16 name.
	// FileNameLength excludes the terminating null.
	const lengthOffset = 2 * (strconv.IntSize / 8)
	info := make([]byte, lengthOffset+4+2*len(name))
	binary.LittleEndian.PutUint32(info, windows.FILE_RENAME_REPLACE_IF_EXISTS|windows.FILE_RENAME_POSIX_SEMANTICS)
	binary.LittleEndian.PutUint32(info[lengthOffset:], uint32(2*(len(name)-1)))
	for i, unit := range name {
		binary.LittleEndian.PutUint16(info[lengthOffset+4+2*i:], unit)
	}
	if err := windows.SetFileInformationByHandle(handle, windows.FileRenameInfoEx, &info[0], uint32(len(info))); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}
