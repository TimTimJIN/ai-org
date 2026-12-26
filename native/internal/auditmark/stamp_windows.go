package auditmark

import (
	"encoding/binary"
	"errors"
	"io"
	"syscall"
	"unsafe"
)

type Stamp struct {
	Volume                    uint32
	FileID                    uint64
	Size                      uint64
	LastWriteTime, ChangeTime int64
	Counter                   uint32
}

var basicInfoProc = syscall.NewLazyDLL("kernel32.dll").NewProc("GetFileInformationByHandleEx")

// ReadStamp samples one handle without following a final reparse point.
func ReadStamp(path string, database bool) (Stamp, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return Stamp{}, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return Stamp{}, err
	}
	defer syscall.CloseHandle(h)
	kind, err := syscall.GetFileType(h)
	if err != nil {
		return Stamp{}, err
	}
	if kind != syscall.FILE_TYPE_DISK {
		return Stamp{}, errors.New("通常ファイルではありません")
	}
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &info); err != nil {
		return Stamp{}, err
	}
	if info.FileAttributes&(syscall.FILE_ATTRIBUTE_DIRECTORY|syscall.FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
		return Stamp{}, errors.New("通常ファイルではありません")
	}
	// FILE_BASIC_INFO includes trailing padding on Windows.
	var basic struct {
		Creation, Access, Write, Change int64
		Attributes, Padding             uint32
	}
	if err := basicInfoProc.Find(); err != nil {
		return Stamp{}, err
	}
	if ok, _, err := basicInfoProc.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&basic)), unsafe.Sizeof(basic)); ok == 0 {
		return Stamp{}, err
	}
	s := Stamp{Volume: info.VolumeSerialNumber, FileID: uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow), Size: uint64(info.FileSizeHigh)<<32 | uint64(info.FileSizeLow), LastWriteTime: basic.Write, ChangeTime: basic.Change}
	if database {
		var header [100]byte
		var n uint32
		if err := syscall.ReadFile(h, header[:], &n, nil); err != nil {
			return Stamp{}, err
		}
		if n != 100 {
			return Stamp{}, io.ErrUnexpectedEOF
		}
		if string(header[:16]) != "SQLite format 3\x00" || header[18] != 1 || header[19] != 1 {
			return Stamp{}, errors.New("SQLite の形式またはジャーナルモードが不正です")
		}
		s.Counter = binary.BigEndian.Uint32(header[24:28])
	}
	return s, nil
}
