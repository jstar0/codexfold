// Package junction reads and writes the folder links of NTFS. They need no
// administrator rights, unlike symbolic links, and Windows uses the same kind
// for a folder on which a volume is mounted.
package junction

import (
	"encoding/binary"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A REPARSE_DATA_BUFFER is an 8 byte header, the offset and length of both
// names, then the names, each with its terminating zero.
const (
	header = 8
	names  = 16
)

// Set makes the folder at path lead to target, which is written as Windows
// itself does: \??\C:\folder or \??\Volume{…}\. Programs show label.
func Set(path, target, label string) error {
	substitute, err := windows.UTF16FromString(target)
	if err != nil {
		return err
	}
	printed, err := windows.UTF16FromString(label)
	if err != nil {
		return err
	}
	size := names + 2*(len(substitute)+len(printed))
	if size > windows.MAXIMUM_REPARSE_DATA_BUFFER_SIZE {
		return errors.New("the junction target is too long")
	}
	data := binary.LittleEndian.AppendUint32(make([]byte, 0, size), windows.IO_REPARSE_TAG_MOUNT_POINT)
	for _, value := range []int{size - header, 0, 0, 2 * (len(substitute) - 1), 2 * len(substitute), 2 * (len(printed) - 1)} {
		data = binary.LittleEndian.AppendUint16(data, uint16(value))
	}
	for _, unit := range append(substitute, printed...) {
		data = binary.LittleEndian.AppendUint16(data, unit)
	}
	handle, err := open(path, windows.FILE_WRITE_ATTRIBUTES)
	if err != nil {
		return err
	}
	var returned uint32
	err = windows.DeviceIoControl(handle, windows.FSCTL_SET_REPARSE_POINT, &data[0], uint32(len(data)), nil, 0, &returned, nil)
	return errors.Join(err, windows.CloseHandle(handle))
}

// Get returns the target and label of the junction at path.
func Get(path string) (target, label string, err error) {
	handle, err := open(path, 0)
	if err != nil {
		return "", "", err
	}
	defer windows.CloseHandle(handle)
	data := make([]byte, windows.MAXIMUM_REPARSE_DATA_BUFFER_SIZE)
	var returned uint32
	if err := windows.DeviceIoControl(handle, windows.FSCTL_GET_REPARSE_POINT, nil, 0, &data[0], uint32(len(data)), &returned, nil); err != nil {
		return "", "", err
	}
	data = data[:returned]
	if len(data) < names || binary.LittleEndian.Uint32(data) != windows.IO_REPARSE_TAG_MOUNT_POINT {
		return "", "", errors.New("the link is not a junction")
	}
	read := func(field int) (string, error) {
		start := names + int(binary.LittleEndian.Uint16(data[field:]))
		length := int(binary.LittleEndian.Uint16(data[field+2:]))
		if start+length > len(data) {
			return "", errors.New("the junction is damaged")
		}
		if length < 2 {
			return "", nil
		}
		return windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(&data[start])), length/2)), nil
	}
	target, targetErr := read(8)
	label, labelErr := read(12)
	return target, label, errors.Join(targetErr, labelErr)
}

func open(path string, access uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(name, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
}
